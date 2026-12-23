package agent_test

// Agents in doc comments end to end over HTTP: a comment that mentions the agent queues a run for its author, the
// poll starts it (DM header, input with the anchored text, the thread and the page), the agent's reply and its
// suggested edit, the run's end, and a reply that continues the same agent thread.

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"

	ygo "github.com/Deln0r/ygo"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/collab"
	"github.com/coollabsio/orbit/server/internal/collab/doc"
	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/pagecomments"
	"github.com/coollabsio/orbit/server/internal/pages"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/teamspaces"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func paragraphBody(parts ...map[string]any) []any {
	content := []any{}
	for _, part := range parts {
		content = append(content, part)
	}
	return []any{map[string]any{"type": "paragraph", "content": content}}
}

func mentionOf(userID id.ID, name string) map[string]any {
	return map[string]any{"type": "mention", "props": map[string]any{"userId": userID.String(), "name": name}}
}

func textOf(text string) map[string]any {
	return map[string]any{"type": "text", "text": text, "styles": map[string]any{}}
}

func TestDocCommentAgentRuns(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s7_pagerun_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		defaultHook := hooks.AgentPageCommented
		hooks.AgentPageCommented = func(ctx context.Context, tx *sql.Tx, workspaceID, pageID, threadID, authorID,
			commentID id.ID, mentioned []id.ID, automated bool, now timestamp.Millis) error {
			return agent.PageCommented(ctx, tx, workspaceID, pageID, threadID, authorID, commentID, mentioned,
				automated, now)
		}
		t.Cleanup(func() {
			hooks.AgentPageCommented = defaultHook
			collab.Of(database).Shutdown(context.Background())
		})
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		store := chat.NewStore(database)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		pages.Register(router, auth, pages.NewStore(database))
		pagecomments.Register(router, auth, pagecomments.NewStore(database))
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test"})
		agent.Register(router, service)
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}

		owner := testdb.User(t, database, "owner@example.com")
		member := testdb.User(t, database, "member@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		testdb.Member(t, database, workspace, member, "member")
		tx, err := database.ImmediateTransaction(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := teamspaces.InsertDefault(ctx, tx, workspace, owner, timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		ownerToken, memberToken := testdb.Session(t, database, owner), testdb.Session(t, database, member)
		ws := "/api/v1/workspaces/" + workspace.String()
		_, body := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
		bot := id.MustParse(body["bot_user_id"].(string))

		_, body = c.call("POST", ws+"/pages", memberToken, map[string]any{"title": "Packing guide"})
		pageID := body["id"].(string)
		threads := ws + "/pages/" + pageID + "/threads"
		status, thread := c.call("POST", threads, memberToken, map[string]any{"quote": "Tape it twice.",
			"body": paragraphBody(mentionOf(bot, "Donna"), textOf(" make this shorter"))})
		if status != 201 || thread["agent_user_id"] != bot.String() || thread["agent_working"] != true {
			t.Fatalf("thread: %d %v", status, thread)
		}
		threadID := thread["id"].(string)
		// The editor marks the commented text in the page's collaborative document.
		seedPageDoc(t, database, pageID, "Pack the box. Tape it twice.", "Tape it twice.", threadID)

		// The poll starts the run: a header in the member's DM with the agent, and an input with the run's text.
		status, body = c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
		inputs := body["inputs"].([]any)
		if status != 200 || len(inputs) != 1 {
			t.Fatalf("inputs: %d %v", status, body)
		}
		input := inputs[0].(map[string]any)
		page := input["page_comment"].(map[string]any)
		runID := page["run_id"].(string)
		text := input["body"].(string)
		if input["author_id"] != member.String() || page["thread_id"] != threadID || page["title"] != "Packing guide" ||
			input["message_id"] != runID || input["root_message_id"] == nil ||
			!strings.Contains(text, "<orbit-data source=\"commented text\">\nTape it twice.\n</orbit-data>") ||
			!strings.Contains(text, "Pack the box. Tape it twice.") || !strings.Contains(text, "suggest_doc_edit") ||
			!strings.HasSuffix(text, "instruction (their comment):\n@Donna make this shorter") {
			t.Fatalf("input: %v", input)
		}
		threadKey, root := input["thread_key"].(string), input["root_message_id"].(string)
		if status, _ = c.call("POST", "/api/internal/agent/inputs/"+runID+"/ack", secret, nil); status != 204 {
			t.Fatalf("ack: %d", status)
		}

		// Only the sidecar writes the agent's reply.
		if status, body = c.call("PUT", "/api/internal/agent/page-runs/"+runID+"/comment", memberToken,
			map[string]any{"body": "x"}); status != 401 {
			t.Fatalf("a person's token: %d %v", status, body)
		}
		if status, body = c.call("PUT", "/api/internal/agent/page-runs/"+runID+"/comment", secret,
			map[string]any{"body": "_Working…_"}); status != 200 {
			t.Fatalf("progress: %d %v", status, body)
		}
		commentID := body["comment_id"]
		status, body = c.call("POST", "/api/internal/agent/page-runs/"+runID+"/suggestion", secret,
			map[string]any{"replacement": "Tape it once.", "rationale": "shorter"})
		if status != 200 || body["old_text"] != "Tape it twice." {
			t.Fatalf("suggestion: %d %v", status, body)
		}
		if status, body = c.call("POST", "/api/internal/agent/page-runs/"+runID+"/suggestion", secret,
			map[string]any{"replacement": "Tape it twice."}); status != 422 || body["code"] != "suggestion_refused" {
			t.Fatalf("no change: %d %v", status, body)
		}
		if status, body = c.call("PUT", "/api/internal/agent/page-runs/"+runID+"/comment", secret,
			map[string]any{"body": "Here is a shorter one.", "final": true}); status != 200 || body["comment_id"] != commentID {
			t.Fatalf("answer: %d %v", status, body)
		}
		if status, _ = c.call("PUT", "/api/internal/agent/threads/"+threadKey, secret, map[string]any{
			"workspace_id": workspace, "conversation_id": input["conversation_id"], "root_message_id": root,
			"status": "idle", "driver_user_id": member, "waiting_for_user_id": nil}); status != 204 {
			t.Fatalf("idle: %d", status)
		}
		_, list := c.call("GET", threads, ownerToken, nil)
		seen := list["items"].([]any)[0].(map[string]any)
		comments := seen["comments"].([]any)
		reply := comments[1].(map[string]any)
		suggestions := seen["suggestions"].([]any)
		if seen["agent_working"] != false || len(comments) != 2 || reply["author_id"] != bot.String() ||
			reply["markdown"] != "Here is a shorter one." || len(suggestions) != 1 ||
			suggestions[0].(map[string]any)["new_text"] != "Tape it once." {
			t.Fatalf("thread after the run: %v", seen)
		}

		// A reply without the mention continues the same agent thread for the same driver.
		if status, _ = c.call("POST", threads+"/"+threadID+"/comments", memberToken,
			map[string]any{"body": paragraphBody(textOf("shorter still"))}); status != 201 {
			t.Fatalf("reply: %d", status)
		}
		_, body = c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
		next := body["inputs"].([]any)[0].(map[string]any)
		if next["thread_key"] != threadKey || next["root_message_id"] != root || next["message_id"] == runID ||
			!strings.HasSuffix(next["body"].(string), "(their comment):\nshorter still") ||
			!strings.Contains(next["body"].(string), "replace the commented text with \"Tape it once.\"") {
			t.Fatalf("continued: %v", next)
		}
		// Someone else's reply in the thread is their own run, in their own DM with the agent.
		if status, _ = c.call("POST", threads+"/"+threadID+"/comments", ownerToken,
			map[string]any{"body": paragraphBody(textOf("and friendlier"))}); status != 201 {
			t.Fatalf("owner reply: %d", status)
		}
		var queued int
		if err := database.Pool().QueryRow("SELECT COUNT(*) FROM agent_page_runs WHERE driver_user_id = $1 "+
			"AND status = 'queued'", owner).Scan(&queued); err != nil || queued != 1 {
			t.Fatalf("owner's run: %d %v", queued, err)
		}

		// No run: a comment without an agent, an agent session's comment, an agent's own comment.
		_, plain := c.call("POST", threads, memberToken, map[string]any{"body": paragraphBody(textOf("just a note"))})
		if plain["agent_user_id"] != nil || plain["agent_working"] != false {
			t.Fatalf("plain: %v", plain)
		}
		before := countRuns(t, database)
		for _, call := range []struct {
			author    id.ID
			automated bool
		}{{member, true}, {bot, false}} {
			tx, err := database.ImmediateTransaction(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := agent.PageCommented(ctx, tx, workspace, id.MustParse(pageID), id.MustParse(threadID), call.author,
				id.New(), []id.ID{bot}, call.automated, timestamp.Now()); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
		if countRuns(t, database) != before {
			t.Fatal("an automated or agent comment started a run")
		}

		// A thread on the whole page has no anchor: the agent answers instead of suggesting.
		_, whole := c.call("POST", threads, memberToken, map[string]any{"body": paragraphBody(mentionOf(bot, "Donna"),
			textOf(" summarize"))})
		var wholeRun string
		if err := database.Pool().QueryRow("SELECT id FROM agent_page_runs WHERE thread_id = $1", whole["id"]).
			Scan(&wholeRun); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Pool().Exec("UPDATE agent_page_runs SET status = 'running' WHERE id = $1", wholeRun); err != nil {
			t.Fatal(err)
		}
		if status, body = c.call("POST", "/api/internal/agent/page-runs/"+wholeRun+"/suggestion", secret,
			map[string]any{"replacement": "Short."}); status != 422 || !strings.Contains(body["detail"].(string), "whole page") {
			t.Fatalf("no anchor: %d %v", status, body)
		}
	})
}

func countRuns(t *testing.T, database *db.Database) int {
	var n int
	if err := database.Pool().QueryRow("SELECT COUNT(*) FROM agent_page_runs").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// seedPageDoc stores the page's collaborative document with marked carrying the thread's comment mark.
func seedPageDoc(t *testing.T, database *db.Database, pageID, text, marked, threadID string) {
	t.Helper()
	d := doc.NewDoc(7)
	if err := ygo.ApplyUpdate(d, doc.BlocksToUpdate([]any{map[string]any{"type": "paragraph", "id": "p1",
		"props": map[string]any{}, "content": []any{textOf(text)}, "children": []any{}}}, 8)); err != nil {
		t.Fatal(err)
	}
	if !doc.MarkComment(d, marked, threadID) {
		t.Fatal("mark")
	}
	now := timestamp.Now().Int64()
	if _, err := database.Pool().Exec("INSERT INTO page_collab_docs (page_id, workspace_id, snapshot, epoch, "+
		"converter_version, created_at, updated_at) SELECT id, workspace_id, $1, 'test', $2, $3, $3 FROM pages "+
		"WHERE id = $4", ygo.EncodeStateAsUpdate(d), doc.ConverterVersion(), now, pageID); err != nil {
		t.Fatal(err)
	}
}
