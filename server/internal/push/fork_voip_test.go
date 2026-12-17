package push

// Fork: a huddle's ring as a phone call on the iPhone (fork_voip.go).

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/config"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

type voipPush struct {
	token   string
	call    VoipCall
	expires time.Time
}

// fakeCallPhones records the alert pushes (fakeDevices) and the VoIP pushes.
type fakeCallPhones struct {
	fakeDevices
	voipMu sync.Mutex
	calls  []voipPush
}

func (f *fakeCallPhones) SendVoip(_ context.Context, token string, payload []byte, expires time.Time) error {
	var body struct {
		Call VoipCall `json:"orbit_call"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return failed(err.Error())
	}
	if strings.HasPrefix(token, "dead") {
		return gone()
	}
	f.voipMu.Lock()
	defer f.voipMu.Unlock()
	f.calls = append(f.calls, voipPush{token, body.Call, expires})
	return nil
}

func (f *fakeCallPhones) takeCalls() []voipPush {
	f.voipMu.Lock()
	defer f.voipMu.Unlock()
	taken := f.calls
	f.calls = nil
	return taken
}

func (f *fixture) voipTokens(userID id.ID) []string {
	f.t.Helper()
	rows, err := f.database.Pool().Query("SELECT token FROM push_voip_devices WHERE user_id = $1 ORDER BY token", userID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var tokens []string
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			f.t.Fatal(err)
		}
		tokens = append(tokens, token)
	}
	return tokens
}

func TestTheVoipPushGoesToTheVoipTopicAtOnceAndExpiresWithTheRing(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	client, err := NewDeviceClient(&config.APNSConfig{Key: config.Secret(p8(t, key)), KeyID: "KEY1234567",
		TeamID: "TEAM123456", Topic: "com.easytomanage.orbit"})
	if err != nil {
		t.Fatal(err)
	}
	var got *http.Request
	var body string
	status := 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got, body = r.Clone(context.Background()), string(raw)
		w.WriteHeader(status)
		if status != 200 {
			_, _ = w.Write([]byte(`{"reason":"BadDeviceToken"}`))
		}
	}))
	defer server.Close()
	client.host = server.URL
	token := strings.Repeat("cd", 32)
	call := VoipCall{Type: "ring", HuddleID: id.New(), WorkspaceID: id.New(), ConversationID: id.New(), UserID: id.New(),
		Caller: "Ada", RingSeconds: 30}
	expires := time.Unix(2_000_000_000, 0)
	if err := client.SendVoip(context.Background(), token, VoipPayload(call), expires); err != nil {
		t.Fatal(err)
	}
	if got.URL.Path != "/3/device/"+token || got.Header.Get("apns-topic") != "com.easytomanage.orbit.voip" ||
		got.Header.Get("apns-push-type") != "voip" || got.Header.Get("apns-priority") != "10" ||
		got.Header.Get("apns-expiration") != strconv.FormatInt(expires.Unix(), 10) ||
		!strings.HasPrefix(got.Header.Get("authorization"), "bearer ") {
		t.Fatalf("headers %v", got.Header)
	}
	var decoded map[string]map[string]any
	if err := json.Unmarshal([]byte(body), &decoded); err != nil || len(decoded) != 1 {
		t.Fatalf("body %s", body)
	}
	if c := decoded["orbit_call"]; c["type"] != "ring" || c["caller"] != "Ada" || c["ring_seconds"] != float64(30) ||
		c["huddle_id"] != call.HuddleID.String() || c["user_id"] != call.UserID.String() || c["reason"] != nil {
		t.Fatalf("call %v", c)
	}
	status = 400
	if kind, _ := sendKind(client.SendVoip(context.Background(), token, VoipPayload(call), expires)); kind != Gone {
		t.Fatalf("bad token: %v", kind)
	}
}

func TestVoipTokensRegisterMoveBetweenUsersAndGo(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ada, adaTok := f.member("ada")
		token := strings.Repeat("EF", 32)
		if status, _ := f.call("POST", "/api/v1/push/voip-devices", f.ownerTok, map[string]any{"token": token}); status != 204 {
			t.Fatalf("register: %d", status)
		}
		if got := f.voipTokens(f.owner); len(got) != 1 || got[0] != strings.Repeat("ef", 32) {
			t.Fatalf("stored %v", got)
		}
		// The alert tokens are apart.
		if len(f.deviceTokens(f.owner)) != 0 {
			t.Fatal("an alert token was stored")
		}
		if status, body := f.call("POST", "/api/v1/push/voip-devices", f.ownerTok, map[string]any{"token": "nothex"}); status != 422 ||
			body.(map[string]any)["code"] != "invalid_device" {
			t.Fatalf("bad token: %d %v", status, body)
		}
		if status, _ := f.call("POST", "/api/v1/push/voip-devices", "nope", map[string]any{"token": token}); status != 401 {
			t.Fatalf("no session: %d", status)
		}
		// The phone signs in as ada: the token moves.
		f.call("POST", "/api/v1/push/voip-devices", adaTok, map[string]any{"token": token})
		if len(f.voipTokens(f.owner)) != 0 || len(f.voipTokens(ada)) != 1 {
			t.Fatal("not moved")
		}
		if status, _ := f.call("DELETE", "/api/v1/push/voip-devices", f.ownerTok, map[string]any{"token": token}); status != 204 ||
			len(f.voipTokens(ada)) != 1 {
			t.Fatalf("delete of another user's token: %d", status)
		}
		if status, _ := f.call("DELETE", "/api/v1/push/voip-devices", adaTok, map[string]any{"token": token}); status != 204 ||
			len(f.voipTokens(ada)) != 0 {
			t.Fatalf("delete: %d", status)
		}
		// The row goes with its session.
		f.call("POST", "/api/v1/push/voip-devices", adaTok, map[string]any{"token": token})
		f.exec("DELETE FROM sessions WHERE user_id = $1", ada)
		if len(f.voipTokens(ada)) != 0 {
			t.Fatal("kept after the session")
		}
	})
}

func TestARingCallsTheIphonesWithAVoipTokenAndTheOthersGetTheRingPush(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		phones := &fakeCallPhones{}
		f.push.SetDeviceSender(phones)
		ada, adaTok := f.member("ada")
		// Phone A has CallKit (a VoIP token in the same session); phone B only the alert token (an older build, or
		// China, where CallKit is off).
		alertA, voipA, alertB := strings.Repeat("a1", 32), strings.Repeat("a2", 32), strings.Repeat("b1", 32)
		f.device(adaTok, alertA)
		f.call("POST", "/api/v1/push/voip-devices", adaTok, map[string]any{"token": voipA})
		f.device(testdb.Session(t, database, ada), alertB)
		dm := f.conversation("dm", "", map[id.ID]string{f.owner: "all", ada: "all"})
		huddle := id.New()
		call := HuddleCall{WorkspaceID: f.ws, ConversationID: dm.conversation, HuddleID: huddle, FromUserID: f.owner,
			UserIDs: []id.ID{ada}, Until: time.Now().Add(30 * time.Second)}

		if err := f.push.HuddleRingNow(ctx, call); err != nil {
			t.Fatal(err)
		}
		calls := phones.takeCalls()
		if len(calls) != 1 || calls[0].token != voipA {
			t.Fatalf("VoIP pushes %+v", calls)
		}
		c := calls[0].call
		if c.Type != "ring" || c.HuddleID != huddle || c.WorkspaceID != f.ws || c.ConversationID != dm.conversation ||
			c.UserID != ada || c.Caller != "Owner" || c.RingSeconds < 29 || c.RingSeconds > 30 ||
			calls[0].expires.Sub(call.Until).Abs() > time.Second {
			t.Fatalf("ring %+v", calls[0])
		}
		// No second ring on phone A: the alert goes to phone B only.
		alerts := phones.take()
		if len(alerts) != 1 || alerts[0].token != alertB || alerts[0].notice == nil || !alerts[0].notice.Ring {
			t.Fatalf("alert pushes %+v", alerts)
		}

		// Answered on phone B: phone A's call ends. Declined on phone A: the end goes to the others only.
		stop := RingStop{WorkspaceID: f.ws, ConversationID: dm.conversation, HuddleID: huddle, UserID: ada, Reason: RingAnswered}
		if err := f.push.HuddleRingStoppedNow(ctx, stop); err != nil {
			t.Fatal(err)
		}
		if calls := phones.takeCalls(); len(calls) != 1 || calls[0].token != voipA || calls[0].call.Type != "end" ||
			calls[0].call.Reason != RingAnswered || calls[0].call.HuddleID != huddle || calls[0].call.RingSeconds != 0 {
			t.Fatalf("end %+v", calls)
		}
		stop.Reason, stop.ExceptToken = RingDeclined, voipA
		if err := f.push.HuddleRingStoppedNow(ctx, stop); err != nil {
			t.Fatal(err)
		}
		if calls := phones.takeCalls(); len(calls) != 0 {
			t.Fatalf("end to the phone that declined %+v", calls)
		}
		if len(phones.take()) != 0 {
			t.Fatal("an end sent an alert")
		}

		// A ring that is over by the time it would go: no call.
		late := call
		late.Until = time.Now().Add(-time.Second)
		if err := f.push.HuddleRingNow(ctx, late); err != nil {
			t.Fatal(err)
		}
		if calls := phones.takeCalls(); len(calls) != 0 {
			t.Fatalf("late ring %+v", calls)
		}
		phones.take()

		// Direct messages turned off: neither a call nor a ring push, and no end that would find no call.
		f.exec("INSERT INTO notification_prefs (user_id, direct_messages, chat_mentions, thread_replies, "+
			"channel_messages, task_assigned, mentions, updated_at) VALUES ($1, 0, 1, 1, 1, 1, 1, 1)", ada)
		if err := f.push.HuddleRingNow(ctx, call); err != nil {
			t.Fatal(err)
		}
		stop.ExceptToken = ""
		if err := f.push.HuddleRingStoppedNow(ctx, stop); err != nil {
			t.Fatal(err)
		}
		if calls := phones.takeCalls(); len(calls) != 0 {
			t.Fatalf("calls while off %+v", calls)
		}
		for _, alert := range phones.take() {
			if alert.notice != nil {
				t.Fatalf("ring push while off %+v", alert)
			}
		}

		// A token APNs no longer knows goes.
		f.exec("DELETE FROM notification_prefs WHERE user_id = $1", ada)
		dead := "dead" + strings.Repeat("0", 60)
		f.call("POST", "/api/v1/push/voip-devices", adaTok, map[string]any{"token": dead})
		if err := f.push.HuddleRingNow(ctx, call); err != nil {
			t.Fatal(err)
		}
		if got := f.voipTokens(ada); len(got) != 1 || got[0] != voipA {
			t.Fatalf("tokens %v", got)
		}
	})
}
