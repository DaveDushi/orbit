package pagecomments_test

import (
	"context"
	"strings"
	"testing"

	ygo "github.com/Deln0r/ygo"

	"github.com/coollabsio/orbit/server/internal/collab"
	"github.com/coollabsio/orbit/server/internal/collab/doc"
	"github.com/coollabsio/orbit/server/internal/pagecomments"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// seedDoc stores the page's collaborative document: one paragraph of text whose part marked carries the thread's
// comment mark, as the editor writes it.
func (f *fixture) seedDoc(t *testing.T, pagePath, text, marked, threadID string) {
	t.Helper()
	pageID := pagePath[strings.LastIndex(pagePath, "/")+1:]
	d := doc.NewDoc(7)
	if err := ygo.ApplyUpdate(d, doc.BlocksToUpdate([]any{map[string]any{"type": "paragraph", "id": "p1",
		"props": map[string]any{}, "content": []any{map[string]any{"type": "text", "text": text,
			"styles": map[string]any{}}}, "children": []any{}}}, 8)); err != nil {
		t.Fatal(err)
	}
	if !doc.MarkComment(d, marked, threadID) {
		t.Fatal("mark")
	}
	now := timestamp.Now().Int64()
	if _, err := f.database.Pool().Exec("INSERT INTO page_collab_docs (page_id, workspace_id, snapshot, epoch, "+
		"converter_version, created_at, updated_at) SELECT id, workspace_id, $1, 'test', $2, $3, $3 FROM pages "+
		"WHERE id = $4", ygo.EncodeStateAsUpdate(d), doc.ConverterVersion(), now, pageID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { collab.Of(f.database).Shutdown(context.Background()) })
}

func (f *fixture) ids(path string) (workspaceID, pageID id.ID) {
	parts := strings.Split(path, "/")
	return id.MustParse(parts[4]), id.MustParse(parts[6])
}

func TestAgentSuggestionsAreAcceptedOnlyByEditorsWhileTheTextIsTheSame(t *testing.T) {
	run(t, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		store := pagecomments.NewStore(f.database)
		threads := f.teamspacePage + "/threads"
		thread := f.member.must(201, "POST", threads, `{"body":`+text("shorter please")+`,"quote":"Tape it twice."}`)
		threadID := id.MustParse(thread["id"].(string))
		f.seedDoc(t, f.teamspacePage, "Pack the box. Tape it twice.", "Tape it twice.", threadID.String())
		workspaceID, pageID := f.ids(f.teamspacePage)
		// The agent is any user here; the run binds the suggestion to its driver's access.
		agentID := f.adminID
		first, err := store.AddSuggestion(ctx, workspaceID, pageID, threadID, id.New(), agentID, f.memberID,
			"Tape it twice.", "Tape it.", "", "test", timestamp.Now())
		if err == nil {
			t.Fatal("a suggestion needs its run")
		}
		runID := f.insertRun(t, workspaceID, pageID, threadID, agentID)
		first, err = store.AddSuggestion(ctx, workspaceID, pageID, threadID, runID, agentID, f.memberID,
			"Tape it twice.", "Tape it.", "  ", "test", timestamp.Now())
		if err != nil || first.Status != "pending" || first.Rationale != nil {
			t.Fatalf("first: %+v %v", first, err)
		}
		second, err := store.AddSuggestion(ctx, workspaceID, pageID, threadID, runID, agentID, f.memberID,
			"Tape it twice.", "Tape once.", "shorter", "test", timestamp.Now())
		if err != nil || second.Rationale == nil || *second.Rationale != "shorter" {
			t.Fatalf("second: %+v %v", second, err)
		}
		listed := f.member.must(200, "GET", threads, "")["items"].([]any)[0].(object)
		suggestions := listed["suggestions"].([]any)
		if len(suggestions) != 2 || suggestions[0].(object)["status"] != "replaced" ||
			suggestions[1].(object)["status"] != "pending" || listed["agent_working"] != true {
			t.Fatalf("listed: %v", listed)
		}
		path := threads + "/" + threadID.String() + "/suggestions/"
		// A replaced suggestion is decided; an unknown one, or one of another thread, is not found.
		f.owner.must(409, "POST", path+first.ID.String()+"/accept", "")
		f.owner.must(404, "POST", path+id.New().String()+"/accept", "")
		other := f.member.must(201, "POST", threads, `{"body":`+text("other")+`}`)["id"].(string)
		f.owner.must(404, "POST", threads+"/"+other+"/suggestions/"+second.ID.String()+"/accept", "")
		// Outsiders, guests and a private page answer like an unknown page.
		outsider := testdb.User(t, f.database, "outsider@example.com")
		testdb.Workspace(t, f.database, outsider, "Elsewhere")
		stranger := client{t, f.owner.router, testdb.Session(t, f.database, outsider)}
		if code, body := stranger.call("POST", path+second.ID.String()+"/accept", ""); code != 404 ||
			body["code"] != "page_not_found" {
			t.Fatalf("outsider: %d %v", code, body)
		}
		guestID := testdb.User(t, f.database, "guest@example.com")
		testdb.Member(t, f.database, workspaceID, guestID, "guest")
		guest := client{t, f.owner.router, testdb.Session(t, f.database, guestID)}
		guest.must(404, "POST", path+second.ID.String()+"/reject", "")
		f.member.must(404, "POST", strings.Replace(path, f.teamspacePage, f.private, 1)+second.ID.String()+"/accept", "")
		// A locked page takes no edit.
		f.owner.must(200, "POST", f.teamspacePage+"/lock", `{"locked":true}`)
		if code, body := f.member.call("POST", path+second.ID.String()+"/accept", ""); code != 423 ||
			body["code"] != "page_locked" {
			t.Fatalf("locked: %d %v", code, body)
		}
		f.owner.must(200, "POST", f.teamspacePage+"/lock", `{"locked":false}`)
		accepted := f.member.must(200, "POST", path+second.ID.String()+"/accept", "")
		last := accepted["suggestions"].([]any)[1].(object)
		if last["status"] != "accepted" || last["decided_by"] != f.memberID.String() || accepted["resolved"] != true ||
			accepted["resolved_by"] != f.memberID.String() {
			t.Fatalf("accepted: %v", accepted)
		}
		f.owner.must(409, "POST", path+second.ID.String()+"/reject", "")
		if f.count("SELECT COUNT(*) FROM audit_events WHERE action = 'page.suggestion_accepted'") != 1 {
			t.Fatal("audit")
		}
	})
}

func (f *fixture) insertRun(t *testing.T, workspaceID, pageID, threadID, agentID id.ID) id.ID {
	t.Helper()
	runID := id.New()
	if _, err := f.database.Pool().Exec("INSERT INTO agent_page_runs (id, workspace_id, page_id, thread_id, "+
		"agent_user_id, driver_user_id, status, created_at) VALUES ($1, $2, $3, $4, $5, $6, 'running', $7)", runID,
		workspaceID, pageID, threadID, agentID, f.memberID, timestamp.Now().Int64()); err != nil {
		t.Fatal(err)
	}
	return runID
}

func TestAStaleSuggestionIsNotAcceptedAndRejectKeepsTheThreadOpen(t *testing.T) {
	run(t, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		store := pagecomments.NewStore(f.database)
		threads := f.teamspacePage + "/threads"
		threadID := id.MustParse(f.member.must(201, "POST", threads, `{"body":`+text("fix")+`}`)["id"].(string))
		f.seedDoc(t, f.teamspacePage, "Ship before 16:00.", "before 16:00.", threadID.String())
		workspaceID, pageID := f.ids(f.teamspacePage)
		runID := f.insertRun(t, workspaceID, pageID, threadID, f.adminID)
		// The text changed since the agent read it.
		stale, err := store.AddSuggestion(ctx, workspaceID, pageID, threadID, runID, f.adminID, f.memberID,
			"before 15:00.", "by 15:00.", "", "test", timestamp.Now())
		if err != nil {
			t.Fatal(err)
		}
		path := threads + "/" + threadID.String() + "/suggestions/"
		if code, body := f.owner.call("POST", path+stale.ID.String()+"/accept", ""); code != 409 ||
			body["code"] != "page_suggestion_stale" {
			t.Fatalf("stale: %d %v", code, body)
		}
		listed := f.owner.must(200, "GET", threads, "")["items"].([]any)[0].(object)
		if listed["suggestions"].([]any)[0].(object)["status"] != "stale" || listed["resolved"] != false {
			t.Fatalf("after stale: %v", listed)
		}
		fresh, err := store.AddSuggestion(ctx, workspaceID, pageID, threadID, runID, f.adminID, f.memberID,
			" before  16:00. ", "by 16:00.", "", "test", timestamp.Now())
		if err != nil {
			t.Fatal(err)
		}
		rejected := f.owner.must(200, "POST", path+fresh.ID.String()+"/reject", "")
		if rejected["suggestions"].([]any)[1].(object)["status"] != "rejected" || rejected["resolved"] != false {
			t.Fatalf("rejected: %v", rejected)
		}
		anchor, err := store.Anchor(ctx, pageID, threadID)
		if err != nil || anchor.Text != "before 16:00." {
			t.Fatalf("the page did not change: %+v %v", anchor, err)
		}
	})
}

func TestAgentRepliesKeepMarkdownAndNotifyTheDriverOnce(t *testing.T) {
	run(t, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		store := pagecomments.NewStore(f.database)
		threads := f.teamspacePage + "/threads"
		threadID := id.MustParse(f.member.must(201, "POST", threads, `{"body":`+text("check prices")+`}`)["id"].(string))
		workspaceID, pageID := f.ids(f.teamspacePage)
		agentID := f.adminID
		progress, err := store.WriteAgentReply(ctx, workspaceID, pageID, threadID, agentID, f.memberID, nil,
			"_Working…_", false, "test", timestamp.Now())
		if err != nil {
			t.Fatal(err)
		}
		notified := "SELECT COUNT(*) FROM notifications WHERE recipient_user_id = $1 AND kind = 'page_comment_mentioned'"
		if f.count(notified, f.memberID) != 0 {
			t.Fatal("progress must not notify")
		}
		answer := "Two prices differ:\n\n| Item | Doc | Shop |\n|---|---|---|\n| M box | 0.65 | 0.69 |"
		final, err := store.WriteAgentReply(ctx, workspaceID, pageID, threadID, agentID, f.memberID, &progress, answer,
			true, "test", timestamp.Now())
		if err != nil || final != progress {
			t.Fatalf("final: %v %v", final, err)
		}
		if _, err := store.WriteAgentReply(ctx, workspaceID, pageID, threadID, agentID, f.memberID, &progress, answer,
			true, "test", timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		if f.count(notified, f.memberID) != 1 {
			t.Fatal("the answer notifies the driver once")
		}
		reply := f.owner.must(200, "GET", threads, "")["items"].([]any)[0].(object)["comments"].([]any)[1].(object)
		if reply["markdown"] != answer || !strings.HasPrefix(reply["body_text"].(string), "@member@example.com") ||
			reply["author_id"] != agentID.String() {
			t.Fatalf("reply: %v", reply)
		}
		// A driver who no longer sees the page gets nothing written.
		if _, err := store.WriteAgentReply(ctx, workspaceID, id.MustParse(f.private[strings.LastIndex(f.private, "/")+1:]),
			threadID, agentID, f.memberID, nil, "x", true, "test", timestamp.Now()); err != pagecomments.ErrPageNotFound {
			t.Fatalf("private page: %v", err)
		}
	})
}
