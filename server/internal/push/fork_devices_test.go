package push

// Fork (F8): the iPhone app's devices, badge and APNs sender.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/config"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

type devicePush struct {
	token  string
	user   id.ID
	notice *Notice
	badge  int64
}

// fakeDevices records the pushes to iPhones. A token that starts with "dead" answers as one APNs no longer knows,
// one that starts with "bad" is refused every time, and one that starts with "b0" is busy the first time.
type fakeDevices struct {
	mu      sync.Mutex
	sent    []devicePush
	tried   []string
	cleared []clearedPush
}

type clearedPush struct {
	token string
	user  id.ID
	tags  []string
}

func (f *fakeDevices) Send(_ context.Context, token string, userID id.ID, notice *Notice, badge int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	earlier := strings.Count(strings.Join(f.tried, " "), token)
	f.tried = append(f.tried, token)
	switch {
	case strings.HasPrefix(token, "dead"):
		return gone()
	case strings.HasPrefix(token, "bad"):
		return failed("refused")
	case strings.HasPrefix(token, "b0") && earlier == 0:
		return busy("busy")
	}
	f.sent = append(f.sent, devicePush{token, userID, notice, badge})
	return nil
}

func (f *fakeDevices) SendCleared(_ context.Context, token string, userID id.ID, tags []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleared = append(f.cleared, clearedPush{token, userID, tags})
	return nil
}

func (f *fakeDevices) takeCleared() []clearedPush {
	f.mu.Lock()
	defer f.mu.Unlock()
	taken := f.cleared
	f.cleared = nil
	return taken
}

func (f *fakeDevices) take() []devicePush {
	f.mu.Lock()
	defer f.mu.Unlock()
	taken := f.sent
	f.sent = nil
	return taken
}

func (f *fixture) device(sessionToken, token string) (int, map[string]any) {
	f.t.Helper()
	status, body := f.call("POST", "/api/v1/push/devices", sessionToken, map[string]any{"token": token, "label": " iPhone "})
	record, _ := body.(map[string]any)
	return status, record
}

func (f *fixture) deviceTokens(userID id.ID) []string {
	f.t.Helper()
	rows, err := f.database.Pool().Query("SELECT token FROM push_devices WHERE user_id = $1 ORDER BY token", userID)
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

func TestOnlyHexDeviceTokensAreTakenInLowercase(t *testing.T) {
	token := strings.Repeat("A1", 32)
	if got, ok := NormalizedToken(" " + token + " "); !ok || got != strings.Repeat("a1", 32) {
		t.Fatalf("%q %v", got, ok)
	}
	// An odd length is a token too (the check is on the length, not on hex pairs); 31 characters are not.
	for _, good := range []string{strings.Repeat("a", 33), strings.Repeat("f", 200)} {
		if _, ok := NormalizedToken(good); !ok {
			t.Errorf("refused %q", good)
		}
	}
	for _, bad := range []string{"abc", strings.Repeat("a", 31), strings.Repeat("zz", 32), strings.Repeat("a", 201),
		"../../3/device/x" + strings.Repeat("a", 32)} {
		if _, ok := NormalizedToken(bad); ok {
			t.Errorf("took %q", bad)
		}
	}
}

func TestADeviceThatApnsNoLongerKnowsIsGoneAndABusyApnsIsTriedAgain(t *testing.T) {
	kind := func(err error) SendKind { k, _ := sendKind(err); return k }
	if apnsOutcome(200, "") != nil {
		t.Fatal("200")
	}
	for _, c := range []struct {
		status int
		reason string
		want   SendKind
	}{
		{410, "Unregistered", Gone}, {400, "BadDeviceToken", Gone}, {400, "DeviceTokenNotForTopic", Gone},
		{429, "TooManyRequests", Busy}, {503, "ServiceUnavailable", Busy}, {403, "ExpiredProviderToken", Busy},
		// A key or topic problem is the server's, not the device's: the device stays for now.
		{403, "InvalidProviderToken", Failed}, {400, "BadCollapseId", Failed},
	} {
		if got := kind(apnsOutcome(c.status, c.reason)); got != c.want {
			t.Errorf("%d %s: %v", c.status, c.reason, got)
		}
	}
}

func TestThePayloadHasTheAlertTheBadgeAndThePageToOpen(t *testing.T) {
	notice := &Notice{Title: "Ada", Body: "hello", URL: "/chat/1", Tag: "chat:1", Sound: "message"}
	user := id.New()
	// The keys are sorted. user_id is the recipient, so an app with several accounts opens the right one.
	want := `{"aps":{"alert":{"body":"hello","title":"Ada"},"badge":3,"sound":"default","thread-id":"chat:1"},` +
		`"body":{"tag":"chat:1","url":"/chat/1","user_id":"` + user.String() + `"},"tag":"chat:1","url":"/chat/1",` +
		`"user_id":"` + user.String() + `"}`
	if got := string(DevicePayload(user, notice, 3)); got != want {
		t.Fatalf("payload %s", got)
	}
	// A badge-only payload has the badge and nothing that shows or sounds.
	if got := string(DevicePayload(user, nil, 4)); got != `{"aps":{"badge":4}}` {
		t.Fatalf("badge only %s", got)
	}
	if got := string(DevicePayload(user, nil, -1)); got != `{"aps":{"badge":0}}` {
		t.Fatalf("negative badge %s", got)
	}
}

// A chat message goes through the iPhone's notification extension (mutable-content) with its sender, the
// conversation, the channel's name and the sender's picture: it shows as a message from the sender.
func TestAChatPayloadNamesTheSenderForTheNotificationExtension(t *testing.T) {
	icon := "/api/v1/users/u1/avatar?v=7"
	notice := &Notice{Title: "Ada in #design", Body: "hello", URL: "/chat/c1", Tag: "chat:c1", Icon: &icon,
		Chat: &ChatNotice{SenderID: "u1", SenderName: "Ada", ConversationID: "c1", GroupName: "design"}}
	user := id.New()
	var payload struct {
		Aps  map[string]any    `json:"aps"`
		Chat map[string]string `json:"chat"`
	}
	if err := json.Unmarshal(DevicePayload(user, notice, 1), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Aps["mutable-content"] != float64(1) {
		t.Errorf("mutable-content %v", payload.Aps["mutable-content"])
	}
	want := map[string]string{"sender_id": "u1", "sender_name": "Ada", "conversation_id": "c1", "group_name": "design",
		"avatar": icon}
	if fmt.Sprint(payload.Chat) != fmt.Sprint(want) {
		t.Errorf("chat %v", payload.Chat)
	}
	// A DM has no group name, and a sender without a picture no avatar.
	notice.Icon, notice.Chat.GroupName = nil, ""
	payload.Chat = nil
	if err := json.Unmarshal(DevicePayload(user, notice, 1), &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload.Chat["group_name"]; ok {
		t.Errorf("DM group name %v", payload.Chat)
	}
	if _, ok := payload.Chat["avatar"]; ok {
		t.Errorf("avatar %v", payload.Chat)
	}
}

// The sender posts to the host of ORBIT_APNS_SANDBOX with the fork's headers.
func TestTheDeviceClientSendsToTheSandboxHostWithTheForkHeaders(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	cfg := &config.APNSConfig{Key: config.Secret(p8(t, key)), KeyID: "KEY1234567", TeamID: "TEAM123456",
		Topic: "com.easytomanage.orbit"}
	client, err := NewDeviceClient(cfg)
	if err != nil || client.host != apnsProductionHost {
		t.Fatalf("production: %v %v", err, client)
	}
	cfg.Sandbox = true
	if client, err = NewDeviceClient(cfg); err != nil || client.host != apnsSandboxHost {
		t.Fatalf("sandbox: %v %v", err, client)
	}

	type request struct {
		path   string
		header http.Header
		body   string
	}
	var mu sync.Mutex
	var got []request
	answer := func(w http.ResponseWriter) {}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, request{r.URL.Path, r.Header.Clone(), string(body)})
		reply := answer
		mu.Unlock()
		reply(w)
	}))
	defer server.Close()
	client.host = server.URL
	ctx := context.Background()
	token := strings.Repeat("ab", 32)
	user := id.New()

	notice := &Notice{Title: "Ada", Body: "hi", URL: "/chat/1", Tag: "chat:1"}
	if err := client.Send(ctx, token, user, notice, 2); err != nil {
		t.Fatal(err)
	}
	if err := client.Send(ctx, token, user, nil, 5); err != nil {
		t.Fatal(err)
	}
	long := &Notice{Title: "x", Tag: "inbox:" + strings.Repeat("y", 64)}
	if err := client.Send(ctx, token, user, long, 0); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("requests %v", got)
	}
	alert, badge, longTag := got[0], got[1], got[2]
	if alert.path != "/3/device/"+token || alert.header.Get("apns-topic") != "com.easytomanage.orbit" ||
		alert.header.Get("apns-push-type") != "alert" || alert.header.Get("apns-priority") != "10" ||
		!strings.HasPrefix(alert.header.Get("authorization"), "bearer ") ||
		alert.body != string(DevicePayload(user, notice, 2)) {
		t.Fatalf("alert %+v", alert)
	}
	if badge.header.Get("apns-priority") != "5" || badge.header.Get("apns-push-type") != "alert" ||
		badge.header.Get("apns-collapse-id") != "badge" || badge.body != `{"aps":{"badge":5}}` {
		t.Fatalf("badge %+v", badge)
	}
	// An alert has no collapse id, so it does not replace the conversation's earlier notification in the iPhone's
	// list (iOS then showed no banner and played no sound: a DM's second answer went unseen).
	for _, sent := range []request{alert, longTag} {
		if _, set := sent.header["Apns-Collapse-Id"]; set {
			t.Fatalf("alert with a collapse id %+v", sent.header)
		}
	}

	// An expired provider token: busy, and the next push makes a new one.
	mu.Lock()
	answer = func(w http.ResponseWriter) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"reason":"ExpiredProviderToken"}`))
	}
	mu.Unlock()
	if kind, _ := sendKind(client.Send(ctx, token, user, notice, 1)); kind != Busy || client.credentials.token != "" {
		t.Fatalf("expired: %v %q", kind, client.credentials.token)
	}
	mu.Lock()
	answer = func(w http.ResponseWriter) {
		w.WriteHeader(410)
		_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
	}
	mu.Unlock()
	if kind, _ := sendKind(client.Send(ctx, token, user, notice, 1)); kind != Gone {
		t.Fatalf("unregistered: %v", kind)
	}
	// A payload over 4 KiB is refused before it goes.
	before := len(got)
	if kind, _ := sendKind(client.Send(ctx, token, user, &Notice{Title: strings.Repeat("x", 5000)}, 1)); kind != Failed ||
		len(got) != before {
		t.Fatalf("too large: %v", kind)
	}
}

func TestIphonesRegisterMoveBetweenUsersAndGoWithTheirTokenOrSession(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ada, adaTok := f.member("ada")
		token := strings.Repeat("AB", 32)

		status, record := f.device(f.ownerTok, token)
		if status != 200 || record["label"] != "iPhone" || record["id"] == nil || record["created_at"] == nil ||
			len(record) != 3 {
			t.Fatalf("register: %d %v", status, record)
		}
		if got := f.deviceTokens(f.owner); len(got) != 1 || got[0] != strings.Repeat("ab", 32) {
			t.Fatalf("stored %v", got)
		}
		for _, bad := range []string{"abc", strings.Repeat("zz", 32)} {
			status, body := f.call("POST", "/api/v1/push/devices", f.ownerTok, map[string]any{"token": bad, "label": "x"})
			if status != 422 || body.(map[string]any)["code"] != "invalid_device" ||
				body.(map[string]any)["instance"] != "/api/v1/push/devices" {
				t.Fatalf("bad token %q: %d %v", bad, status, body)
			}
		}
		if status, _ := f.call("POST", "/api/v1/push/devices", f.ownerTok, map[string]any{"token": token}); status != 400 {
			t.Fatalf("no label: %d", status)
		}
		if status, _ := f.call("POST", "/api/v1/push/devices", "nope", map[string]any{"token": token, "label": "x"}); status != 401 {
			t.Fatalf("no session: %d", status)
		}

		// The same phone signs in as ada: the row moves, with the same id.
		_, moved := f.device(adaTok, token)
		if moved["id"] != record["id"] || len(f.deviceTokens(f.owner)) != 0 || len(f.deviceTokens(ada)) != 1 {
			t.Fatalf("moved %v", moved)
		}
		// Another user's token: nothing happens.
		if status, _ := f.call("DELETE", "/api/v1/push/devices", f.ownerTok, map[string]any{"token": token}); status != 204 ||
			len(f.deviceTokens(ada)) != 1 {
			t.Fatalf("delete of another user's token: %d", status)
		}
		if status, _ := f.call("DELETE", "/api/v1/push/devices", adaTok, map[string]any{"token": strings.ToUpper(token)}); status != 204 ||
			len(f.deviceTokens(ada)) != 0 {
			t.Fatalf("delete by body: %d", status)
		}
		f.device(adaTok, token)
		status, body := f.call("DELETE", "/api/v1/push/devices/nothex", adaTok, nil)
		if status != 422 || body.(map[string]any)["instance"] != "/api/v1/push/devices/{token}" {
			t.Fatalf("bad path token: %d %v", status, body)
		}
		if status, _ := f.call("DELETE", "/api/v1/push/devices/"+token, adaTok, nil); status != 204 || len(f.deviceTokens(ada)) != 0 {
			t.Fatalf("delete by path: %d", status)
		}

		// The newest twenty stay.
		for n := range MaxSubscriptions + 2 {
			f.device(f.ownerTok, strings.Repeat("c", 30)+string(rune('a'+n/16))+string("0123456789abcdef"[n%16]))
		}
		if got := f.deviceTokens(f.owner); len(got) != MaxSubscriptions || got[0] != strings.Repeat("c", 30)+"a2" {
			t.Fatalf("kept %v", got)
		}
	})
}

func TestIphonesGetEveryPushWithTheBadgeAndABadgeOnlyPushWhenItChanged(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		phones := &fakeDevices{}
		f.push.SetDeviceSender(phones)
		phone := strings.Repeat("ab", 32)
		f.device(f.ownerTok, phone)
		f.subscribe(f.ownerTok, "https://fcm.googleapis.com/fcm/send/one")
		general := f.conversation("public", "badge", map[id.ID]string{f.owner: "all"})
		f.exec("UPDATE chat_conversations SET message_count = 3 WHERE id = $1", general.conversation)

		notify := func(kind Kind) {
			t.Helper()
			if err := f.push.Notify(ctx, f.owner, kind, testNotice()); err != nil {
				t.Fatal(err)
			}
		}
		notify(DirectMessages)
		got := phones.take()
		if len(got) != 1 || got[0].token != phone || got[0].user != f.owner || got[0].badge != 3 || got[0].notice == nil ||
			got[0].notice.Tag != "chat:1" || len(f.sender.take()) != 1 {
			t.Fatalf("push %v", got)
		}
		// An active tab: no browser push, the iPhone still gets it.
		tab := live.Of(database).Connect(f.ws, f.owner, false, live.DefaultStatus())
		notify(DirectMessages)
		if got := phones.take(); len(got) != 1 || len(f.sender.take()) != 0 {
			t.Fatalf("at a tab: %v", got)
		}
		live.Of(database).Disconnect(f.ws, tab.ID, f.owner)

		// A badge-only push goes only when the badge changed.
		if n, err := f.push.UpdateBadge(ctx, f.owner); err != nil || n != 0 || len(phones.take()) != 0 {
			t.Fatalf("unchanged badge: %d %v", n, err)
		}
		f.exec("UPDATE chat_members SET read_count = 3 WHERE conversation_id = $1", general.conversation)
		if n, err := f.push.UpdateBadge(ctx, f.owner); err != nil || n != 1 {
			t.Fatalf("changed badge: %d %v", n, err)
		}
		if got := phones.take(); len(got) != 1 || got[0].notice != nil || got[0].badge != 0 {
			t.Fatalf("badge only %v", got)
		}
		// A kind the user turned off: not shown, the badge still goes when it changed.
		f.exec("INSERT INTO notification_prefs (user_id, direct_messages, chat_mentions, thread_replies, "+
			"channel_messages, task_assigned, mentions, updated_at) VALUES ($1, 0, 1, 1, 1, 1, 1, 1)", f.owner)
		f.exec("UPDATE chat_conversations SET message_count = 4 WHERE id = $1", general.conversation)
		notify(DirectMessages)
		if got := phones.take(); len(got) != 1 || got[0].notice != nil || got[0].badge != 1 || len(f.sender.take()) != 0 {
			t.Fatalf("held back: %v", got)
		}
		notify(DirectMessages)
		if got := phones.take(); len(got) != 0 {
			t.Fatalf("held back, same badge: %v", got)
		}
		// The session ended: nothing goes to its iPhone.
		f.exec("UPDATE sessions SET revoked_at = 1 WHERE user_id = $1", f.owner)
		notify(ChatMentions)
		if got := phones.take(); len(got) != 0 {
			t.Fatalf("revoked session: %v", got)
		}
	})
}

func TestADeadIphoneGoesAndOneThatKeepsFailingGoesAfterFiveTries(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		phones := &fakeDevices{}
		f.push.SetDeviceSender(phones)
		dead, refused, busyOnce := "dead"+strings.Repeat("0", 60), "bad"+strings.Repeat("0", 61), "b0"+strings.Repeat("1", 62)
		f.exec("INSERT INTO push_devices (id, user_id, session_id, token, label, created_at, failures) VALUES "+
			"($1, $2, $3, $4, 'a', 1, 0), ($5, $2, $3, $6, 'b', 1, 0), ($7, $2, $3, $8, 'c', 1, 3)",
			id.New(), f.owner, f.sessionOf(f.owner), dead, id.New(), refused, id.New(), busyOnce)
		for range 2 {
			if _, err := f.push.Push(ctx, f.owner, testNotice()); err != nil {
				t.Fatal(err)
			}
		}
		if got := phones.take(); len(got) != 2 || got[0].token != busyOnce {
			t.Fatalf("sent %v", got)
		}
		var failures []int64
		rows, _ := database.Pool().Query("SELECT failures FROM push_devices ORDER BY token")
		for rows.Next() {
			var n int64
			_ = rows.Scan(&n)
			failures = append(failures, n)
		}
		rows.Close()
		// The dead one went; the busy one took it on the second try (its count is back at 0); the refused one counts.
		if got := f.deviceTokens(f.owner); len(got) != 2 || failures[0] != 0 || failures[1] != 2 {
			t.Fatalf("left %v %v", got, failures)
		}
		for range 3 {
			_, _ = f.push.Push(ctx, f.owner, testNotice())
		}
		if got := f.deviceTokens(f.owner); len(got) != 1 || got[0] != busyOnce {
			t.Fatalf("after five failures %v", got)
		}
	})
}

func TestTheBadgeCountsUnreadChatAndTheInboxAsTheAppShowsThem(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ada, adaTok := f.member("ada")
		badge := func(token string) float64 {
			t.Helper()
			status, body := f.call("GET", "/api/v1/push/badge", token, nil)
			if status != 200 {
				t.Fatalf("badge %d %v", status, body)
			}
			return body.(map[string]any)["count"].(float64)
		}
		if n := badge(adaTok); n != 0 {
			t.Fatalf("empty %v", n)
		}
		all := f.conversation("public", "all", map[id.ID]string{ada: "all"})
		mentions := f.conversation("public", "mentions", map[id.ID]string{ada: "mentions"})
		muted := f.conversation("public", "muted", map[id.ID]string{ada: "muted"})
		ours := []any{all.conversation, mentions.conversation, muted.conversation}
		f.exec("UPDATE chat_conversations SET message_count = 10 WHERE id IN ($1, $2, $3)", ours...)
		f.exec("UPDATE chat_members SET read_count = 4, mention_count = 2, broadcast_count = 1 "+
			"WHERE user_id = $1 AND conversation_id IN ($2, $3, $4)", append([]any{ada}, ours...)...)
		// all: 10 - 4; mentions: 2 + 1; muted: the mentions only.
		if n := badge(adaTok); n != 6+3+2 {
			t.Fatalf("chat %v", n)
		}
		f.exec("UPDATE chat_conversations SET archived_at = 1 WHERE id IN ($1, $2, $3)", all.conversation,
			mentions.conversation, muted.conversation)
		task := f.task("Ship", false)
		f.notification(ada, "task_assigned", &task)
		f.exec("INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_user_id, kind, "+
			"chat_conversation_id, chat_message_id, dedupe_key, created_at) "+
			"VALUES ($1, $2, $3, $4, 'chat_mentioned', $5, $6, 'chat', 1)",
			id.New(), f.ws, ada, f.owner, all.conversation, all.message(f.owner, "hi", ada).ID)
		f.notification(ada, "task_assigned", id.Ptr(f.task("Secret", true)))
		read := f.notification(ada, "task_assigned", &task)
		f.exec("UPDATE notifications SET read_at = 1 WHERE id = $1", read)
		// One unread task notice; not the chat mention (chat counts it), the private task, or the read one.
		if n := badge(adaTok); n != 1 {
			t.Fatalf("inbox %v", n)
		}
		// A guest has no inbox.
		f.exec("UPDATE memberships SET role = 'guest' WHERE user_id = $1", ada)
		if n := badge(adaTok); n != 0 {
			t.Fatalf("guest %v", n)
		}
		if status, _ := f.call("GET", "/api/v1/push/badge", "nope", nil); status != 401 {
			t.Fatalf("no session %d", status)
		}
	})
}

// The upstream phone routes are not served: they answer as any unknown route.
func TestUpstreamPhoneRoutesAreNotServed(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		for _, route := range []string{"GET /api/v1/push/apns", "POST /api/v1/push/fcm", "DELETE /api/v1/push/apns/x"} {
			method, path, _ := strings.Cut(route, " ")
			request := httptest.NewRequest(method, path, strings.NewReader("{}"))
			request.Header.Set("Authorization", "Bearer "+f.ownerTok)
			response := httptest.NewRecorder()
			f.router.ServeHTTP(response, request)
			if response.Code != 404 {
				t.Errorf("%s: %d", route, response.Code)
			}
		}
	})
}
