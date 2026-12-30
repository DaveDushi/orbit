package agent_test

// The team agent's spoken answer in a huddle (huddle_answer.go): one Messages call on the workspace key with web
// search as its only tool, the team's and the agent's instructions after the huddle's rules, the answer text after the
// searches, and its cost (tokens and searches) recorded for the team agent in Models & billing.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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

type searcher struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (s *searcher) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(data, &body)
	s.mu.Lock()
	s.bodies = append(s.bodies, body)
	s.mu.Unlock()
	if r.Header.Get("X-Api-Key") != testKey {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"model":"claude-opus-5-5","stop_reason":"end_turn","usage":{"input_tokens":1000,`+
		`"output_tokens":50,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"server_tool_use":{"web_search_requests":1}},`+
		`"content":[{"type":"text","text":"Let me check."},{"type":"server_tool_use","id":"s1","name":"web_search","input":{"query":"capital of France"}},`+
		`{"type":"web_search_tool_result","tool_use_id":"s1","content":[]},{"type":"text","text":"Paris is "},{"type":"text","text":"the capital."}]}`)
}

func TestTheTeamAgentAnswersInAHuddleWithWebSearchOnly(t *testing.T) {
	fake := &searcher{}
	anthropic := httptest.NewServer(fake)
	t.Cleanup(anthropic.Close)
	t.Setenv("ORBIT_AGENT_ANTHROPIC_URL", anthropic.URL)
	testdb.EachBackendNamed(t, "go_huddle_answer_", func(t *testing.T, database *db.Database) {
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
		nora := testdb.User(t, database, "nora@example.com")
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		exec("INSERT INTO agent_profiles (id, workspace_id, user_id, instructions, created_at, updated_at) "+
			"VALUES ($1, $2, $3, 'Keep it friendly.', 1, 1)", id.New(), workspace, nora)
		exec("INSERT INTO agent_team_instructions (workspace_id, body, updated_at) VALUES ($1, 'We sell bottles.', 1)", workspace)

		// No key: no call.
		if _, err := service.AnswerInHuddle(ctx, workspace, owner, nora, "RULES", "PROMPT"); err != agent.ErrNoDecider {
			t.Fatalf("without a key: %v", err)
		}
		if status, body := c.call("PUT", "/api/v1/workspaces/"+workspace.String()+"/agent/model-access",
			testdb.Session(t, database, owner), map[string]any{"api_key": testKey, "model": "claude-opus-5-5"}); status != 200 {
			t.Fatalf("set the key: %d %v", status, body)
		}
		fake.mu.Lock()
		fake.bodies = nil
		fake.mu.Unlock()

		answer, err := service.AnswerInHuddle(ctx, workspace, owner, nora, "RULES", "PROMPT")
		if err != nil || answer.Text != "Paris is the capital." {
			t.Fatalf("answer: %+v %v", answer, err)
		}
		// 1,000 input tokens at $4/M + 50 output at $20/M = 5,000 micro-dollars, and one search ($0.01).
		if answer.CostMicros != 5000+10000 {
			t.Fatalf("cost: %d", answer.CostMicros)
		}
		fake.mu.Lock()
		body := fake.bodies[0]
		fake.mu.Unlock()
		tools := body["tools"].([]any)
		if len(tools) != 1 || tools[0].(map[string]any)["type"] != "web_search_20260209" || tools[0].(map[string]any)["max_uses"] != float64(2) {
			t.Fatalf("tools: %v", tools)
		}
		system := body["system"].([]any)[0].(map[string]any)["text"].(string)
		if !strings.HasPrefix(system, "RULES") || !strings.Contains(system, "We sell bottles.") || !strings.Contains(system, "Keep it friendly.") ||
			strings.Index(system, "We sell bottles.") < strings.Index(system, "RULES") {
			t.Fatalf("system: %q", system)
		}
		if body["model"] != "claude-opus-5-5" || body["messages"].([]any)[0].(map[string]any)["content"] != "PROMPT" {
			t.Fatalf("request: %v", body)
		}
		var agentID, userID string
		if err := database.Pool().QueryRowContext(ctx, "SELECT agent_user_id, user_id FROM agent_model_usage WHERE workspace_id = $1",
			workspace).Scan(&agentID, &userID); err != nil || agentID != nora.String() || userID != owner.String() {
			t.Fatalf("usage row: %s %s %v", agentID, userID, err)
		}
	})
}
