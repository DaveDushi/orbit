package huddles_test

// The listening agent (.ai/huddle-voice.md) on SQLite and Postgres, against a fake Cloudflare (the SFU's WebSocket
// adapters connect to Orbit's endpoint like the real ones) and a fake Workers AI (speech-to-text over a WebSocket,
// the voice over HTTP): it starts with a new huddle, takes the agent's seat with its audio track, hears each person
// into the notes, stays quiet on small talk, answers when spoken to (a read-only run in the driver's DM thread), speaks
// the answer, stops when a person talks over it, obeys "be quiet", counts its use and stops at the monthly limit.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/huddles"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

const (
	aiAccount = "6c7d0e1f2a3b4c5d6e7f8091a2b3c4d5"
	aiToken   = "workers-ai-token-5e1f-never-in-an-answer"
)

// fakeAdapter is one WebSocket adapter: the fake SFU's side of the socket.
type fakeAdapter struct {
	id, location, trackName, sessionID string
	conn                               atomic.Pointer[websocket.Conn]
	closed                             atomic.Bool
	// received: the bytes of PCM an ingest adapter got (the agent's voice).
	received atomic.Int64
	// mic: what an egress adapter sends (a person's microphone).
	mic chan []byte
}

func (f *fakeCloudflare) adapter(operation string, r *http.Request, answer func(int, any)) {
	var body struct {
		Tracks []struct {
			Location  string `json:"location"`
			SessionID string `json:"sessionId"`
			TrackName string `json:"trackName"`
			Endpoint  string `json:"endpoint"`
			AdapterID string `json:"adapterId"`
		} `json:"tracks"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	results := []any{}
	for _, t := range body.Tracks {
		if operation == "close" {
			if a := f.adapters[t.AdapterID]; a != nil {
				a.closed.Store(true)
				if conn := a.conn.Load(); conn != nil {
					_ = conn.Close()
				}
			}
			results = append(results, map[string]any{"adapterId": t.AdapterID})
			continue
		}
		f.next++
		a := &fakeAdapter{id: fmt.Sprintf("adapter%d", f.next), location: t.Location, trackName: t.TrackName,
			sessionID: t.SessionID, mic: make(chan []byte, 1000)}
		if t.Location == "local" {
			// The SFU's own session publishes the ingested track: the clients pull it from there.
			a.sessionID = fmt.Sprintf("cfadapter%022d", f.next)
			f.sessions[a.sessionID] = &fakeSession{tracks: map[string]*fakeTrack{"0": {location: "local", name: t.TrackName}}}
		}
		f.adapters[a.id] = a
		// The SFU opens the WebSocket (after the answer here: the fake holds its lock).
		go a.connect(t.Endpoint)
		result := map[string]any{"adapterId": a.id, "trackName": t.TrackName, "endpoint": t.Endpoint}
		if t.Location == "local" {
			result["sessionId"] = a.sessionID
		}
		results = append(results, result)
	}
	answer(http.StatusOK, map[string]any{"tracks": results})
}

func (a *fakeAdapter) connect(endpoint string) {
	conn, _, err := websocket.DefaultDialer.Dial(endpoint, nil)
	if err != nil {
		return
	}
	a.conn.Store(conn)
	if a.location == "local" {
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			// The payload is the frame (field 5); its size is enough here.
			a.received.Add(int64(len(data)))
		}
	}
	var sequence uint64
	for frame := range a.mic {
		if a.closed.Load() {
			return
		}
		sequence++
		packet := binary.AppendUvarint([]byte{1 << 3}, sequence)
		packet = binary.AppendUvarint(append(packet, 5<<3|2), uint64(len(frame)))
		if err := conn.WriteMessage(websocket.BinaryMessage, append(packet, frame...)); err != nil {
			return
		}
	}
}

// adapters is the adapters of a location ("local": the agent's voice; "remote": microphones), open ones only.
func (f *fakeCloudflare) openAdapters(location string) []*fakeAdapter {
	f.mu.Lock()
	defer f.mu.Unlock()
	var list []*fakeAdapter
	for _, a := range f.adapters {
		if a.location == location && !a.closed.Load() {
			list = append(list, a)
		}
	}
	return list
}

// micOf is the egress adapter of a person's microphone track (by the participant's session).
func (f *fakeCloudflare) micOf(t *testing.T, sessionID string) *fakeAdapter {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, a := range f.openAdapters("remote") {
			if a.sessionID == sessionID && a.conn.Load() != nil {
				return a
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no microphone adapter for session %s", sessionID)
	return nil
}

// speak sends a second of a loud tone, then a little silence, in 20 ms frames of 48 kHz stereo.
func (a *fakeAdapter) speak(seconds float64) {
	frames := int(seconds * 50)
	for i := range frames + 10 {
		frame := make([]byte, 3840)
		if i < frames {
			for s := range 960 {
				value := uint16(int16(9000 * math.Sin(float64(i*960+s)*2*math.Pi*220/48000)))
				binary.LittleEndian.PutUint16(frame[s*4:], value)
				binary.LittleEndian.PutUint16(frame[s*4+2:], value)
			}
		}
		a.mic <- frame
	}
}

// fakeAI is Workers AI: a speech-to-text WebSocket that says the next queued text after each burst of speech, the
// voice (0.1 s of PCM for each character), Whisper, and the token check.
type fakeAI struct {
	server  *httptest.Server
	mu      sync.Mutex
	queue   []string
	streams int
	spoken  []string
	calls   []string
}

func newFakeAI(t *testing.T) *fakeAI {
	f := &fakeAI{}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeAI) client() *huddles.AIClient {
	return &huddles.AIClient{Base: f.server.URL, HTTP: &http.Client{Timeout: 5 * time.Second}}
}

func (f *fakeAI) next(text string) {
	f.mu.Lock()
	f.queue = append(f.queue, text)
	f.mu.Unlock()
}

func (f *fakeAI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+aiToken {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
		return
	}
	prefix := "/accounts/" + aiAccount + "/ai/"
	model, ok := strings.CutPrefix(r.URL.Path, prefix+"run/")
	switch {
	case r.URL.Path == prefix+"models/search":
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	case ok && model == "@cf/deepgram/flux":
		f.listen(w, r)
	case ok && model == "@cf/deepgram/aura-2-en":
		var body struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.spoken = append(f.spoken, body.Text)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(make([]byte, len(body.Text)*2400*2))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeAI) listen(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("encoding") != "linear16" || r.URL.Query().Get("sample_rate") != "16000" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	f.mu.Lock()
	f.streams++
	f.mu.Unlock()
	heard, started, last := 0, false, time.Now()
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if kind != websocket.BinaryMessage {
			continue
		}
		// A new turn after a pause, as Flux says.
		if time.Since(last) > 300*time.Millisecond {
			heard, started = 0, false
		}
		last = time.Now()
		if !started {
			started = true
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"event":"StartOfTurn","transcript":""}`))
		}
		heard += len(data)
		// After half a second of audio: the next text, as the end of the turn.
		if heard >= 16000 {
			heard, started = 0, false
			f.mu.Lock()
			text := ""
			if len(f.queue) > 0 {
				text, f.queue = f.queue[0], f.queue[1:]
			}
			f.mu.Unlock()
			if text != "" {
				encoded, _ := json.Marshal(map[string]any{"event": "EndOfTurn", "transcript": text})
				_ = conn.WriteMessage(websocket.TextMessage, encoded)
			}
		}
	}
}

// gate is the fake decision model: it answers with the next decision and keeps what it was asked.
type gate struct {
	mu     sync.Mutex
	answer huddles.GateAnswer
	states []string
}

func (g *gate) decide(_ context.Context, _, _ id.ID, d agent.Decision, state string) (json.RawMessage, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if d.Name != "huddle_voice" {
		return nil, fmt.Errorf("unexpected decision %s", d.Name)
	}
	g.states = append(g.states, state)
	return json.Marshal(g.answer)
}

func (g *gate) state(i int) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.states[i]
}

func (g *gate) set(answer huddles.GateAnswer) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.answer = answer
}

func (f *fakeAI) said() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.spoken...)
}

func (g *gate) asked() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.states)
}

// voiceWorld is a world with huddles, notes, the default agent called Donna, Workers AI and the runner.
func voiceWorld(t *testing.T, database *db.Database) (*world, user, *fakeAI, *gate, id.ID) {
	t.Helper()
	w, owner := notesWorld(t, database)
	bot, err := agent.EnsureBot(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Pool().ExecContext(context.Background(), "UPDATE users SET display_name = 'Donna' WHERE id = $1",
		bot); err != nil {
		t.Fatal(err)
	}
	ai := newFakeAI(t)
	g := &gate{}
	w.store.SetVoice(huddles.Voice{AI: ai.client(), Origin: w.server.URL, Decide: g.decide, Runner: "server-a"})
	t.Cleanup(w.store.VoiceClose)
	return w, owner, ai, g, bot
}

// round is one round of the runner.
func (w *world) round() {
	w.t.Helper()
	if err := w.store.VoiceRound(context.Background()); err != nil {
		w.t.Fatal(err)
	}
}

// eventually waits up to 5 s for ok, with a round of the runner each time.
func (w *world) eventually(what string, ok func() bool) {
	w.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			w.t.Fatalf("timed out: %s", what)
		}
		time.Sleep(50 * time.Millisecond)
		w.round()
	}
}

func (w *world) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.database.Pool().QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
	return n
}

func TestTheAgentListensSpeaksWhenAskedAndStaysQuietOtherwise(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		t.Setenv("TMPDIR", t.TempDir())
		w, owner, ai, g, bot := voiceWorld(t, database)
		anna := w.join("anna", "member")
		room := owner.channel("room", "public", anna)

		// Without Workers AI the agent cannot listen; a wrong token is refused; the token is write-only.
		owner.rawMust(http.StatusBadGateway, "PUT", "/api/v1/admin/settings/huddles/ai",
			map[string]any{"account_id": aiAccount, "token": "wrong"})
		saved := owner.rawMust(http.StatusOK, "PUT", "/api/v1/admin/settings/huddles/ai",
			map[string]any{"account_id": aiAccount, "token": aiToken})
		if saved["account_id"] != aiAccount || saved["token_saved"] != true {
			t.Fatalf("saved: %v", saved)
		}
		anna.rawMust(http.StatusForbidden, "GET", "/api/v1/admin/settings/huddles/ai", nil)
		settingsPath := "/api/v1/workspaces/" + w.workspace.String() + "/settings/huddle-voice"
		if s := anna.rawMust(http.StatusOK, "GET", settingsPath, nil); s["enabled"] != true || s["available"] != true ||
			s["can_edit"] != false || s["language"] != "en" {
			t.Fatalf("settings for a member: %v", s)
		}
		anna.rawMust(http.StatusForbidden, "PUT", settingsPath, map[string]any{"enabled": true, "comments": true,
			"language": "en", "monthly_cap_cents": 100000})
		owner.rawMust(http.StatusUnprocessableEntity, "PUT", settingsPath, map[string]any{"enabled": true,
			"comments": true, "language": "fr", "monthly_cap_cents": 500})

		// A new huddle: the starter's agent listens (the workspace's default), and notes start with it.
		ownerSeat := owner.enter(room)
		annaSeat := anna.enter(room)
		huddle := ownerSeat.mustPost(http.StatusOK, "heartbeat", nil)["huddle"].(map[string]any)
		voice, _ := huddle["voice"].(map[string]any)
		if voice == nil || voice["state"] != "on" || voice["driver_id"] != owner.id.String() ||
			voice["agent_user_id"] != bot.String() || huddle["notes"] == nil {
			t.Fatalf("huddle after the start: %v", huddle)
		}
		ownerSeat.publish("audio")
		annaSeat.publish("audio")

		// The runner: the agent's seat with its voice track, and a listener for each microphone.
		w.round()
		var agentSeat map[string]any
		w.eventually("the agent's seat", func() bool {
			huddle = ownerSeat.mustPost(http.StatusOK, "heartbeat", nil)["huddle"].(map[string]any)
			for _, p := range huddle["participants"].([]any) {
				if p := p.(map[string]any); p["agent"] == true {
					agentSeat = p
				}
			}
			return agentSeat != nil && len(w.fake.openAdapters("remote")) == 2
		})
		if agentSeat["user_id"] != bot.String() || len(agentSeat["tracks"].([]any)) != 1 {
			t.Fatalf("agent's seat: %v", agentSeat)
		}
		// Anna pulls the agent's voice like any other track.
		pulled := annaSeat.mustPost(http.StatusOK, "subscribe", map[string]any{"tracks": []any{
			map[string]any{"participant_id": agentSeat["id"], "kind": "audio"}}})
		if track := pulled["tracks"].([]any)[0].(map[string]any); track["error"] != nil {
			t.Fatalf("pulling the agent's voice: %v", pulled)
		}
		annaMic, ownerMic := w.fake.micOf(t, w.sessionOf(annaSeat.participant)), w.fake.micOf(t, w.sessionOf(ownerSeat.participant))
		notesID := huddle["notes"].(map[string]any)["id"].(string)
		segments := func() int {
			return w.count("SELECT COUNT(*) FROM huddle_note_segments WHERE notes_id = $1", notesID)
		}

		// Small talk: into the notes as Anna; the gate is asked and says quiet; no answer.
		g.set(huddles.GateAnswer{Kind: "none", Confidence: 0.95})
		ai.next("Nice weather today, how was your weekend at the lake with the kids?")
		annaMic.speak(1)
		w.eventually("Anna's words in the notes", func() bool { return segments() == 1 && g.asked() == 1 })
		if who := w.scalar("SELECT user_id FROM huddle_note_segments WHERE notes_id = $1", notesID); who != anna.id.String() {
			t.Fatalf("speaker of the segment: %s", who)
		}
		if state := g.state(0); !strings.Contains(state, "anna") || !strings.Contains(state, "weekend at the lake") ||
			!strings.Contains(state, "name: Donna") {
			t.Fatalf("gate state: %s", state)
		}
		time.Sleep(200 * time.Millisecond)
		if n := w.count("SELECT COUNT(*) FROM huddle_voice_turns"); n != 0 {
			t.Fatalf("turns after small talk: %d", n)
		}
		// A client's own piece is not needed while the agent listens.
		if _, answer := annaSeat.said("from the client", time.Now()); len(answer["segments"].([]any)) != 0 {
			t.Fatalf("client segments while the agent listens: %v", answer)
		}

		// Spoken to: an answer run, read-only, in the owner's DM thread with the agent.
		ai.next("Donna, what is the capital of France?")
		ownerMic.speak(1)
		w.eventually("the agent's run", func() bool { return w.count("SELECT COUNT(*) FROM huddle_voice_turns") == 1 })
		turn := w.scalar("SELECT id FROM huddle_voice_turns")
		if kind := w.scalar("SELECT kind FROM agent_inputs WHERE message_id = $1", turn); kind != "instruction" {
			t.Fatalf("input kind: %s", kind)
		}
		if author := w.scalar("SELECT author_id FROM agent_inputs WHERE message_id = $1", turn); author != owner.id.String() {
			t.Fatalf("input author: %s", author)
		}
		prompt := w.scalar("SELECT prompt FROM huddle_voice_turns WHERE id = $1", turn)
		for _, want := range []string{"<huddle-voice-transcript>", "what is the capital of France?", "weekend at the lake",
			"This run cannot change anything", "Nothing to add."} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("prompt lacks %q:\n%s", want, prompt)
			}
		}
		if events := w.eventsFor(anna.id, "huddle.voice"); len(events) == 0 || !strings.Contains(events[len(events)-1], `"kind":"thinking"`) {
			t.Fatalf("thinking event: %v", events)
		}

		// The answer is spoken (Markdown out), shown to the huddle and kept in the notes.
		message := w.scalar("SELECT message_id FROM huddle_voice_turns WHERE id = $1", turn)
		w.store.AgentAnswered(context.Background(), w.workspace, id.MustParse(message), "**Paris** is the capital of France.")
		voiceOut := w.fake.openAdapters("local")[0]
		w.eventually("the agent's voice", func() bool { return voiceOut.received.Load() > 0 })
		if status := w.scalar("SELECT status FROM huddle_voice_turns WHERE id = $1", turn); status != "spoken" {
			t.Fatalf("turn status: %s", status)
		}
		if spoken := ai.said(); len(spoken) != 1 || spoken[0] != "Paris is the capital of France." {
			t.Fatalf("spoken: %v", spoken)
		}
		said := w.eventsFor(anna.id, "huddle.voice")
		if !strings.Contains(said[len(said)-1], `"kind":"said"`) || !strings.Contains(said[len(said)-1], "Paris is the capital") {
			t.Fatalf("said event: %v", said)
		}
		w.eventually("the agent's line in the notes", func() bool {
			return w.count("SELECT COUNT(*) FROM huddle_note_segments WHERE notes_id = $1 AND user_id = $2", notesID, bot.String()) == 1
		})
		if n := w.count("SELECT COUNT(*) FROM huddle_note_people WHERE notes_id = $1 AND user_id = $2", notesID, bot.String()); n != 0 {
			t.Fatalf("the agent is one of the notes' people")
		}

		// A long answer, and Anna talks over it: the voice stops at once.
		ai.next("Donna, tell us the whole history of Paris please.")
		ownerMic.speak(1)
		w.eventually("the second run", func() bool { return w.count("SELECT COUNT(*) FROM huddle_voice_turns") == 2 })
		second := w.scalar("SELECT message_id FROM huddle_voice_turns WHERE status = 'running'")
		long := strings.Repeat("Paris was a Roman city first. ", 18)
		before := voiceOut.received.Load()
		w.store.AgentAnswered(context.Background(), w.workspace, id.MustParse(second), long)
		w.eventually("the long answer starts", func() bool { return voiceOut.received.Load() > before })
		annaMic.speak(0.3)
		w.eventually("the barge-in", func() bool {
			events := w.eventsFor(anna.id, "huddle.voice")
			return strings.Contains(events[len(events)-1], `"kind":"stopped"`)
		})
		stoppedAt := voiceOut.received.Load()
		time.Sleep(300 * time.Millisecond)
		full := int64(len(strings.TrimSpace(long))) * 2400 * 2 * 2 * 2
		if got := voiceOut.received.Load(); got-before >= full/2 || got-stoppedAt > 40_000 {
			t.Fatalf("voice after the barge-in: %d of %d bytes, %d after the stop", got-before, full, got-stoppedAt)
		}

		// "Donna, be quiet": no comments of its own, which the huddle shows.
		ai.next("Donna, be quiet for now.")
		ownerMic.speak(1)
		w.eventually("quiet", func() bool {
			h := ownerSeat.mustPost(http.StatusOK, "heartbeat", nil)["huddle"].(map[string]any)
			return h["voice"].(map[string]any)["quiet"] == true
		})
		g.set(huddles.GateAnswer{Speak: true, Kind: "fact", Confidence: 0.99, Reason: "a fact"})
		ai.next("The launch is on Thursday and the budget is forty thousand dollars for the whole quarter.")
		annaMic.speak(1)
		time.Sleep(300 * time.Millisecond)
		w.round()
		if n := w.count("SELECT COUNT(*) FROM huddle_voice_turns WHERE reason = 'comment'"); n != 0 {
			t.Fatalf("a comment while quiet")
		}
		annaSeat.mustPost(http.StatusNoContent, "voice/quiet", map[string]any{"quiet": false})

		// The use is counted; at the monthly limit the agent stops and leaves the call, the notes go on.
		usage := owner.rawMust(http.StatusOK, "GET", settingsPath, nil)["usage"].(map[string]any)
		if usage["audio_seconds"].(float64) < 1 || usage["tts_chars"].(float64) < 30 || usage["cost_micros"].(float64) <= 0 {
			t.Fatalf("usage: %v", usage)
		}
		owner.rawMust(http.StatusOK, "PUT", settingsPath, map[string]any{"enabled": true, "comments": true,
			"language": "en", "monthly_cap_cents": 0})
		w.eventually("paused at the limit", func() bool {
			h := ownerSeat.mustPost(http.StatusOK, "heartbeat", nil)["huddle"].(map[string]any)
			v, _ := h["voice"].(map[string]any)
			for _, p := range h["participants"].([]any) {
				if p.(map[string]any)["agent"] == true {
					return false
				}
			}
			return v != nil && v["state"] == "paused" && strings.Contains(fmt.Sprint(v["detail"]), "limit") &&
				len(w.fake.openAdapters("local")) == 0 && len(w.fake.openAdapters("remote")) == 0
		})
		if _, answer := annaSeat.said("back to the client", time.Now()); len(answer["segments"].([]any)) != 1 {
			t.Fatalf("client segments after the pause: %v", answer)
		}
		annaSeat.mustPost(http.StatusConflict, "voice", nil)

		// Anyone can turn it off; the huddle ends when the people leave, never kept by the agent.
		annaSeat.mustPost(http.StatusNoContent, "voice/stop", nil)
		if n := w.count("SELECT COUNT(*) FROM huddle_voices"); n != 0 {
			t.Fatalf("voice rows after stop: %d", n)
		}
		ownerSeat.mustPost(http.StatusNoContent, "leave", nil)
		annaSeat.mustPost(http.StatusNoContent, "leave", nil)
		if n := w.count("SELECT COUNT(*) FROM huddles"); n != 0 {
			t.Fatalf("huddles left: %d", n)
		}
		for name, text := range map[string]string{"answers": w.output.String()} {
			if strings.Contains(text, aiToken) || strings.Contains(text, "cfadapter") {
				t.Fatalf("%s carry a secret or an adapter session", name)
			}
		}
	})
}
