package apitokens

import "testing"

func TestForkScopesParseInTheirOrder(t *testing.T) {
	got := FormatScopeList(ParseScopeList("webhooks:manage drive:write mail:read tasks:import docs:manage tasks:read " +
		"workspace:export"))
	if got != "tasks:read docs:manage mail:read drive:write webhooks:manage" {
		t.Fatalf("%q: upstream-only scopes are dropped, ours keep the fork's order", got)
	}
	var scope Scope
	if scope.UnmarshalText([]byte("tasks:import")) == nil || scope.UnmarshalText([]byte("tasks:manage")) != nil ||
		scope.UnmarshalText([]byte("mail:write")) != nil {
		t.Fatal("a request may name our scopes only")
	}
}

func TestManageScopesNeedTheirWriteScope(t *testing.T) {
	cases := []struct {
		scopes         []Scope
		serviceAccount bool
		route, store   bool
	}{
		{nil, false, false, false},
		{[]Scope{TasksRead}, false, true, true},
		{[]Scope{TasksManage}, false, false, false},
		{[]Scope{TasksWrite, TasksManage}, false, true, true},
		{[]Scope{DocsManage, DocsRead}, false, false, false},
		{[]Scope{DocsWrite, DocsManage}, false, true, true},
		{[]Scope{TasksWrite}, true, true, true},
		{[]Scope{TasksWrite, TasksManage}, true, false, false},
		{[]Scope{TasksRead, DriveRead}, true, false, false},
		{[]Scope{TasksRead, ChatRead}, true, false, false},
		{[]Scope{MailRead, MailWrite}, false, true, true},
		{[]Scope{TasksRead, MailRead}, true, false, false},
		// The route lets webhooks:manage through for a service account; the repository refuses it (404).
		{[]Scope{TasksRead, WebhooksManage}, true, true, false},
	}
	for _, c := range cases {
		if got := ValidRequest(c.scopes, c.serviceAccount); got != c.route {
			t.Errorf("route %v sa=%v: %v", c.scopes, c.serviceAccount, got)
		}
		if got := ValidCombination(c.scopes, c.serviceAccount); got != c.store {
			t.Errorf("store %v sa=%v: %v", c.scopes, c.serviceAccount, got)
		}
	}
}

func TestWriteScopesIncludeReadsButNotManage(t *testing.T) {
	p := &Principal{Scopes: []Scope{TasksWrite, DocsWrite}}
	if !p.Allows(TasksRead) || !p.Allows(DocsRead) || p.Allows(TasksManage) || p.Allows(DocsManage) ||
		p.Allows(ChatRead) || p.Allows(DriveRead) {
		t.Fatal("allows")
	}
	if (&Principal{Scopes: []Scope{DriveWrite}}).Allows(DriveRead) {
		t.Fatal("drive:write does not include drive:read")
	}
	if !TasksManage.Writes() || !DocsWrite.Writes() || TasksRead.Writes() || DriveWrite.Writes() {
		t.Fatal("writes")
	}
}
