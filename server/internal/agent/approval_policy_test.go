package agent

// Ports of the Rust unit tests of approval_policy.rs, and the scope rule that keeps an agent from writing a "yes".

import (
	"net/http"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

func TestRiskyOperationsOfIntegrationsAlwaysAsk(t *testing.T) {
	for _, c := range []struct {
		method, name string
		mutation     bool
		want         string
	}{
		{"DELETE", "/zones/*", false, RiskDeletes},
		{"POST", "/graphql.json", true, RiskSends},
		{"", "deleteProduct", false, RiskDeletes},
		{"", "send_email", false, RiskSends},
		{"POST", "/v1/messages", false, RiskSends},
		{"PUT", "/orders/*", false, RiskMoney},
		{"PATCH", "/products/*/price", false, RiskMoney},
		{"", "inventory_adjust", false, RiskMoney},
		{"", "add_collaborator", false, RiskAccess},
		{"", "set_user_role", false, RiskAccess},
		{"POST", "/bulk/tags", false, RiskBulk},
	} {
		if got := IntegrationRisk(c.method, c.name, c.mutation, nil); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.method, c.name, got, c.want)
		}
	}
	many := make([]any, 21)
	if got := IntegrationRisk("POST", "/tags", false, map[string]any{"tags": []any{map[string]any{"ids": many}}}); got != RiskBulk {
		t.Errorf("21 items: %q", got)
	}
}

func TestOrdinaryWritesAreNotRisky(t *testing.T) {
	for _, c := range [][2]string{{"", "create_issue"}, {"POST", "/tags"}, {"PATCH", "/zones/*/settings/ssl"},
		{"PUT", "/admin/api/*/products/*"}} {
		if got := IntegrationRisk(c[0], c[1], false, nil); got != "" {
			t.Errorf("%s %s: %q", c[0], c[1], got)
		}
	}
	if got := IntegrationRisk("POST", "/tags", false, map[string]any{"ids": make([]any, 20)}); got != "" {
		t.Errorf("20 items: %q", got)
	}
}

func TestIDsInAPathDoNotSplitRules(t *testing.T) {
	for in, want := range map[string]string{
		"/client/v4/zones/023e105f4ecef8ad9ca31a8372d0c353/purge_cache?x=1": "/client/v4/zones/*/purge_cache",
		"/admin/api/2024-01/products/123456.json":                           "/admin/api/*/products/*",
		"/v1/tags": "/v1/tags",
	} {
		if got := OperationPath(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestARiskyPolicyOffersItsOwnRule(t *testing.T) {
	policy := OrbitPolicy(id.ID{}, "drive_trash", "Drive: move to the trash", RiskDeletes)
	risky := policy.Question(map[string]any{})
	if *risky["always_allow"].(*string) != "Drive: move to the trash" || *risky["risky"].(*string) != RiskDeletes {
		t.Errorf("risky: %v", risky)
	}
	// Its rule is not the harmless calls' rule of the same tool.
	if key, _, reason := policy.offered(); *key != "orbit:drive_trash:risky" || *reason != RiskDeletes {
		t.Errorf("risky rule: %s %v", *key, reason)
	}
	safe := OrbitPolicy(id.ID{}, "send_later", "Send messages later", "").Question(map[string]any{})
	if *safe["always_allow"].(*string) != "Send messages later" || safe["risky"] != (*string)(nil) {
		t.Errorf("safe: %v", safe)
	}
}

func TestAnAgentNeverWritesChatMessagesAsItsDriver(t *testing.T) {
	// A "yes" it wrote would approve its own write; and it never changes how often it is asked.
	for _, c := range [][2]string{{"POST", "/chat/conversations/abc/messages"}, {"PATCH", "/chat/messages/abc"},
		{"PUT", "/chat/messages/abc"}, {"POST", "/chat/messages/abc/forward"}, {"PUT", "/agent/approvals"},
		{"POST", "/agent/approvals/rules"}} {
		if Allows(testWorkspace, c[0], wsPath(c[1])) {
			t.Errorf("%s %s allowed", c[0], c[1])
		}
	}
	if !Allows(testWorkspace, http.MethodGet, wsPath("/chat/conversations/abc/messages")) {
		t.Error("reading messages is refused")
	}
}

func TestEachGraphQLMutationIsItsOwnRule(t *testing.T) {
	integration := &Integration{ID: "i1", Name: "Shopify"}
	call := func(query string) *Policy {
		action := &toolAction{method: "POST", path: "/admin/api/2026-10/graphql.json", body: map[string]any{"query": query}}
		return action.policy(id.ID{}, integration)
	}
	article := call("mutation { b: articleUpdate(id: 1) { id } a: articleUpdate(id: 2) { id } }")
	if article.Risky != "" || article.RuleKey != "integration:i1:POST /admin/api/*/graphql.json mutation articleUpdate" ||
		article.RuleLabel != "Shopify: POST /admin/api/*/graphql.json mutation articleUpdate" {
		t.Errorf("articleUpdate: %+v", article)
	}
	if two := call("mutation { productUpdate(id: 1) { id } articleUpdate(id: 2) { id } }"); two.RuleKey != "integration:i1:POST /admin/api/*/graphql.json mutation articleUpdate, productUpdate" {
		t.Errorf("two mutations: %+v", two)
	}
	// Words in a mutation's name make it risky, as in a path.
	if order := call("mutation { orderClose(input: {}) { order { id } } }"); order.Risky != RiskMoney {
		t.Errorf("orderClose: %+v", order)
	}
	// Fail closed: a mutation beside another operation is not read, so it always asks.
	if unread := call("query q { shop { id } } mutation m { articleUpdate(id: 1) { id } }"); unread.Risky != RiskSends {
		t.Errorf("unread mutation: %+v", unread)
	}
}

func TestARiskyHostCanBeAllowedAlwaysByAnAdmin(t *testing.T) {
	if refused := mayAnswer(answerAlways, false, true, true, "webhook.site"); refused != "" {
		t.Errorf("an admin's Allow always on a risky host: %s", refused)
	}
	if refused := mayAnswer(answerAlways, false, true, false, "webhook.site"); refused != "admin_only" {
		t.Errorf("a member's Allow always: %s", refused)
	}
	if rule, problem := CheckRuleHost("webhook.site", true, ""); rule != "webhook.site" || problem != "" {
		t.Errorf("a rule for a risky host: %q %q", rule, problem)
	}
}
