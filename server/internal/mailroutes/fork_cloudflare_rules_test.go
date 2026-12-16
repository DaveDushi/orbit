package mailroutes

// Fork: Cloudflare routing rules that Orbit manages (fork_cloudflare_rules.go, mailcfrules), against a fake
// Cloudflare API.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/orbit/server/internal/mailcfrules"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

const (
	cfZone   = "d5c8cce33c7a1e80a5636f445a897859"
	cfToken  = "cf-test-token-0123456789-secret"
	cfWorker = "orbit-mail-inbound"
)

// fakeCloudflare is the Email Routing rules API of one zone.
type fakeCloudflare struct {
	mu     sync.Mutex
	rules  []mailcfrules.Rule
	next   int
	fail   bool // every create answers 500
	calls  []string
	server *httptest.Server
}

func newFakeCloudflare(t *testing.T) *fakeCloudflare {
	fake := &fakeCloudflare{}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeCloudflare) add(address, worker string, actions ...mailcfrules.Action) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	ruleID := fmt.Sprintf("rule%028d", f.next)
	if len(actions) == 0 {
		actions = []mailcfrules.Action{{Type: "worker", Value: []string{worker}}}
	}
	f.rules = append(f.rules, mailcfrules.Rule{ID: ruleID, Name: "by hand", Enabled: true,
		Matchers: []mailcfrules.Matcher{{Type: "literal", Field: "to", Value: address}}, Actions: actions})
	return ruleID
}

func (f *fakeCloudflare) addresses() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := []string{}
	for _, rule := range f.rules {
		list = append(list, rule.Address())
	}
	slices.Sort(list)
	return list
}

func (f *fakeCloudflare) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if strings.HasPrefix(call, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeCloudflare) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	answer := func(status int, result any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": status < 300, "errors": []any{}, "result": result,
			"result_info": map[string]any{"page": 1, "per_page": 50, "total_pages": 1, "total_count": len(f.rules)}})
	}
	if r.Header.Get("Authorization") != "Bearer "+cfToken {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false,
			"errors": []any{map[string]any{"code": 10000, "message": "Authentication error"}}})
		return
	}
	base := "/zones/" + cfZone + "/email/routing/rules"
	switch {
	case r.Method == http.MethodGet && r.URL.Path == base:
		answer(http.StatusOK, f.rules)
	case r.Method == http.MethodPost && r.URL.Path == base:
		if f.fail {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false,
				"errors": []any{map[string]any{"code": 2007, "message": "Internal error"}}})
			return
		}
		var rule mailcfrules.Rule
		_ = json.NewDecoder(r.Body).Decode(&rule)
		f.next++
		rule.ID = fmt.Sprintf("rule%028d", f.next)
		f.rules = append(f.rules, rule)
		answer(http.StatusOK, rule)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, base+"/"):
		ruleID := strings.TrimPrefix(r.URL.Path, base+"/")
		for index, rule := range f.rules {
			if rule.ID == ruleID {
				f.rules = append(f.rules[:index], f.rules[index+1:]...)
				answer(http.StatusOK, rule)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []any{}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type cfFixture struct {
	*srFixture
	fake     *fakeCloudflare
	domainID id.ID
}

// cfSetup: workspace first with the verified domain mail.example.com routed to a Cloudflare provider.
func cfSetup(t *testing.T, database *db.Database) *cfFixture {
	f := &cfFixture{srFixture: srSetup(t, database, srHostname, false), fake: newFakeCloudflare(t)}
	f.state.Rules = &mailcfrules.Service{Mail: f.store,
		Client: &mailcfrules.Client{Base: f.fake.server.URL, HTTP: f.fake.server.Client()}}
	domain, err := f.store.CreateDomain(f.ctx, f.first, f.owner, "mail.example.com", "test")
	if err != nil {
		t.Fatal(err)
	}
	f.domainID = domain.ID
	f.exec("UPDATE mail_domains SET status = 'verified' WHERE id = $1", f.domainID)
	provider, err := f.store.CreateProvider(f.ctx, mailstore.ProviderScopeInstance, f.owner, mailstore.NewProvider{
		Kind: mailstore.ProviderKindCloudflare, Name: "Cloudflare"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetDomainRoute(f.ctx, f.first, f.owner, f.domainID, &provider.Provider.ID,
		"test"); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *cfFixture) rulesPath() string {
	return "/domains/" + f.domainID.String() + "/cloudflare-rules"
}

func (f *cfFixture) turnOn() map[string]any {
	f.t.Helper()
	status, body := f.ws("PUT", f.rulesPath(), map[string]any{"zone_id": cfZone, "worker_name": cfWorker,
		"api_token": cfToken})
	if status != http.StatusOK {
		f.t.Fatalf("turn on: %d %v", status, body)
	}
	return body
}

func (f *cfFixture) mailbox(local string) string {
	f.t.Helper()
	status, body := f.ws("POST", "/mailboxes", map[string]any{"kind": "shared", "name": "Box " + local,
		"domain_id": f.domainID.String(), "local_part": local})
	if status != http.StatusCreated {
		f.t.Fatalf("mailbox %s: %d %v", local, status, body)
	}
	return body["id"].(string)
}

func strs(value any) []string {
	list := []string{}
	items, _ := value.([]any)
	for _, item := range items {
		switch item := item.(type) {
		case string:
			list = append(list, item)
		case map[string]any:
			list = append(list, item["address"].(string)+"/"+fmt.Sprint(item["origin"]))
		}
	}
	slices.Sort(list)
	return list
}

func TestCloudflareRulesFollowAddressesAndKeepForeignRules(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := cfSetup(t, database)
		// before Orbit manages the rules: info@ has a rule to the Worker (made by hand), other@ forwards elsewhere,
		// and a rule of another domain in the zone
		f.mailbox("info")
		adopted := f.fake.add("info@mail.example.com", cfWorker)
		foreign := f.fake.add("other@mail.example.com", "", mailcfrules.Action{Type: "forward",
			Value: []string{"someone@example.org"}})
		f.fake.add("inbound@support.example.com", "support-worker")
		if f.fake.count("") != 0 {
			t.Fatal("no Cloudflare call before the settings are saved")
		}

		body := f.turnOn()
		if got := strs(body["rules"]); !slices.Equal(got, []string{"info@mail.example.com/adopted"}) {
			t.Fatalf("rules after turning on: %v", got)
		}
		if got := strs(body["foreign_rules"]); !slices.Equal(got, []string{"other@mail.example.com/<nil>"}) {
			t.Fatalf("foreign rules: %v", got)
		}
		if body["last_error"] != nil || len(strs(body["missing"])) != 0 {
			t.Fatalf("state: %v", body)
		}

		// a new mailbox gets its rule at once; a second check makes nothing new (idempotent)
		sales := f.mailbox("sales")
		if got := f.fake.addresses(); !slices.Equal(got, []string{"inbound@support.example.com",
			"info@mail.example.com", "other@mail.example.com", "sales@mail.example.com"}) {
			t.Fatalf("rules at Cloudflare: %v", got)
		}
		creates := f.fake.count("POST")
		status, body := f.ws("POST", f.rulesPath()+"/check", nil)
		if status != http.StatusOK || f.fake.count("POST") != creates {
			t.Fatalf("check: %d %v, creates %d -> %d", status, body, creates, f.fake.count("POST"))
		}
		if got := strs(body["rules"]); !slices.Equal(got, []string{"info@mail.example.com/adopted",
			"sales@mail.example.com/created"}) {
			t.Fatalf("rules: %v", got)
		}

		// an alias gets a rule; removing it deletes that rule
		status, box := f.ws("POST", "/mailboxes/"+sales+"/addresses", map[string]any{
			"domain_id": f.domainID.String(), "local_part": "orders"})
		if status != http.StatusCreated {
			t.Fatalf("alias: %d %v", status, box)
		}
		if !slices.Contains(f.fake.addresses(), "orders@mail.example.com") {
			t.Fatal("the alias has no rule")
		}
		var aliasID string
		for _, address := range box["addresses"].([]any) {
			if entry := address.(map[string]any); entry["local_part"] == "orders" {
				aliasID = entry["id"].(string)
			}
		}
		if status, _ := f.ws("DELETE", "/mailboxes/"+sales+"/addresses/"+aliasID, nil); status != http.StatusOK {
			t.Fatalf("remove alias: %d", status)
		}
		if slices.Contains(f.fake.addresses(), "orders@mail.example.com") {
			t.Fatal("the removed alias's rule stays")
		}

		// deleting a mailbox deletes the rule Orbit made, and the one it adopted; never the foreign one
		var infoID string
		f.scalarText(&infoID, "SELECT mailbox_id FROM mail_addresses WHERE local_part = 'info'")
		for _, mailbox := range []string{sales, infoID} {
			if status, _ := f.ws("DELETE", "/mailboxes/"+mailbox, nil); status != http.StatusNoContent {
				t.Fatalf("delete mailbox: %d", status)
			}
		}
		if got := f.fake.addresses(); !slices.Equal(got, []string{"inbound@support.example.com",
			"other@mail.example.com"}) {
			t.Fatalf("rules after the deletes: %v", got)
		}
		if f.countRows("SELECT COUNT(*) FROM mail_cloudflare_rules WHERE rule_id IN ($1, $2)", adopted,
			foreign) != 0 {
			t.Fatal("rule rows stay")
		}
	})
}

func (f *cfFixture) scalarText(dst *string, query string, args ...any) {
	f.t.Helper()
	if err := f.database.Pool().QueryRowContext(f.ctx, query, args...).Scan(dst); err != nil {
		f.t.Fatal(err)
	}
}

func (f *cfFixture) countRows(query string, args ...any) int64 {
	f.t.Helper()
	var n int64
	if err := f.database.Pool().QueryRowContext(f.ctx, query, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestCloudflareRuleFailureKeepsTheAddressAndRetries(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := cfSetup(t, database)
		f.turnOn()
		f.fake.fail = true
		f.mailbox("team")
		status, list := f.ws("GET", "/cloudflare-rules", nil)
		if status != http.StatusOK {
			t.Fatalf("list: %d %v", status, list)
		}
		item := list["items"].([]any)[0].(map[string]any)
		if got := strs(item["missing"]); !slices.Equal(got, []string{"team@mail.example.com"}) {
			t.Fatalf("missing: %v", got)
		}
		if text, _ := item["last_error"].(string); !strings.Contains(text, "Cloudflare rule missing for "+
			"team@mail.example.com") || item["failing_since"] == nil {
			t.Fatalf("error state: %v", item)
		}
		// an hour of failures: one inbox note for each owner and admin, once
		f.exec("UPDATE mail_cloudflare_routing SET failing_since = failing_since - $1", int64(2*60*60*1000))
		job := func() {
			if err := f.state.Rules.RunJob(f.ctx, jobs.JobContext{}); err != nil {
				t.Fatal(err)
			}
		}
		job()
		job()
		if n := f.countRows("SELECT COUNT(*) FROM notifications WHERE kind = 'mail_rules_failed' "+
			"AND mail_domain_id = $1 AND read_at IS NULL", f.domainID); n != 2 {
			t.Fatalf("notes: %d, want 2 (owner and admin)", n)
		}
		// Cloudflare works again: the job makes the rule, clears the error and marks the notes read
		f.fake.fail = false
		job()
		if !slices.Contains(f.fake.addresses(), "team@mail.example.com") {
			t.Fatal("the retry made no rule")
		}
		if n := f.countRows("SELECT COUNT(*) FROM mail_cloudflare_routing WHERE last_error IS NULL " +
			"AND failing_since IS NULL AND notified_at IS NULL"); n != 1 {
			t.Fatal("the error state stays")
		}
		if n := f.countRows("SELECT COUNT(*) FROM notifications WHERE kind = 'mail_rules_failed' " +
			"AND read_at IS NULL"); n != 0 {
			t.Fatalf("unread notes: %d", n)
		}
	})
}

func TestCloudflareTokenIsNeverShownOrLogged(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
		defer slog.SetDefault(previous)
		f := cfSetup(t, database)
		answers := []string{jsonText(f.turnOn())}
		f.mailbox("hello")
		_, list := f.ws("GET", "/cloudflare-rules", nil)
		answers = append(answers, jsonText(list))
		// a refused token: the error names the scope it needs, not the token
		_, changed := f.ws("PUT", f.rulesPath(), map[string]any{"zone_id": cfZone, "worker_name": cfWorker,
			"api_token": "wrong-token-abcdefghijklmnop"})
		answers = append(answers, jsonText(changed))
		if text, _ := changed["last_error"].(string); !strings.Contains(text, "Email Routing Rules") {
			t.Fatalf("refused token: %v", changed)
		}
		// the saved token is kept when none is given
		_, kept := f.ws("PUT", f.rulesPath(), map[string]any{"zone_id": cfZone, "worker_name": cfWorker,
			"api_token": cfToken})
		_, again := f.ws("PUT", f.rulesPath(), map[string]any{"zone_id": cfZone, "worker_name": cfWorker})
		answers = append(answers, jsonText(kept), jsonText(again))
		if again["last_error"] != nil {
			t.Fatalf("kept token: %v", again)
		}
		for _, answer := range answers {
			if strings.Contains(answer, cfToken) || strings.Contains(answer, "wrong-token") {
				t.Fatalf("an answer has the token: %s", answer)
			}
		}
		if strings.Contains(logs.String(), cfToken) || strings.Contains(logs.String(), "wrong-token") {
			t.Fatal("the logs have the token")
		}
		var sealed []byte
		if err := f.database.Pool().QueryRowContext(f.ctx, "SELECT token_sealed FROM mail_cloudflare_routing").
			Scan(&sealed); err != nil || bytes.Contains(sealed, []byte(cfToken)) {
			t.Fatalf("token stored in the clear (%v)", err)
		}
		// members cannot read or change the settings
		path := "/api/v1/workspaces/" + f.first.String() + "/mail"
		if status, _ := f.raw(f.member, "GET", path+"/cloudflare-rules", nil); status != http.StatusForbidden {
			t.Fatalf("member list: %d", status)
		}
		if status, _ := f.raw(f.outsider, "POST", path+f.rulesPath()+"/check", nil); status != http.StatusNotFound {
			t.Fatalf("outsider check: %d", status)
		}
		// turning it off forgets the rules here and leaves them in Cloudflare
		if status, _ := f.ws("DELETE", f.rulesPath(), nil); status != http.StatusNoContent {
			t.Fatalf("turn off: %d", status)
		}
		if !slices.Contains(f.fake.addresses(), "hello@mail.example.com") ||
			f.countRows("SELECT COUNT(*) FROM mail_cloudflare_rules") != 0 {
			t.Fatal("turning off changed Cloudflare or kept rule rows")
		}
	})
}
