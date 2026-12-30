//go:build eval

package agent_test

// Real model calls on a workspace key set to Claude Sonnet 5.6, through Orbit's own code: a related-messages
// decision (Decide, always Claude Haiku 5.5 with thinking off and a forced tool), and the sidecar's pi-ai calls
// through Orbit's Anthropic proxy at each thinking level an agent card can set
// (apps/agent/test/eval/workspace-calls.ts). Not part of the normal tests (it costs money, ~$0.01):
//
//	ORBIT_EVAL_APP_KEY_FILE=<app key file> ORBIT_EVAL_SEALED_HEX=<file with hex(agent_model_keys.sealed)> \
//	go test -tags eval ./server/internal/agent/ -run TestWorkspaceKeyRealCalls -v
//
// The workspace key stays sealed in the files; only Orbit's own code opens it in this process.

import (
	"context"
	"encoding/hex"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/config"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestWorkspaceKeyRealCalls(t *testing.T) {
	appKeyText, err := os.ReadFile(os.Getenv("ORBIT_EVAL_APP_KEY_FILE"))
	if err != nil {
		t.Skip("ORBIT_EVAL_APP_KEY_FILE: ", err)
	}
	parsed, ok := config.ParseAppKey(string(appKeyText))
	if !ok {
		t.Fatal("bad app key")
	}
	key := [32]byte(parsed)
	sealedHex, err := os.ReadFile(os.Getenv("ORBIT_EVAL_SEALED_HEX"))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := hex.DecodeString(strings.TrimSpace(string(sealedHex)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	database := testdb.Sqlite(t)
	router := httpx.NewRouter()
	auth := session.NewAuthenticator(database, session.SecureCookies())
	store := chat.NewStore(database)
	chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
	service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
		Auth: auth, Chat: store, AppKey: &key, PublicOrigin: "https://orbit.test"})
	agent.Register(router, service)
	server := httptest.NewServer(agent.ScopeLayer(database)(router))
	t.Cleanup(server.Close)
	c := client{t, server}

	owner := testdb.User(t, database, "owner@example.com")
	workspace := testdb.Workspace(t, database, owner, "Acme")
	ownerToken := testdb.Session(t, database, owner)
	if _, err := database.Pool().ExecContext(ctx, "INSERT INTO agent_model_keys (workspace_id, provider, sealed, last4, "+
		"model, updated_at) VALUES ($1, 'anthropic', $2, 'xxxx', 'claude-sonnet-5-6', $3)", workspace, sealed,
		timestamp.Now()); err != nil {
		t.Fatal(err)
	}
	if status, _ := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil); status != 200 {
		t.Fatal("first poll")
	}

	// The decision: Haiku 5.5 whatever the key's model.
	result, err := service.Decide(ctx, workspace, owner, agent.Decision{Name: "answer", Description: "The answer.",
		Question: "Does the message ask a question? Answer with the tool.",
		Schema: map[string]any{"type": "object", "additionalProperties": false, "required": []string{"question"},
			"properties": map[string]any{"question": map[string]any{"type": "boolean"}}}, MaxTokens: 100},
		"Message: Can you send me the report by Friday?")
	if err != nil {
		t.Fatalf("decision: %v", err)
	}
	t.Logf("decision: model %s answer %s cost $%.6f", result.Model, result.Answer, float64(result.CostMicros)/1e6)

	// The sidecar's calls: a workspace agent's run session, then pi-ai through the proxy.
	ws := "/api/v1/workspaces/" + workspace.String()
	status, card := c.call("POST", ws+"/agents", ownerToken, map[string]any{"name": "Writer", "billing": "workspace"})
	if status != 200 {
		t.Fatalf("workspace agent: %d %v", status, card)
	}
	writer := id.MustParse(card["user_id"].(string))
	status, body := c.call("POST", ws+"/chat/dms", ownerToken, map[string]any{"user_ids": []string{writer.String()}})
	if status != 200 && status != 201 {
		t.Fatalf("dm: %d %v", status, body)
	}
	dm := body["result"].(map[string]any)["id"].(string)
	thread := agent.AgentThreadKey(&writer, id.MustParse(dm)).String()
	if status, _ := c.call("PUT", "/api/internal/agent/threads/"+thread, secret, map[string]any{
		"workspace_id": workspace, "conversation_id": dm, "root_message_id": nil, "status": "running",
		"driver_user_id": owner, "waiting_for_user_id": nil, "agent_user_id": writer}); status != 204 {
		t.Fatalf("thread: %d", status)
	}
	status, body = c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": owner,
		"workspace_id": workspace, "agent_user_id": writer, "thread_key": thread})
	if status != 200 {
		t.Fatalf("session: %d %v", status, body)
	}
	script, _ := filepath.Abs("../../../apps/agent/test/eval/workspace-calls.ts")
	command := exec.Command("bun", script)
	command.Env = append(os.Environ(), "EVAL_ORBIT_URL="+server.URL, "EVAL_SECRET="+secret,
		"EVAL_SESSION="+body["token"].(string), "EVAL_MODEL=claude-sonnet-5-6")
	output, err := command.CombinedOutput()
	t.Logf("sidecar calls:\n%s", output)
	if err != nil {
		t.Fatalf("sidecar calls: %v", err)
	}
	var spent int64
	if err := database.Pool().QueryRowContext(ctx, "SELECT COALESCE(CAST(SUM(cost_micros) AS BIGINT), 0) FROM "+
		"agent_model_usage WHERE workspace_id = $1", workspace).Scan(&spent); err != nil {
		t.Fatal(err)
	}
	t.Logf("total counted on the workspace key: $%.6f", float64(spent)/1e6)
}
