package app

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/coollabsio/orbit/server/internal/platform/config"
)

// rustJobKinds is every job kind that the Rust fork queues in the jobs table (apps/server/src/app.rs
// production_services and the register_job(s) it calls), with the area that ports its handler. Production had the
// first ten in jobs and schedules on 2026-12-06. Go fails a claimed job of a kind without a handler permanently,
// so every kind needs one before the cutover. The agent's own jobs (agent/jobs.rs, scheduled/) live in their
// own tables, not here.
var rustJobKinds = map[string]string{
	"workspace.retention":   "app (production.go)",
	"integrity.weekly":      "app (production.go)",
	"backup.scheduled":      "app (production.go)",
	"notion.cleanup":        "app (production.go)",
	"docs.search_text":      "databases",
	"drive.maintenance":     "S5",
	"agent.sign_in_notices": "S7",
	"file.preview":          "S5",
	"file.preview.backfill": "S5",
	"github.comment":        "S6",
	"support.send":          "S6",
	"webhook.deliver":       "webhooks",
	"workspace.export":      "workspaceexport",
	"notion.scan":           "notion",
	"notion.import":         "notion",
	"billing.stripe_sync":   "billing (Orbit Cloud only)",
}

// jobKindsInProgress: Rust kinds that Go does not handle yet, with the owner. Delete a line when its handler
// lands; the test fails on a line that is no longer needed, so this list only shrinks.
var jobKindsInProgress = map[string]string{
	"file.preview":          "S5b: previews",
	"file.preview.backfill": "S5b: previews",
}

// TestForkEveryRustJobKindHasAHandler builds the real server (billing on, as TestEverythingIsWired) and checks
// that the worker handles every job kind of the Rust fork.
func TestForkEveryRustJobKindHasAHandler(t *testing.T) {
	cfg := testConfig(t)
	cfg.Billing = &config.BillingConfig{SecretKey: "sk_test", WebhookSecret: "whsec_test",
		Plans: []config.Plan{{Key: "team", PriceID: "price_team"}}, APIBase: "http://127.0.0.1:1",
		Trial: config.DefaultTrial()}
	server, err := Build(context.Background(), cfg, Options{Version: "0.0.0-test", Frontend: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	for kind, owner := range rustJobKinds {
		_, pending := jobKindsInProgress[kind]
		switch handled := server.worker.Handles(kind); {
		case !handled && !pending:
			t.Errorf("job kind %s (%s) has no Go handler", kind, owner)
		case handled && pending:
			t.Errorf("job kind %s has a Go handler now: delete its line from jobKindsInProgress", kind)
		}
	}
	for kind := range jobKindsInProgress {
		if _, ok := rustJobKinds[kind]; !ok {
			t.Errorf("jobKindsInProgress lists %s, which is not a Rust job kind", kind)
		}
	}
}
