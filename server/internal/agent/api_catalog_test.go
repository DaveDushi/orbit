package agent

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestAPICatalogKinds(t *testing.T) {
	catalog := APICatalog()
	want := map[string]string{
		"list_members": APIRead, "get_task": APIRead, "query_tasks": APIRead, "list_chat_conversations": APIRead,
		"update_chat_channel": APIWrite, "create_task": APIWrite, "update_task": APIWrite, "create_chat_channel": APIWrite,
		"delete_task": APIRisky, "archive_chat_channel": APIRisky, "delete_chat_category": APIRisky,
		"change_member_role": APIRisky, "remove_member": APIRisky, "create_invitation": APIRisky,
		"create_role": APIRisky, "rename_workspace": APIRisky, "billing_checkout": APIRisky,
		"create_workspace_export": APIRisky, "update_webhook": APIRisky, "create_mail_domain": APIRisky,
		"set_mail_domain_route": APIRisky, "send_mail_draft": APIRisky, "bulk_tasks": APIRisky,
		"trash_drive_node": APIRisky, "empty_task_trash": APIRisky, "set_project_grant": APIRisky,
		"login": APIDenied, "change_password": APIDenied, "enable_totp": APIDenied, "list_passkeys": APIDenied,
		"create_recovery_link": APIDenied, "set_instance_admin": APIDenied, "delete_workspace": APIDenied,
		"transfer_ownership": APIDenied, "create_api_token": APIDenied, "list_api_tokens": APIDenied,
		"get_chat_webhook_signing_secret": APIDenied, "create_webhook": APIDenied, "send_chat_message": APIDenied,
		"edit_chat_message": APIDenied, "click_chat_action": APIDenied, "pin_chat_message": APIDenied,
		"upload_chat_file": APIDenied, "download_task_attachment": APIDenied, "get_support_mailbox": APIDenied,
		"public_get_me": APIDenied, "logout": APIDenied, "list_sessions": APIDenied,
		"me": APIRead, "update_me": APIWrite, "put_notification_preferences": APIWrite,
		"get_mail_workspace_signature": APIRead, "preview_mail_workspace_signature": APIRead,
		"put_mail_workspace_signature": APIWrite, "put_mail_signature_fields": APIWrite,
		"put_mailbox_signature": APIWrite, "update_mailbox": APIRisky,
		"list_search_results": APIRead, "list_recent_items": APIRead, "list_matching_task_ids": APIRead,
		"record_visit": APIDenied,
	}
	for id, kind := range want {
		op := catalog.Operation(id)
		if op == nil {
			t.Errorf("%s: not in the contract", id)
			continue
		}
		if op.Kind != kind {
			t.Errorf("%s: %s (%s), want %s", id, op.Kind, op.Reason, kind)
		}
	}
	for _, id := range []string{"me", "update_me", "list_mail_threads", "list_notifications",
		"list_search_results", "list_recent_items"} {
		if !catalog.Operation(id).Private {
			t.Errorf("%s is not private", id)
		}
	}
	for _, id := range []string{"update_chat_channel", "list_matching_task_ids", "list_chat_search"} {
		if catalog.Operation(id).Private {
			t.Errorf("%s is private", id)
		}
	}
	// Nothing of the agent's own settings or approvals is in the contract, so no id reaches them.
	for _, op := range catalog.Operations() {
		if strings.Contains(op.Path, "{workspace_id}/agent") && op.Kind != APIDenied {
			t.Errorf("%s (%s) is an agent route that orbit_api may call", op.ID, op.Path)
		}
	}
}

func TestAPICallRiskFromTheBody(t *testing.T) {
	op := APICatalog().Operation("update_chat_channel")
	if risk := op.CallRisk(map[string]any{"topic": "Q4"}); risk != "" {
		t.Fatalf("topic: %q", risk)
	}
	if risk := op.CallRisk(map[string]any{"kind": "public"}); risk != RiskAccess {
		t.Fatalf("kind: %q", risk)
	}
	list := make([]any, BulkItems+1)
	if risk := APICatalog().Operation("create_task").CallRisk(map[string]any{"label_ids": list}); risk != RiskBulk {
		t.Fatalf("bulk: %q", risk)
	}
}

func TestAPISearchFindsOperations(t *testing.T) {
	found := SearchAPI("change channel topic")
	if len(found) == 0 || found[0].OperationID != "update_chat_channel" && found[1].OperationID != "update_chat_channel" {
		t.Fatalf("search: %+v", found)
	}
	for _, view := range SearchAPI("api token password") {
		if view.Kind == APIDenied {
			t.Fatalf("a denied operation in a search: %+v", view)
		}
	}
	exact := SearchAPI("create_api_token")
	if len(exact) != 1 || exact[0].Denied == "" {
		t.Fatalf("exact denied: %+v", exact)
	}
	if body := SearchAPI("update_chat_channel")[0].Body; body == nil {
		t.Fatal("no body schema")
	}
}

func TestAPIResultsAreTrimmedAndRedacted(t *testing.T) {
	items := make([]any, 500)
	for i := range items {
		items[i] = map[string]any{"id": i, "name": strings.Repeat("x", 100)}
	}
	value, note := fitResult(map[string]any{"items": items, "signing_secret": "whsec"}, 5_000)
	data, _ := json.Marshal(value)
	if len(data) > 5_000 || !strings.Contains(note, "of 500 items") {
		t.Fatalf("cut: %d %q", len(data), note)
	}
	redacted := redactSecrets(map[string]any{"signing_secret": "whsec", "has_password": true,
		"nested": []any{map[string]any{"token": "t", "token_prefix": "orb_"}}}).(map[string]any)
	if redacted["signing_secret"] != hiddenValue || redacted["has_password"] != true {
		t.Fatalf("redacted: %v", redacted)
	}
	nested := redacted["nested"].([]any)[0].(map[string]any)
	if nested["token"] != hiddenValue || nested["token_prefix"] != "orb_" {
		t.Fatalf("nested: %v", nested)
	}
	if !safeSegment("abc-123") || safeSegment("..") || safeSegment("a/b") || safeSegment("a%2Fb") {
		t.Fatal("safeSegment")
	}
}

// TestAPICatalogDump writes every operation with its kind as JSON to $AGENT_PARITY_OUT (the audit in
// .ai/agent-parity.md is made from it); skipped without it.
func TestAPICatalogDump(t *testing.T) {
	out := os.Getenv("AGENT_PARITY_OUT")
	if out == "" {
		t.Skip("AGENT_PARITY_OUT is not set")
	}
	type row struct {
		ID, Method, Path, Tag, Kind, Reason string
		Private                             bool
		Tools                               []string
	}
	rows := []row{}
	for _, op := range APICatalog().Operations() {
		r := row{ID: op.ID, Method: op.Method, Path: op.Path, Tag: op.Tag, Kind: op.Kind, Reason: op.Reason,
			Private: op.Private}
		if op.Workspace {
			rest := strings.TrimPrefix(strings.TrimPrefix(op.Path, workspacePrefix), "/")
			parts := strings.Split(rest, "/")
			for i, part := range parts {
				if strings.HasPrefix(part, "{") {
					parts[i] = "x"
				}
			}
			if tools, ok := routeNeed(op.Method, strings.Join(parts, "/")); ok {
				r.Tools = tools
			}
		}
		rows = append(rows, r)
	}
	data, _ := json.MarshalIndent(rows, "", " ")
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
