package huddles_test

// The huddle routes against a fake Cloudflare Realtime API, on SQLite and (with ORBIT_TEST_POSTGRES_URL) Postgres:
// who may join, that every id is checked against the caller's own huddle, the lifecycle, the cleanup, the egress
// estimate, and that no answer, live event or log line carries a Cloudflare secret, session id or track name.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/huddles"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

const (
	appID     = "0a1b2c3d4e5f60718293a4b5c6d7e8f9"
	appSecret = "app-secret-4f9d2c7e1b-never-in-an-answer"
	turnKeyID = "2b9c5ee75e3a45f034f2a9d688661035"
	turnToken = "turn-token-77aa1c0e9d-never-in-an-answer"
)

var testAppKey = [32]byte{9, 8, 7}

// fakeCloudflare is the SFU's Connection API of one app and the TURN credentials API of one key.
type fakeCloudflare struct {
	mu       sync.Mutex
	next     int
	sessions map[string]*fakeSession
	// adapters: the WebSocket adapters (voice_test.go), by id.
	adapters map[string]*fakeAdapter
	calls    []string
	// down: every call answers 503.
	down   bool
	server *httptest.Server
}

type fakeSession struct {
	// tracks by mid.
	tracks map[string]*fakeTrack
}

type fakeTrack struct {
	location  string
	name      string
	publisher string
	closed    bool
}

func newFakeCloudflare(t *testing.T) *fakeCloudflare {
	fake := &fakeCloudflare{sessions: map[string]*fakeSession{}, adapters: map[string]*fakeAdapter{}}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeCloudflare) client() *huddles.Client {
	return &huddles.Client{Base: f.server.URL, HTTP: &http.Client{Timeout: 5 * time.Second}}
}

func (f *fakeCloudflare) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if strings.HasPrefix(call, prefix) {
			n++
		}
	}
	return n
}

// open is how many tracks of the session with this id are not closed.
func (f *fakeCloudflare) open(sessionID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	if s := f.sessions[sessionID]; s != nil {
		for _, t := range s.tracks {
			if !t.closed {
				n++
			}
		}
	}
	return n
}

func (f *fakeCloudflare) sessionIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := []string{}
	for sessionID := range f.sessions {
		ids = append(ids, sessionID)
	}
	return ids
}

func (f *fakeCloudflare) trackNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := []string{}
	for _, s := range f.sessions {
		for _, t := range s.tracks {
			names = append(names, t.name)
		}
	}
	return names
}

func (f *fakeCloudflare) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	answer := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	fail := func(status int, code, description string) {
		answer(status, map[string]any{"errorCode": code, "errorDescription": description})
	}
	if f.down {
		fail(http.StatusServiceUnavailable, "temporarily_unavailable_error", "try later")
		return
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, "/turn/keys/"); ok {
		if rest != turnKeyID+"/credentials/generate-ice-servers" || r.Header.Get("Authorization") != "Bearer "+turnToken {
			fail(http.StatusUnauthorized, "unauthorized", "wrong TURN key")
			return
		}
		f.next++
		answer(http.StatusCreated, map[string]any{"iceServers": []any{
			map[string]any{"urls": []string{"stun:stun.cloudflare.com:3478", "stun:stun.cloudflare.com:53"}},
			map[string]any{"urls": []string{"turn:turn.cloudflare.com:3478?transport=udp", "turn:turn.cloudflare.com:53?transport=udp",
				"turns:turn.cloudflare.com:443?transport=tcp"}, "username": fmt.Sprintf("turn-user-%d", f.next),
				"credential": fmt.Sprintf("turn-credential-%d", f.next)},
		}})
		return
	}
	if adapter, ok := strings.CutPrefix(r.URL.Path, "/apps/"+appID+"/adapters/websocket/"); ok &&
		r.Header.Get("Authorization") == "Bearer "+appSecret {
		f.adapter(adapter, r, answer)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/apps/"+appID+"/sessions/")
	if !ok || r.Header.Get("Authorization") != "Bearer "+appSecret {
		fail(http.StatusUnauthorized, "unauthorized", "wrong app id or secret")
		return
	}
	if rest == "new" {
		f.next++
		sessionID := fmt.Sprintf("cfsession%023d", f.next)
		f.sessions[sessionID] = &fakeSession{tracks: map[string]*fakeTrack{}}
		answer(http.StatusCreated, map[string]any{"sessionId": sessionID})
		return
	}
	sessionID, operation, _ := strings.Cut(rest, "/")
	current := f.sessions[sessionID]
	if current == nil {
		fail(http.StatusGone, "session_error", "no live connection")
		return
	}
	var body struct {
		SessionDescription *huddles.SessionDescription `json:"sessionDescription"`
		Force              bool                        `json:"force"`
		AutoDiscover       bool                        `json:"autoDiscover"`
		Tracks             []struct {
			Location  string `json:"location"`
			Mid       string `json:"mid"`
			SessionID string `json:"sessionId"`
			TrackName string `json:"trackName"`
		} `json:"tracks"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch r.Method + " " + operation {
	case "GET ":
		tracks := []any{}
		for mid, t := range current.tracks {
			status := "active"
			if t.closed {
				status = "inactive"
			}
			tracks = append(tracks, map[string]any{"location": t.location, "mid": mid, "trackName": t.name, "status": status})
		}
		answer(http.StatusOK, map[string]any{"tracks": tracks, "dataChannels": []any{}})
	case "POST tracks/new":
		results := []any{}
		pulled := false
		// autoDiscover publishes each new media section of the offer under a random name (here: a video section).
		if body.AutoDiscover && body.SessionDescription != nil && strings.Contains(body.SessionDescription.SDP, "m=video") {
			f.next++
			mid := fmt.Sprintf("d%d", f.next)
			current.tracks[mid] = &fakeTrack{location: "local", name: fmt.Sprintf("random%d", f.next)}
			results = append(results, map[string]any{"trackName": current.tracks[mid].name, "mid": mid})
		}
		for _, t := range body.Tracks {
			if t.Location == "local" {
				current.tracks[t.Mid] = &fakeTrack{location: "local", name: t.TrackName}
				results = append(results, map[string]any{"trackName": t.TrackName, "mid": t.Mid})
				continue
			}
			published := false
			if publisher := f.sessions[t.SessionID]; publisher != nil {
				for _, track := range publisher.tracks {
					published = published || track.location == "local" && track.name == t.TrackName && !track.closed
				}
			}
			if !published {
				results = append(results, map[string]any{"sessionId": t.SessionID, "trackName": t.TrackName,
					"errorCode": "not_found_track_error", "errorDescription": "Track not found"})
				continue
			}
			f.next++
			mid := fmt.Sprintf("r%d", f.next)
			current.tracks[mid] = &fakeTrack{location: "remote", name: t.TrackName, publisher: t.SessionID}
			results = append(results, map[string]any{"sessionId": t.SessionID, "trackName": t.TrackName, "mid": mid})
			pulled = true
		}
		switch {
		case body.SessionDescription != nil:
			answer(http.StatusOK, map[string]any{"requiresImmediateRenegotiation": false, "tracks": results,
				"sessionDescription": map[string]any{"type": "answer", "sdp": "v=0 answer of the SFU"}})
		case pulled:
			answer(http.StatusOK, map[string]any{"requiresImmediateRenegotiation": true, "tracks": results,
				"sessionDescription": map[string]any{"type": "offer", "sdp": "v=0 offer of the SFU"}})
		default:
			answer(http.StatusOK, map[string]any{"requiresImmediateRenegotiation": false, "tracks": results})
		}
	case "PUT renegotiate":
		answer(http.StatusOK, map[string]any{})
	case "PUT tracks/close":
		results := []any{}
		for _, t := range body.Tracks {
			if track := current.tracks[t.Mid]; track != nil {
				track.closed = true
			}
			results = append(results, map[string]any{"mid": t.Mid})
		}
		answer(http.StatusOK, map[string]any{"requiresImmediateRenegotiation": false, "tracks": results})
	default:
		fail(http.StatusNotFound, "not_found", "no such operation")
	}
}

// world is one workspace served by the chat and huddle routes.
type world struct {
	t         *testing.T
	database  *db.Database
	server    *httptest.Server
	store     *huddles.Store
	fake      *fakeCloudflare
	workspace id.ID
	started   []huddles.Started
	rung      []huddles.Rung
	stops     []huddles.RingStop
	// output is every answer body the server gave, to search for secrets.
	output bytes.Buffer
}

type user struct {
	w     *world
	id    id.ID
	token string
}

func newWorld(t *testing.T, database *db.Database) (*world, user) {
	t.Helper()
	w := &world{t: t, database: database, fake: newFakeCloudflare(t)}
	router := httpx.NewRouter()
	auth := session.NewAuthenticator(database, session.SecureCookies())
	uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
		files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
	chatStore := chat.NewStore(database).WithUploads(uploads)
	chat.Register(router, auth, chatStore, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
	w.store = huddles.NewStore(database, chatStore, w.fake.client(), &testAppKey)
	w.store.OnStarted = func(started huddles.Started) { w.started = append(w.started, started) }
	w.store.OnRing = func(rung huddles.Rung) { w.rung = append(w.rung, rung) }
	w.store.OnRingStopped = func(stop huddles.RingStop) { w.stops = append(w.stops, stop) }
	huddles.Register(router, auth, w.store)
	w.server = httptest.NewServer(router)
	t.Cleanup(w.server.Close)
	ownerID := testdb.User(t, database, "owner@example.com")
	if _, err := database.Pool().ExecContext(context.Background(),
		"UPDATE users SET installation_admin = 1 WHERE id = $1", ownerID); err != nil {
		t.Fatal(err)
	}
	w.workspace = testdb.Workspace(t, database, ownerID, "Acme")
	return w, user{w, ownerID, testdb.Session(t, database, ownerID)}
}

// setUp saves the fake app and TURN key as the owner.
func (w *world) setUp(owner user) {
	w.t.Helper()
	owner.rawMust(http.StatusOK, "PUT", "/api/v1/admin/settings/huddles", map[string]any{"app_id": appID,
		"app_secret": appSecret, "turn_key_id": turnKeyID, "turn_key_token": turnToken})
}

func (w *world) join(name, role string) user {
	w.t.Helper()
	userID := testdb.User(w.t, w.database, name+"@example.com")
	testdb.Member(w.t, w.database, w.workspace, userID, role)
	return user{w, userID, testdb.Session(w.t, w.database, userID)}
}

func (u user) raw(method, path string, body any) (int, map[string]any, string) {
	u.w.t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			u.w.t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, u.w.server.URL+path, reader)
	if err != nil {
		u.w.t.Fatal(err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Authorization", "Bearer "+u.token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		u.w.t.Fatal(err)
	}
	defer response.Body.Close()
	text, _ := io.ReadAll(response.Body)
	u.w.output.Write(text)
	u.w.output.WriteByte('\n')
	var decoded map[string]any
	_ = json.Unmarshal(text, &decoded)
	return response.StatusCode, decoded, string(text)
}

func (u user) rawMust(want int, method, path string, body any) map[string]any {
	u.w.t.Helper()
	status, decoded, text := u.raw(method, path, body)
	if status != want {
		u.w.t.Fatalf("%s %s: status %d, want %d: %s", method, path, status, want, text)
	}
	return decoded
}

// call is a request under /api/v1/workspaces/{workspace}/chat.
func (u user) call(method, rest string, body any) (int, map[string]any) {
	u.w.t.Helper()
	status, decoded, _ := u.raw(method, "/api/v1/workspaces/"+u.w.workspace.String()+"/chat"+rest, body)
	return status, decoded
}

func (u user) must(want int, method, rest string, body any) map[string]any {
	u.w.t.Helper()
	return u.rawMust(want, method, "/api/v1/workspaces/"+u.w.workspace.String()+"/chat"+rest, body)
}

// channel creates a channel with these other members and returns its id.
func (u user) channel(name, kind string, members ...user) string {
	u.w.t.Helper()
	ids := []string{}
	for _, m := range members {
		ids = append(ids, m.id.String())
	}
	created := u.must(http.StatusOK, "POST", "/conversations", map[string]any{"name": name, "kind": kind, "member_ids": ids})
	return created["result"].(map[string]any)["id"].(string)
}

// seat is a person in a huddle.
type seat struct {
	user
	huddle      string
	participant string
}

// enter joins (or starts) the conversation's huddle.
func (u user) enter(conversation string) seat {
	u.w.t.Helper()
	joined := u.must(http.StatusOK, "POST", "/conversations/"+conversation+"/huddle", nil)
	return seat{u, joined["huddle"].(map[string]any)["id"].(string), joined["participant_id"].(string)}
}

func (s seat) post(operation string, body map[string]any) (int, map[string]any) {
	s.w.t.Helper()
	if body == nil {
		body = map[string]any{}
	}
	body["participant_id"] = s.participant
	return s.call("POST", "/huddles/"+s.huddle+"/"+operation, body)
}

func (s seat) mustPost(want int, operation string, body map[string]any) map[string]any {
	s.w.t.Helper()
	status, decoded := s.post(operation, body)
	if status != want {
		s.w.t.Fatalf("%s: status %d, want %d: %v", operation, status, want, decoded)
	}
	return decoded
}

// publish publishes one track of kind with a mid of its own.
func (s seat) publish(kind string) {
	s.w.t.Helper()
	answer := s.mustPost(http.StatusOK, "publish", map[string]any{"offer": "v=0 offer of " + s.participant,
		"tracks": []any{map[string]any{"mid": "m-" + kind, "kind": kind}}})
	if answer["answer"] != "v=0 answer of the SFU" {
		s.w.t.Fatalf("publish answer: %v", answer)
	}
	track := answer["tracks"].([]any)[0].(map[string]any)
	if track["kind"] != kind || track["mid"] != "m-"+kind || track["error"] != nil {
		s.w.t.Fatalf("published track: %v", track)
	}
}

// huddles is the caller's list of live huddles.
func (u user) huddles() []map[string]any {
	u.w.t.Helper()
	listed := u.must(http.StatusOK, "GET", "/huddles", nil)
	items := []map[string]any{}
	for _, item := range listed["items"].([]any) {
		items = append(items, item.(map[string]any))
	}
	return items
}

func participantsOf(huddle map[string]any) []map[string]any {
	list := []map[string]any{}
	for _, p := range huddle["participants"].([]any) {
		list = append(list, p.(map[string]any))
	}
	return list
}

// kindsOf is the kinds a participant publishes, as "audio video".
func kindsOf(participant map[string]any) string {
	kinds := []string{}
	for _, track := range participant["tracks"].([]any) {
		kinds = append(kinds, track.(map[string]any)["kind"].(string))
	}
	return strings.Join(kinds, " ")
}

// sessionOf is the Cloudflare session of a participant, from the database.
func (w *world) sessionOf(participant string) string {
	w.t.Helper()
	var sessionID string
	if err := w.database.Pool().QueryRowContext(context.Background(),
		"SELECT session_id FROM huddle_participants WHERE id = $1", participant).Scan(&sessionID); err != nil {
		w.t.Fatal(err)
	}
	return sessionID
}

// eventually waits for a condition that work after an answer makes true (the tracks of a removed session close).
func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	for range 200 {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

// huddleEvents is the huddle events kept for the live socket, as their frames, with who gets each.
func (w *world) huddleEvents() []live.Stored {
	w.t.Helper()
	stored, err := live.After(context.Background(), w.database.Pool(), w.workspace, 0)
	if err != nil {
		w.t.Fatal(err)
	}
	var events []live.Stored
	for _, event := range stored {
		if strings.Contains(event.Frame, `"topic":"huddle"`) {
			events = append(events, event)
		}
	}
	return events
}

func eachBackend(t *testing.T, test func(t *testing.T, database *db.Database)) {
	testdb.EachBackendNamed(t, "go_huddles_", test)
}

func TestHuddlesAreOffUntilAnAdminSavesTheCloudflareApp(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		member := w.join("member", "member")
		general := owner.channel("calls", "public", member)

		if listed := owner.must(http.StatusOK, "GET", "/huddles", nil); listed["enabled"] != false {
			t.Fatalf("enabled before setup: %v", listed)
		}
		if status, problem := owner.call("POST", "/conversations/"+general+"/huddle", nil); status != http.StatusConflict || problem["code"] != "huddles_off" {
			t.Fatalf("join without setup: %d %v", status, problem)
		}

		const admin = "/api/v1/admin/settings/huddles"
		// Only an installation admin reads or changes the settings.
		for _, method := range []string{"GET", "PUT", "DELETE"} {
			if status, problem, _ := member.raw(method, admin, map[string]any{"app_id": appID, "app_secret": appSecret}); status != http.StatusForbidden || problem["code"] != "installation_admin_required" {
				t.Fatalf("%s as a member: %d %v", method, status, problem)
			}
		}
		// A secret that Cloudflare refuses is not saved.
		status, problem, _ := owner.raw("PUT", admin, map[string]any{"app_id": appID, "app_secret": "wrong"})
		if status != http.StatusBadGateway || problem["code"] != "huddle_unavailable" {
			t.Fatalf("wrong secret: %d %v", status, problem)
		}
		if view := owner.rawMust(http.StatusOK, "GET", admin, nil); view["configured"] != false {
			t.Fatalf("saved a refused secret: %v", view)
		}
		// A TURN key needs its token.
		if status, _, _ := owner.raw("PUT", admin, map[string]any{"app_id": appID, "app_secret": appSecret, "turn_key_id": turnKeyID}); status != http.StatusUnprocessableEntity {
			t.Fatalf("TURN key without a token: %d", status)
		}

		w.setUp(owner)
		view := owner.rawMust(http.StatusOK, "GET", admin, nil)
		if view["configured"] != true || view["app_id"] != appID || view["turn_key_id"] != turnKeyID ||
			view["egress_cap_gb"] != float64(huddles.DefaultCapGB) || view["free_tier_gb"] != float64(1000) {
			t.Fatalf("settings: %v", view)
		}
		// The secrets are sealed in the database.
		var secret, token []byte
		if err := database.Pool().QueryRowContext(context.Background(),
			"SELECT app_secret_sealed, turn_token_sealed FROM huddle_settings WHERE id = 1").Scan(&secret, &token); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(secret, []byte(appSecret)) || bytes.Contains(token, []byte(turnToken)) {
			t.Fatal("a Cloudflare secret is in the database in clear")
		}
		// A save without the secrets keeps them: only the cap changes.
		owner.rawMust(http.StatusOK, "PUT", admin, map[string]any{"app_id": appID, "turn_key_id": turnKeyID, "egress_cap_gb": 500})
		if view := owner.rawMust(http.StatusOK, "GET", admin, nil); view["egress_cap_gb"] != float64(500) || view["configured"] != true {
			t.Fatalf("settings after a save without secrets: %v", view)
		}
		if listed := member.must(http.StatusOK, "GET", "/huddles", nil); listed["enabled"] != true {
			t.Fatalf("enabled after setup: %v", listed)
		}
		// A save without a TURN key removes the saved one: the clients then get STUN only.
		owner.rawMust(http.StatusOK, "PUT", admin, map[string]any{"app_id": appID})
		if view := owner.rawMust(http.StatusOK, "GET", admin, nil); view["turn_key_id"] != nil || view["configured"] != true {
			t.Fatalf("settings after the TURN key was removed: %v", view)
		}
		joined := owner.must(http.StatusOK, "POST", "/conversations/"+general+"/huddle", nil)
		if ice, _ := json.Marshal(joined["ice_servers"]); string(ice) != `[{"urls":["stun:stun.cloudflare.com:3478"]}]` {
			t.Fatalf("ice servers without a TURN key: %s", ice)
		}
		owner.must(http.StatusNoContent, "POST", "/huddles/"+joined["huddle"].(map[string]any)["id"].(string)+"/leave",
			map[string]any{"participant_id": joined["participant_id"]})

		// Removing the app ends the live huddles.
		inCall := owner.enter(general)
		owner.rawMust(http.StatusNoContent, "DELETE", admin, nil)
		if list := member.huddles(); len(list) != 0 {
			t.Fatalf("huddles after the app was removed: %v", list)
		}
		if status, _ := inCall.post("heartbeat", nil); status != http.StatusNotFound {
			t.Fatalf("heartbeat after the app was removed: %d", status)
		}
		if strings.Contains(w.output.String(), appSecret) || strings.Contains(w.output.String(), turnToken) {
			t.Fatal("an answer carries a Cloudflare secret")
		}
	})
}

func TestAHuddleStartsRunsAndEndsWithItsLastParticipant(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
		t.Cleanup(func() { slog.SetDefault(previous) })

		w, owner := newWorld(t, database)
		anna, ben := w.join("anna", "member"), w.join("ben", "member")
		w.setUp(owner)
		room := owner.channel("room", "private", anna, ben)

		// The first join starts the huddle; the answer has short-lived TURN credentials, without port 53.
		joined := owner.must(http.StatusOK, "POST", "/conversations/"+room+"/huddle", nil)
		huddle := joined["huddle"].(map[string]any)
		if huddle["conversation_id"] != room || huddle["started_by"] != owner.id.String() || len(participantsOf(huddle)) != 1 {
			t.Fatalf("started huddle: %v", huddle)
		}
		ice, _ := json.Marshal(joined["ice_servers"])
		if !strings.Contains(string(ice), "turn-credential-") || strings.Contains(string(ice), ":53") {
			t.Fatalf("ice servers: %s", ice)
		}
		if len(w.started) != 1 || w.started[0].ConversationID.String() != room || w.started[0].StarterID != owner.id {
			t.Fatalf("started hook: %v", w.started)
		}
		first := seat{owner, huddle["id"].(string), joined["participant_id"].(string)}
		first.publish("audio")

		// A second member joins the same huddle, pulls the first one's audio and answers the SFU's offer.
		second := anna.enter(room)
		if second.huddle != first.huddle || len(w.started) != 1 {
			t.Fatalf("the second join made another huddle: %s, hook %v", second.huddle, w.started)
		}
		second.publish("audio")
		subscribed := second.mustPost(http.StatusOK, "subscribe", map[string]any{"tracks": []any{
			map[string]any{"participant_id": first.participant, "kind": "audio"},
			map[string]any{"participant_id": first.participant, "kind": "video"},
		}})
		tracks := subscribed["tracks"].([]any)
		audio, video := tracks[0].(map[string]any), tracks[1].(map[string]any)
		published := participantsOf(anna.huddles()[0])[0]["tracks"].([]any)[0].(map[string]any)
		if subscribed["offer"] != "v=0 offer of the SFU" || audio["mid"] == nil || audio["error"] != nil ||
			audio["participant_id"] != first.participant || audio["track_id"] != published["id"] ||
			video["mid"] != nil || video["error"] == nil || video["track_id"] != nil {
			t.Fatalf("subscribed: %v", subscribed)
		}
		second.mustPost(http.StatusNoContent, "renegotiate", map[string]any{"answer": "v=0 answer of the client"})

		// The second member's network changes: an ICE restart of the same session, its tracks stay.
		restarted := second.mustPost(http.StatusOK, "restart", map[string]any{"offer": "v=0 restart offer"})
		if restarted["answer"] != "v=0 answer of the SFU" || w.fake.open(w.sessionOf(second.participant)) != 2 {
			t.Fatalf("restart: %v, open tracks %d", restarted, w.fake.open(w.sessionOf(second.participant)))
		}
		// An offer that also adds media is refused, and what Cloudflare published from it is closed again.
		if status, problem := second.post("restart", map[string]any{"offer": "v=0 restart offer\nm=video 9"}); status != http.StatusUnprocessableEntity {
			t.Fatalf("restart with new media: %d %v", status, problem)
		}
		if w.fake.open(w.sessionOf(second.participant)) != 2 {
			t.Fatalf("the media of a refused restart stayed open: %d", w.fake.open(w.sessionOf(second.participant)))
		}

		// Camera on, mute, camera off: the others see each change.
		first.publish("video")
		first.mustPost(http.StatusNoContent, "state", map[string]any{"muted": true})
		beat := second.mustPost(http.StatusOK, "heartbeat", nil)
		seen := participantsOf(beat["huddle"].(map[string]any))
		if len(seen) != 2 || seen[0]["id"] != first.participant || seen[0]["muted"] != true ||
			kindsOf(seen[0]) != "audio video" || kindsOf(seen[1]) != "audio" {
			t.Fatalf("huddle at the heartbeat: %v", seen)
		}
		cameraBefore := participantsOf(anna.huddles()[0])[0]["tracks"].([]any)[1].(map[string]any)["id"]
		first.mustPost(http.StatusNoContent, "unpublish", map[string]any{"kinds": []string{"video"}})
		first.publish("video")
		if again := participantsOf(anna.huddles()[0])[0]["tracks"].([]any)[1].(map[string]any)["id"]; again == cameraBefore {
			t.Fatal("a camera that is published again kept its track id")
		}
		first.mustPost(http.StatusNoContent, "unpublish", map[string]any{"kinds": []string{"video"}})
		if w.fake.open(w.sessionOf(first.participant)) != 1 {
			t.Fatal("the camera track is still open at Cloudflare")
		}
		// A pulled track closes by its mid; the caller's own published mid is not closed through this route.
		second.mustPost(http.StatusNoContent, "unsubscribe", map[string]any{"mids": []any{audio["mid"], "m-audio"}})
		if w.fake.open(w.sessionOf(second.participant)) != 1 {
			t.Fatal("unsubscribe closed the caller's own track, or left the pulled one open")
		}

		// Everybody who reads the conversation sees the huddle; a person who cannot read it sees nothing.
		outsider := w.join("outsider", "member")
		if list := ben.huddles(); len(list) != 1 || list[0]["id"] != first.huddle {
			t.Fatalf("a member's list: %v", list)
		}
		if list := outsider.huddles(); len(list) != 0 {
			t.Fatalf("an outsider's list: %v", list)
		}

		// A leave closes the tracks at Cloudflare too, so a client that keeps its connection hears nothing more.
		secondSession := w.sessionOf(second.participant)
		second.mustPost(http.StatusNoContent, "leave", nil)
		eventually(t, "the tracks of the one who left close", func() bool { return w.fake.open(secondSession) == 0 })
		if list := ben.huddles(); len(list) != 1 || len(participantsOf(list[0])) != 1 {
			t.Fatalf("after one left: %v", list)
		}
		// The last one leaves: the huddle ends.
		first.mustPost(http.StatusNoContent, "leave", nil)
		if list := ben.huddles(); len(list) != 0 {
			t.Fatalf("after the last one left: %v", list)
		}
		if status, _ := first.post("heartbeat", nil); status != http.StatusNotFound {
			t.Fatalf("heartbeat of an ended huddle: %d", status)
		}
		var rows int
		if err := database.Pool().QueryRowContext(context.Background(), "SELECT (SELECT COUNT(*) FROM huddles) + "+
			"(SELECT COUNT(*) FROM huddle_participants) + (SELECT COUNT(*) FROM huddle_tracks)").Scan(&rows); err != nil || rows != 0 {
			t.Fatalf("rows after the end: %d %v", rows, err)
		}

		// The live socket got every change, for the conversation's members only, and the end.
		events := w.huddleEvents()
		if len(events) < 8 || !strings.Contains(events[len(events)-1].Frame, `"type":"huddle.ended"`) ||
			!strings.Contains(events[0].Frame, `"type":"huddle.updated"`) {
			t.Fatalf("huddle events: %v", events)
		}
		for _, event := range events {
			if event.Recipients.Includes(outsider.id, false) || !event.Recipients.Includes(ben.id, false) {
				t.Fatalf("event recipients: %+v", event.Recipients)
			}
		}
		// The audit log has the start, the joins, the leaves and the end.
		for action, want := range map[string]int{"huddle.started": 1, "huddle.joined": 2, "huddle.left": 2, "huddle.ended": 1} {
			var n int
			if err := database.Pool().QueryRowContext(context.Background(),
				"SELECT COUNT(*) FROM audit_events WHERE action = $1 AND workspace_id = $2", action, w.workspace).Scan(&n); err != nil || n != want {
				t.Fatalf("audit %s: %d, want %d (%v)", action, n, want, err)
			}
		}

		// No answer, live event, audit row or log line has a Cloudflare secret, session id or track name.
		var audit strings.Builder
		rowsOf, err := database.Pool().QueryContext(context.Background(), "SELECT metadata_json FROM audit_events")
		if err != nil {
			t.Fatal(err)
		}
		for rowsOf.Next() {
			var metadata string
			_ = rowsOf.Scan(&metadata)
			audit.WriteString(metadata)
		}
		rowsOf.Close()
		var frames strings.Builder
		for _, event := range events {
			frames.WriteString(event.Frame)
		}
		private := append([]string{appSecret, turnToken}, w.fake.sessionIDs()...)
		private = append(private, w.fake.trackNames()...)
		if len(private) < 6 {
			t.Fatalf("the fake saw too little: %v", private)
		}
		for name, text := range map[string]string{"answers": w.output.String(), "live events": frames.String(),
			"audit": audit.String(), "logs": logs.String()} {
			for _, secret := range private {
				if strings.Contains(text, secret) {
					t.Fatalf("%s carry %q", name, secret)
				}
			}
		}
	})
}

func TestOnlyMembersJoinAndEveryIdIsTheCallersOwn(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		anna, ben, guest := w.join("anna", "member"), w.join("ben", "member"), w.join("guest", "guest")
		w.setUp(owner)
		private := owner.channel("private", "private", anna)
		public := owner.channel("public", "public")
		other := owner.channel("other", "private", ben)

		missing := func(what string, status int, problem map[string]any) {
			t.Helper()
			if status != http.StatusNotFound || problem["code"] != "huddle_not_found" {
				t.Fatalf("%s: %d %v", what, status, problem)
			}
		}
		// A private channel the caller is not in, and an id that names nothing, give the same answer.
		status, problem := ben.call("POST", "/conversations/"+private+"/huddle", nil)
		missing("join of a private channel", status, problem)
		statusRandom, problemRandom := ben.call("POST", "/conversations/"+id.New().String()+"/huddle", nil)
		missing("join of an unknown conversation", statusRandom, problemRandom)
		if problem["detail"] != problemRandom["detail"] || problem["title"] != problemRandom["title"] {
			t.Fatalf("a private channel answers differently from an unknown one: %v / %v", problem, problemRandom)
		}
		// A guest sees no public channel; a member who can read a channel without being in it must join it first.
		status, problem = guest.call("POST", "/conversations/"+public+"/huddle", nil)
		missing("guest in a public channel", status, problem)
		late := w.join("late", "member")
		if status, problem := late.call("POST", "/conversations/"+public+"/huddle", nil); status != http.StatusForbidden || problem["code"] != "huddle_forbidden" {
			t.Fatalf("join without being in the channel: %d %v", status, problem)
		}
		// Someone outside the workspace gets nothing at all.
		stranger := user{w, testdb.User(t, database, "stranger@example.com"), ""}
		stranger.token = testdb.Session(t, database, stranger.id)
		status, problem = stranger.call("POST", "/conversations/"+private+"/huddle", nil)
		missing("stranger joins", status, problem)
		status, problem = stranger.call("GET", "/huddles", nil)
		missing("stranger lists", status, problem)
		// An archived channel starts no huddle.
		archived := owner.channel("old", "private", anna)
		owner.must(http.StatusOK, "POST", "/conversations/"+archived+"/archive", nil)
		if status, _ := owner.call("POST", "/conversations/"+archived+"/huddle", nil); status != http.StatusForbidden {
			t.Fatalf("huddle in an archived channel: %d", status)
		}
		if w.fake.count("POST /apps/"+appID+"/sessions/new") != 1 { // the check of the saved app only
			t.Fatal("a refused join made a Cloudflare session")
		}

		ownerSeat, annaSeat := owner.enter(private), anna.enter(private)
		ownerSeat.publish("audio")
		benSeat := ben.enter(other)
		benSeat.publish("audio")

		// Another person's participant id, in every operation: not found, and Cloudflare is not called.
		before := w.fake.count("")
		thief := seat{ben, ownerSeat.huddle, ownerSeat.participant}
		for operation, body := range map[string]map[string]any{
			"publish":     {"offer": "v=0", "tracks": []any{map[string]any{"mid": "0", "kind": "audio"}}},
			"unpublish":   {"kinds": []string{"audio"}},
			"subscribe":   {"tracks": []any{map[string]any{"participant_id": annaSeat.participant, "kind": "audio"}}},
			"renegotiate": {"answer": "v=0"},
			"restart":     {"offer": "v=0"},
			"unsubscribe": {"mids": []string{"m-audio"}},
			"state":       {"muted": true},
			"heartbeat":   {},
			"leave":       {},
		} {
			status, problem := thief.post(operation, body)
			missing(operation+" with another person's participant", status, problem)
			// A member of the same huddle cannot act as another participant either.
			status, problem = seat{anna, ownerSeat.huddle, ownerSeat.participant}.post(operation, body)
			missing(operation+" as another participant of the same huddle", status, problem)
			// The caller's own participant with another huddle's id.
			status, problem = seat{ben, ownerSeat.huddle, benSeat.participant}.post(operation, body)
			missing(operation+" with another huddle's id", status, problem)
			status, problem = seat{ben, benSeat.huddle, "not-an-id"}.post(operation, body)
			missing(operation+" with a participant id that is no id", status, problem)
		}
		if w.fake.count("") != before {
			t.Fatalf("refused calls reached Cloudflare: %v", w.fake.calls[before:])
		}
		if len(participantsOf(owner.huddles()[0])) != 2 {
			t.Fatal("a refused leave removed somebody")
		}

		// A track of another huddle cannot be pulled, and Cloudflare is not asked for it.
		before = w.fake.count("")
		subscribed := benSeat.mustPost(http.StatusOK, "subscribe", map[string]any{"tracks": []any{
			map[string]any{"participant_id": ownerSeat.participant, "kind": "audio"}}})
		track := subscribed["tracks"].([]any)[0].(map[string]any)
		if subscribed["offer"] != nil || track["mid"] != nil || track["error"] == nil || w.fake.count("") != before {
			t.Fatalf("pull of another huddle's track: %v, calls %v", subscribed, w.fake.calls[before:])
		}
		// The caller's own track is not pulled either.
		subscribed = ownerSeat.mustPost(http.StatusOK, "subscribe", map[string]any{"tracks": []any{
			map[string]any{"participant_id": ownerSeat.participant, "kind": "audio"}}})
		if subscribed["offer"] != nil {
			t.Fatalf("pull of the caller's own track: %v", subscribed)
		}

		// Another workspace's huddle id, with the caller's own participant there.
		elsewhere := testdb.Workspace(t, database, owner.id, "Elsewhere")
		status, _, _ = owner.raw("POST", "/api/v1/workspaces/"+elsewhere.String()+"/chat/huddles/"+ownerSeat.huddle+"/heartbeat",
			map[string]any{"participant_id": ownerSeat.participant})
		if status != http.StatusNotFound {
			t.Fatalf("a huddle through another workspace: %d", status)
		}

		// Bad requests.
		for operation, body := range map[string]map[string]any{
			"publish":     {"offer": "", "tracks": []any{map[string]any{"mid": "0", "kind": "audio"}}},
			"unpublish":   {"kinds": []string{"audio", "smell"}},
			"subscribe":   {"tracks": []any{}},
			"renegotiate": {"answer": strings.Repeat("a", 64*1024+1)},
			"restart":     {"offer": ""},
			"unsubscribe": {"mids": []string{""}},
		} {
			if status, problem := ownerSeat.post(operation, body); status != http.StatusUnprocessableEntity {
				t.Fatalf("bad %s: %d %v", operation, status, problem)
			}
		}
		if status, _ := ownerSeat.post("publish", map[string]any{"offer": "v=0", "tracks": []any{
			map[string]any{"mid": "1", "kind": "video"}, map[string]any{"mid": "2", "kind": "video"}}}); status != http.StatusUnprocessableEntity {
			t.Fatalf("two tracks of one kind: %d", status)
		}

		// A member who is removed from the channel loses the huddle at the next call, and Cloudflare closes the tracks.
		annaSeat.publish("audio")
		annaSession := w.sessionOf(annaSeat.participant)
		owner.must(http.StatusOK, "DELETE", "/conversations/"+private+"/members/"+anna.id.String(), nil)
		status, problem = annaSeat.post("subscribe", map[string]any{"tracks": []any{
			map[string]any{"participant_id": ownerSeat.participant, "kind": "audio"}}})
		missing("subscribe after the removal from the channel", status, problem)
		if list := owner.huddles(); len(participantsOf(list[0])) != 1 {
			t.Fatalf("the removed member is still in the huddle: %v", list)
		}
		eventually(t, "the removed member's tracks close", func() bool { return w.fake.open(annaSession) == 0 })
	})
}

func TestOnePlaceForEachPersonAndALimitForEachHuddle(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		anna := w.join("anna", "member")
		w.setUp(owner)
		room := owner.channel("room", "private", anna)
		side := owner.channel("side", "private", anna)

		// A join from a second device replaces the first: one participant, the old id is gone, no second start.
		first := owner.enter(room)
		first.publish("audio")
		firstSession := w.sessionOf(first.participant)
		again := owner.enter(room)
		if again.huddle != first.huddle || again.participant == first.participant || len(w.started) != 1 {
			t.Fatalf("second join: %+v, first %+v, started %d", again, first, len(w.started))
		}
		if list := owner.huddles(); len(list) != 1 || len(participantsOf(list[0])) != 1 {
			t.Fatalf("after the second join: %v", list)
		}
		if status, _ := first.post("heartbeat", nil); status != http.StatusNotFound {
			t.Fatalf("the replaced participant still answers: %d", status)
		}
		eventually(t, "the replaced connection's tracks close", func() bool { return w.fake.open(firstSession) == 0 })

		// A join of another conversation leaves this one: its huddle ends when it is empty.
		annaSeat := anna.enter(side)
		moved := owner.enter(side)
		if moved.huddle != annaSeat.huddle {
			t.Fatalf("moved to %s, want %s", moved.huddle, annaSeat.huddle)
		}
		list := anna.huddles()
		if len(list) != 1 || list[0]["id"] != annaSeat.huddle || len(participantsOf(list[0])) != 2 {
			t.Fatalf("huddles after the move: %v", list)
		}

		// The 16th person does not fit.
		crowd := owner.channel("crowd", "private")
		for i := range huddles.MaxParticipants {
			person := w.join(fmt.Sprintf("p%d", i), "member")
			owner.must(http.StatusOK, "POST", "/conversations/"+crowd+"/members", map[string]any{"user_ids": []string{person.id.String()}})
			person.enter(crowd)
		}
		if status, problem := owner.call("POST", "/conversations/"+crowd+"/huddle", nil); status != http.StatusConflict || problem["code"] != "huddle_full" {
			t.Fatalf("the 16th join: %d %v", status, problem)
		}
	})
}

func TestTheSweeperRemovesSilentParticipantsAndCountsTheEgressEstimate(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		anna := w.join("anna", "member")
		w.setUp(owner)
		room := owner.channel("room", "private", anna)
		ctx := context.Background()

		ownerSeat, annaSeat := owner.enter(room), anna.enter(room)
		ownerSeat.publish("audio")
		annaSeat.publish("audio")
		annaSeat.publish("video")

		// 30 seconds later: both heard a moment ago, nobody is removed. Two audio tracks and one camera, each to one
		// receiver: (40 + 40 + 400) kbit/s for 30 s is 1.8 MB.
		later := time.Now().Add(30 * time.Second)
		if err := w.store.Sweep(ctx, later); err != nil {
			t.Fatal(err)
		}
		view := owner.rawMust(http.StatusOK, "GET", "/api/v1/admin/settings/huddles", nil)
		if bytes := view["usage_bytes"].(float64); bytes < 1_700_000 || bytes > 1_900_000 {
			t.Fatalf("estimate after 30 s: %v", view)
		}
		// The same round again counts nothing twice.
		if err := w.store.Sweep(ctx, later); err != nil {
			t.Fatal(err)
		}
		if again := owner.rawMust(http.StatusOK, "GET", "/api/v1/admin/settings/huddles", nil); again["usage_bytes"] != view["usage_bytes"] {
			t.Fatalf("the estimate grew without time: %v then %v", view, again)
		}

		// Anna's client goes silent; the owner's still sends heartbeats.
		ownerSession, annaSession := w.sessionOf(ownerSeat.participant), w.sessionOf(annaSeat.participant)
		if _, err := database.Pool().ExecContext(ctx, "UPDATE huddle_participants SET last_seen_at = $1 WHERE id = $2",
			time.Now().Add(2*time.Minute).UnixMilli(), ownerSeat.participant); err != nil {
			t.Fatal(err)
		}
		if err := w.store.Sweep(ctx, time.Now().Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		list := owner.huddles()
		if len(list) != 1 || len(participantsOf(list[0])) != 1 || participantsOf(list[0])[0]["id"] != ownerSeat.participant {
			t.Fatalf("after the sweep: %v", list)
		}
		eventually(t, "the silent participant's tracks close", func() bool { return w.fake.open(annaSession) == 0 })
		if w.fake.open(ownerSession) != 1 {
			t.Fatal("the sweep closed a live participant's track")
		}
		// Her client comes back: its heartbeat says "gone", and it joins again.
		if status, _ := annaSeat.post("heartbeat", nil); status != http.StatusNotFound {
			t.Fatalf("heartbeat of a swept participant: %d", status)
		}
		// Everybody silent: the huddle ends.
		if err := w.store.Sweep(ctx, time.Now().Add(10*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if list := owner.huddles(); len(list) != 0 {
			t.Fatalf("after everybody went silent: %v", list)
		}

		// At the cap nobody joins and no camera starts; the month's estimate is what counts.
		if _, err := database.Pool().ExecContext(ctx, "UPDATE huddle_usage SET egress_bytes = $1",
			int64(huddles.DefaultCapGB)*1_000_000_000-1); err != nil {
			t.Fatal(err)
		}
		last := owner.enter(room)
		last.publish("audio")
		if _, err := database.Pool().ExecContext(ctx, "UPDATE huddle_usage SET egress_bytes = egress_bytes + 1"); err != nil {
			t.Fatal(err)
		}
		if status, problem := anna.call("POST", "/conversations/"+room+"/huddle", nil); status != http.StatusConflict || problem["code"] != "huddle_quota_reached" {
			t.Fatalf("join at the cap: %d %v", status, problem)
		}
		if status, problem := last.post("publish", map[string]any{"offer": "v=0", "tracks": []any{
			map[string]any{"mid": "9", "kind": "screen"}}}); status != http.StatusConflict || problem["code"] != "huddle_quota_reached" {
			t.Fatalf("screen share at the cap: %d %v", status, problem)
		}
		// The running audio goes on.
		last.mustPost(http.StatusOK, "heartbeat", nil)
	})
}

// A call shorter than one sweep is counted too: each change settles the time before it.
func TestTheEstimateCountsUpToEachChangeOfAHuddle(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		anna := w.join("anna", "member")
		w.setUp(owner)
		room := owner.channel("room", "private", anna)
		ctx := context.Background()
		usage := func() float64 {
			return owner.rawMust(http.StatusOK, "GET", "/api/v1/admin/settings/huddles", nil)["usage_bytes"].(float64)
		}
		// age moves the huddle's counted time into the past, as if seconds went by.
		age := func(seconds int64) {
			if _, err := database.Pool().ExecContext(ctx, "UPDATE huddles SET usage_at = usage_at - $1", seconds*1000); err != nil {
				t.Fatal(err)
			}
		}

		ownerSeat := owner.enter(room)
		ownerSeat.publish("audio")
		age(10)
		// Alone for 10 s: nobody receives, nothing is counted at the join of the second person.
		annaSeat := anna.enter(room)
		if got := usage(); got != 0 {
			t.Fatalf("estimate of a huddle of one: %v", got)
		}
		age(10)
		// 10 s with one microphone and one receiver (40 kbit/s = 5 kB/s), counted when the second one publishes.
		annaSeat.publish("audio")
		if got := usage(); got < 50_000 || got > 55_000 {
			t.Fatalf("estimate after 10 s of one track: %v", got)
		}
		age(10)
		// 10 s with two microphones, counted at the leave; the huddle then ends with all of its time counted.
		annaSeat.mustPost(http.StatusNoContent, "leave", nil)
		if got := usage(); got < 150_000 || got > 165_000 {
			t.Fatalf("estimate after 10 s more with two tracks: %v", got)
		}
		ownerSeat.mustPost(http.StatusNoContent, "leave", nil)
	})
}

func TestCloudflareDownIsAnUnavailableCallService(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		w.setUp(owner)
		room := owner.channel("room", "private")
		inCall := owner.enter(room)
		w.fake.mu.Lock()
		w.fake.down = true
		w.fake.mu.Unlock()
		status, problem := inCall.post("publish", map[string]any{"offer": "v=0", "tracks": []any{map[string]any{"mid": "0", "kind": "audio"}}})
		if status != http.StatusBadGateway || problem["code"] != "huddle_unavailable" || strings.Contains(fmt.Sprint(problem), "try later") {
			t.Fatalf("publish while Cloudflare is down: %d %v", status, problem)
		}
		other := w.join("anna", "member")
		side := owner.channel("side", "private", other)
		if status, problem := other.call("POST", "/conversations/"+side+"/huddle", nil); status != http.StatusBadGateway || problem["code"] != "huddle_unavailable" {
			t.Fatalf("join while Cloudflare is down: %d %v", status, problem)
		}
		// Nothing half-made stays behind, and the huddle that runs is still there.
		if list := owner.huddles(); len(list) != 1 || kindsOf(participantsOf(list[0])[0]) != "" {
			t.Fatalf("after the failures: %v", list)
		}
		inCall.mustPost(http.StatusOK, "heartbeat", nil)
	})
}

// dm opens the DM of the caller and these people.
func (u user) dm(with ...user) string {
	u.w.t.Helper()
	ids := []string{}
	for _, m := range with {
		ids = append(ids, m.id.String())
	}
	opened := u.must(http.StatusOK, "POST", "/dms", map[string]any{"user_ids": ids})
	return opened["result"].(map[string]any)["id"].(string)
}

// rings is the caller's open invitations, from the list of huddles.
func (u user) rings() []map[string]any {
	u.w.t.Helper()
	list := []map[string]any{}
	for _, ring := range u.must(http.StatusOK, "GET", "/huddles", nil)["rings"].([]any) {
		list = append(list, ring.(map[string]any))
	}
	return list
}

// eventsFor is the huddle events of one type that reach the user, as their frames.
func (w *world) eventsFor(userID id.ID, kind string) []string {
	var frames []string
	for _, event := range w.huddleEvents() {
		if event.Recipients.Includes(userID, false) && strings.Contains(event.Frame, `"type":"`+kind+`"`) {
			frames = append(frames, event.Frame)
		}
	}
	return frames
}

// bodies is the texts of the conversation's messages.
func (u user) bodies(conversation string) []string {
	u.w.t.Helper()
	page := u.must(http.StatusOK, "GET", "/conversations/"+conversation+"/messages", nil)
	texts := []string{}
	for _, item := range page["items"].([]any) {
		texts = append(texts, item.(map[string]any)["body"].(string))
	}
	return texts
}

func TestAHuddleInADmRingsTheOtherPersonUntilTheyAnswerDeclineOrMissIt(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		anna, ben, dana := w.join("anna", "member"), w.join("ben", "member"), w.join("dana", "member")
		w.setUp(owner)
		ctx := context.Background()

		// A channel's huddle notifies and rings nobody.
		room := owner.channel("room", "private", anna)
		inRoom := owner.enter(room)
		if len(w.rung) != 0 || len(w.started) != 1 || len(anna.rings()) != 0 {
			t.Fatalf("a channel's huddle rang: %v, started %v", w.rung, w.started)
		}
		inRoom.mustPost(http.StatusNoContent, "leave", nil)

		// A DM's huddle rings the other person, and only them; it is not a "started" notice.
		direct := owner.dm(anna)
		call := owner.enter(direct)
		if len(w.rung) != 1 || len(w.rung[0].UserIDs) != 1 || w.rung[0].UserIDs[0] != anna.id || w.rung[0].FromUserID != owner.id || len(w.started) != 1 ||
			time.Until(w.rung[0].Until) < 29*time.Second || time.Until(w.rung[0].Until) > 30*time.Second || w.rung[0].HuddleID.String() != call.huddle {
			t.Fatalf("ring of a DM's huddle: %+v, started %d", w.rung, len(w.started))
		}
		rings := anna.rings()
		if len(rings) != 1 || rings[0]["huddle_id"] != call.huddle || rings[0]["ringing"] != true || rings[0]["member"] != true || rings[0]["from_user_id"] != owner.id.String() {
			t.Fatalf("anna's rings: %v", rings)
		}
		if len(w.eventsFor(anna.id, "huddle.ring")) != 1 || len(w.eventsFor(owner.id, "huddle.ring")) != 0 || len(w.eventsFor(ben.id, "huddle.ring")) != 0 || len(owner.rings()) != 0 {
			t.Fatal("the ring did not go to the called person alone")
		}
		// She answers on one device: the ring ends on all of hers.
		answer := anna.enter(direct)
		if len(anna.rings()) != 0 || len(w.eventsFor(anna.id, "huddle.ring_ended")) != 1 || !strings.Contains(w.eventsFor(anna.id, "huddle.ring_ended")[0], `"reason":"answered"`) {
			t.Fatalf("after the answer: rings %v, events %v", anna.rings(), w.eventsFor(anna.id, "huddle.ring_ended"))
		}
		// The call on her iPhones ends (CallKit): answered elsewhere.
		if len(w.stops) != 1 || w.stops[0] != (huddles.RingStop{WorkspaceID: w.workspace, ConversationID: id.MustParse(direct),
			HuddleID: id.MustParse(call.huddle), UserID: anna.id, Reason: "answered"}) {
			t.Fatalf("stops after the answer: %+v", w.stops)
		}
		answer.mustPost(http.StatusNoContent, "leave", nil)
		call.mustPost(http.StatusNoContent, "leave", nil)
		if texts := owner.bodies(direct); len(texts) != 0 {
			t.Fatalf("an answered huddle left a message: %v", texts)
		}

		// Decline: the ring ends for her, the caller gets a quiet note, and it works once.
		call = owner.enter(direct)
		someone := id.New().String()
		if status, problem := ben.call("POST", "/huddles/"+call.huddle+"/decline", nil); status != http.StatusNotFound || problem["code"] != "huddle_not_found" {
			t.Fatalf("decline without an invitation: %d %v", status, problem)
		}
		if status, _ := anna.call("POST", "/huddles/"+someone+"/decline", nil); status != http.StatusNotFound {
			t.Fatalf("decline of an unknown huddle: %d", status)
		}
		// The iPhone that declined names its PushKit token: the end of the call goes to her other phones only.
		if status, _ := anna.call("POST", "/huddles/"+call.huddle+"/decline", map[string]any{"voip_token": 5}); status != http.StatusBadRequest {
			t.Fatalf("decline with a bad body: %d", status)
		}
		anna.must(http.StatusNoContent, "POST", "/huddles/"+call.huddle+"/decline", map[string]any{"voip_token": strings.Repeat("AB", 32)})
		if len(w.stops) != 2 || w.stops[1].Reason != "declined" || w.stops[1].UserID != anna.id ||
			w.stops[1].ExceptToken != strings.Repeat("ab", 32) || w.stops[1].HuddleID.String() != call.huddle {
			t.Fatalf("stops after the decline: %+v", w.stops)
		}
		declined := w.eventsFor(owner.id, "huddle.declined")
		if len(declined) != 1 || !strings.Contains(declined[0], anna.id.String()) || len(w.eventsFor(anna.id, "huddle.declined")) != 0 || len(anna.rings()) != 0 {
			t.Fatalf("after the decline: %v, rings %v", declined, anna.rings())
		}
		if status, _ := anna.call("POST", "/huddles/"+call.huddle+"/decline", nil); status != http.StatusNotFound {
			t.Fatalf("a second decline: %d", status)
		}
		// A decline is no missed huddle, also when the time runs out; she can still join.
		if err := w.store.Sweep(ctx, time.Now().Add(31*time.Second)); err != nil {
			t.Fatal(err)
		}
		if texts := owner.bodies(direct); len(texts) != 0 {
			t.Fatalf("a declined huddle left a message: %v", texts)
		}
		anna.enter(direct).mustPost(http.StatusNoContent, "leave", nil)
		call.mustPost(http.StatusNoContent, "leave", nil)

		// No answer for 30 seconds: the ring ends, and the DM gets one "Missed huddle" message from the caller.
		call = owner.enter(direct)
		if err := w.store.Sweep(ctx, time.Now().Add(20*time.Second)); err != nil {
			t.Fatal(err)
		}
		if len(anna.rings()) != 1 {
			t.Fatal("the ring ended before its time")
		}
		for range 2 {
			if err := w.store.Sweep(ctx, time.Now().Add(31*time.Second)); err != nil {
				t.Fatal(err)
			}
		}
		timeouts := 0
		for _, frame := range w.eventsFor(anna.id, "huddle.ring_ended") {
			if strings.Contains(frame, `"reason":"timeout"`) {
				timeouts++
			}
		}
		texts := anna.bodies(direct)
		if timeouts != 1 || len(anna.rings()) != 0 || len(texts) != 1 || !strings.Contains(texts[0], "Missed huddle") {
			t.Fatalf("after the timeout: %d timeouts, rings %v, messages %v", timeouts, anna.rings(), texts)
		}
		call.mustPost(http.StatusNoContent, "leave", nil)
		if texts := anna.bodies(direct); len(texts) != 1 {
			t.Fatalf("the end of a missed huddle wrote again: %v", texts)
		}
		// A ring that ran out ends on the phone by itself: no end of the call is sent, then or with the huddle.
		if len(w.stops) != 2 {
			t.Fatalf("stops after the timeout: %+v", w.stops)
		}

		// The caller gives up while it rings: the ring ends, and it is a missed huddle.
		other := owner.dm(ben)
		call = owner.enter(other)
		call.mustPost(http.StatusNoContent, "leave", nil)
		ended := w.eventsFor(ben.id, "huddle.ring_ended")
		if len(ended) != 1 || !strings.Contains(ended[0], `"reason":"ended"`) || len(ben.rings()) != 0 {
			t.Fatalf("after the caller left: %v", ended)
		}
		if texts := ben.bodies(other); len(texts) != 1 || !strings.Contains(texts[0], "Missed huddle") {
			t.Fatalf("messages after the caller left: %v", texts)
		}
		if len(w.stops) != 3 || w.stops[2].Reason != "ended" || w.stops[2].UserID != ben.id || w.stops[2].ExceptToken != "" {
			t.Fatalf("stops after the caller left: %+v", w.stops)
		}

		// "Do not disturb": no ring; the huddle is still hers to join.
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO user_status (user_id, presence, updated_at) VALUES ($1, 'dnd', 0)", dana.id); err != nil {
			t.Fatal(err)
		}
		rungBefore := len(w.rung)
		quiet := owner.dm(dana)
		call = owner.enter(quiet)
		if len(w.rung) != rungBefore || len(dana.rings()) != 0 || len(w.eventsFor(dana.id, "huddle.ring")) != 0 {
			t.Fatalf("a ring in do not disturb: %v", dana.rings())
		}
		dana.enter(quiet)
		if len(w.stops) != 3 {
			t.Fatalf("a quiet invitation ended a call: %+v", w.stops)
		}
	})
}

func TestAddPeopleRingsThemAndLetsAnOutsiderIntoThisHuddleOnly(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		anna, ben, guest := w.join("anna", "member"), w.join("ben", "member"), w.join("guest", "guest")
		agent := user{w, testdb.User(t, database, "helper@agents.orbit.invalid"), ""}
		testdb.Member(t, database, w.workspace, agent.id, "member")
		stranger := user{w, testdb.User(t, database, "stranger@example.com"), ""}
		stranger.token = testdb.Session(t, database, stranger.id)
		w.setUp(owner)
		room := owner.channel("room", "private", anna)
		owner.must(http.StatusOK, "POST", "/conversations/"+room+"/messages", map[string]any{"body": "for members only", "nonce": "n1"})
		seat1 := owner.enter(room)
		seat1.publish("audio")
		join := "/huddles/" + seat1.huddle + "/join"

		// Without an invitation the huddle of a channel he is not in does not exist for Ben: by id as by any id.
		status, problem := ben.call("POST", join, nil)
		statusRandom, problemRandom := ben.call("POST", "/huddles/"+id.New().String()+"/join", nil)
		if status != http.StatusNotFound || statusRandom != http.StatusNotFound || problem["detail"] != problemRandom["detail"] || problem["code"] != problemRandom["code"] {
			t.Fatalf("join without an invitation: %d %v / %d %v", status, problem, statusRandom, problemRandom)
		}
		if len(ben.huddles()) != 0 || len(ben.rings()) != 0 {
			t.Fatal("an outsider sees the huddle")
		}

		// Only a participant adds people, and only active people of the workspace who are no agents.
		invite := func(from seat, users ...id.ID) int {
			ids := []string{}
			for _, userID := range users {
				ids = append(ids, userID.String())
			}
			status, _ := from.post("invite", map[string]any{"user_ids": ids})
			return status
		}
		if got := invite(seat{anna, seat1.huddle, seat1.participant}, ben.id); got != http.StatusNotFound {
			t.Fatalf("invite with another person's participant: %d", got)
		}
		if got := invite(seat{ben, seat1.huddle, id.New().String()}, anna.id); got != http.StatusNotFound {
			t.Fatalf("invite by an outsider: %d", got)
		}
		for name, target := range map[string]id.ID{"a stranger": stranger.id, "an agent": agent.id, "a guest outside the channel": guest.id, "themselves": owner.id, "nobody known": id.New()} {
			if got := invite(seat1, target); got != http.StatusUnprocessableEntity {
				t.Fatalf("invite of %s: %d", name, got)
			}
		}
		if got := invite(seat1); got != http.StatusUnprocessableEntity {
			t.Fatalf("invite of nobody: %d", got)
		}
		if len(w.rung) != 0 {
			t.Fatalf("a refused invite rang: %v", w.rung)
		}

		// Ben and Anna are added: both ring; Ben's ring says that he is not in the channel.
		if got := invite(seat1, ben.id, anna.id); got != http.StatusNoContent {
			t.Fatalf("invite: %d", got)
		}
		if len(w.rung) != 1 || len(w.rung[0].UserIDs) != 2 {
			t.Fatalf("rung: %+v", w.rung)
		}
		rings := ben.rings()
		if len(rings) != 1 || rings[0]["member"] != false || rings[0]["ringing"] != true || rings[0]["huddle_id"] != seat1.huddle {
			t.Fatalf("ben's rings: %v", rings)
		}
		if rings := anna.rings(); len(rings) != 1 || rings[0]["member"] != true {
			t.Fatalf("anna's rings: %v", rings)
		}
		if list := ben.huddles(); len(list) != 1 || list[0]["id"] != seat1.huddle {
			t.Fatalf("the invited outsider's huddles: %v", list)
		}
		// The ring runs out: Ben keeps the card (his only way in), Anna has the channel.
		if err := w.store.Sweep(context.Background(), time.Now().Add(31*time.Second)); err != nil {
			t.Fatal(err)
		}
		if rings := ben.rings(); len(rings) != 1 || rings[0]["ringing"] != false {
			t.Fatalf("ben's card after the ring: %v", rings)
		}
		if len(anna.rings()) != 0 || len(owner.bodies(room)) != 1 {
			t.Fatalf("after the ring in a channel: %v, %v", anna.rings(), owner.bodies(room))
		}

		// Ben joins this huddle, hears the others, and still reads nothing of the channel.
		joined := ben.must(http.StatusOK, "POST", join, nil)
		benSeat := seat{ben, seat1.huddle, joined["participant_id"].(string)}
		benSeat.publish("audio")
		pulled := benSeat.mustPost(http.StatusOK, "subscribe", map[string]any{"tracks": []any{map[string]any{"participant_id": seat1.participant, "kind": "audio"}}})
		if pulled["offer"] == nil {
			t.Fatalf("the invited person pulls nothing: %v", pulled)
		}
		benSeat.mustPost(http.StatusOK, "heartbeat", nil)
		if len(ben.rings()) != 0 {
			t.Fatal("the card stays after the join")
		}
		for _, path := range []string{"/conversations/" + room + "/messages", "/conversations/" + room + "/pins"} {
			if status, _ := ben.call("GET", path, nil); status != http.StatusNotFound {
				t.Fatalf("the invited outsider reads %s: %d", path, status)
			}
		}
		if status, _ := ben.call("POST", "/conversations/"+room+"/huddle", nil); status != http.StatusNotFound {
			t.Fatalf("the invited outsider joins by the conversation: %d", status)
		}
		// He gets the huddle's events now; an outsider without an invitation never does.
		events := w.huddleEvents()
		last := events[len(events)-1]
		if !last.Recipients.Includes(ben.id, false) || last.Recipients.Includes(stranger.id, false) || !last.Recipients.Includes(anna.id, false) {
			t.Fatalf("recipients of the huddle's events: %+v", last.Recipients)
		}
		// A member can also join by the huddle's id.
		annaJoined := anna.must(http.StatusOK, "POST", join, nil)
		seat{anna, seat1.huddle, annaJoined["participant_id"].(string)}.mustPost(http.StatusNoContent, "leave", nil)

		// The invitation is for this huddle: when it is over, the next one in the channel is closed to him again.
		benSeat.mustPost(http.StatusNoContent, "leave", nil)
		seat1.mustPost(http.StatusNoContent, "leave", nil)
		if status, _ := ben.call("POST", join, nil); status != http.StatusNotFound {
			t.Fatalf("join of the ended huddle: %d", status)
		}
		next := owner.enter(room)
		if status, _ := ben.call("POST", "/huddles/"+next.huddle+"/join", nil); status != http.StatusNotFound || len(ben.huddles()) != 0 {
			t.Fatalf("join of the next huddle with the old invitation: %d", status)
		}
		// Removed from the workspace during a huddle he was invited to: the invitation is void.
		if got := invite(next, ben.id); got != http.StatusNoContent {
			t.Fatalf("second invite: %d", got)
		}
		again := ben.must(http.StatusOK, "POST", "/huddles/"+next.huddle+"/join", nil)
		if _, err := database.Pool().ExecContext(context.Background(), "DELETE FROM memberships WHERE workspace_id = $1 AND user_id = $2", w.workspace, ben.id); err != nil {
			t.Fatal(err)
		}
		if status, _ := (seat{ben, next.huddle, again["participant_id"].(string)}).post("heartbeat", nil); status != http.StatusNotFound {
			t.Fatalf("heartbeat after the removal from the workspace: %d", status)
		}
		if list := owner.huddles(); len(participantsOf(list[0])) != 1 {
			t.Fatalf("the removed person is still in the huddle: %v", list)
		}
	})
}

// The caller's side of a ring (.ai/huddles.md, "The caller's side of a ring"): the huddle names each invitation and
// its state, so the caller sees "Calling…", "Ringing", "Declined", "No answer" or "Busy", live.
func TestTheCallerSeesWhereEachRingIs(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		anna, ben := w.join("anna", "member"), w.join("ben", "member")
		w.setUp(owner)
		ctx := context.Background()
		inviteOf := func(u user) map[string]any {
			t.Helper()
			list := owner.huddles()
			if len(list) != 1 {
				t.Fatalf("huddles: %v", list)
			}
			for _, item := range list[0]["invites"].([]any) {
				if invite := item.(map[string]any); invite["user_id"] == u.id.String() {
					return invite
				}
			}
			t.Fatalf("no invitation of %s: %v", u.id, list[0]["invites"])
			return nil
		}
		updates := func() int { return len(w.eventsFor(owner.id, "huddle.updated")) }

		direct := owner.dm(anna)
		call := owner.enter(direct)
		invite := inviteOf(anna)
		if invite["state"] != "ringing" || invite["rung"] != false || invite["busy"] != false || invite["invited_by"] != owner.id.String() {
			t.Fatalf("a new ring: %v", invite)
		}
		// Her device shows the ring: "Ringing" for the caller, once.
		if status, _ := ben.call("POST", "/huddles/"+call.huddle+"/ringing", nil); status != http.StatusNotFound {
			t.Fatalf("ringing without an invitation: %d", status)
		}
		before := updates()
		anna.must(http.StatusNoContent, "POST", "/huddles/"+call.huddle+"/ringing", nil)
		anna.must(http.StatusNoContent, "POST", "/huddles/"+call.huddle+"/ringing", nil)
		if inviteOf(anna)["rung"] != true || updates() != before+1 {
			t.Fatalf("after ringing: %v, %d updates", inviteOf(anna), updates()-before)
		}
		// She declines: the caller's huddle says so at once.
		anna.must(http.StatusNoContent, "POST", "/huddles/"+call.huddle+"/decline", nil)
		frames := w.eventsFor(owner.id, "huddle.updated")
		if inviteOf(anna)["state"] != "declined" || !strings.Contains(frames[len(frames)-1], `"state":"declined"`) {
			t.Fatalf("after the decline: %v", inviteOf(anna))
		}
		call.mustPost(http.StatusNoContent, "leave", nil)

		// Nobody answers: "missed" after the ring's end, also before the sweeper ran, and an event when it runs.
		call = owner.enter(direct)
		if _, err := database.Pool().ExecContext(ctx, "UPDATE huddle_invites SET ring_until = $1 WHERE huddle_id = $2",
			time.Now().Add(-time.Second).UnixMilli(), call.huddle); err != nil {
			t.Fatal(err)
		}
		if inviteOf(anna)["state"] != "missed" {
			t.Fatalf("a ring past its end: %v", inviteOf(anna))
		}
		before = updates()
		if err := w.store.Sweep(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
		if updates() != before+1 {
			t.Fatal("the timeout did not tell the caller")
		}
		// A ring that is over is not "Ringing" any more.
		anna.must(http.StatusNoContent, "POST", "/huddles/"+call.huddle+"/ringing", nil)
		if inviteOf(anna)["rung"] != false {
			t.Fatalf("a late ringing: %v", inviteOf(anna))
		}
		call.mustPost(http.StatusNoContent, "leave", nil)

		// Ben is in another huddle: busy. His iPhone took the ring (the push's callback): ringing.
		room := ben.channel("room", "private")
		ben.enter(room)
		call = owner.enter(owner.dm(ben))
		if invite := inviteOf(ben); invite["busy"] != true || invite["rung"] != false {
			t.Fatalf("a busy person: %v", invite)
		}
		if err := w.store.RingSeen(ctx, w.workspace, ben.id, id.MustParse(call.huddle)); err != nil {
			t.Fatal(err)
		}
		if inviteOf(ben)["rung"] != true {
			t.Fatalf("after the iPhone took the ring: %v", inviteOf(ben))
		}
		// The answer: "joined", and the caller sees the participant.
		ben.enter(owner.dm(ben))
		if inviteOf(ben)["state"] != "joined" {
			t.Fatalf("after the answer: %v", inviteOf(ben))
		}
	})
}
