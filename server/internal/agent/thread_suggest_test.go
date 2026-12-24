package agent_test

// The related-messages check with the workspace's Anthropic key (thread_suggest.go, decide.go): one forced strict
// tool call, thinking off, the question cached; the answer's ids checked against the candidates; the threshold; the
// cost in the workspace's model use; the fallback without a key.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// decider is a fake Anthropic Messages API that answers a decision with `answer` as the tool's input.
type decider struct {
	mu     sync.Mutex
	bodies []map[string]any
	answer string
}

func (d *decider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(data, &body)
	d.mu.Lock()
	d.bodies = append(d.bodies, body)
	answer := d.answer
	d.mu.Unlock()
	if r.Header.Get("X-Api-Key") != testKey {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"model":"claude-haiku-5-5","stop_reason":"tool_use","usage":{"input_tokens":200,`+
		`"output_tokens":60,"cache_read_input_tokens":700,"cache_creation_input_tokens":0},"content":[{"type":"tool_use",`+
		`"name":"related_messages","input":`+answer+`}]}`)
}

func TestThreadSuggestionsDecideWithTheWorkspaceKey(t *testing.T) {
	fake := &decider{}
	anthropic := httptest.NewServer(fake)
	t.Cleanup(anthropic.Close)
	t.Setenv("ORBIT_AGENT_ANTHROPIC_URL", anthropic.URL)
	testdb.EachBackendNamed(t, "go_tsd_", func(t *testing.T, database *db.Database) {
		fake.mu.Lock()
		fake.bodies = nil
		fake.mu.Unlock()
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: chat.NewStore(database), AppKey: &appKey, PublicOrigin: "https://orbit.test"})
		agent.Register(router, service)
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}
		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		if _, err := agent.EnsureBot(ctx, database); err != nil {
			t.Fatal(err)
		}

		a, b, lunch := id.New(), id.New(), id.New()
		input := chat.ThreadSuggestInput{WorkspaceID: workspace, UserID: owner,
			Thread: []chat.SuggestionLine{{ID: id.New(), Author: "Ana", Body: "Ship on Friday?"}},
			Candidates: []chat.SuggestionLine{{ID: a, Author: "Ben", Body: "Friday works", Minutes: 3,
				Quotes: "Ana: Ship on Friday?", InThread: true},
				{ID: lunch, Author: "Cleo", Body: "Lunch?", Minutes: 4}, {ID: b, Author: "Orbit (agent)", Body: "Notes tonight", Minutes: 90}}}

		// No key: the fallback (the sidecar, unreachable here) suggests nothing, and Anthropic gets no call.
		if _, err := service.SuggestThreadMessages(ctx, input); err != chat.ErrSuggestionsOff || len(fake.bodies) != 0 {
			t.Fatalf("without a key: %v, %d calls", err, len(fake.bodies))
		}

		ownerToken := testdb.Session(t, database, owner)
		if status, body := c.call("PUT", "/api/v1/workspaces/"+workspace.String()+"/agent/model-access", ownerToken,
			map[string]any{"api_key": testKey, "model": "claude-opus-5-5"}); status != 200 {
			t.Fatalf("set the key: %d %v", status, body)
		}

		// m1 related and sure, m2 not related, m3 related but below the default threshold (0.5).
		fake.answer = `{"decisions":[{"id":"m1","related":true,"confidence":0.92},` +
			`{"id":"m2","related":false,"confidence":0.9},{"id":"m3","related":true,"confidence":0.45}]}`
		ids, err := service.SuggestThreadMessages(ctx, input)
		if err != nil || !slices.Equal(ids, []id.ID{a}) {
			t.Fatalf("suggestions: %v %v", ids, err)
		}
		// The threshold is a setting.
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_model_settings (id, thread_suggest_threshold, "+
			"updated_at) VALUES (1, 40, 0) ON CONFLICT (id) DO UPDATE SET thread_suggest_threshold = 40"); err != nil {
			t.Fatal(err)
		}
		if ids, err := service.SuggestThreadMessages(ctx, input); err != nil || !slices.Equal(ids, []id.ID{a, b}) {
			t.Fatalf("suggestions at 0.4: %v %v", ids, err)
		}

		// The request: Haiku, thinking off, no temperature, one strict tool forced, the question cached, the state last.
		body := fake.bodies[0]
		tools, _ := body["tools"].([]any)
		tool, _ := tools[0].(map[string]any)
		system, _ := body["system"].([]any)
		cached, _ := system[0].(map[string]any)
		messages, _ := body["messages"].([]any)
		last, _ := messages[len(messages)-1].(map[string]any)
		if body["model"] != "claude-haiku-5-5" || body["thinking"].(map[string]any)["type"] != "disabled" ||
			body["temperature"] != nil || tool["strict"] != true ||
			body["tool_choice"].(map[string]any)["name"] != "related_messages" || cached["cache_control"] == nil ||
			last["role"] != "user" {
			t.Fatalf("request: %v", body)
		}
		// The state: each candidate with its short id, its time after the root, its author and what it quotes.
		if state, _ := last["content"].(string); !strings.Contains(state, "- [m1] (+3 min) Ben: Friday works\n"+
			"  (quotes a thread message: Ana: Ship on Friday?)\n") || !strings.Contains(state, "- [m3] (+90 min) Orbit (agent): Notes tonight") {
			t.Fatalf("state: %s", state)
		}
		// The candidates' ids are a fixed enum (m1…m50): the model cannot invent one, and the schema stays cached.
		schema, _ := json.Marshal(tool["input_schema"])
		if !strings.Contains(string(schema), `"enum":["m1","m2","m3"`) || !strings.Contains(string(schema), `"m50"]`) {
			t.Fatalf("schema: %s", schema)
		}

		// A wrong answer (an id that is no candidate, a missing one, a confidence above 1) suggests nothing.
		for _, wrong := range []string{
			`{"decisions":[{"id":"m1","related":true,"confidence":0.9},{"id":"m2","related":false,"confidence":0.9},{"id":"m9","related":true,"confidence":0.9}]}`,
			`{"decisions":[{"id":"m1","related":true,"confidence":0.9}]}`,
			`{"decisions":[{"id":"m1","related":true,"confidence":1.5},{"id":"m2","related":false,"confidence":0.9},{"id":"m3","related":true,"confidence":0.9}]}`,
		} {
			fake.answer = wrong
			if _, err := service.SuggestThreadMessages(ctx, input); err != chat.ErrSuggestionsOff {
				t.Fatalf("answer %s: %v", wrong, err)
			}
		}

		// Each check counts in the workspace's model use, for the person, on Haiku: 200 × 0.10 + 60 × 0.50 + 700 × 0.01
		// micro-dollars = 57.
		var requests, cost int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT requests, cost_micros FROM agent_model_usage "+
			"WHERE workspace_id = $1 AND user_id = $2 AND model = 'claude-haiku-5-5'", workspace, owner).
			Scan(&requests, &cost); err != nil || requests != 5 || cost != 5*57 {
			t.Fatalf("usage: %d requests, %d micros, %v", requests, cost, err)
		}
	})
}
