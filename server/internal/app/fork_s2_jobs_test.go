package app

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/coollabsio/orbit/server/internal/platform/config"
)

// jobKinds is every job kind that production queues in the jobs table, with the package that handles it. The
// worker fails a claimed job of a kind without a handler permanently, so every kind needs one. The agent's own
// jobs (agent/jobs.go, scheduled/) live in their own tables, not here.
var jobKinds = map[string]string{
	"workspace.retention":   "app (production.go)",
	"integrity.weekly":      "app (production.go)",
	"backup.scheduled":      "app (production.go)",
	"notion.cleanup":        "app (production.go)",
	"docs.search_text":      "databases",
	"drive.maintenance":     "drive",
	"agent.sign_in_notices": "agent",
	"file.preview":          "previews",
	"file.preview.backfill": "previews",
	"github.comment":        "integrations",
	"support.send":          "support",
	"webhook.deliver":       "webhooks",
	"workspace.export":      "workspaceexport",
	"notion.scan":           "notion",
	"notion.import":         "notion",
	"billing.stripe_sync":   "billing (Orbit Cloud only)",
}

// TestForkEveryJobKindHasAHandler builds the real server (billing on, as TestEverythingIsWired) and checks that
// the worker handles every job kind that production queues.
func TestForkEveryJobKindHasAHandler(t *testing.T) {
	cfg := testConfig(t)
	cfg.Billing = &config.BillingConfig{SecretKey: "sk_test", WebhookSecret: "whsec_test",
		Plans: []config.Plan{{Key: "team", PriceID: "price_team"}}, APIBase: "http://127.0.0.1:1",
		Trial: config.DefaultTrial()}
	server, err := Build(context.Background(), cfg, Options{Version: "0.0.0-test", Frontend: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	for kind, owner := range jobKinds {
		if !server.worker.Handles(kind) {
			t.Errorf("job kind %s (%s) has no handler", kind, owner)
		}
	}
}
