package huddles

// voice_room.go: the runner of the listening agent (.ai/huddle-voice.md). For each huddle where the agent is on, one
// server holds a lease and a room: an ingest adapter for the agent's voice (the agent's seat in the huddle, whose
// audio track the clients pull like any other) and an egress adapter for each person's microphone. Cloudflare opens
// a WebSocket to Orbit for each adapter (GET /api/v1/huddle-voice/{token}; the token is the only proof and lives in
// this server's memory). A person's audio goes to speech-to-text only while it is loud enough (a level gate with
// half a second before the speech), so silence and muted microphones cost nothing. The rest of the room's work (what
// was said, when to speak) is in voice_turns.go.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// voiceEvery is how often the runner looks at the huddles (and at once after a change).
	voiceEvery = 2 * time.Second
	// leaseFor: another server takes a huddle's adapters over when this one did not renew its lease for so long.
	leaseFor = 30 * time.Second
	// voicePath is the route that Cloudflare's adapters connect to.
	voicePath = "/api/v1/huddle-voice/"
	// speechLevel is the mean sample (of 32768) at which a microphone counts as speaking; the clients' noise
	// suppression makes the rest close to zero.
	speechLevel = 180
	// hangover: speech-to-text keeps getting audio this long after the last loud part (the end of a turn needs some
	// silence), and its stream closes after closeAfter without speech.
	hangover   = 2500 * time.Millisecond
	closeAfter = 8 * time.Second
	// preroll is the audio kept before speech starts, so the first word is whole.
	preroll = 500 * time.Millisecond
)

// voiceRuntime is this server's runner.
type voiceRuntime struct {
	store *Store
	cfg   Voice
	wake  chan struct{}

	mu        sync.Mutex
	rooms     map[id.ID]*room
	endpoints map[string]*endpoint
}

// endpoint is what an adapter's WebSocket feeds: a listener (egress) or the room's voice (ingest).
type endpoint struct {
	room     *room
	listener *listener
}

func newVoiceRuntime(s *Store, cfg Voice) *voiceRuntime {
	if cfg.AI == nil {
		cfg.AI = NewAIClient()
	}
	if cfg.Runner == "" {
		cfg.Runner = id.New().String()
	}
	return &voiceRuntime{store: s, cfg: cfg, wake: make(chan struct{}, 1), rooms: map[id.ID]*room{},
		endpoints: map[string]*endpoint{}}
}

func (v *voiceRuntime) kick() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

func (v *voiceRuntime) log(what string, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	slog.Warn("huddle agent: "+what, "error", err.Error())
}

// RunVoice runs the rooms of this server until ctx ends. An error of one round is logged; the next round tries again.
func (s *Store) RunVoice(ctx context.Context) error {
	if s.voice == nil {
		<-ctx.Done()
		return nil
	}
	v := s.voice
	ticker := time.NewTicker(voiceEvery)
	defer ticker.Stop()
	defer v.closeAll()
	for {
		if err := v.reconcile(ctx); err != nil && ctx.Err() == nil {
			v.log("round", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		case <-v.wake:
		}
	}
}

func (v *voiceRuntime) closeAll() {
	v.mu.Lock()
	rooms := make([]*room, 0, len(v.rooms))
	for _, r := range v.rooms {
		rooms = append(rooms, r)
	}
	v.mu.Unlock()
	for _, r := range rooms {
		r.close(context.Background(), false)
	}
}

// voiceRow is a huddle's voice row with what a room needs.
type voiceRow struct {
	huddleID, workspaceID, conversationID, driverID, agentUserID id.ID
	custom                                                       *id.ID
	state                                                        string
	quiet                                                        bool
	runner                                                       *string
	runnerSeenAt                                                 *int64
}

// reconcile makes this server's rooms match the voice rows it holds the lease of.
func (v *voiceRuntime) reconcile(ctx context.Context) error {
	pool := v.store.db.Pool()
	rows, err := pool.QueryContext(ctx, "SELECT v.huddle_id, v.workspace_id, h.conversation_id, v.driver_id, "+
		"v.agent_user_id, v.custom_agent_id, v.state, v.quiet, v.runner, v.runner_seen_at FROM huddle_voices v "+
		"JOIN huddles h ON h.id = v.huddle_id")
	if err != nil {
		return err
	}
	var list []voiceRow
	for rows.Next() {
		var (
			row   voiceRow
			quiet int64
		)
		if err := rows.Scan(&row.huddleID, &row.workspaceID, &row.conversationID, &row.driverID, &row.agentUserID,
			&row.custom, &row.state, &quiet, &row.runner, &row.runnerSeenAt); err != nil {
			rows.Close()
			return err
		}
		row.quiet = quiet == 1
		list = append(list, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := time.Now()
	mine := map[id.ID]voiceRow{}
	for _, row := range list {
		if row.state != "on" {
			continue
		}
		held := row.runner != nil && *row.runner == v.cfg.Runner
		fresh := row.runnerSeenAt != nil && now.UnixMilli()-*row.runnerSeenAt < leaseFor.Milliseconds()/3
		if held && fresh {
			mine[row.huddleID] = row
			continue
		}
		// Take or renew the lease (one atomic statement): free, ours, or older than leaseFor.
		result, err := pool.ExecContext(ctx, "UPDATE huddle_voices SET runner = $2, runner_seen_at = $3 "+
			"WHERE huddle_id = $1 AND state = 'on' AND (runner IS NULL OR runner = $2 OR runner_seen_at < $4)",
			row.huddleID, v.cfg.Runner, now.UnixMilli(), now.Add(-leaseFor).UnixMilli())
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 1 {
			mine[row.huddleID] = row
		}
	}
	v.mu.Lock()
	var gone []*room
	for huddleID, r := range v.rooms {
		if _, ok := mine[huddleID]; !ok {
			gone = append(gone, r)
			delete(v.rooms, huddleID)
		}
	}
	var keep []*room
	for huddleID, row := range mine {
		r := v.rooms[huddleID]
		if r == nil {
			r = newRoom(v, row)
			v.rooms[huddleID] = r
		}
		r.update(row)
		keep = append(keep, r)
	}
	v.mu.Unlock()
	for _, r := range gone {
		r.close(ctx, true)
	}
	for _, r := range keep {
		if err := r.sync(ctx); err != nil {
			v.log("huddle "+r.huddleID.String(), err)
		}
	}
	return nil
}

// newToken is a random endpoint token (32 bytes, URL-safe).
func newToken() string {
	buffer := make([]byte, 32)
	_, _ = rand.Read(buffer)
	return base64.RawURLEncoding.EncodeToString(buffer)
}

func (v *voiceRuntime) register(token string, e *endpoint) {
	v.mu.Lock()
	v.endpoints[token] = e
	v.mu.Unlock()
}

func (v *voiceRuntime) unregister(token string) {
	v.mu.Lock()
	delete(v.endpoints, token)
	v.mu.Unlock()
}

func (v *voiceRuntime) endpointURL(token string) string {
	origin := strings.TrimRight(v.cfg.Origin, "/")
	return strings.Replace(origin, "http", "ws", 1) + voicePath + token
}

// room is one huddle's agent on this server.
type room struct {
	v                                     *voiceRuntime
	huddleID, workspaceID, conversationID id.ID
	driverID, agentUserID                 id.ID
	custom                                *id.ID
	ctx                                   context.Context
	cancel                                context.CancelFunc
	mu                                    sync.Mutex
	quiet                                 bool
	listeners                             map[id.ID]*listener
	voice                                 *voiceOut
	failures                              int
	retryAt                               time.Time
	// micRetry: a microphone whose adapter failed waits until then (it has no media yet: a silent or muted
	// microphone, or a track Cloudflare dropped); micFailures counts its failures in a row.
	micRetry                                map[id.ID]time.Time
	micFailures                             map[id.ID]int
	touchedAt                               time.Time
	usageAudioMs, usageTTSChars, usageMicro atomic.Int64
	talk                                    *talk
}

func newRoom(v *voiceRuntime, row voiceRow) *room {
	ctx, cancel := context.WithCancel(context.Background())
	r := &room{v: v, huddleID: row.huddleID, workspaceID: row.workspaceID, conversationID: row.conversationID,
		driverID: row.driverID, agentUserID: row.agentUserID, custom: row.custom, ctx: ctx, cancel: cancel,
		listeners: map[id.ID]*listener{}, micRetry: map[id.ID]time.Time{}, micFailures: map[id.ID]int{}}
	r.talk = newTalk(r)
	return r
}

func (r *room) update(row voiceRow) {
	r.mu.Lock()
	r.quiet = row.quiet
	r.mu.Unlock()
}

// sync makes the room's adapters match the huddle: the agent's voice, one listener for each person's microphone.
func (r *room) sync(ctx context.Context) error {
	store := r.v.store
	pool := store.db.Pool()
	if over, err := overVoiceCap(ctx, pool, r.workspaceID); err != nil {
		return err
	} else if over {
		return r.pause(ctx, "The agent reached this month's limit for huddles. Notes go on without it.")
	}
	settings, err := store.settings(ctx)
	if err != nil || settings == nil {
		return cmpOr(err, ErrOff)
	}
	ai, err := store.aiAccount(ctx)
	if err != nil || ai == nil {
		return r.pause(ctx, "Workers AI is not set up (Admin → Huddles).")
	}
	r.talk.setAI(*ai)
	if time.Now().Before(r.retryAt) {
		// A failed call to Cloudflare waits before the next one.
		return r.flushUsage(ctx)
	}
	if r.voice == nil {
		if err := r.openVoice(ctx, settings.App); err != nil {
			return r.failed(ctx, "the agent's voice", err)
		}
	}
	// The people's microphones.
	rows, err := pool.QueryContext(ctx, "SELECT p.id, p.user_id, p.session_id, t.id, t.track_name FROM huddle_participants p "+
		"JOIN huddle_tracks t ON t.participant_id = p.id AND t.kind = 'audio' WHERE p.huddle_id = $1 AND p.agent = 0",
		r.huddleID)
	if err != nil {
		return err
	}
	type mic struct {
		participantID, userID, trackID id.ID
		sessionID, trackName           string
	}
	mics := map[id.ID]mic{}
	for rows.Next() {
		var m mic
		if err := rows.Scan(&m.participantID, &m.userID, &m.sessionID, &m.trackID, &m.trackName); err != nil {
			rows.Close()
			return err
		}
		mics[m.trackID] = m
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	var closing []*listener
	for trackID, l := range r.listeners {
		if _, ok := mics[trackID]; !ok {
			closing = append(closing, l)
			delete(r.listeners, trackID)
		}
	}
	r.mu.Unlock()
	for _, l := range closing {
		l.close(settings.App)
	}
	for trackID := range r.micRetry {
		if _, ok := mics[trackID]; !ok {
			delete(r.micRetry, trackID)
			delete(r.micFailures, trackID)
		}
	}
	for trackID, m := range mics {
		r.mu.Lock()
		_, have := r.listeners[trackID]
		r.mu.Unlock()
		if have || time.Now().Before(r.micRetry[trackID]) {
			continue
		}
		l := &listener{room: r, trackID: trackID, participantID: m.participantID, userID: m.userID, token: newToken()}
		r.v.register(l.token, &endpoint{room: r, listener: l})
		adapter, err := store.client.ListenTo(ctx, settings.App, m.sessionID, m.trackName, r.v.endpointURL(l.token))
		if err != nil {
			// One microphone never stops the agent: it tries again later (5 s, 10 s, … at most 30 s).
			r.v.unregister(l.token)
			r.micFailures[trackID]++
			r.micRetry[trackID] = time.Now().Add(min(time.Duration(5*r.micFailures[trackID])*time.Second, 30*time.Second))
			var apiError *APIError
			if errors.As(err, &apiError) && (apiError.Code == "empty_track_error" || apiError.Code == "not_found_track_error") {
				slog.Info("huddle agent: a microphone has no media yet", "code", apiError.Code)
			} else {
				r.v.log("a microphone", err)
			}
			continue
		}
		delete(r.micFailures, trackID)
		l.adapterID = adapter.ID
		r.mu.Lock()
		r.listeners[trackID] = l
		r.mu.Unlock()
	}
	r.failures = 0
	people, err := tippers(ctx, pool, r.huddleID)
	if err != nil {
		return err
	}
	r.talk.setTippers(people)
	if err := r.deliverTips(ctx); err != nil {
		return err
	}
	// The agent's seat stays fresh (the sweeper removes a seat without one), and the use is counted.
	if time.Since(r.touchedAt) > 10*time.Second && r.voice != nil {
		r.touchedAt = time.Now()
		if _, err := pool.ExecContext(ctx, "UPDATE huddle_participants SET last_seen_at = $1 WHERE id = $2",
			timestamp.Now().Int64(), r.voice.participantID); err != nil {
			return err
		}
	}
	return r.flushUsage(ctx)
}

func (r *room) flushUsage(ctx context.Context) error {
	audio, chars, cost := r.usageAudioMs.Swap(0), r.usageTTSChars.Swap(0), r.usageMicro.Swap(0)
	if err := addVoiceUsage(ctx, r.v.store.db.Pool(), r.workspaceID, audio, chars, cost); err != nil {
		r.usageAudioMs.Add(audio)
		r.usageTTSChars.Add(chars)
		r.usageMicro.Add(cost)
		return err
	}
	return nil
}

// failed counts a failure of Cloudflare: the next try waits 2, 4, 8, 16 s; the fifth in a row (about 30 s of
// trying) pauses the agent.
func (r *room) failed(ctx context.Context, what string, err error) error {
	r.failures++
	r.retryAt = time.Now().Add(min(time.Duration(1<<r.failures)*time.Second, 30*time.Second))
	r.v.log(what, err)
	if r.failures >= 5 {
		return r.pause(ctx, "The agent could not connect to the call. Turn it on again to retry.")
	}
	return nil
}

// pause stops the agent with a reason for the people (state paused); the notes go on with the clients' pieces.
func (r *room) pause(ctx context.Context, detail string) error {
	store := r.v.store
	err := store.setVoice(ctx, r.workspaceID, r.conversationID, r.huddleID, "state = 'paused', detail = $2, runner = NULL",
		detail)
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	if err == nil {
		store.voiceKick()
	}
	return err
}

// openVoice makes the ingest adapter and the agent's seat with its audio track.
func (r *room) openVoice(ctx context.Context, app App) error {
	store := r.v.store
	out := &voiceOut{room: r, token: newToken(), participantID: id.New(), trackID: id.New(),
		frames: make(chan []byte, 3000)}
	r.v.register(out.token, &endpoint{room: r})
	r.mu.Lock()
	r.voice = out
	r.mu.Unlock()
	adapter, err := store.client.SpeakFrom(ctx, app, "agent-"+id.New().String(), r.v.endpointURL(out.token))
	if err != nil {
		r.v.unregister(out.token)
		r.mu.Lock()
		r.voice = nil
		r.mu.Unlock()
		return err
	}
	out.adapterID = adapter.ID
	err = store.write(ctx, r.workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		now := timestamp.Now().Int64()
		// A seat of an earlier runner (a restart) goes first.
		if _, err := tx.ExecContext(ctx, "DELETE FROM huddle_participants WHERE huddle_id = $1 AND agent = 1",
			r.huddleID); err != nil {
			return nil, err
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO huddle_participants (id, huddle_id, workspace_id, user_id, "+
			"session_id, joined_at, last_seen_at, agent) SELECT $1, $2, $3, $4, $5, $6, $6, 1 "+
			"WHERE EXISTS (SELECT 1 FROM huddle_voices WHERE huddle_id = $2 AND state = 'on')",
			out.participantID, r.huddleID, r.workspaceID, r.agentUserID, adapter.SessionID, now)
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return nil, cmpOr(err, ErrNotFound)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO huddle_tracks (id, participant_id, kind, track_name, mid) "+
			"VALUES ($1, $2, 'audio', $3, '0')", out.trackID, out.participantID, adapter.TrackName); err != nil {
			return nil, err
		}
		return store.huddleChanged(ctx, tx, r.workspaceID, r.conversationID, r.huddleID)
	})
	if err != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = store.client.CloseAdapter(closeCtx, app, adapter.ID)
		r.v.unregister(out.token)
		r.mu.Lock()
		r.voice = nil
		r.mu.Unlock()
	}
	return err
}

// close ends the room: every adapter closes; seat: the agent's seat goes too (not when the server stops: another
// server takes the huddle over and replaces it).
func (r *room) close(ctx context.Context, seat bool) {
	r.cancel()
	store := r.v.store
	settings, _ := store.settings(context.WithoutCancel(ctx))
	r.mu.Lock()
	listeners := r.listeners
	r.listeners = map[id.ID]*listener{}
	out := r.voice
	r.voice = nil
	r.mu.Unlock()
	if settings != nil {
		for _, l := range listeners {
			l.close(settings.App)
		}
	}
	if out != nil {
		r.v.unregister(out.token)
		out.detach()
		if settings != nil {
			closeAdapter(store, settings.App, out.adapterID)
		}
		if seat {
			if err := store.write(context.WithoutCancel(ctx), r.workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
				result, err := tx.ExecContext(ctx, "DELETE FROM huddle_participants WHERE id = $1", out.participantID)
				if err != nil {
					return nil, err
				}
				if n, err := result.RowsAffected(); err != nil || n == 0 {
					return nil, err
				}
				return store.huddleChanged(ctx, tx, r.workspaceID, r.conversationID, r.huddleID)
			}); err != nil {
				r.v.log("removing the agent's seat", err)
			}
		}
	}
	_ = r.flushUsage(context.WithoutCancel(ctx))
}

func closeAdapter(store *Store, app App, adapterID string) {
	if adapterID == "" {
		return
	}
	go func() {
		for attempt := range 3 {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err := store.client.CloseAdapter(ctx, app, adapterID)
			cancel()
			if err == nil {
				return
			}
			slog.Warn("huddle agent: closing an adapter", "attempt", attempt+1, "error", err.Error())
			time.Sleep(time.Duration(attempt+1) * 2 * time.Second)
		}
	}()
}

// publish sends a live event to the huddle's readers (the agent's words, that it thinks or stopped).
func (r *room) publish(body map[string]any) {
	store := r.v.store
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	readers, err := store.readers(ctx, store.db.Pool(), r.conversationID, r.huddleID)
	if err != nil {
		r.v.log("the readers of a huddle", err)
		return
	}
	body["huddle_id"] = r.huddleID
	release, err := store.hub.WriteLock(ctx, r.workspaceID)
	if err != nil {
		return
	}
	defer release()
	if _, err := store.hub.Publish(ctx, r.workspaceID, []live.NewEvent{{Recipients: readers, Topic: Topic,
		Event: body}}); err != nil {
		r.v.log("a live event", err)
	}
}

// listener is one person's microphone through an egress adapter.
type listener struct {
	room                           *room
	trackID, participantID, userID id.ID
	token, adapterID               string
	closed                         atomic.Bool
	// mu keeps the speech-to-text stream and the audio that waits for it, so the audio goes out in order.
	mu      sync.Mutex
	stream  *sttStream
	pending []byte
	sentAt  time.Time
}

func (l *listener) close(app App) {
	if l.closed.Swap(true) {
		return
	}
	l.room.v.unregister(l.token)
	closeAdapter(l.room.v.store, app, l.adapterID)
	l.mu.Lock()
	stream := l.stream
	l.stream = nil
	l.mu.Unlock()
	if stream != nil {
		stream.Close()
	}
}

// voiceHandler is GET /api/v1/huddle-voice/{token}: an adapter's WebSocket. An unknown token is 404.
func (s *Store) voiceHandler(w http.ResponseWriter, r *http.Request) {
	if s.voice == nil {
		http.NotFound(w, r)
		return
	}
	token := r.PathValue("token")
	s.voice.mu.Lock()
	e := s.voice.endpoints[token]
	s.voice.mu.Unlock()
	if e == nil || len(token) < 40 {
		http.NotFound(w, r)
		return
	}
	if rejection := httpx.WebSocketUpgradeRejection(r); rejection != "" {
		httpx.PlainText(w, httpx.WebSocketUpgradeStatus(rejection), rejection)
		return
	}
	upgrade := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }, ReadBufferSize: 64 << 10}
	conn, err := upgrade.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(64 << 10)
	if e.listener != nil {
		e.listener.serve(conn)
		return
	}
	e.room.mu.Lock()
	out := e.room.voice
	e.room.mu.Unlock()
	if out == nil || out.token != token {
		return
	}
	out.serve(conn)
}

// serve reads a microphone's packets until the adapter closes.
func (l *listener) serve(conn *websocket.Conn) {
	var (
		down     downsampler
		lastLoud time.Time
		before   []byte // the preroll: the last half second before speech
		dialing  atomic.Bool
	)
	room := l.room
	for !l.closed.Load() && room.ctx.Err() == nil {
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if kind != websocket.BinaryMessage {
			continue
		}
		p, err := decodePacket(data)
		if err != nil || len(p.Payload) == 0 {
			continue
		}
		mono := down.convert(p.Payload)
		now := time.Now()
		if level(mono) >= speechLevel {
			lastLoud = now
		}
		l.mu.Lock()
		switch {
		case now.Sub(lastLoud) > hangover:
			before = append(before, mono...)
			if extra := len(before) - pcmBytes(preroll); extra > 0 {
				before = before[extra:]
			}
			if l.stream != nil && now.Sub(l.sentAt) > closeAfter {
				// Silence for a while: the stream closes (Deepgram gives its last words first).
				go l.stream.Close()
				l.stream = nil
			}
		case l.stream == nil:
			l.pending = append(append(l.pending, before...), mono...)
			before = before[:0]
			if extra := len(l.pending) - pcmBytes(3*time.Second); extra > 0 {
				l.pending = l.pending[extra:]
			}
			if !dialing.Swap(true) {
				go l.dial(&dialing)
			}
		default:
			l.pending = append(l.pending, mono...)
			l.sendLocked(now)
		}
		l.mu.Unlock()
	}
}

// pcmBytes is the size of a duration of speech-to-text audio.
func pcmBytes(d time.Duration) int { return int(d.Milliseconds()) * sttRate / 1000 * 2 }

// sendLocked sends the waiting audio to the stream and counts it; l.mu is held.
func (l *listener) sendLocked(now time.Time) {
	chunk := l.pending
	l.pending = nil
	if len(chunk) == 0 {
		return
	}
	if err := l.stream.Send(chunk); err != nil {
		l.stream = nil
		return
	}
	l.sentAt = now
	room := l.room
	ms := int64(len(chunk) / 2 * 1000 / sttRate)
	room.usageAudioMs.Add(ms)
	room.usageMicro.Add(ms * room.talk.listenPrice() / 60000)
}

// dial opens the speech-to-text stream, sends the audio that waited for it, and reads its events until it closes.
func (l *listener) dial(dialing *atomic.Bool) {
	defer dialing.Store(false)
	room := l.room
	ai, language := room.talk.account()
	if ai.Token == "" {
		return
	}
	ctx, cancel := context.WithTimeout(room.ctx, 15*time.Second)
	stream, err := room.v.cfg.AI.Listen(ctx, ai, language)
	cancel()
	if err != nil {
		room.v.log("speech-to-text", err)
		return
	}
	l.mu.Lock()
	if l.closed.Load() {
		l.mu.Unlock()
		stream.Close()
		return
	}
	l.stream = stream
	l.sendLocked(time.Now())
	l.mu.Unlock()
	go func() {
		interim := ""
		for {
			event, err := stream.Next()
			if err != nil {
				// A turn that was not finished when the stream closed is said all the same.
				if strings.TrimSpace(interim) != "" {
					room.talk.heard(l.userID, interim)
				}
				l.mu.Lock()
				if l.stream == stream {
					l.stream = nil
				}
				l.mu.Unlock()
				return
			}
			switch {
			case event.Final:
				interim = ""
				if event.Text != "" {
					room.talk.heard(l.userID, event.Text)
				}
			case event.Started:
				room.talk.someoneSpeaks(l.userID, 0)
			default:
				interim = event.Text
				room.talk.someoneSpeaks(l.userID, len(strings.Fields(event.Text)))
			}
		}
	}()
}

// voiceOut is the agent's voice through the ingest adapter: frames of 20 ms, sent in real time, so a barge-in stops
// the voice at once.
type voiceOut struct {
	room                   *room
	token, adapterID       string
	participantID, trackID id.ID
	frames                 chan []byte
	speaking               atomic.Bool
	connMu                 sync.Mutex
	conn                   *websocket.Conn
}

// serve writes the voice's frames to the adapter until it closes.
func (o *voiceOut) serve(conn *websocket.Conn) {
	o.connMu.Lock()
	if o.conn != nil {
		_ = o.conn.Close()
	}
	o.conn = conn
	o.connMu.Unlock()
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	var sequence uint32
	for {
		select {
		case <-closed:
			return
		case <-o.room.ctx.Done():
			return
		case <-ping.C:
			_ = conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
		case <-tick.C:
			select {
			case frame := <-o.frames:
				sequence++
				_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if err := conn.WriteMessage(websocket.BinaryMessage, encodePacket(packet{Sequence: sequence,
					Timestamp: sequence * 960, Payload: frame})); err != nil {
					return
				}
				o.speaking.Store(true)
			default:
				if o.speaking.Swap(false) {
					o.room.talk.doneSpeaking()
				}
			}
		}
	}
}

// say queues 16-bit mono PCM at rate for the voice.
func (o *voiceOut) say(mono []byte, rate int) {
	pcm := toAdapter(mono, rate)
	for len(pcm) > 0 {
		n := min(frameBytes, len(pcm))
		frame := make([]byte, frameBytes)
		copy(frame, pcm[:n])
		pcm = pcm[n:]
		select {
		case o.frames <- frame:
		default:
			return
		}
	}
}

// hush drops what the voice did not say yet (a barge-in).
func (o *voiceOut) hush() bool {
	dropped := false
	for {
		select {
		case <-o.frames:
			dropped = true
		default:
			return dropped
		}
	}
}

func (o *voiceOut) detach() {
	o.connMu.Lock()
	defer o.connMu.Unlock()
	if o.conn != nil {
		_ = o.conn.Close()
		o.conn = nil
	}
}
