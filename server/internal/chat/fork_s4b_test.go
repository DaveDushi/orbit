package chat_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// Fork (S4b): the web app's search filters (Rust repositories/chat/search.rs mentions_me, has_link, threads_only,
// oldest_first).
func TestSearchFiltersOfTheWebApp(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		member := w.join("member", "member")
		room := owner.channel("room", "public", member)
		link := owner.send(room, "see https://example.test/a")["id"]
		mention := owner.send(room, "hello <@"+member.id.String()+">")["id"]
		root := owner.send(room, "root")["id"].(string)
		reply := owner.send(room, "a reply", map[string]any{"thread_root_id": root})["id"]
		ids := func(query string) []any {
			t.Helper()
			page := member.must(http.StatusOK, "GET", "/chat/search?"+query, nil)
			out := []any{}
			for _, item := range page["items"].([]any) {
				out = append(out, item.(map[string]any)["message"].(map[string]any)["id"])
			}
			return out
		}
		// The unified index (filled) and the older chat_search (until the fill job is done) apply the same filters.
		for _, done := range []int{1, 0} {
			a2Exec(t, database, "UPDATE search_fill SET done = $1 WHERE source = 'chat'", done)
			for query, want := range map[string][]any{
				"mentions_me=true":  {mention},
				"has_link=true":     {link},
				"threads_only=true": {reply},
			} {
				if got := ids(query); len(got) != 1 || got[0] != want[0] {
					t.Errorf("%s: %v, want %v", query, got, want)
				}
			}
			newest := ids("conversation_id=" + room)
			oldest := ids("conversation_id=" + room + "&sort=oldest")
			if len(newest) != 4 || len(oldest) != 4 || newest[0] != reply || oldest[0] != link {
				t.Errorf("sort: newest %v, oldest %v", newest, oldest)
			}
			if status, _ := member.call("GET", "/chat/search?has_link=true&sort=sideways", nil); status != http.StatusBadRequest {
				t.Errorf("bad sort: %d", status)
			}
			if got := ids("query="); len(got) != 0 {
				t.Errorf("no words, no filter: %v", got)
			}
			// Words with a filter and the oldest first.
			if got := ids("query=a&threads_only=true&sort=oldest"); len(got) != 1 || got[0] != reply {
				t.Errorf("done=%d: words and a filter: %v", done, got)
			}
		}
	})
}

// Fork (S4b): an agent that the caller may not use (S7's hooks) cannot be DMed, and a DM with it takes no new
// message (Rust conversations.rs open_dm may_use, safety.rs require_dm_agents_usable).
func TestDmsWithAnAgentTheCallerMayNotUse(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := newWorld(t, database)
		bot := w.join("bot", "member")
		dm := owner.dm(bot)
		mayUse, unusable := hooks.AgentMayUse, hooks.AgentUnusableSQL
		t.Cleanup(func() { hooks.AgentMayUse, hooks.AgentUnusableSQL = mayUse, unusable })
		hooks.AgentMayUse = func(_ context.Context, _ db.Querier, agentID, _ id.ID) (bool, error) {
			return agentID != bot.id, nil
		}
		hooks.AgentUnusableSQL = func(column string, _ id.ID) string {
			return column + " = '" + bot.id.String() + "'"
		}
		if status, _ := owner.call("POST", "/chat/dms", map[string]any{"user_ids": []string{bot.id.String()}}); status != http.StatusNotFound {
			t.Errorf("open DM: %d", status)
		}
		status, body := owner.call("POST", "/chat/conversations/"+dm+"/messages", map[string]any{"body": "hi",
			"nonce": "agent-dm"})
		if status != http.StatusForbidden {
			t.Errorf("send in DM: %d %v", status, body)
		}
	})
}
