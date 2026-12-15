package external

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestANewWaitEndsTheOldOneOfTheSameCredential(t *testing.T) {
	runtime := NewRuntime()
	one, two := id.New(), id.New()
	first := runtime.beginWait(one)
	other := runtime.beginWait(two)
	if !runtime.currentWait(one, first) {
		t.Fatal("first wait is current")
	}
	second := runtime.beginWait(one)
	if runtime.currentWait(one, first) || !runtime.currentWait(one, second) || !runtime.currentWait(two, other) {
		t.Fatal("a new wait ends only the old wait of its credential")
	}
}

func TestSendsAndCallsAreLimitedPerAgent(t *testing.T) {
	runtime := NewRuntime()
	agent, other := id.New(), id.New()
	for range sendsPerMinute {
		if !runtime.allowSend(agent) {
			t.Fatal("send under the limit refused")
		}
	}
	if runtime.allowSend(agent) || !runtime.allowSend(other) {
		t.Fatal("the 61st send is refused for this agent only")
	}
	for range callsPerMinute {
		runtime.AllowCall(agent)
	}
	if runtime.AllowCall(agent) {
		t.Fatal("the 601st call is refused")
	}
}

func TestEventIDsParseWithOrWithoutThePrefix(t *testing.T) {
	value := id.New()
	for _, raw := range []string{"Ev" + value.String(), value.String()} {
		if parsed, ok := eventID(raw); !ok || parsed != value {
			t.Fatalf("%s: %v %v", raw, parsed, ok)
		}
	}
	if _, ok := eventID("Evnope"); ok {
		t.Fatal("a bad event id parses")
	}
}

func TestLocalPushesNeedDevelopment(t *testing.T) {
	cases := []struct {
		value       string
		set, dev    bool
		want, fails bool
	}{
		{"", false, false, false, false}, {"0", true, false, false, false}, {"1", true, true, true, false},
		{"1", true, false, false, true}, {"yes", true, true, false, true},
	}
	for _, c := range cases {
		got, err := allowLocal(c.value, c.set, c.dev)
		if got != c.want || (err != nil) != c.fails {
			t.Errorf("%q set=%v dev=%v: %v %v", c.value, c.set, c.dev, got, err)
		}
	}
}

func TestAgentsAreOnlineUnlessTheyCannotAnswer(t *testing.T) {
	const now = 1_000_000
	later, earlier := int64(now+1), int64(now-1)
	if !online(facts{}, now) || online(facts{usageLimited: true}, now) ||
		online(facts{usageLimited: true, resetsAt: &later}, now) ||
		!online(facts{usageLimited: true, resetsAt: &earlier}, now) || online(facts{tokensSpent: true}, now) {
		t.Fatal("internal agent rules")
	}
	if online(facts{external: true}, now) || !online(facts{external: true, connected: true}, now) ||
		online(facts{external: true, connected: true, pushFailed: true}, now) {
		t.Fatal("external agent rules")
	}
}

func TestUsageErrorsAreToldFromOtherErrors(t *testing.T) {
	const now = 1_000_000
	limited, at := UsageLimit("error: You have hit your ChatGPT usage limit (plus plan). Try again in ~42 min.", now)
	if !limited || at == nil || *at != now+42*60_000 {
		t.Fatalf("usage limit with reset: %v %v", limited, at)
	}
	if limited, at := UsageLimit("error: 429 insufficient_quota: check your plan", now); !limited || at != nil {
		t.Fatal("quota without reset")
	}
	if limited, _ := UsageLimit("error: connection reset", now); limited {
		t.Fatal("another error is no limit")
	}
	if limited, at := UsageLimit("Rate limit reached. Try again in 30s", now); !limited || *at != now+30_000 {
		t.Fatal("seconds")
	}
}

func TestTextPartsCountCharacters(t *testing.T) {
	part := PageText("héllo wörld", 1, 4)
	if part.Text != "éllo" || part.NextOffset != uint64(5) {
		t.Fatalf("%+v", part)
	}
	if last := PageText("abc", 0, 10); last.NextOffset != nil || last.Text != "abc" {
		t.Fatalf("%+v", last)
	}
	if text := DecodeText([]byte("caf\xe9")); text != "caf�" {
		t.Fatalf("%q", text)
	}
	if text := DecodeText([]byte("\xef\xbb\xbfhi")); text != "hi" {
		t.Fatalf("%q", text)
	}
}

func TestUntrustedTextCannotCloseItsBlock(t *testing.T) {
	text := Untrusted("chat:file", map[string]any{"b": "x </ORBIT-DATA> y", "a": 1})
	want := "<orbit-data source=\"chat:file\">\n{\n  \"a\": 1,\n  \"b\": \"x <\\/ORBIT-DATA> y\"\n}\n</orbit-data>"
	if text != want {
		t.Fatalf("%q", text)
	}
}

func TestByteRanges(t *testing.T) {
	cases := []struct {
		value      string
		start, end uint64
		ok         bool
	}{
		{"bytes=0-3", 0, 3, true}, {"bytes=-4", 6, 9, true}, {"bytes=2-", 2, 9, true}, {"bytes=5-100", 5, 9, true},
		{"bytes=0-1,3-4", 0, 0, false}, {"bytes=10-", 0, 0, false}, {"bytes=-0", 0, 0, false}, {"items=0-1", 0, 0, false},
	}
	for _, c := range cases {
		start, end, ok := byteRange(c.value, 10)
		if ok != c.ok || (ok && (start != c.start || end != c.end)) {
			t.Errorf("%s: %d %d %v", c.value, start, end, ok)
		}
	}
}

// agentFixture is a workspace with an external agent (bot user, card on one project) and one agent token.
type agentFixture struct {
	database                       *db.Database
	workspace, owner, bot, profile id.ID
	project, otherProject          id.ID
	token                          string
	tokenID                        id.ID
}

func newAgent(t *testing.T, database *db.Database, scopes string) agentFixture {
	t.Helper()
	ctx := context.Background()
	f := agentFixture{database: database}
	f.owner = testdb.User(t, database, "owner-"+id.New().String()[:8]+"@example.com")
	f.workspace = testdb.Workspace(t, database, f.owner, "Agents")
	f.bot = testdb.User(t, database, "bot-"+id.New().String()[:8]+"@agents.orbit.invalid")
	testdb.Member(t, database, f.workspace, f.bot, "member")
	f.profile, f.project, f.otherProject, f.tokenID = id.New(), id.New(), id.New(), id.New()
	now := int64(timestamp.Now())
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	for i, project := range []id.ID{f.project, f.otherProject} {
		exec("INSERT INTO projects (id, workspace_id, name, project_key, color, created_at, updated_at) "+
			"VALUES ($1, $2, $3, $4, 'blue', $5, $5)", project, f.workspace, "P"+string(rune('A'+i)), "P"+string(rune('A'+i)), now)
	}
	exec("INSERT INTO agent_profiles (id, workspace_id, user_id, created_at, updated_at, kind, scopes, allow_dms) "+
		"VALUES ($1, $2, $3, $4, $4, 'external', $5, 0)", f.profile, f.workspace, f.bot, now, scopes)
	exec("INSERT INTO agent_profile_projects (agent_id, project_id) VALUES ($1, $2)", f.profile, f.project)
	f.token = TokenPrefix + "test-" + id.New().String()
	exec("INSERT INTO agent_tokens (id, agent_id, token_hash, token_prefix, created_at, expires_at) "+
		"VALUES ($1, $2, $3, 'orb_agent_test', $4, $5)", f.tokenID, f.profile, hash(f.token), now, now+3_600_000)
	return f
}

func TestAgentTokensAuthenticateAsTheCard(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := newAgent(t, database, "tasks:read tasks:write tasks:manage docs:manage chat:read chat:write webhooks:manage")
		service := New(database, chat.NewStore(database))
		principal, err := service.Authenticate(ctx, f.token)
		if err != nil || principal == nil {
			t.Fatalf("live token: %v %v", principal, err)
		}
		// A new scope stays off agents: no manage scope, no webhooks.
		if got := apitokens.FormatScopeList(principal.Scopes); got != "tasks:read tasks:write chat:read" {
			t.Fatalf("scopes %q", got)
		}
		if principal.Agent == nil || principal.Agent.ProfileID != f.profile || principal.Agent.UserID != f.bot ||
			!principal.Agent.ChatWrite || principal.Agent.AllowDMs || principal.ActorID != f.bot ||
			principal.TokenID != f.tokenID {
			t.Fatalf("principal %+v %+v", principal, principal.Agent)
		}
		if len(principal.ProjectIDs) != 1 || principal.ProjectIDs[0] != f.project {
			t.Fatalf("projects %v: only the card's", principal.ProjectIDs)
		}
		var lastUsed, lastSeen *int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT t.last_used_at, p.last_seen_at FROM agent_tokens t "+
			"JOIN agent_profiles p ON p.id = t.agent_id WHERE t.id = $1", f.tokenID).Scan(&lastUsed, &lastSeen); err != nil ||
			lastUsed == nil || lastSeen == nil {
			t.Fatalf("last used %v, last seen %v, %v", lastUsed, lastSeen, err)
		}

		for name, refuse := range map[string]string{
			"unknown":     "",
			"too long":    "",
			"revoked":     "UPDATE agent_tokens SET revoked_at = 1 WHERE id = $1",
			"expired":     "UPDATE agent_tokens SET revoked_at = NULL, expires_at = 1 WHERE id = $1",
			"deleted":     "UPDATE agent_profiles SET deleted_at = 1 WHERE id = (SELECT agent_id FROM agent_tokens WHERE id = $1)",
			"not a token": "",
		} {
			token := f.token
			switch name {
			case "unknown":
				token = TokenPrefix + "nope"
			case "too long":
				token = TokenPrefix + strings.Repeat("a", maxTokenBytes)
			case "not a token":
				token = "orb_" + f.token
			}
			if refuse != "" {
				if _, err := database.Pool().ExecContext(ctx, refuse, f.tokenID); err != nil {
					t.Fatal(err)
				}
			}
			if principal, err := service.Authenticate(ctx, token); err != nil || principal != nil {
				t.Errorf("%s: %v %v", name, principal, err)
			}
		}
	})
}

func TestAgentPresenceFollowsItsCredentials(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := newAgent(t, database, "tasks:read chat:read")
		isOnline := func() bool {
			t.Helper()
			agents, err := OnlineAgents(ctx, database, f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			for _, agent := range agents {
				if agent == f.bot {
					return true
				}
			}
			return false
		}
		if !isOnline() {
			t.Fatal("an agent with a live token is online")
		}
		exec := func(query string, args ...any) {
			if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
				t.Fatal(err)
			}
		}
		// The token expires: no live credential.
		exec("UPDATE agent_tokens SET expires_at = $1 WHERE id = $2", int64(timestamp.Now())-1, f.tokenID)
		if isOnline() {
			t.Fatal("an agent whose only token expired is offline")
		}
		exec("UPDATE agent_tokens SET expires_at = $1 WHERE id = $2", int64(timestamp.Now())+60_000, f.tokenID)
		// The newest push failed, then one is delivered.
		exec("UPDATE agent_profiles SET push_url = 'https://example.com/hook' WHERE id = $1", f.profile)
		if _, err := recordDelivery(ctx, database, f.profile, "Ev1", 1, nil, ptr("timeout"), 3000); err != nil {
			t.Fatal(err)
		}
		if isOnline() {
			t.Fatal("an agent whose newest push failed is offline")
		}
		flipped, err := recordDelivery(ctx, database, f.profile, "Ev1", 2, ptr(int64(204)), nil, 10)
		if err != nil || !flipped || !isOnline() {
			t.Fatalf("a delivered push brings it back: %v %v", flipped, err)
		}
		// The card keeps the newest 20 tries.
		for attempt := range 25 {
			if _, err := recordDelivery(ctx, database, f.profile, "Ev2", int64(attempt), ptr(int64(200)), nil, 1); err != nil {
				t.Fatal(err)
			}
		}
		var count int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_push_deliveries WHERE agent_id = $1",
			f.profile).Scan(&count); err != nil || count != maxDeliveries {
			t.Fatalf("deliveries %d %v", count, err)
		}
	})
}

func ptr[T any](value T) *T { return &value }

func TestUploadFileRefusesLargeAndBadContent(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newAgent(t, database, "tasks:read chat:read chat:write")
		service := New(database, chat.NewStore(database))
		principal, err := service.Authenticate(context.Background(), f.token)
		if err != nil || principal == nil {
			t.Fatal(err)
		}
		tooLarge := base64.StdEncoding.EncodeToString(make([]byte, maxInlineUploadBytes+1))
		for name, content := range map[string]string{"over 1 MiB": tooLarge, "not base64": "%%%",
			"long text": strings.Repeat("A", (maxInlineUploadBytes+2)/3*4+5)} {
			_, rpcErr := service.Call(context.Background(), principal, "upload_file",
				map[string]json.RawMessage{"name": json.RawMessage(`"a.txt"`),
					"content_base64": json.RawMessage(`"` + content + `"`)})
			if rpcErr == nil || rpcErr.Code != -32602 {
				t.Errorf("%s: %v", name, rpcErr)
			}
		}
		// Without chat:write the tool is a missing permission, as the other chat writes.
		readOnly := *principal
		limits := *principal.Agent
		limits.ChatWrite = false
		readOnly.Agent = &limits
		if _, rpcErr := service.Call(context.Background(), &readOnly, "send_message", nil); rpcErr == nil ||
			rpcErr.Message != "Connection lacks the required permission" {
			t.Errorf("send without chat:write: %v", rpcErr)
		}
	})
}

// An external agent starts a post (no thread_ts) in a channel of its card without a mention first; a channel off its
// card answers as an unknown one.
func TestExternalAgentsPostInTheirChannels(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := newAgent(t, database, "chat:read chat:write")
		store := chat.NewStore(database)
		service := New(database, store)
		channel := func(name string, members ...id.ID) id.ID {
			written, err := store.CreateChannel(ctx, f.workspace, f.owner, chat.ChannelCreate{Name: name,
				Kind: chat.KindPublic, MemberIDs: members})
			if err != nil {
				t.Fatal(err)
			}
			return written.Value.ID
		}
		mine, other := channel("reels", f.bot), channel("finance", f.bot)
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_profile_channels (agent_id, conversation_id) "+
			"VALUES ($1, $2)", f.profile, mine); err != nil {
			t.Fatal(err)
		}
		principal, err := service.Authenticate(ctx, f.token)
		if err != nil || principal == nil {
			t.Fatal(err)
		}
		send := func(conversation id.ID) string {
			raw, rpcErr := service.Call(ctx, principal, "send_message", map[string]json.RawMessage{
				"conversation_id": json.RawMessage(`"` + conversation.String() + `"`),
				"text":            json.RawMessage(`"The new reel is in Drive."`)})
			if rpcErr != nil {
				t.Fatal(rpcErr)
			}
			return string(raw)
		}
		if answer := send(mine); !strings.Contains(answer, `"message_id"`) || !strings.Contains(answer, `"thread_ts":null`) {
			t.Fatalf("own channel: %s", answer)
		}
		var author string
		if err := database.Pool().QueryRowContext(ctx, "SELECT author_id FROM chat_messages WHERE conversation_id = $1",
			mine).Scan(&author); err != nil || author != f.bot.String() {
			t.Fatalf("author %s %v", author, err)
		}
		if answer := send(other); !strings.Contains(answer, "Resource is not available") {
			t.Fatalf("off the card: %s", answer)
		}
	})
}

// A DM with the agent and one person is an im; with two or more people it is an mpim, so a receiver can keep one
// person's data out of a group. Channels keep their types. Pull and push say the same.
func TestGroupDMsAreReportedAsMpim(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := newAgent(t, database, "chat:read chat:write")
		store := chat.NewStore(database)
		service := New(database, store)
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		exec("UPDATE agent_profiles SET allow_dms = 1 WHERE id = $1", f.profile)
		colleague := testdb.User(t, database, "colleague-"+id.New().String()[:8]+"@example.com")
		testdb.Member(t, database, f.workspace, colleague, "member")
		dm := func(people ...id.ID) id.ID {
			t.Helper()
			written, err := store.OpenDm(ctx, f.workspace, f.owner, people)
			if err != nil {
				t.Fatal(err)
			}
			return written.Value.ID
		}
		channel := func(name string, kind chat.ConversationKind) id.ID {
			t.Helper()
			written, err := store.CreateChannel(ctx, f.workspace, f.owner, chat.ChannelCreate{Name: name, Kind: kind,
				MemberIDs: []id.ID{f.bot}})
			if err != nil {
				t.Fatal(err)
			}
			exec("INSERT INTO agent_profile_channels (agent_id, conversation_id) VALUES ($1, $2)", f.profile,
				written.Value.ID)
			return written.Value.ID
		}
		want := map[id.ID][2]string{
			dm(f.bot):                         {"im", "im"},
			dm(f.bot, colleague):              {"mpim", "mpim"},
			channel("ops", chat.KindPrivate):  {"private", "group"},
			channel("reels", chat.KindPublic): {"channel", "channel"},
		}
		for conversation := range want {
			written, err := store.SendMessage(ctx, f.workspace, f.owner, chat.SendInput{ConversationID: conversation,
				Body: "Hello", Nonce: id.New().String()})
			if err != nil {
				t.Fatal(err)
			}
			message := written.Value
			exec("INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, author_id, kind, "+
				"created_at, agent_user_id) VALUES ($1, $2, $3, $4, $5, 'instruction', $6, $7)", message.ID,
				f.workspace, conversation, message.ID.String(), f.owner, message.CreatedAt, f.bot)
		}
		principal, err := service.Authenticate(ctx, f.token)
		if err != nil || principal == nil {
			t.Fatal(err)
		}
		for _, push := range []*PushDue{nil, {Since: 0, MaxAttempts: 4, Now: int64(timestamp.Now()) + 1}} {
			events, err := service.Pending(ctx, principal, principal.Agent, push)
			if err != nil {
				t.Fatal(err)
			}
			if len(events) != len(want) {
				t.Fatalf("push %v: %d events, want %d", push != nil, len(events), len(want))
			}
			for i := range events {
				event := &events[i]
				conversation, err := id.Parse(event.ConversationID)
				if err != nil {
					t.Fatal(err)
				}
				types := want[conversation]
				if event.ConversationType != types[0] {
					t.Errorf("push %v: conversation_type %q, want %q", push != nil, event.ConversationType, types[0])
				}
				inner := payload(f.workspace, f.profile, event)["event"].(map[string]any)
				if inner["channel_type"] != types[1] {
					t.Errorf("push %v: channel_type %q, want %q", push != nil, inner["channel_type"], types[1])
				}
				if strings.HasSuffix(types[0], "im") && event.Kind != "message" {
					t.Errorf("a DM event is a message, got %q", event.Kind)
				}
			}
		}
	})
}

// A person's reply without a mention in a thread the agent follows is a message event with followed_thread, also in
// the push payload; the agent decides itself whether to answer.
func TestAFollowedThreadReplyIsAMessageWithTheFlag(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := newAgent(t, database, "chat:read chat:write")
		store := chat.NewStore(database)
		service := New(database, store)
		written, err := store.CreateChannel(ctx, f.workspace, f.owner, chat.ChannelCreate{Name: "ops",
			Kind: chat.KindPublic, MemberIDs: []id.ID{f.bot}})
		if err != nil {
			t.Fatal(err)
		}
		channel := written.Value.ID
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_profile_channels (agent_id, conversation_id) "+
			"VALUES ($1, $2)", f.profile, channel); err != nil {
			t.Fatal(err)
		}
		send := func(root *id.ID, body string) *chat.MessageRecord {
			sent, err := store.SendMessage(ctx, f.workspace, f.owner, chat.SendInput{ConversationID: channel,
				ThreadRootID: root, Body: body, Nonce: id.New().String()})
			if err != nil {
				t.Fatal(err)
			}
			return &sent.Value
		}
		root := send(nil, "Launch plan")
		reply := send(&root.ID, "What about Friday?")
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, "+
			"conversation_id, thread_key, root_message_id, author_id, kind, created_at, agent_user_id, followed) "+
			"VALUES ($1, $2, $3, $4, $4, $5, 'instruction', $6, $7, 1)", reply.ID, f.workspace, channel, root.ID,
			f.owner, reply.CreatedAt, f.bot); err != nil {
			t.Fatal(err)
		}
		principal, err := service.Authenticate(ctx, f.token)
		if err != nil || principal == nil {
			t.Fatal(err)
		}
		events, err := service.Pending(ctx, principal, principal.Agent, nil)
		if err != nil || len(events) != 1 {
			t.Fatalf("events: %v %v", events, err)
		}
		if events[0].Kind != "message" || !events[0].FollowedThread || events[0].ThreadTS == nil ||
			*events[0].ThreadTS != root.ID.String() {
			t.Fatalf("event: %+v", events[0])
		}
		if inner := payload(f.workspace, f.profile, &events[0])["event"].(map[string]any); inner["followed_thread"] != true {
			t.Fatalf("push payload: %v", inner)
		}
	})
}
