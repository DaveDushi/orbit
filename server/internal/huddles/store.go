// Package huddles is Orbit's audio calls with optional video and screen share in a channel or DM (fork; design in
// .ai/huddles.md). The media goes through Cloudflare Realtime: Orbit keeps who is in which huddle, checks who may
// join, and carries the SDP between its clients and Cloudflare's SFU API.
//
//   - cloudflare.go: the client of Cloudflare's SFU and TURN APIs.
//   - store.go: the live huddles and their participants; every change publishes a `huddle` event on the live socket.
//   - settings.go: the installation's Cloudflare app (Admin → Huddles) and the month's egress estimate.
//   - sweep.go: the loop that removes participants without a heartbeat and counts the estimate.
//   - routes.go: the routes.
//
// A client never sees a Cloudflare session id or track name: it names a participant and a track kind, and the
// server maps them inside the caller's own huddle. Cloudflare is never called inside a database transaction.
package huddles

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// MaxParticipants is how many people one huddle holds.
	MaxParticipants = 15
	// HeartbeatEvery is how often a client says that it is still there; a participant that is silent for StaleAfter
	// is removed.
	HeartbeatEvery = 15 * time.Second
	StaleAfter     = 45 * time.Second
	// credentialsTTL is how long a join's TURN credentials work. A reconnect joins again and gets new ones.
	credentialsTTL = 6 * time.Hour
	// maxSDPBytes is the largest offer or answer a client may send.
	maxSDPBytes = 64 * 1024
	// Topic is the live socket's topic of huddle events.
	Topic = "huddle"
)

// The kinds of track a participant publishes, one of each at most.
const (
	KindAudio  = "audio"
	KindVideo  = "video"
	KindScreen = "screen"
)

var kinds = []string{KindAudio, KindVideo, KindScreen}

var (
	// ErrNotFound: no such huddle, conversation or participant for the caller. One answer for all of them.
	ErrNotFound = errors.New("huddle not found")
	// ErrOff: no Cloudflare app is saved.
	ErrOff = errors.New("huddles are off")
	// ErrFull: the huddle has MaxParticipants people.
	ErrFull = errors.New("huddle is full")
	// ErrQuota: the month's egress estimate reached the cap.
	ErrQuota = errors.New("huddle quota reached")
)

// ForbiddenError is a refusal with a reason for the person.
type ForbiddenError struct{ Detail string }

func (e *ForbiddenError) Error() string { return e.Detail }

// InvalidError names the field of a request that is wrong.
type InvalidError struct{ Field string }

func (e *InvalidError) Error() string { return "invalid " + e.Field }

// Participant is a person in a huddle.
type Participant struct {
	ID       id.ID            `json:"id"`
	UserID   id.ID            `json:"user_id"`
	JoinedAt timestamp.Millis `json:"joined_at"`
	Muted    bool             `json:"muted"`
	// Agent: the agent that listens (.ai/huddle-voice.md); its voice is its audio track.
	Agent bool `json:"agent"`
	// Tracks is what this participant publishes now: one track of a kind at most.
	Tracks []Track `json:"tracks"`
}

// Track is a publication of a participant. Its id changes each time the participant publishes the kind again
// (camera off and on), so a client knows that what it pulled before is over.
type Track struct {
	ID   id.ID  `json:"id"`
	Kind string `json:"kind"`
}

// Huddle is a live huddle.
type Huddle struct {
	ID             id.ID            `json:"id"`
	ConversationID id.ID            `json:"conversation_id"`
	StartedBy      id.ID            `json:"started_by"`
	StartedAt      timestamp.Millis `json:"started_at"`
	Participants   []Participant    `json:"participants"`
	// Notes is the huddle's notes while they take the transcript (.ai/huddle-notes.md); nil when they are off.
	Notes *NotesOn `json:"notes"`
	// Voice is the agent that listens in this huddle; nil: none.
	Voice *VoiceOn `json:"voice"`
	// Invites is who was asked into the huddle and where their ring is: the caller's "Calling…" view.
	Invites []Invite `json:"invites"`
}

// Started is a huddle that a join began, for the push notification.
type Started struct {
	WorkspaceID    id.ID
	ConversationID id.ID
	HuddleID       id.ID
	StarterID      id.ID
}

// Store is the huddles of one database.
type Store struct {
	db     *db.Database
	chat   *chat.Store
	hub    *live.Hub
	client *Client
	appKey *[32]byte
	// OnStarted is told about each new huddle after its events went out (the push notification); nil tells nobody.
	OnStarted func(Started)
	// OnRing is told who a change rang (the push that rings a phone); nil tells nobody.
	OnRing func(Rung)
	// OnRingStopped is told about each ring that ended while it rang (the push that ends an iPhone's call); nil
	// tells nobody.
	OnRingStopped func(RingStop)
	started       time.Time
	// notes is what huddle notes need (SetNotes); nil: notes cannot start.
	notes *Notes
	// retainedAt is the sweeper's last look for notes past their retention (per server).
	retainedAt time.Time
	// voice runs the listening agent (SetVoice); nil: it cannot listen.
	voice *voiceRuntime
}

// NewStore is the huddles of database. appKey seals the Cloudflare secrets; without one huddles cannot be set up.
func NewStore(database *db.Database, chatStore *chat.Store, client *Client, appKey *[32]byte) *Store {
	return &Store{db: database, chat: chatStore, hub: live.Of(database), client: client, appKey: appKey,
		started: time.Now()}
}

// event is a huddle event for the live socket.
type event struct {
	readers live.Recipients
	body    map[string]any
	// missed is not an event of the socket: after the commit the DM gets its "Missed huddle" message.
	missed *missedNote
	// notes is not an event of the socket either: notes that ended get their message and agent run after the commit.
	notes *id.ID
	// stop is not an event of the socket either: after the commit, the ring's call ends on the person's iPhones.
	stop *RingStop
}

func updated(readers live.Recipients, huddle *Huddle) event {
	return event{readers: readers, body: map[string]any{"type": "huddle.updated", "huddle": huddle}}
}

func ended(readers live.Recipients, huddleID, conversationID id.ID) event {
	return event{readers: readers, body: map[string]any{"type": "huddle.ended", "huddle_id": huddleID,
		"conversation_id": conversationID}}
}

// write runs a change of a workspace's huddles and publishes its events. The hub's write lock is held from before
// the transaction until the events are out, so they are published in commit order.
func (s *Store) write(ctx context.Context, workspaceID id.ID, change func(ctx context.Context, tx *sql.Tx) ([]event, error)) error {
	ctx = context.WithoutCancel(ctx)
	release, err := s.hub.WriteLock(ctx, workspaceID)
	if err != nil {
		return err
	}
	unlock := sync.OnceFunc(release)
	defer unlock()
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	events, err := change(ctx, tx)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	var (
		published []live.NewEvent
		notes     []missedNote
		ended     []id.ID
		stops     []RingStop
	)
	for _, e := range events {
		if e.missed != nil {
			notes = append(notes, *e.missed)
			continue
		}
		if e.notes != nil {
			ended = append(ended, *e.notes)
			continue
		}
		if e.stop != nil {
			stops = append(stops, *e.stop)
			continue
		}
		published = append(published, live.NewEvent{Recipients: e.readers, Topic: Topic, Event: e.body})
	}
	if _, err := s.hub.Publish(ctx, workspaceID, published); err != nil {
		// The change is done; the clients get the huddle again with their next heartbeat.
		slog.Warn("huddle events for the live socket", "error", err.Error())
	}
	unlock()
	if s.OnRingStopped != nil {
		for _, stop := range stops {
			s.OnRingStopped(stop)
		}
	}
	for _, note := range notes {
		// A chat write of its own, after this one: it takes the same lock.
		if err := s.chat.SendHuddleNote(ctx, note.workspaceID, note.callerID, note.conversationID,
			"huddle-missed-"+note.huddleID.String(), missedBody); err != nil {
			slog.Warn("missed huddle message", "error", err.Error())
		}
	}
	for _, notesID := range ended {
		// The sweeper tries again when this fails.
		if err := s.afterNotes(ctx, notesID); err != nil {
			slog.Warn("huddle notes after their end", "notes_id", notesID, "error", err.Error())
		}
	}
	return nil
}

// loadHuddles is the huddles of a workspace (all of them, or only one) with their participants.
func loadHuddles(ctx context.Context, q db.Querier, workspaceID id.ID, only *id.ID) ([]Huddle, error) {
	args := []any{workspaceID}
	one, oneParticipants := "", ""
	if only != nil {
		one, oneParticipants = " AND id = $2", " AND p.huddle_id = $2"
		args = append(args, *only)
	}
	rows, err := q.QueryContext(ctx, "SELECT h.id, h.conversation_id, h.started_by, h.started_at, n.id, n.started_by, "+
		"n.started_at, v.driver_id, v.agent_user_id, v.state, v.detail, v.quiet, v.started_at, au.display_name FROM huddles h "+
		"LEFT JOIN huddle_notes n ON n.huddle_id = h.id AND n.status = 'live' LEFT JOIN huddle_voices v ON v.huddle_id = h.id "+
		"LEFT JOIN users au ON au.id = v.agent_user_id "+
		"WHERE h.workspace_id = $1"+strings.ReplaceAll(one, "id", "h.id")+" ORDER BY h.started_at, h.id", args...)
	if err != nil {
		return nil, err
	}
	huddles := []Huddle{}
	index := map[id.ID]int{}
	for rows.Next() {
		h := Huddle{Participants: []Participant{}, Invites: []Invite{}}
		var (
			notesID, notesBy, voiceDriver, voiceAgent *id.ID
			notesAt, voiceAt                          *int64
			voiceState, voiceDetail, voiceName        *string
			voiceQuiet                                *int64
		)
		if err := rows.Scan(&h.ID, &h.ConversationID, &h.StartedBy, &h.StartedAt, &notesID, &notesBy,
			&notesAt, &voiceDriver, &voiceAgent, &voiceState, &voiceDetail, &voiceQuiet, &voiceAt, &voiceName); err != nil {
			rows.Close()
			return nil, err
		}
		if voiceDriver != nil && voiceAgent != nil && voiceState != nil && voiceAt != nil {
			h.Voice = &VoiceOn{DriverID: *voiceDriver, AgentUserID: *voiceAgent, AgentName: deref(voiceName), State: *voiceState,
				Detail: voiceDetail, Quiet: voiceQuiet != nil && *voiceQuiet == 1, StartedAt: timestamp.Millis(*voiceAt)}
		}
		if notesID != nil && notesAt != nil {
			h.Notes = &NotesOn{ID: *notesID, StartedBy: notesBy, StartedAt: timestamp.Millis(*notesAt)}
		}
		index[h.ID] = len(huddles)
		huddles = append(huddles, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(huddles) == 0 {
		return huddles, err
	}
	rows, err = q.QueryContext(ctx,
		"SELECT p.id, p.huddle_id, p.user_id, p.joined_at, p.muted, p.agent, t.id, t.kind FROM huddle_participants p "+
			"LEFT JOIN huddle_tracks t ON t.participant_id = p.id "+
			"WHERE p.workspace_id = $1"+oneParticipants+" ORDER BY p.joined_at, p.id, t.kind", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			p        Participant
			huddleID id.ID
			muted    db.Flag
			agent    db.Flag
			trackID  *id.ID
			kind     *string
		)
		if err := rows.Scan(&p.ID, &huddleID, &p.UserID, &p.JoinedAt, &muted, &agent, &trackID, &kind); err != nil {
			return nil, err
		}
		at, ok := index[huddleID]
		if !ok {
			continue
		}
		list := huddles[at].Participants
		if n := len(list); n == 0 || list[n-1].ID != p.ID {
			p.Muted, p.Agent, p.Tracks = bool(muted), bool(agent), []Track{}
			list = append(list, p)
		}
		if trackID != nil && kind != nil {
			list[len(list)-1].Tracks = append(list[len(list)-1].Tracks, Track{ID: *trackID, Kind: *kind})
		}
		huddles[at].Participants = list
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return huddles, loadInvites(ctx, q, huddles, index, args)
}

// loadHuddle is one huddle; nil when it is not live.
func loadHuddle(ctx context.Context, q db.Querier, workspaceID, huddleID id.ID) (*Huddle, error) {
	huddles, err := loadHuddles(ctx, q, workspaceID, &huddleID)
	if err != nil || len(huddles) == 0 {
		return nil, err
	}
	return &huddles[0], nil
}

// List is the live huddles of the conversations the caller can read. ErrNotFound for someone who is not in the
// workspace.
func (s *Store) List(ctx context.Context, workspaceID, actorID id.ID) ([]Huddle, error) {
	if err := s.chat.RequireMember(ctx, workspaceID, actorID); err != nil {
		return nil, notFound(err)
	}
	huddles, err := loadHuddles(ctx, s.db.Pool(), workspaceID, nil)
	if err != nil || len(huddles) == 0 {
		return huddles, err
	}
	readable, err := s.chat.ReadableConversations(ctx, workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	// Also the huddles the caller was asked into from outside their conversation.
	asked := map[id.ID]bool{}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT huddle_id FROM huddle_invites WHERE workspace_id = $1 AND user_id = $2",
		workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var huddleID id.ID
		if err := rows.Scan(&huddleID); err != nil {
			return nil, err
		}
		asked[huddleID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(huddles, func(h Huddle) bool {
		_, ok := readable[h.ConversationID]
		return !ok && !asked[h.ID]
	}), nil
}

// notFound turns chat's "not found" into this package's; other errors pass.
func notFound(err error) error {
	if errors.Is(err, chat.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// memberAccess is the caller as a member of a conversation that is not archived.
func (s *Store) memberAccess(ctx context.Context, q db.Querier, workspaceID, actorID, conversationID id.ID) (*chat.HuddleAccess, error) {
	access, err := s.chat.HuddleAccess(ctx, q, workspaceID, actorID, conversationID)
	if err != nil {
		return nil, notFound(err)
	}
	if !access.Member {
		return nil, &ForbiddenError{"Join the channel first."}
	}
	if access.Archived {
		return nil, &ForbiddenError{"This channel is archived."}
	}
	return access, nil
}

// Joined is the answer to a join.
type Joined struct {
	Huddle        *Huddle     `json:"huddle"`
	ParticipantID id.ID       `json:"participant_id"`
	IceServers    []IceServer `json:"ice_servers"`
}

// Join puts the caller into the conversation's huddle and starts one when none is live. Only a member of the
// conversation may. A person is in a huddle once and in one huddle of the workspace: the caller's other
// participants (another device, another conversation) are removed.
func (s *Store) Join(ctx context.Context, workspaceID, actorID, conversationID id.ID, requestID string) (*Joined, error) {
	return s.join(ctx, workspaceID, actorID, conversationID, nil, requestID)
}

// join is Join; with via, into that live huddle only (never a new one), also for a person invited from outside the
// conversation.
func (s *Store) join(ctx context.Context, workspaceID, actorID, conversationID id.ID, via *id.ID, requestID string) (*Joined, error) {
	settings, err := s.settings(ctx)
	if err != nil {
		return nil, err
	}
	if settings == nil {
		return nil, ErrOff
	}
	if _, err := s.seatOf(ctx, s.db.Pool(), workspaceID, actorID, conversationID, via); err != nil {
		return nil, err
	}
	if over, err := s.overCap(ctx, settings); err != nil {
		return nil, err
	} else if over {
		return nil, ErrQuota
	}
	var others int64
	if err := s.db.Pool().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM huddle_participants p JOIN huddles h ON h.id = p.huddle_id "+
			"WHERE h.conversation_id = $1 AND p.user_id <> $2 AND p.agent = 0", conversationID, actorID).Scan(&others); err != nil {
		return nil, err
	}
	if others >= MaxParticipants {
		return nil, ErrFull
	}
	// Cloudflare before the transaction: a session that the transaction then does not use is never connected and
	// costs nothing. The TURN credentials come at the same time: the join waits for one round trip, not two.
	iceServers, iceErr := stunOnly(), error(nil)
	var turn sync.WaitGroup
	if settings.Turn != nil {
		turn.Go(func() { iceServers, iceErr = s.client.IceServers(ctx, *settings.Turn, credentialsTTL) })
	}
	sessionID, err := s.client.NewSession(ctx, settings.App)
	turn.Wait()
	if err != nil {
		return nil, err
	}
	if iceErr != nil {
		return nil, iceErr
	}
	joined := &Joined{ParticipantID: id.New(), IceServers: iceServers}
	var (
		replaced []string
		started  bool
		dm       bool
		rung     []id.ID
	)
	// The estimate up to now, for the huddle that gets a participant and for the ones the caller leaves.
	changing, err := s.liveHuddles(ctx, "h.conversation_id = $1 OR h.id IN (SELECT p.huddle_id FROM huddle_participants p "+
		"WHERE p.workspace_id = $2 AND p.user_id = $3)", conversationID, workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	for _, huddleID := range changing {
		s.settleNow(ctx, huddleID)
	}
	now := timestamp.Now()
	err = s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		seat, err := s.seatOf(ctx, tx, workspaceID, actorID, conversationID, via)
		if err != nil {
			return nil, err
		}
		// The caller's other participants in this workspace go first.
		mine, err := participantsWhere(ctx, tx, "p.workspace_id = $1 AND p.user_id = $2", workspaceID, actorID)
		if err != nil {
			return nil, err
		}
		var events []event
		for _, old := range mine {
			// In this conversation the huddle stays (the caller comes back in a moment), and its event follows below.
			removed, err := s.removeIn(ctx, tx, old, "replaced", &actorID, requestID, now, old.conversationID == conversationID)
			if err != nil {
				return nil, err
			}
			replaced = append(replaced, old.sessionID)
			events = append(events, removed...)
		}
		var huddleID id.ID
		err = tx.QueryRowContext(ctx, "SELECT id FROM huddles WHERE conversation_id = $1", conversationID).Scan(&huddleID)
		if via != nil && (err != nil || huddleID != *via) {
			// The huddle the person was asked into is over.
			return nil, cmpOr(ignoreNoRows(err), ErrNotFound)
		}
		if errors.Is(err, sql.ErrNoRows) {
			huddleID, started = id.New(), true
			if _, err := tx.ExecContext(ctx, "INSERT INTO huddles (id, workspace_id, conversation_id, started_by, "+
				"started_at, usage_at) VALUES ($1, $2, $3, $4, $5, $5)", huddleID, workspaceID, conversationID, actorID,
				now); err != nil {
				return nil, err
			}
			if err := record(ctx, tx, workspaceID, &actorID, "huddle.started", huddleID, requestID,
				map[string]any{"conversation_id": conversationID}, now); err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM huddle_participants WHERE huddle_id = $1 AND agent = 0",
			huddleID).Scan(&count); err != nil {
			return nil, err
		}
		if count >= MaxParticipants {
			return nil, ErrFull
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO huddle_participants (id, huddle_id, workspace_id, user_id, "+
			"session_id, joined_at, last_seen_at) VALUES ($1, $2, $3, $4, $5, $6, $6)", joined.ParticipantID, huddleID,
			workspaceID, actorID, sessionID, now); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE huddles SET peak_participants = $1 WHERE id = $2 "+
			"AND peak_participants < $1", count+1, huddleID); err != nil {
			return nil, err
		}
		if err := record(ctx, tx, workspaceID, &actorID, "huddle.joined", huddleID, requestID,
			map[string]any{"conversation_id": conversationID}, now); err != nil {
			return nil, err
		}
		// The caller answered a ring: it stops on their other devices.
		stopped, err := answered(ctx, tx, participant{workspaceID: workspaceID, conversationID: conversationID,
			huddleID: huddleID, userID: actorID}, now)
		if err != nil {
			return nil, err
		}
		events = append(events, stopped...)
		// A new huddle of a DM rings the other people of the DM.
		if started && seat.dm {
			targets, err := callable(ctx, tx, conversationID, actorID)
			if err != nil {
				return nil, err
			}
			rings, ringing, err := s.ringIn(ctx, tx, workspaceID, huddleID, conversationID, actorID, targets, now)
			if err != nil {
				return nil, err
			}
			events, rung = append(events, rings...), ringing
		}
		if joined.Huddle, err = loadHuddle(ctx, tx, workspaceID, huddleID); err != nil {
			return nil, err
		}
		readers, err := s.readers(ctx, tx, conversationID, huddleID)
		if err != nil {
			return nil, err
		}
		dm = seat.dm
		return append(events, updated(readers, joined.Huddle)), nil
	})
	if err != nil {
		return nil, err
	}
	s.evict(settings.App, replaced...)
	s.pushRing(Rung{WorkspaceID: workspaceID, ConversationID: conversationID, HuddleID: joined.Huddle.ID,
		FromUserID: actorID, UserIDs: rung, Until: now.Time().Add(RingFor)})
	// A channel's new huddle notifies its members; a DM's rings them (above).
	if started && !dm && s.OnStarted != nil {
		s.OnStarted(Started{WorkspaceID: workspaceID, ConversationID: conversationID, HuddleID: joined.Huddle.ID,
			StarterID: actorID})
	}
	if started {
		// The workspace's choice: the starter's agent listens in a new huddle.
		s.autoVoice(ctx, workspaceID, actorID, joined.Huddle.ID)
	}
	s.voiceKick()
	return joined, nil
}

// participant is a huddle_participants row with its huddle's conversation.
type participant struct {
	id             id.ID
	huddleID       id.ID
	workspaceID    id.ID
	conversationID id.ID
	userID         id.ID
	sessionID      string
	// agent: the listening agent's seat (its session is an ingest adapter's, closed by the voice runner).
	agent bool
}

func participantsWhere(ctx context.Context, q db.Querier, where string, args ...any) ([]participant, error) {
	rows, err := q.QueryContext(ctx, "SELECT p.id, p.huddle_id, p.workspace_id, h.conversation_id, p.user_id, "+
		"p.session_id, p.agent FROM huddle_participants p JOIN huddles h ON h.id = p.huddle_id WHERE "+where+
		" ORDER BY p.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []participant
	for rows.Next() {
		var (
			p     participant
			agent db.Flag
		)
		if err := rows.Scan(&p.id, &p.huddleID, &p.workspaceID, &p.conversationID, &p.userID, &p.sessionID, &agent); err != nil {
			return nil, err
		}
		p.agent = bool(agent)
		list = append(list, p)
	}
	return list, rows.Err()
}

// own is the caller's own participant of a huddle of the workspace. ErrNotFound for every other id: an unknown
// one, another person's, another huddle's, another workspace's.
func own(ctx context.Context, q db.Querier, workspaceID, actorID, huddleID, participantID id.ID) (*participant, error) {
	list, err := participantsWhere(ctx, q, "p.id = $1 AND p.huddle_id = $2 AND p.user_id = $3 AND p.workspace_id = $4",
		participantID, huddleID, actorID, workspaceID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// acting is own for a call that goes on in the huddle: the caller must still be a member of the conversation, or
// hold an invitation to this huddle. Someone who does not is taken out of the huddle and gets ErrNotFound.
func (s *Store) acting(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID) (*participant, *settings, error) {
	p, err := own(ctx, s.db.Pool(), workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return nil, nil, err
	}
	if _, err := s.seatOf(ctx, s.db.Pool(), workspaceID, actorID, p.conversationID, &huddleID); err != nil {
		var forbidden *ForbiddenError
		if !errors.Is(err, ErrNotFound) && !errors.As(err, &forbidden) {
			return nil, nil, err
		}
		if err := s.Remove(ctx, *p, "access_lost", nil, ""); err != nil {
			return nil, nil, err
		}
		return nil, nil, ErrNotFound
	}
	settings, err := s.settings(ctx)
	if err != nil {
		return nil, nil, err
	}
	if settings == nil {
		return nil, nil, ErrOff
	}
	return p, settings, nil
}

// record writes a huddle's audit row.
func record(ctx context.Context, tx *sql.Tx, workspaceID id.ID, actorID *id.ID, action string, huddleID id.ID,
	requestID string, metadata map[string]any, now timestamp.Millis) error {
	return audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: actorID, Action: action, Outcome: audit.Success,
		ResourceType: "huddle", ResourceID: &huddleID, RequestID: requestID, Metadata: metadata, Now: now})
}

// removeIn deletes a participant inside a write; the huddle ends when it was the last one. With rejoining the
// huddle stays and there is no event: the caller puts the same person back in and publishes the huddle itself. No
// events for a participant that is gone already.
func (s *Store) removeIn(ctx context.Context, tx *sql.Tx, p participant, reason string, actorID *id.ID,
	requestID string, now timestamp.Millis, rejoining bool) ([]event, error) {
	result, err := tx.ExecContext(ctx, "DELETE FROM huddle_participants WHERE id = $1", p.id)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return nil, err
	}
	metadata := map[string]any{"conversation_id": p.conversationID, "user_id": p.userID, "reason": reason}
	if err := record(ctx, tx, p.workspaceID, actorID, "huddle.left", p.huddleID, requestID, metadata, now); err != nil {
		return nil, err
	}
	if rejoining {
		return nil, nil
	}
	// Only people keep a huddle: the agent's seat goes with it.
	var left int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM huddle_participants WHERE huddle_id = $1 AND agent = 0",
		p.huddleID).Scan(&left); err != nil {
		return nil, err
	}
	readers, err := s.readers(ctx, tx, p.conversationID, p.huddleID)
	if err != nil {
		return nil, err
	}
	if left == 0 {
		// The rings end with the huddle; a DM that nobody answered gets its note.
		rings, err := endRings(ctx, tx, p, now)
		if err != nil {
			return nil, err
		}
		// Notes that are on end with it: the agent writes them.
		notes, err := s.endNotesIn(ctx, tx, p.workspaceID, p.huddleID, actorID, requestID, now)
		if err != nil {
			return nil, err
		}
		rings = append(rings, notes...)
		var startedAt, peak int64
		if err := tx.QueryRowContext(ctx, "SELECT started_at, peak_participants FROM huddles WHERE id = $1",
			p.huddleID).Scan(&startedAt, &peak); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM huddles WHERE id = $1", p.huddleID); err != nil {
			return nil, err
		}
		if err := record(ctx, tx, p.workspaceID, actorID, "huddle.ended", p.huddleID, requestID, map[string]any{
			"conversation_id": p.conversationID, "seconds": (now.Int64() - startedAt) / 1000, "peak_participants": peak,
		}, now); err != nil {
			return nil, err
		}
		return append(rings, ended(readers, p.huddleID, p.conversationID)), nil
	}
	huddle, err := loadHuddle(ctx, tx, p.workspaceID, p.huddleID)
	if err != nil || huddle == nil {
		return nil, err
	}
	return []event{updated(readers, huddle)}, nil
}

// Remove takes a participant out of its huddle, tells the readers, and closes its tracks at Cloudflare, so a
// client that keeps its connection open gets no more media.
func (s *Store) Remove(ctx context.Context, p participant, reason string, actorID *id.ID, requestID string) error {
	if err := s.remove(ctx, p, reason, actorID, requestID); err != nil {
		return err
	}
	if settings, err := s.settings(ctx); err == nil && settings != nil && !p.agent {
		s.evict(settings.App, p.sessionID)
	}
	return nil
}

// remove is Remove without the call to Cloudflare.
func (s *Store) remove(ctx context.Context, p participant, reason string, actorID *id.ID, requestID string) error {
	s.settleNow(ctx, p.huddleID)
	return s.write(ctx, p.workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		return s.removeIn(ctx, tx, p, reason, actorID, requestID, timestamp.Now(), false)
	})
}

// Leave takes the caller out of the huddle.
func (s *Store) Leave(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, requestID string) error {
	p, err := own(ctx, s.db.Pool(), workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return err
	}
	return s.Remove(ctx, *p, "left", &actorID, requestID)
}

// evict closes every track of sessions that are out of their huddle, after the answer: a person who left (or was
// removed) and keeps the connection open must not hear the others. A session without a live connection is done.
func (s *Store) evict(app App, sessionIDs ...string) {
	for _, sessionID := range sessionIDs {
		go func() {
			for attempt := range 3 {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				mids, err := s.client.ActiveMids(ctx, app, sessionID)
				if err == nil {
					err = s.client.Close(ctx, app, sessionID, mids)
				}
				cancel()
				var apiError *APIError
				// No live connection: it closed (410), or it never connected (425).
				if err == nil || errors.As(err, &apiError) && (apiError.Gone() || apiError.Status == http.StatusTooEarly) {
					return
				}
				slog.Warn("closing a huddle session's tracks", "attempt", attempt+1, "error", err.Error())
				time.Sleep(time.Duration(attempt+1) * 2 * time.Second)
			}
		}()
	}
}

// PublishTrack is a track of the caller's offer.
type PublishTrack struct {
	Mid  string `json:"mid"`
	Kind string `json:"kind"`
}

// TrackResult is one track of a publish or a subscribe. Error is why this one failed.
type TrackResult struct {
	// ParticipantID is the publisher of a subscribed track; absent for a published one.
	ParticipantID *id.ID `json:"participant_id,omitempty"`
	// TrackID is the publication that was pulled; absent for a published track and for one that failed.
	TrackID *id.ID  `json:"track_id,omitempty"`
	Kind    string  `json:"kind"`
	Mid     *string `json:"mid"`
	Error   *string `json:"error"`
}

// Published is the answer to a publish.
type Published struct {
	Answer string        `json:"answer"`
	Tracks []TrackResult `json:"tracks"`
}

func validSDP(sdp string) bool { return sdp != "" && len(sdp) <= maxSDPBytes }

func validMid(mid string) bool { return mid != "" && len(mid) <= 32 }

// Publish adds the caller's tracks (microphone, camera, screen) to its connection: offer is the client's SDP
// offer, the answer is the SFU's.
func (s *Store) Publish(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, offer string,
	tracks []PublishTrack) (*Published, error) {
	if !validSDP(offer) {
		return nil, &InvalidError{"offer"}
	}
	if len(tracks) == 0 || len(tracks) > len(kinds) {
		return nil, &InvalidError{"tracks"}
	}
	seen := map[string]bool{}
	video := false
	for _, t := range tracks {
		if !slices.Contains(kinds, t.Kind) || seen[t.Kind] || !validMid(t.Mid) {
			return nil, &InvalidError{"tracks"}
		}
		seen[t.Kind] = true
		video = video || t.Kind != KindAudio
	}
	p, settings, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return nil, err
	}
	if video {
		if over, err := s.overCap(ctx, settings); err != nil {
			return nil, err
		} else if over {
			return nil, ErrQuota
		}
	}
	// A kind that is published already is replaced: its old track closes.
	old, err := tracksOf(ctx, s.db.Pool(), p.id)
	if err != nil {
		return nil, err
	}
	var stale []string
	local := make([]localTrack, len(tracks))
	names := map[string]string{}
	for i, t := range tracks {
		if previous, ok := old[t.Kind]; ok && previous.mid != t.Mid {
			stale = append(stale, previous.mid)
		}
		local[i] = localTrack{Mid: t.Mid, TrackName: t.Kind + "-" + id.New().String()}
		names[local[i].TrackName] = t.Kind
	}
	answer, results, err := s.client.Publish(ctx, settings.App, p.sessionID, offer, local)
	if err != nil {
		return nil, err
	}
	if len(stale) > 0 {
		if err := s.client.Close(ctx, settings.App, p.sessionID, stale); err != nil {
			slog.Warn("closing a replaced huddle track", "error", err.Error())
		}
	}
	published := &Published{Answer: answer, Tracks: []TrackResult{}}
	var rows []storedTrack
	for _, result := range results {
		kind, ok := names[result.TrackName]
		if !ok {
			continue
		}
		item := TrackResult{Kind: kind}
		if result.Err != "" || result.Mid == "" {
			reason := result.Err
			if reason == "" {
				reason = "Cloudflare did not publish this track"
			}
			item.Error = &reason
		} else {
			item.Mid = &result.Mid
			rows = append(rows, storedTrack{kind: kind, name: result.TrackName, mid: result.Mid})
		}
		published.Tracks = append(published.Tracks, item)
	}
	if len(rows) == 0 {
		return published, nil
	}
	s.settleNow(ctx, p.huddleID)
	err = s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		// The participant can be gone by now (it left, or the sweeper took it): then nothing is recorded.
		if _, err := own(ctx, tx, workspaceID, actorID, huddleID, participantID); err != nil {
			return nil, err
		}
		for _, row := range rows {
			if _, err := tx.ExecContext(ctx, "INSERT INTO huddle_tracks (id, participant_id, kind, track_name, mid) "+
				"VALUES ($1, $2, $3, $4, $5) ON CONFLICT (participant_id, kind) DO UPDATE SET id = excluded.id, "+
				"track_name = excluded.track_name, mid = excluded.mid", id.New(), p.id, row.kind, row.name, row.mid); err != nil {
				return nil, err
			}
		}
		return s.changed(ctx, tx, p)
	})
	if err != nil {
		return nil, err
	}
	return published, nil
}

// changed is the event of a huddle whose participant changed.
func (s *Store) changed(ctx context.Context, tx *sql.Tx, p *participant) ([]event, error) {
	huddle, err := loadHuddle(ctx, tx, p.workspaceID, p.huddleID)
	if err != nil || huddle == nil {
		return nil, err
	}
	readers, err := s.readers(ctx, tx, p.conversationID, p.huddleID)
	if err != nil {
		return nil, err
	}
	return []event{updated(readers, huddle)}, nil
}

// storedTrack is a huddle_tracks row.
type storedTrack struct {
	kind string
	name string
	mid  string
}

func tracksOf(ctx context.Context, q db.Querier, participantID id.ID) (map[string]storedTrack, error) {
	rows, err := q.QueryContext(ctx, "SELECT kind, track_name, mid FROM huddle_tracks WHERE participant_id = $1",
		participantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tracks := map[string]storedTrack{}
	for rows.Next() {
		var t storedTrack
		if err := rows.Scan(&t.kind, &t.name, &t.mid); err != nil {
			return nil, err
		}
		tracks[t.kind] = t
	}
	return tracks, rows.Err()
}

// Unpublish closes the caller's tracks of these kinds.
func (s *Store) Unpublish(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, unpublish []string) error {
	if len(unpublish) == 0 || len(unpublish) > len(kinds) {
		return &InvalidError{"kinds"}
	}
	for _, kind := range unpublish {
		if !slices.Contains(kinds, kind) {
			return &InvalidError{"kinds"}
		}
	}
	p, settings, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return err
	}
	tracks, err := tracksOf(ctx, s.db.Pool(), p.id)
	if err != nil {
		return err
	}
	var mids []string
	for _, kind := range unpublish {
		if t, ok := tracks[kind]; ok {
			mids = append(mids, t.mid)
		}
	}
	if len(mids) == 0 {
		return nil
	}
	if err := s.client.Close(ctx, settings.App, p.sessionID, mids); err != nil {
		var apiError *APIError
		if !errors.As(err, &apiError) || !apiError.Gone() {
			return err
		}
	}
	s.settleNow(ctx, p.huddleID)
	return s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		for _, kind := range unpublish {
			if _, err := tx.ExecContext(ctx, "DELETE FROM huddle_tracks WHERE participant_id = $1 AND kind = $2",
				p.id, kind); err != nil {
				return nil, err
			}
		}
		return s.changed(ctx, tx, p)
	})
}

// SubscribeTrack names a track of another participant of the caller's huddle.
type SubscribeTrack struct {
	ParticipantID id.ID  `json:"participant_id"`
	Kind          string `json:"kind"`
}

// Subscribed is the answer to a subscribe: the SFU's offer (nil when no track could be pulled) and the mid of each
// track in the caller's connection.
type Subscribed struct {
	Offer  *string       `json:"offer"`
	Tracks []TrackResult `json:"tracks"`
}

// Subscribe pulls tracks of other participants of the caller's huddle into the caller's connection. The caller
// answers the offer through Renegotiate.
func (s *Store) Subscribe(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID,
	wanted []SubscribeTrack) (*Subscribed, error) {
	if len(wanted) == 0 || len(wanted) > 64 {
		return nil, &InvalidError{"tracks"}
	}
	seen := map[SubscribeTrack]bool{}
	for _, t := range wanted {
		if !slices.Contains(kinds, t.Kind) || seen[t] {
			return nil, &InvalidError{"tracks"}
		}
		seen[t] = true
	}
	p, settings, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return nil, err
	}
	// Only the tracks of this huddle's other participants can be named: an id from anywhere else finds nothing.
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT o.id, o.session_id, t.id, t.kind, t.track_name "+
		"FROM huddle_tracks t JOIN huddle_participants o ON o.id = t.participant_id "+
		"WHERE o.huddle_id = $1 AND o.id <> $2", p.huddleID, p.id)
	if err != nil {
		return nil, err
	}
	available := map[SubscribeTrack]remoteTrack{}
	trackIDs := map[remoteTrack]id.ID{}
	for rows.Next() {
		var (
			key     SubscribeTrack
			remote  remoteTrack
			trackID id.ID
		)
		if err := rows.Scan(&key.ParticipantID, &remote.SessionID, &trackID, &key.Kind, &remote.TrackName); err != nil {
			rows.Close()
			return nil, err
		}
		available[key], trackIDs[remote] = remote, trackID
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	subscribed := &Subscribed{Tracks: make([]TrackResult, len(wanted))}
	var (
		pull  []remoteTrack
		index = map[remoteTrack]int{}
	)
	unpublished := "This track is not published."
	for i, t := range wanted {
		subscribed.Tracks[i] = TrackResult{ParticipantID: &wanted[i].ParticipantID, Kind: t.Kind}
		remote, ok := available[t]
		if !ok {
			subscribed.Tracks[i].Error = &unpublished
			continue
		}
		index[remote] = i
		pull = append(pull, remote)
	}
	if len(pull) == 0 {
		return subscribed, nil
	}
	offer, results, err := s.client.Pull(ctx, settings.App, p.sessionID, pull)
	if err != nil {
		return nil, err
	}
	for _, result := range results {
		remote := remoteTrack{SessionID: result.SessionID, TrackName: result.TrackName}
		i, ok := index[remote]
		if !ok {
			continue
		}
		delete(index, remote)
		if result.Err != "" || result.Mid == "" {
			reason := "Cloudflare did not send this track."
			subscribed.Tracks[i].Error = &reason
			slog.Warn("pulling a huddle track", "error", result.Err)
			continue
		}
		trackID := trackIDs[remote]
		subscribed.Tracks[i].Mid, subscribed.Tracks[i].TrackID = &result.Mid, &trackID
	}
	for _, i := range index {
		subscribed.Tracks[i].Error = &unpublished
	}
	if offer != "" {
		subscribed.Offer = &offer
	}
	return subscribed, nil
}

// Renegotiate gives the SFU the caller's answer to the offer of a subscribe.
func (s *Store) Renegotiate(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, answer string) error {
	if !validSDP(answer) {
		return &InvalidError{"answer"}
	}
	p, settings, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return err
	}
	return s.client.Renegotiate(ctx, settings.App, p.sessionID, answer)
}

// Restart gives the SFU the caller's ICE-restart offer (the client's network changed or was away) and returns the
// SFU's answer: the session and its tracks stay.
func (s *Store) Restart(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, offer string) (string, error) {
	if !validSDP(offer) {
		return "", &InvalidError{"offer"}
	}
	p, settings, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return "", err
	}
	return s.client.Restart(ctx, settings.App, p.sessionID, offer)
}

// Unsubscribe closes tracks that the caller pulled, by their mids in the caller's connection. The caller's own
// published tracks are closed with Unpublish only.
func (s *Store) Unsubscribe(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, mids []string) error {
	if len(mids) == 0 || len(mids) > 64 || slices.ContainsFunc(mids, func(mid string) bool { return !validMid(mid) }) {
		return &InvalidError{"mids"}
	}
	p, settings, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return err
	}
	published, err := tracksOf(ctx, s.db.Pool(), p.id)
	if err != nil {
		return err
	}
	mids = slices.DeleteFunc(slices.Clone(mids), func(mid string) bool {
		for _, t := range published {
			if t.mid == mid {
				return true
			}
		}
		return false
	})
	err = s.client.Close(ctx, settings.App, p.sessionID, mids)
	var apiError *APIError
	if errors.As(err, &apiError) && apiError.Gone() {
		return nil
	}
	return err
}

// SetMuted records whether the caller's microphone is muted, for the others' view.
func (s *Store) SetMuted(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, muted bool) error {
	p, _, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return err
	}
	flag := int64(0)
	if muted {
		flag = 1
	}
	return s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		result, err := tx.ExecContext(ctx, "UPDATE huddle_participants SET muted = $1 WHERE id = $2 AND muted <> $1",
			flag, p.id)
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return nil, err
		}
		return s.changed(ctx, tx, p)
	})
}

// Heartbeat says that the caller is still in the huddle and returns the huddle as it is now. A caller who lost
// access to the conversation is removed (ErrNotFound).
func (s *Store) Heartbeat(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID) (*Huddle, error) {
	p, _, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return nil, err
	}
	// One statement on the pool: no write transaction for the most frequent call.
	result, err := s.db.Pool().ExecContext(ctx, "UPDATE huddle_participants SET last_seen_at = $1 WHERE id = $2",
		timestamp.Now(), p.id)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return nil, cmpOr(err, ErrNotFound)
	}
	huddle, err := loadHuddle(ctx, s.db.Pool(), workspaceID, huddleID)
	if err != nil {
		return nil, err
	}
	if huddle == nil {
		return nil, ErrNotFound
	}
	return huddle, nil
}

// ignoreNoRows is nil for "no rows".
func ignoreNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func cmpOr(err, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}
