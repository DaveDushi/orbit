package push

// Fork: a status change of a member's "Suggest a change" request is an inbox item (kind improvement_status) and a
// push "Your suggestion is <status>" with the note, for the author; only apps that ask get the item in the list.

import (
	"context"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

func TestASuggestionStatusChangeIsPushedToItsAuthor(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		ada, adaTok := f.member("ada")
		f.subscribe(adaTok, "https://web.push.apple.com/ada")
		requestID, notificationID := id.New(), id.New()
		f.exec("INSERT INTO improvement_requests (id, author_id, body, context_path, context_viewport, "+
			"context_revision, status, status_note, created_at, updated_at, category, needs_approval) "+
			"VALUES ($1, $2, 'Dark mode', '/', '1x1', 'test', 'live', 'Deployed on Monday', 1, 2, 'idea', 1)",
			requestID, ada)
		// The CLI has no Orbit user: "Orbit" stands for the agent.
		f.exec("INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_github_login, kind, "+
			"improvement_request_id, dedupe_key, created_at) VALUES ($1, $2, $3, 'Orbit', 'improvement_status', $4, $5, 3)",
			notificationID, f.ws, ada, requestID, "improvement_status:"+requestID.String())
		if _, err := f.push.PushInbox(ctx); err != nil {
			t.Fatal(err)
		}
		sent := f.sender.take()
		if len(sent) != 1 {
			t.Fatalf("sent %v", sent)
		}
		p := sent[0].payload
		if p["title"] != "Your suggestion is live" || p["body"] != "Deployed on Monday" || p["url"] != "/profile/suggestions" ||
			p["tag"] != "inbox:"+notificationID.String() {
			t.Fatalf("payload %v", p)
		}

		store := tasks.NewStore(database)
		without, err := store.NotificationsOf(ctx, f.ws, ada, false, tasks.NotificationKinds{}, nil, 50)
		if err != nil || len(without.Items) != 0 {
			t.Fatalf("an app that does not ask: %v %v", without.Items, err)
		}
		with, err := store.NotificationsOf(ctx, f.ws, ada, false, tasks.NotificationKinds{Improvements: true}, nil, 50)
		if err != nil || len(with.Items) != 1 {
			t.Fatalf("an app that asks: %v %v", with.Items, err)
		}
		item := with.Items[0]
		if item.Kind != "improvement_status" || item.ImprovementRequestID == nil || *item.ImprovementRequestID != requestID ||
			item.ImprovementStatus == nil || *item.ImprovementStatus != "live" || item.ImprovementNote == nil ||
			*item.ImprovementNote != "Deployed on Monday" {
			t.Fatalf("item %+v", item)
		}
	})
}
