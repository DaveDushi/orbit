package huddles

// rings.go: who is asked into a live huddle (.ai/huddles.md, "Ringing and invitations"). A huddle that starts in a
// DM rings its other members; "Add people" rings the chosen workspace members. An invitation is also the right to
// join that one huddle for a person who is not in its channel or DM: they hear the call and see no message. A ring
// ends when the person joins (on any device), declines, after RingFor, or when the huddle ends.

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// RingFor is how long a ring lasts without an answer.
	RingFor = 30 * time.Second
	// maxInvitesAtOnce is how many people one "Add people" may name.
	maxInvitesAtOnce = 15
	// missedBody is the message a DM gets when nobody answered its huddle.
	missedBody = "📞 Missed huddle"
)

// Ring is an invitation as its person sees it.
type Ring struct {
	HuddleID       id.ID `json:"huddle_id"`
	ConversationID id.ID `json:"conversation_id"`
	FromUserID     id.ID `json:"from_user_id"`
	// Ringing: ring now, until RingUntil. False: asked without a ring (do not disturb), or the ring is over.
	Ringing   bool             `json:"ringing"`
	RingUntil timestamp.Millis `json:"ring_until"`
	// Member: the person is in the huddle's channel or DM. False: they may join this huddle only.
	Member bool `json:"member"`
}

// Invite is an invitation as everybody in the huddle sees it: the caller's "Calling…", "Ringing", "Declined" or
// "No answer".
type Invite struct {
	UserID    id.ID `json:"user_id"`
	InvitedBy id.ID `json:"invited_by"`
	// "ringing", "quiet" (asked in "do not disturb": no ring), "joined", "declined" or "missed" (also a ring past
	// RingUntil that the sweeper did not mark yet).
	State     string           `json:"state"`
	RingUntil timestamp.Millis `json:"ring_until"`
	// Rung: a device of the person took the ring (a client showed it, an iPhone took the VoIP push).
	Rung bool `json:"rung"`
	// Busy: the person is in another huddle of the workspace.
	Busy bool `json:"busy"`
}

// loadInvites adds the invitations to huddles (index: position by id). args is loadHuddles': the workspace, and
// the one huddle when there is one.
func loadInvites(ctx context.Context, q db.Querier, huddles []Huddle, index map[id.ID]int, args []any) error {
	one := ""
	if len(args) > 1 {
		one = " AND i.huddle_id = $2"
	}
	rows, err := q.QueryContext(ctx, "SELECT i.huddle_id, i.user_id, i.invited_by, i.state, i.ring_until, "+
		"i.rung_at IS NOT NULL, EXISTS (SELECT 1 FROM huddle_participants p WHERE p.workspace_id = i.workspace_id "+
		"AND p.user_id = i.user_id AND p.huddle_id <> i.huddle_id) FROM huddle_invites i "+
		"WHERE i.workspace_id = $1"+one+" ORDER BY i.created_at, i.user_id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	now := timestamp.Now()
	for rows.Next() {
		var (
			invite     Invite
			huddleID   id.ID
			rung, busy db.Flag
		)
		if err := rows.Scan(&huddleID, &invite.UserID, &invite.InvitedBy, &invite.State, &invite.RingUntil, &rung,
			&busy); err != nil {
			return err
		}
		at, ok := index[huddleID]
		if !ok {
			continue
		}
		if invite.State == "ringing" && invite.RingUntil <= now {
			invite.State = "missed"
		}
		invite.Rung, invite.Busy = bool(rung), bool(busy)
		huddles[at].Invites = append(huddles[at].Invites, invite)
	}
	return rows.Err()
}

// Rung is the people a change rang, for the push notification.
type Rung struct {
	WorkspaceID    id.ID
	ConversationID id.ID
	HuddleID       id.ID
	FromUserID     id.ID
	UserIDs        []id.ID
	// The end of the ring without an answer.
	Until time.Time
}

// RingStop is a ring that ended while it still rang: an iPhone that shows it as a phone call ends the call.
type RingStop struct {
	WorkspaceID    id.ID
	ConversationID id.ID
	HuddleID       id.ID
	UserID         id.ID
	// "answered", "declined" or "ended" (a ring nobody answers ends on the phone by itself).
	Reason string
	// The PushKit token of the phone that declined: its call is over already.
	ExceptToken string
}

// stopped is the after-commit note of a ring that ended while it rang.
func stopped(stop RingStop) event { return event{stop: &stop} }

// missedNote is a DM whose huddle nobody answered.
type missedNote struct {
	workspaceID    id.ID
	conversationID id.ID
	huddleID       id.ID
	callerID       id.ID
}

func rang(userID id.ID, ring Ring) event {
	return event{readers: live.Users(userID), body: map[string]any{"type": "huddle.ring", "ring": ring}}
}

// ringEnded stops the ring on every device of the person: answered, declined, timeout or ended.
func ringEnded(userID, huddleID id.ID, reason string) event {
	return event{readers: live.Users(userID), body: map[string]any{"type": "huddle.ring_ended", "huddle_id": huddleID,
		"reason": reason}}
}

// invited is whether userID holds an invitation to the huddle and is still a member of the workspace.
func invited(ctx context.Context, q db.Querier, workspaceID, huddleID, userID id.ID) (bool, error) {
	var found db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM huddle_invites i "+
		"JOIN memberships m ON m.workspace_id = i.workspace_id AND m.user_id = i.user_id "+
		"JOIN users u ON u.id = i.user_id AND u.suspended_at IS NULL "+
		"WHERE i.huddle_id = $1 AND i.user_id = $2 AND i.workspace_id = $3)", huddleID, userID, workspaceID).Scan(&found)
	return bool(found), err
}

// seat is the caller's right to be in a conversation's huddle.
type seat struct {
	// readers is who reads the conversation (without the huddle's invited outsiders).
	readers live.Recipients
	// member: in the conversation. False: by an invitation to the huddle.
	member bool
	dm     bool
}

// seatOf is the caller as a member of the conversation, or, with via, as a person invited to that huddle.
// ErrNotFound and ForbiddenError as memberAccess for everybody else.
func (s *Store) seatOf(ctx context.Context, q db.Querier, workspaceID, actorID, conversationID id.ID, via *id.ID) (*seat, error) {
	access, err := s.memberAccess(ctx, q, workspaceID, actorID, conversationID)
	if err == nil {
		return &seat{readers: access.Readers, member: true, dm: access.Kind == "dm"}, nil
	}
	var forbidden *ForbiddenError
	if via == nil || !errors.Is(err, ErrNotFound) && !errors.As(err, &forbidden) {
		return nil, err
	}
	ok, lookupErr := invited(ctx, q, workspaceID, *via, actorID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	if !ok {
		return nil, err
	}
	readers, lookupErr := s.chat.ConversationReaders(ctx, q, conversationID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	return &seat{readers: readers}, nil
}

// readers is who gets a huddle's events: the readers of its conversation and the people invited from outside it.
func (s *Store) readers(ctx context.Context, q db.Querier, conversationID, huddleID id.ID) (live.Recipients, error) {
	readers, err := s.chat.ConversationReaders(ctx, q, conversationID)
	if err != nil || readers.To != live.ToUsers {
		return readers, err
	}
	rows, err := q.QueryContext(ctx, "SELECT user_id FROM huddle_invites WHERE huddle_id = $1", huddleID)
	if err != nil {
		return readers, err
	}
	defer rows.Close()
	users := slices.Clone(readers.Users)
	for rows.Next() {
		var userID id.ID
		if err := rows.Scan(&userID); err != nil {
			return readers, err
		}
		if !slices.Contains(users, userID) {
			users = append(users, userID)
		}
	}
	return live.Users(users...), rows.Err()
}

// ringIn asks people into the huddle inside a write: an invitation each, and a ring unless the person set "do not
// disturb" or is in the huddle already. It returns the events and who rings (for the push).
func (s *Store) ringIn(ctx context.Context, tx *sql.Tx, workspaceID, huddleID, conversationID, fromID id.ID,
	targets []id.ID, now timestamp.Millis) ([]event, []id.ID, error) {
	var (
		events []event
		rung   []id.ID
	)
	until := timestamp.FromMillis(now.Int64() + RingFor.Milliseconds())
	for _, userID := range targets {
		var inHuddle, member db.Flag
		var presence string
		if err := tx.QueryRowContext(ctx, "SELECT "+
			"EXISTS (SELECT 1 FROM huddle_participants WHERE huddle_id = $1 AND user_id = $2), "+
			"EXISTS (SELECT 1 FROM chat_members WHERE conversation_id = $3 AND user_id = $2), "+
			"COALESCE((SELECT presence FROM user_status WHERE user_id = $2), 'online')",
			huddleID, userID, conversationID).Scan(&inHuddle, &member, &presence); err != nil {
			return nil, nil, err
		}
		if inHuddle {
			continue
		}
		state := "ringing"
		if presence == "dnd" {
			state = "quiet"
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO huddle_invites (huddle_id, workspace_id, user_id, invited_by, "+
			"state, ring_until, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (huddle_id, user_id) "+
			"DO UPDATE SET invited_by = excluded.invited_by, state = excluded.state, ring_until = excluded.ring_until",
			huddleID, workspaceID, userID, fromID, state, until, now); err != nil {
			return nil, nil, err
		}
		ring := Ring{HuddleID: huddleID, ConversationID: conversationID, FromUserID: fromID, Ringing: state == "ringing",
			RingUntil: until, Member: bool(member)}
		// A person from outside the conversation gets the card also without a ring: it is their only way in.
		if ring.Ringing || !ring.Member {
			events = append(events, rang(userID, ring))
		}
		if ring.Ringing {
			rung = append(rung, userID)
		}
	}
	return events, rung, nil
}

// callable is the members of a DM that a new huddle rings: everybody but the caller, without agents (their address
// is a placeholder) and suspended accounts.
func callable(ctx context.Context, q db.Querier, conversationID, callerID id.ID) ([]id.ID, error) {
	rows, err := q.QueryContext(ctx, "SELECT cm.user_id FROM chat_members cm JOIN users u ON u.id = cm.user_id "+
		"WHERE cm.conversation_id = $1 AND cm.user_id <> $2 AND u.suspended_at IS NULL "+
		"AND lower(u.email) NOT LIKE '%.invalid' ORDER BY cm.user_id", conversationID, callerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []id.ID
	for rows.Next() {
		var userID id.ID
		if err := rows.Scan(&userID); err != nil {
			return nil, err
		}
		users = append(users, userID)
	}
	return users, rows.Err()
}

// answered marks the caller's invitation as used and stops the ring on their other devices.
func answered(ctx context.Context, tx *sql.Tx, p participant, now timestamp.Millis) ([]event, error) {
	var ringing db.Flag
	err := tx.QueryRowContext(ctx, "SELECT state = 'ringing' AND ring_until > $3 FROM huddle_invites "+
		"WHERE huddle_id = $1 AND user_id = $2 AND state <> 'joined'", p.huddleID, p.userID, now).Scan(&ringing)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE huddle_invites SET state = 'joined' WHERE huddle_id = $1 AND user_id = $2",
		p.huddleID, p.userID); err != nil {
		return nil, err
	}
	events := []event{ringEnded(p.userID, p.huddleID, "answered")}
	if ringing {
		events = append(events, stopped(RingStop{WorkspaceID: p.workspaceID, ConversationID: p.conversationID,
			HuddleID: p.huddleID, UserID: p.userID, Reason: "answered"}))
	}
	return events, nil
}

// endRings is the events of the rings that end with their huddle, and the "missed" note of a DM. Call it before the
// huddle's row goes (the invitations go with it).
func endRings(ctx context.Context, tx *sql.Tx, p participant, now timestamp.Millis) ([]event, error) {
	rows, err := tx.QueryContext(ctx, "SELECT i.user_id, i.invited_by, i.state = 'ringing', "+
		"EXISTS (SELECT 1 FROM chat_members cm WHERE cm.conversation_id = $2 AND cm.user_id = i.user_id), "+
		"i.state = 'ringing' AND i.ring_until > $3 "+
		"FROM huddle_invites i WHERE i.huddle_id = $1 AND i.state IN ('ringing', 'quiet', 'missed')",
		p.huddleID, p.conversationID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var (
		events []event
		missed *missedNote
	)
	for rows.Next() {
		var (
			userID, invitedBy         id.ID
			ringing, member, ringsNow db.Flag
		)
		if err := rows.Scan(&userID, &invitedBy, &ringing, &member, &ringsNow); err != nil {
			return nil, err
		}
		// Also for a ring that is over: an outsider's Join card goes with the huddle.
		events = append(events, ringEnded(userID, p.huddleID, "ended"))
		if ringsNow {
			events = append(events, stopped(RingStop{WorkspaceID: p.workspaceID, ConversationID: p.conversationID,
				HuddleID: p.huddleID, UserID: userID, Reason: "ended"}))
		}
		if bool(ringing) && bool(member) {
			missed = &missedNote{workspaceID: p.workspaceID, conversationID: p.conversationID, huddleID: p.huddleID,
				callerID: invitedBy}
		}
	}
	if err := rows.Err(); err != nil || missed == nil {
		return events, err
	}
	rows.Close()
	return withMissed(ctx, tx, events, *missed)
}

// withMissed adds the note of a missed huddle when the conversation is a DM.
func withMissed(ctx context.Context, q db.Querier, events []event, note missedNote) ([]event, error) {
	var dm db.Flag
	err := q.QueryRowContext(ctx, "SELECT kind = 'dm' FROM chat_conversations WHERE id = $1", note.conversationID).Scan(&dm)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !bool(dm) {
		return events, nil
	}
	if err != nil {
		return nil, err
	}
	return append(events, event{missed: &note}), nil
}

// JoinHuddle is Join by the huddle's id: for a person who was asked in, also from outside the conversation.
func (s *Store) JoinHuddle(ctx context.Context, workspaceID, actorID, huddleID id.ID, requestID string) (*Joined, error) {
	var conversationID id.ID
	err := s.db.Pool().QueryRowContext(ctx, "SELECT conversation_id FROM huddles WHERE id = $1 AND workspace_id = $2",
		huddleID, workspaceID).Scan(&conversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.join(ctx, workspaceID, actorID, conversationID, &huddleID, requestID)
}

// Invite asks workspace members into the caller's huddle ("Add people"): each gets an invitation and a ring. People
// from outside the channel or DM may join this huddle only. Only a participant invites; every target must be an
// active member of the workspace who is no agent (a guest only when it is in the conversation).
func (s *Store) Invite(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, userIDs []id.ID,
	requestID string) error {
	slices.SortFunc(userIDs, func(a, b id.ID) int { return slices.Compare(a[:], b[:]) })
	userIDs = slices.Compact(userIDs)
	if len(userIDs) == 0 || len(userIDs) > maxInvitesAtOnce || slices.Contains(userIDs, actorID) {
		return &InvalidError{"user_ids"}
	}
	p, _, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return err
	}
	var rung []id.ID
	now := timestamp.Now()
	err = s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		if _, err := own(ctx, tx, workspaceID, actorID, huddleID, participantID); err != nil {
			return nil, err
		}
		for _, userID := range userIDs {
			var ok db.Flag
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM memberships m JOIN users u ON u.id = m.user_id "+
				"WHERE m.workspace_id = $1 AND m.user_id = $2 AND u.suspended_at IS NULL "+
				"AND lower(u.email) NOT LIKE '%.invalid' AND (m.role <> 'guest' OR EXISTS (SELECT 1 FROM chat_members cm "+
				"WHERE cm.conversation_id = $3 AND cm.user_id = m.user_id)))", workspaceID, userID, p.conversationID).Scan(&ok); err != nil {
				return nil, err
			}
			if !ok {
				return nil, &InvalidError{"user_ids"}
			}
		}
		events, ringing, err := s.ringIn(ctx, tx, workspaceID, huddleID, p.conversationID, actorID, userIDs, now)
		if err != nil {
			return nil, err
		}
		rung = ringing
		if err := record(ctx, tx, workspaceID, &actorID, "huddle.invited", huddleID, requestID,
			map[string]any{"conversation_id": p.conversationID, "user_ids": userIDs}, now); err != nil {
			return nil, err
		}
		// The others see who rings.
		changed, err := s.changed(ctx, tx, p)
		return append(events, changed...), err
	})
	if err != nil {
		return err
	}
	s.pushRing(Rung{WorkspaceID: workspaceID, ConversationID: p.conversationID, HuddleID: huddleID, FromUserID: actorID,
		UserIDs: rung, Until: now.Time().Add(RingFor)})
	return nil
}

func (s *Store) pushRing(rung Rung) {
	if len(rung.UserIDs) > 0 && s.OnRing != nil {
		s.OnRing(rung)
	}
}

// Decline ends the caller's ring on every device and tells the person who asked, quietly. ErrNotFound without an
// open invitation to this huddle. voipToken is the PushKit token of the iPhone that declined (its call is over
// already), or empty.
func (s *Store) Decline(ctx context.Context, workspaceID, actorID, huddleID id.ID, voipToken string) error {
	now := timestamp.Now()
	return s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		var (
			invitedBy, conversationID id.ID
			ringing                   db.Flag
		)
		err := tx.QueryRowContext(ctx, "SELECT i.invited_by, h.conversation_id, i.state = 'ringing' AND i.ring_until > $4 "+
			"FROM huddle_invites i JOIN huddles h ON h.id = i.huddle_id WHERE i.huddle_id = $1 AND i.user_id = $2 "+
			"AND i.workspace_id = $3 AND i.state IN ('ringing', 'quiet', 'missed')", huddleID, actorID, workspaceID,
			now).Scan(&invitedBy, &conversationID, &ringing)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE huddle_invites SET state = 'declined' WHERE huddle_id = $1 AND user_id = $2",
			huddleID, actorID); err != nil {
			return nil, err
		}
		events := []event{ringEnded(actorID, huddleID, "declined"), {readers: live.Users(invitedBy),
			body: map[string]any{"type": "huddle.declined", "huddle_id": huddleID, "user_id": actorID}}}
		if ringing {
			events = append(events, stopped(RingStop{WorkspaceID: workspaceID, ConversationID: conversationID,
				HuddleID: huddleID, UserID: actorID, Reason: "declined", ExceptToken: voipToken}))
		}
		// The caller's "Calling…" turns into "Declined".
		changed, err := s.changed(ctx, tx, &participant{workspaceID: workspaceID, conversationID: conversationID,
			huddleID: huddleID})
		return append(events, changed...), err
	})
}

// RingSeen marks that a device of the caller took the ring of the huddle (a client that shows it, an iPhone that
// took the VoIP push): the person who calls sees "Ringing" instead of "Calling…". Once per ring; ErrNotFound without
// an invitation to the huddle.
func (s *Store) RingSeen(ctx context.Context, workspaceID, actorID, huddleID id.ID) error {
	now := timestamp.Now()
	return s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		var conversationID id.ID
		var first db.Flag
		err := tx.QueryRowContext(ctx, "SELECT h.conversation_id, i.state = 'ringing' AND i.ring_until > $4 "+
			"AND i.rung_at IS NULL FROM huddle_invites i JOIN huddles h ON h.id = i.huddle_id WHERE i.huddle_id = $1 "+
			"AND i.user_id = $2 AND i.workspace_id = $3", huddleID, actorID, workspaceID, now).Scan(&conversationID, &first)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil || !first {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE huddle_invites SET rung_at = $3 WHERE huddle_id = $1 AND user_id = $2",
			huddleID, actorID, now); err != nil {
			return nil, err
		}
		return s.changed(ctx, tx, &participant{workspaceID: workspaceID, conversationID: conversationID, huddleID: huddleID})
	})
}

// Rings is the caller's open invitations in the workspace: the ones that ring now, and for a person from outside
// the conversation also the ones that do not (the card is their way into the huddle).
func (s *Store) Rings(ctx context.Context, workspaceID, actorID id.ID) ([]Ring, error) {
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT i.huddle_id, h.conversation_id, i.invited_by, i.state, i.ring_until, "+
		"EXISTS (SELECT 1 FROM chat_members cm WHERE cm.conversation_id = h.conversation_id AND cm.user_id = i.user_id) "+
		"FROM huddle_invites i JOIN huddles h ON h.id = i.huddle_id WHERE i.workspace_id = $1 AND i.user_id = $2 "+
		"AND i.state IN ('ringing', 'quiet', 'missed') AND NOT EXISTS (SELECT 1 FROM huddle_participants p "+
		"WHERE p.huddle_id = i.huddle_id AND p.user_id = i.user_id) ORDER BY i.created_at", workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rings := []Ring{}
	now := timestamp.Now()
	for rows.Next() {
		var (
			ring   Ring
			state  string
			member db.Flag
		)
		if err := rows.Scan(&ring.HuddleID, &ring.ConversationID, &ring.FromUserID, &state, &ring.RingUntil, &member); err != nil {
			return nil, err
		}
		ring.Member, ring.Ringing = bool(member), state == "ringing" && ring.RingUntil > now
		if ring.Ringing || !ring.Member {
			rings = append(rings, ring)
		}
	}
	return rings, rows.Err()
}

// expireRings ends the rings nobody answered in time: "missed" for the person, and a note in a DM.
func (s *Store) expireRings(ctx context.Context, now time.Time) error {
	type due struct {
		p         participant // the huddle, with the invited person as userID
		invitedBy id.ID
	}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT i.huddle_id, i.workspace_id, h.conversation_id, i.user_id, "+
		"i.invited_by FROM huddle_invites i JOIN huddles h ON h.id = i.huddle_id WHERE i.state = 'ringing' "+
		"AND i.ring_until <= $1 ORDER BY i.workspace_id, i.huddle_id", now.UnixMilli())
	if err != nil {
		return err
	}
	byWorkspace := map[id.ID][]due{}
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.p.huddleID, &d.p.workspaceID, &d.p.conversationID, &d.p.userID, &d.invitedBy); err != nil {
			rows.Close()
			return err
		}
		byWorkspace[d.p.workspaceID] = append(byWorkspace[d.p.workspaceID], d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for workspaceID, list := range byWorkspace {
		err := s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
			var events []event
			noted := map[id.ID]bool{}
			changed := map[id.ID]participant{}
			for _, d := range list {
				// Only the server that changes the row tells: another one, or an answer, can be first.
				result, err := tx.ExecContext(ctx, "UPDATE huddle_invites SET state = 'missed' WHERE huddle_id = $1 "+
					"AND user_id = $2 AND state = 'ringing'", d.p.huddleID, d.p.userID)
				if err != nil {
					return nil, err
				}
				if n, err := result.RowsAffected(); err != nil {
					return nil, err
				} else if n == 0 {
					continue
				}
				events = append(events, ringEnded(d.p.userID, d.p.huddleID, "timeout"))
				changed[d.p.huddleID] = d.p
				var member db.Flag
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM chat_members WHERE conversation_id = $1 "+
					"AND user_id = $2)", d.p.conversationID, d.p.userID).Scan(&member); err != nil {
					return nil, err
				}
				if bool(member) && !noted[d.p.huddleID] {
					noted[d.p.huddleID] = true
					if events, err = withMissed(ctx, tx, events, missedNote{workspaceID: workspaceID,
						conversationID: d.p.conversationID, huddleID: d.p.huddleID, callerID: d.invitedBy}); err != nil {
						return nil, err
					}
				}
			}
			// The caller's "Ringing" turns into "No answer".
			for _, p := range changed {
				updatedHuddle, err := s.changed(ctx, tx, &p)
				if err != nil {
					return nil, err
				}
				events = append(events, updatedHuddle...)
			}
			return events, nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
