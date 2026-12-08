package agent_test

// Workspace agents (model_access.go): the key (stored sealed, never shown, never audited), who may set it, the
// proxy's choice of credential per card, the requesting person's access, the budget stop and its notice, usage per
// person and agent, and approvals by the person who asked.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/agent/external"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

const testKey = "sk-ant-api03-secret-test-key-0123456789-WXYZ"

// standIn is a fake Anthropic: it records what it got and answers with a short stream.
type standIn struct {
	mu    sync.Mutex
	calls []*http.Request
	// page: answer model calls with a gateway's HTML error page.
	page bool
}

func (s *standIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.calls = append(s.calls, r.Clone(context.Background()))
	s.mu.Unlock()
	if r.URL.Path == "/v1/models" {
		if r.Header.Get("X-Api-Key") != testKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
		return
	}
	s.mu.Lock()
	page := s.page
	s.mu.Unlock()
	if page {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "<html><head><title>503 Service Unavailable</title></head><body>nginx</body></html>")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\","+
		"\"usage\":{\"input_tokens\":12,\"output_tokens\":1,\"cache_read_input_tokens\":100}}}\n\n"+
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":"+
		"\"text_delta\",\"text\":\"Hello from the stand-in\"}}\n\n"+
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":7}}\n\n"+
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
}

func (s *standIn) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *standIn) last() *http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[len(s.calls)-1]
}

// proxyCall is a model call as the sidecar makes it.
func proxyCall(t *testing.T, server *httptest.Server, bearer, session string) (int, string) {
	t.Helper()
	request, _ := http.NewRequest("POST", server.URL+agent.AnthropicProxyPath+"?beta=true",
		strings.NewReader(`{"model":"claude-opus-5-5","stream":true,"max_tokens":100,"messages":[]}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Anthropic-Version", "2023-06-01")
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	request.Header.Set("X-Api-Key", session)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(body)
}

func rawCall(t *testing.T, server *httptest.Server, method, path, token string, body any) (int, string) {
	t.Helper()
	encoded, _ := json.Marshal(body)
	request, _ := http.NewRequest(method, server.URL+path, bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	text, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(text)
}

func TestUsageCountAndCost(t *testing.T) {
	opus := agent.AnthropicModels[0]
	// $4 in, $20 out, $0.20 cache read, $5 cache write per million tokens = micro-dollars per token.
	if got := opus.CostMicros(agent.ModelUsage{Input: 12, Output: 7, CacheRead: 100, CacheWrite: 10}); got != 12*4+7*20+20+50 {
		t.Fatalf("opus cost: %d", got)
	}
	var haiku agent.ModelPrice
	for _, model := range agent.AnthropicModels {
		if model.ID == "claude-haiku-5-5" {
			haiku = model
		}
	}
	// Above 100,000 prompt tokens Haiku 5.5 costs $0.50 / $2.50.
	if got := haiku.CostMicros(agent.ModelUsage{Input: 200_000, Output: 1_000}); got != 100_000+2_500 {
		t.Fatalf("haiku long prompt: %d", got)
	}
	if got := haiku.CostMicros(agent.ModelUsage{Input: 10_000, Output: 1_000}); got != 1_000+500 {
		t.Fatalf("haiku short prompt: %d", got)
	}
}

func TestWorkspaceAgents(t *testing.T) {
	fake := &standIn{}
	anthropic := httptest.NewServer(fake)
	t.Cleanup(anthropic.Close)
	t.Setenv("ORBIT_AGENT_ANTHROPIC_URL", anthropic.URL)
	testdb.EachBackendNamed(t, "go_wsa_", func(t *testing.T, database *db.Database) {
		fake.mu.Lock()
		fake.calls = nil
		fake.mu.Unlock()
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test"})
		agent.Register(router, service)
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}

		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		ownerToken := testdb.Session(t, database, owner)
		member := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, workspace, member, "member")
		memberToken := testdb.Session(t, database, member)
		other := testdb.User(t, database, "other@example.com")
		testdb.Member(t, database, workspace, other, "member")
		otherToken := testdb.Session(t, database, other)
		ws := "/api/v1/workspaces/" + workspace.String()
		if status, _ := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil); status != 200 {
			t.Fatal("first poll")
		}

		// The key: owners and admins only.
		if status, _ := c.call("GET", ws+"/agent/model-access", memberToken, nil); status != 403 {
			t.Fatalf("member reads the key settings: %d", status)
		}
		if status, _ := c.call("PUT", ws+"/agent/model-access", memberToken, map[string]any{"api_key": testKey}); status != 403 {
			t.Fatalf("member sets the key: %d", status)
		}
		if status, body := c.call("PUT", ws+"/agent/model-access", ownerToken, map[string]any{"model": "claude-opus-5-5"}); status != 422 {
			t.Fatalf("no key yet: %d %v", status, body)
		}
		if status, _ := c.call("PUT", ws+"/agent/model-access", ownerToken, map[string]any{"api_key": "not a key"}); status != 422 {
			t.Fatalf("bad key: %d", status)
		}
		if status, body := c.call("POST", ws+"/agent/model-access/test", ownerToken, map[string]any{"api_key": "sk-ant-wrong-0123456789abc"}); status != 200 || body["ok"] != false {
			t.Fatalf("test a wrong key: %d %v", status, body)
		}
		status, text := rawCall(t, server, "PUT", ws+"/agent/model-access", ownerToken,
			map[string]any{"api_key": "  " + testKey + " ", "model": "claude-opus-5-5", "budget_usd": 1})
		if status != 200 || strings.Contains(text, "secret-test-key") || !strings.Contains(text, `"key_last4":"WXYZ"`) ||
			!strings.Contains(text, `"budget_usd":1`) {
			t.Fatalf("set key: %d %s", status, text)
		}
		if status, body := c.call("POST", ws+"/agent/model-access/test", ownerToken, nil); status != 200 || body["ok"] != true {
			t.Fatalf("test the stored key: %d %v", status, body)
		}
		// Stored sealed; the audit row has no part of it.
		var sealed []byte
		if err := database.Pool().QueryRowContext(ctx, "SELECT sealed FROM agent_model_keys WHERE workspace_id = $1",
			workspace).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte("secret-test-key")) {
			t.Fatalf("sealed: %v", err)
		}
		var audits int
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_events WHERE action = "+
			"'agent.model_access_updated' AND (metadata_json LIKE '%secret-test%' OR metadata_json LIKE '%WXYZ%')").Scan(&audits); err != nil || audits != 0 {
			t.Fatalf("audit leaks the key: %d %v", audits, err)
		}
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_events WHERE action = "+
			"'agent.model_access_updated'").Scan(&audits); err != nil || audits != 1 {
			t.Fatalf("audit row: %d %v", audits, err)
		}

		// Two agents: one paid by the workspace, one by each person.
		status, card := c.call("POST", ws+"/agents", ownerToken, map[string]any{"name": "Writer", "billing": "workspace"})
		if status != 200 || card["billing"] != "workspace" {
			t.Fatalf("workspace agent: %d %v", status, card)
		}
		writer := id.MustParse(card["user_id"].(string))
		status, card = c.call("POST", ws+"/agents", ownerToken, map[string]any{"name": "Helper"})
		if status != 200 || card["billing"] != "personal" {
			t.Fatalf("personal agent: %d %v", status, card)
		}
		helper := id.MustParse(card["user_id"].(string))
		if status, _ := c.call("POST", ws+"/agents", ownerToken, map[string]any{"name": "Other", "billing": "free"}); status != 422 {
			t.Fatalf("unknown billing: %d", status)
		}
		status, list := c.call("GET", ws+"/agents", memberToken, nil)
		if status != 200 || list["workspace_model"].(map[string]any)["name"] != "Claude Opus 5.5" {
			t.Fatalf("list: %d %v", status, list["workspace_model"])
		}

		// A run of the member with each agent: the member drives it and gets its agent session.
		session := func(token string, driver, agentUser id.ID) string {
			t.Helper()
			status, body := c.call("POST", ws+"/chat/dms", token, map[string]any{"user_ids": []string{agentUser.String()}})
			if status != 200 && status != 201 {
				t.Fatalf("dm: %d %v", status, body)
			}
			dm := body["result"].(map[string]any)["id"].(string)
			thread := agent.AgentThreadKey(&agentUser, id.MustParse(dm)).String()
			if status, _ := c.call("PUT", "/api/internal/agent/threads/"+thread, secret, map[string]any{
				"workspace_id": workspace, "conversation_id": dm, "root_message_id": nil, "status": "running",
				"driver_user_id": driver, "waiting_for_user_id": nil, "agent_user_id": agentUser}); status != 204 {
				t.Fatalf("thread: %d", status)
			}
			status, body = c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": driver,
				"workspace_id": workspace, "agent_user_id": agentUser, "thread_key": thread})
			if status != 200 {
				t.Fatalf("session: %d %v", status, body)
			}
			return body["token"].(string)
		}
		writerSession := session(memberToken, member, writer)
		helperSession := session(memberToken, member, helper)

		// The proxy: the sidecar's secret and a valid agent session only.
		if status, _ := proxyCall(t, server, "", writerSession); status != 401 {
			t.Fatalf("no secret: %d", status)
		}
		if status, text := proxyCall(t, server, secret, "orbit-agent.unknown"); status != 401 ||
			!strings.Contains(text, "authentication_error") {
			t.Fatalf("unknown session: %d %s", status, text)
		}
		// A personal agent's run never uses the workspace's key.
		if status, text := proxyCall(t, server, secret, helperSession); status != 403 || !strings.Contains(text, "permission_error") {
			t.Fatalf("personal agent: %d %s", status, text)
		}
		if fake.count() != 2 { // the two key tests
			t.Fatalf("Anthropic was called for a refused call: %d", fake.count())
		}
		status, text = proxyCall(t, server, secret, writerSession)
		if status != 200 || !strings.Contains(text, "Hello from the stand-in") {
			t.Fatalf("workspace agent: %d %s", status, text)
		}
		upstream := fake.last()
		if upstream.Header.Get("X-Api-Key") != testKey || upstream.Header.Get("Authorization") != "" ||
			upstream.URL.RawQuery != "beta=true" || upstream.Header.Get("Anthropic-Version") != "2023-06-01" {
			t.Fatalf("upstream request: %v %q", upstream.Header, upstream.URL.RawQuery)
		}
		// A gateway's HTML page on Anthropic's side reaches the sidecar as Anthropic's JSON error, same status.
		fake.mu.Lock()
		fake.page = true
		fake.mu.Unlock()
		status, text = proxyCall(t, server, secret, writerSession)
		fake.mu.Lock()
		fake.page = false
		fake.mu.Unlock()
		if status != 503 || strings.Contains(text, "<html") || !strings.Contains(text, `"type":"api_error"`) ||
			!strings.Contains(text, "Anthropic answered 503") {
			t.Fatalf("HTML error page: %d %s", status, text)
		}

		// The use counts for the member and the agent (12 in, 7 out, 100 cache reads: 48 + 140 + 20 micro-dollars).
		waitFor(t, func() bool {
			var cost int64
			err := database.Pool().QueryRowContext(ctx, "SELECT cost_micros FROM agent_model_usage WHERE workspace_id = $1 "+
				"AND user_id = $2 AND agent_user_id = $3", workspace, member, writer).Scan(&cost)
			return err == nil && cost == 208
		})
		status, view := c.call("GET", ws+"/agent/model-access", ownerToken, nil)
		usage := view["usage"].([]any)
		if status != 200 || len(usage) != 1 || usage[0].(map[string]any)["user_name"] == nil ||
			usage[0].(map[string]any)["agent_name"] != "Writer" || usage[0].(map[string]any)["requests"] != float64(1) {
			t.Fatalf("usage view: %d %v", status, view)
		}

		// The requesting person's access: once the member is a guest, their run's calls are refused.
		if _, err := database.Pool().ExecContext(ctx, "UPDATE memberships SET role = 'guest' WHERE user_id = $1 "+
			"AND workspace_id = $2", member, workspace); err != nil {
			t.Fatal(err)
		}
		if status, _ := proxyCall(t, server, secret, writerSession); status != 401 {
			t.Fatalf("guest: %d", status)
		}
		if _, err := database.Pool().ExecContext(ctx, "UPDATE memberships SET role = 'member' WHERE user_id = $1 "+
			"AND workspace_id = $2", member, workspace); err != nil {
			t.Fatal(err)
		}
		// Someone who does not drive a run gets no session for it.
		if status, _ := c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": other,
			"workspace_id": workspace, "agent_user_id": writer}); status != 403 {
			t.Fatalf("a non-driver's session: %d", status)
		}

		// The budget: at 80 % the owners get a notice; at 100 % calls stop before Anthropic.
		if status, _ := c.call("PUT", ws+"/agent/model-access", ownerToken, map[string]any{"budget_usd": 0.01}); status != 200 {
			t.Fatal("budget")
		}
		if err := agent.RecordModelUsage(ctx, database.Pool(), workspace, writer, member, time.UnixMilli(int64(timestamp.Now())).UTC().Format("2006-01"),
			&agent.AnthropicModels[0], agent.ModelUsage{Output: 400}); err != nil { // 8,000 micro-dollars more
			t.Fatal(err)
		}
		if status, _ := proxyCall(t, server, secret, writerSession); status != 200 {
			t.Fatalf("under the budget: %d", status)
		}
		waitFor(t, func() bool {
			var level int64
			err := database.Pool().QueryRowContext(ctx, "SELECT MAX(level) FROM agent_model_budget_notices "+
				"WHERE workspace_id = $1", workspace).Scan(&level)
			return err == nil && level == 80
		})
		calls := fake.count()
		if status, _ := c.call("PUT", ws+"/agent/model-access", ownerToken, map[string]any{"budget_usd": 0}); status != 200 {
			t.Fatal("budget 0")
		}
		if status, text := proxyCall(t, server, secret, writerSession); status != 402 || !strings.Contains(text, "billing_error") {
			t.Fatalf("budget used: %d %s", status, text)
		}
		if fake.count() != calls {
			t.Fatal("a call past the budget reached Anthropic")
		}
		// It shows as offline while the budget is used; the personal agent stays online.
		online, err := external.OnlineAgents(ctx, database, workspace)
		if err != nil || slices.Contains(online, writer) || !slices.Contains(online, helper) {
			t.Fatalf("presence: %v %v", online, err)
		}

		// Approvals stay with the person who asked: another member's "yes" does not approve the member's write.
		status, body := c.call("POST", ws+"/chat/dms", otherToken, map[string]any{"user_ids": []string{member.String()}})
		if status != 200 && status != 201 {
			t.Fatalf("dm: %d %v", status, body)
		}
		dm := body["result"].(map[string]any)["id"].(string)
		subject := agent.ApprovesDrive(workspace.String())
		first, err := agent.Approve(ctx, database, subject, member, dm, nil, "drive_trash", "hash", nil)
		if err != nil || first.Granted {
			t.Fatalf("question: %v %v", first, err)
		}
		if status, _ := c.call("POST", ws+"/chat/conversations/"+dm+"/messages", otherToken,
			map[string]any{"body": "yes", "nonce": "y1"}); status != 200 && status != 201 {
			t.Fatal("other's yes")
		}
		if again, err := agent.Approve(ctx, database, subject, member, dm, nil, "drive_trash", "hash", nil); err != nil || again.Granted {
			t.Fatalf("someone else's yes approved it: %v %v", again, err)
		}
		if status, _ := c.call("POST", ws+"/chat/conversations/"+dm+"/messages", memberToken,
			map[string]any{"body": "yes", "nonce": "y2"}); status != 200 && status != 201 {
			t.Fatal("member's yes")
		}
		if granted, err := agent.Approve(ctx, database, subject, member, dm, nil, "drive_trash", "hash", nil); err != nil || !granted.Granted {
			t.Fatalf("the requester's yes: %v %v", granted, err)
		}

		// The key goes; workspace agents then cannot run.
		if status, view := c.call("DELETE", ws+"/agent/model-access", ownerToken, nil); status != 200 || view["configured"] != false {
			t.Fatalf("delete: %d %v", status, view)
		}
		if status, _ := proxyCall(t, server, secret, writerSession); status != 403 {
			t.Fatalf("no key: %d", status)
		}
	})
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for range 100 {
		if done() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out")
}
