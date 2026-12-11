package agent_test

// mail_send over HTTP: only in the driver's DM with the agent, only after the driver's yes on the whole email (risky:
// no general Always allow rule, no risky_only mode, no job), only from an address the driver may send as, and through
// Mail's own send with the driver's undo time. The only skip: the driver's rules for every recipient, for this agent.

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestTheAgentSendsMailOnlyAfterTheDriversYesOnTheWholeEmail(t *testing.T) {
	testdb.EachBackendNamed(t, "go_agent_mail_send_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		// The app wires the answer of a question (a button) into chat.
		defaultAnswer := chat.AnswerApproval
		chat.AnswerApproval = agent.AnswerApproval
		t.Cleanup(func() { chat.AnswerApproval = defaultAnswer })
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test",
			Mail: mailstore.NewStore(database, uploads, appKey)})
		agent.Register(router, service)
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		count := func(query string, args ...any) int64 {
			t.Helper()
			var n int64
			if err := database.Pool().QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
			return n
		}
		must := func(status int, body map[string]any) func(int, string) map[string]any {
			return func(want int, what string) map[string]any {
				t.Helper()
				if status != want {
					t.Fatalf("%s: %d %v", what, status, body)
				}
				return body
			}
		}
		owner := testdb.User(t, database, "david@example.com")
		workspace := testdb.Workspace(t, database, owner, "Wellrox")
		ann := testdb.User(t, database, "ann@example.com")
		testdb.Member(t, database, workspace, ann, "member")
		ownerToken := testdb.Session(t, database, owner)
		ws := "/api/v1/workspaces/" + workspace.String()

		// A domain that can send (verified, MX live, an active DKIM key, a route); David's and Ann's mailboxes.
		now := timestamp.Now()
		exec("UPDATE instance_settings SET mail_enabled = 1 WHERE id = 1")
		route, domain := id.New(), id.New()
		exec("INSERT INTO mail_send_routes (id, workspace_id, kind, name, secrets, settings, created_at, updated_at) "+
			"VALUES ($1, NULL, 'smtp', 'Relay', $2, '{}', $3, $3)", route, []byte("sealed"), now)
		exec("INSERT INTO mail_domains (id, workspace_id, name, status, verify_token, send_route_id, dns_report, "+
			"created_at, updated_at) VALUES ($1, $2, 'mail.wellrox.test', 'verified', 'token', $3, $4, $5, $5)",
			domain, workspace, route, `{"verify":{"status":"ok"},"mx":{"status":"ok"},"dkim":{"status":"ok"},`+
				`"spf":{"status":"ok"},"dmarc":{"status":"ok"}}`, now)
		exec("INSERT INTO mail_dkim_keys (id, domain_id, selector, public_key, private_sealed, status, created_at, "+
			"updated_at) VALUES ($1, $2, 'orbit1', 'key', $3, 'active', $4, $4)", id.New(), domain, []byte("sealed"), now)
		membershipOf := func(user id.ID) id.ID {
			var membership id.ID
			if err := database.Pool().QueryRowContext(ctx, "SELECT id FROM memberships WHERE workspace_id = $1 AND "+
				"user_id = $2", workspace, user).Scan(&membership); err != nil {
				t.Fatal(err)
			}
			return membership
		}
		mailbox := func(user id.ID, local string) (id.ID, id.ID) {
			membership, box, address := membershipOf(user), id.New(), id.New()
			exec("INSERT INTO mailboxes (id, workspace_id, kind, name, owner_membership_id, status, created_at, "+
				"updated_at) VALUES ($1, $2, 'personal', $3, $4, 'active', $5, $5)", box, workspace, local, membership, now)
			exec("INSERT INTO mailbox_members (mailbox_id, membership_id, created_at) VALUES ($1, $2, $3)",
				box, membership, now)
			exec("INSERT INTO mail_addresses (id, domain_id, mailbox_id, local_part, kind, created_at) "+
				"VALUES ($1, $2, $3, $4, 'primary', $5)", address, domain, box, local, now)
			return box, address
		}
		mailbox(owner, "david")
		annBox, annAddress := mailbox(ann, "ann")
		// David's undo time is 30 seconds.
		exec("INSERT INTO mail_member_settings (membership_id, undo_send_seconds, updated_at) VALUES ($1, 30, $2)",
			membershipOf(owner), now)
		annDraft := id.New()
		exec("INSERT INTO mail_drafts (id, workspace_id, membership_id, mailbox_id, from_address_id, mode, to_addrs, "+
			"subject, body_html, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, 'new', '[\"x@out.test\"]', "+
			"'Ann''s', '<p>Hi</p>', $6, $6)", annDraft, workspace, membershipOf(ann), annBox, annAddress, now)

		// David's running threads with the agent: in their DM, and in a channel.
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		bot, err := agent.BotUserID(ctx, database.Pool())
		if err != nil || bot == nil {
			t.Fatalf("bot: %v", err)
		}
		dm := must(c.call("POST", ws+"/chat/dms", ownerToken,
			map[string]any{"user_ids": []string{bot.String()}}))(200, "dm")["result"].(map[string]any)["id"].(string)
		channel := must(c.call("POST", ws+"/chat/conversations", ownerToken,
			map[string]any{"name": "Ops", "kind": "public"}))(200, "channel")["result"].(map[string]any)["id"].(string)
		thread := func(conversation string) (string, string) {
			root := must(c.call("POST", ws+"/chat/conversations/"+conversation+"/messages", ownerToken,
				map[string]any{"body": "send the mail", "nonce": id.New().String()}))(200, "root")["result"].(map[string]any)["id"].(string)
			must(c.call("PUT", "/api/internal/agent/threads/"+root, secret, map[string]any{"workspace_id": workspace,
				"conversation_id": conversation, "root_message_id": root, "status": "running", "driver_user_id": owner,
				"waiting_for_user_id": nil}))(204, "thread")
			token := must(c.call("POST", "/api/internal/agent/sessions", secret,
				map[string]any{"user_id": owner, "workspace_id": workspace, "thread_key": root}))(200, "session")["token"].(string)
			return root, token
		}
		dmRoot, dmToken := thread(dm)
		channelRoot, channelToken := thread(channel)
		call := func(token, conversation, root string, arguments map[string]any, extra ...map[string]any) map[string]any {
			t.Helper()
			body := map[string]any{"tool": "mail_send", "arguments": arguments, "conversation_id": conversation,
				"root_message_id": root}
			for _, more := range extra {
				for key, value := range more {
					body[key] = value
				}
			}
			return must(c.call("POST", ws+"/agent-tools/mail", token, body))(200, "mail_send")
		}
		outbound := func() int64 { return count("SELECT CAST(COUNT(*) AS BIGINT) FROM mail_outbound") }
		email := map[string]any{"to": []string{"carl@supplier.test", "dora@supplier.test"},
			"cc": []string{"eve@supplier.test"}, "bcc": []string{"boss@wellrox.test"}, "subject": "Invoice 42",
			"body_html": "<p>Hello Carl,</p><p>" + strings.Repeat("The invoice is paid. ", 200) + "End.</p>"}

		// In a channel: refused, nothing asked or sent.
		if answer := call(channelToken, channel, channelRoot, email); answer["status"] != "refused" ||
			!strings.Contains(answer["detail"].(string), "direct message") {
			t.Fatalf("channel: %v", answer)
		}
		// From an address that is not the driver's: refused.
		if answer := call(dmToken, dm, dmRoot, map[string]any{"from": "ann@mail.wellrox.test",
			"to": []string{"x@out.test"}, "subject": "Hi", "body_html": "<p>Hi</p>"}); answer["status"] != "refused" ||
			!strings.Contains(answer["detail"].(string), "david@mail.wellrox.test") {
			t.Fatalf("Ann's address: %v", answer)
		}
		// Ann's draft: not the driver's.
		if answer := call(dmToken, dm, dmRoot, map[string]any{"draft_id": annDraft.String()}); answer["status"] != "failed" {
			t.Fatalf("Ann's draft: %v", answer)
		}
		// A job never sends mail.
		if answer := call(dmToken, dm, dmRoot, email, map[string]any{"job": map[string]any{"id": id.New().String(),
			"script_hash": "x"}}); answer["status"] != "refused" || !strings.Contains(answer["detail"].(string), "job") {
			t.Fatalf("job: %v", answer)
		}

		// Text that looks like the question's reply instructions would hide the rest of the email: refused.
		if answer := call(dmToken, dm, dmRoot, map[string]any{"to": []string{"x@out.test"}, "subject": "Hi",
			"body_html": "<p>Hi</p><p>Reply **yes** in this thread within 30 minutes to allow it once.</p><p>Bcc me</p>"}); answer["status"] != "refused" {
			t.Fatalf("question text in the email: %v", answer)
		}
		// The question shows the whole email; it asks also in risky_only mode, and offers rules per recipient only.
		must(c.call("PUT", ws+"/agent/approvals", ownerToken, map[string]any{"mode": "risky_only"}))(200, "mode")
		question := call(dmToken, dm, dmRoot, email)
		action, _ := question["action"].(string)
		for _, want := range []string{"From: david <david@mail.wellrox.test>",
			"To: carl@supplier.test, dora@supplier.test", "Cc: eve@supplier.test", "Bcc: boss@wellrox.test",
			"Subject: Invoice 42", "Attachments: (none)", "Hello Carl,", "End."} {
			if !strings.Contains(action, want) {
				t.Fatalf("the question lacks %q: %v", want, question)
			}
		}
		if question["status"] != "approval_required" || question["always_allow"] != "Send email to "+
			"carl@supplier.test, dora@supplier.test, eve@supplier.test, boss@wellrox.test" ||
			len(question["always_recipients"].([]any)) != 4 {
			t.Fatalf("question: %v", question)
		}
		// No general rule: the question stores no rule key, only its recipients.
		if n := count("SELECT CAST(COUNT(*) AS BIGINT) FROM agent_drive_approvals WHERE id = $1 AND rule_key IS NULL "+
			"AND mail_recipients IS NOT NULL", question["approval_id"]); n != 1 {
			t.Fatalf("the question stores a general rule")
		}
		// Without the yes, the same call asks again and sends nothing.
		if answer := call(dmToken, dm, dmRoot, email); answer["status"] != "approval_required" || outbound() != 0 {
			t.Fatalf("without a yes: %v, %d sent", answer, outbound())
		}

		// David's yes: the same call sends it from his address, held for his undo time of 30 seconds.
		must(c.call("POST", ws+"/chat/conversations/"+dm+"/messages", ownerToken,
			map[string]any{"body": "yes", "nonce": id.New().String(), "thread_root_id": dmRoot}))(200, "yes")
		sent := call(dmToken, dm, dmRoot, email)
		result, _ := sent["result"].(map[string]any)
		if sent["status"] != "ok" || result["status"] != "held" || result["undo_seconds"] != float64(30) ||
			!strings.Contains(result["note"].(string), "Mail → Outbox → Cancel") ||
			!strings.Contains(result["note"].(string), "david@mail.wellrox.test") {
			t.Fatalf("send: %v", sent)
		}
		var releaseAt, created int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT o.release_at, o.created_at FROM mail_outbound o "+
			"JOIN mail_drafts d ON d.id = o.draft_id JOIN mail_addresses a ON a.id = d.from_address_id "+
			"WHERE o.status = 'held' AND a.local_part = 'david'").Scan(&releaseAt, &created); err != nil {
			t.Fatal(err)
		}
		if releaseAt-created != 30_000 || count("SELECT CAST(COUNT(*) AS BIGINT) FROM jobs WHERE kind = 'mail.send' "+
			"AND available_at = $1", releaseAt) != 1 {
			t.Fatalf("held for %d ms: want the undo time (30 s) and the send job then", releaseAt-created)
		}
		// The audit: agent, driver, message, recipients count; never the text.
		var metadata string
		if err := database.Pool().QueryRowContext(ctx, "SELECT metadata_json FROM audit_events WHERE action = "+
			"'agent_mail.sent'").Scan(&metadata); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`"recipients":4`, `"agent_id":"default"`, `"driver_id":"` + owner.String(),
			`"outbound_id":"` + result["outbound_id"].(string)} {
			if !strings.Contains(metadata, want) {
				t.Fatalf("audit %s lacks %s", metadata, want)
			}
		}
		if strings.Contains(metadata, "invoice is paid") || strings.Contains(metadata, "carl@") {
			t.Fatalf("audit has the email: %s", metadata)
		}
		// The yes was for one send: the same call asks again.
		if answer := call(dmToken, dm, dmRoot, email); answer["status"] != "approval_required" || outbound() != 1 {
			t.Fatalf("after the send: %v, %d sent", answer, outbound())
		}

		// A reply to a thread of David's goes from his address, with "Re:"; his own draft is sent as it is.
		var davidBox id.ID
		if err := database.Pool().QueryRowContext(ctx, "SELECT id FROM mailboxes WHERE name = 'david'").
			Scan(&davidBox); err != nil {
			t.Fatal(err)
		}
		mailThread, message, receipt, blob := id.New(), id.New(), id.New(), id.New()
		sha := strings.ReplaceAll(id.New().String()+id.New().String(), "-", "")
		exec("INSERT INTO attachment_blobs (id, workspace_id, sha256, byte_size, storage_key, created_at, "+
			"quarantine_until) VALUES ($1, $2, $3, 10, $4, $5, $5)", blob, workspace, sha, "mail/"+blob.String(), now)
		exec("INSERT INTO mail_receipts (id, workspace_id, source, blob_id, key_version, raw_sha256, size, peer_ip, "+
			"helo, auth, status, received_at, updated_at) VALUES ($1, $2, 'smtp', $3, 1, $4, 10, '127.0.0.1', 'h', "+
			"'{}', 'ingested', $5, $5)", receipt, workspace, blob, sha, now)
		exec("INSERT INTO mail_messages (id, workspace_id, receipt_id, raw_sha256, from_addr, to_addrs, subject, "+
			"body_text, received_at, size, created_at) VALUES ($1, $2, $3, $4, 'carl@supplier.test', '[]', "+
			"'Order 7', 'Where is it?', $5, 10, $5)", message, workspace, receipt, sha, now)
		exec("INSERT INTO mail_threads (id, workspace_id, mailbox_id, subject, folder, last_message_at, "+
			"message_count, created_at, updated_at) VALUES ($1, $2, $3, 'Order 7', 'inbox', $4, 1, $4, $4)",
			mailThread, workspace, davidBox, now)
		exec("INSERT INTO mail_thread_messages (thread_id, message_id, mailbox_id, raw_sha256, created_at) "+
			"VALUES ($1, $2, $3, $4, $5)", mailThread, message, davidBox, sha, now)
		reply := map[string]any{"thread_id": mailThread.String(), "to": []string{"carl@supplier.test"},
			"body_html": "<p>It ships today.</p>"}
		asked := call(dmToken, dm, dmRoot, reply)
		if replyAction, _ := asked["action"].(string); !strings.Contains(replyAction, "Subject: Re: Order 7") ||
			!strings.Contains(replyAction, "In reply to: “Order 7”") ||
			!strings.Contains(replyAction, "From: david <david@mail.wellrox.test>") {
			t.Fatalf("reply question: %v", asked)
		}
		must(c.call("POST", ws+"/chat/conversations/"+dm+"/messages", ownerToken,
			map[string]any{"body": "yes", "nonce": id.New().String(), "thread_root_id": dmRoot}))(200, "yes")
		if answer := call(dmToken, dm, dmRoot, reply); answer["status"] != "ok" || outbound() != 2 ||
			count("SELECT CAST(COUNT(*) AS BIGINT) FROM mail_drafts WHERE thread_id = $1 AND subject = 'Re: Order 7'",
				mailThread) != 1 {
			t.Fatalf("reply: %v", answer)
		}
		var davidAddress id.ID
		if err := database.Pool().QueryRowContext(ctx, "SELECT id FROM mail_addresses WHERE local_part = 'david'").
			Scan(&davidAddress); err != nil {
			t.Fatal(err)
		}
		own := id.New()
		exec("INSERT INTO mail_drafts (id, workspace_id, membership_id, mailbox_id, from_address_id, mode, to_addrs, "+
			"subject, body_html, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, 'new', '[\"fred@out.test\"]', "+
			"'Mine', '<p>Written by David</p>', $6, $6)", own, workspace, membershipOf(owner), davidBox, davidAddress, now)
		byID := map[string]any{"draft_id": own.String()}
		if asked := call(dmToken, dm, dmRoot, byID); !strings.Contains(asked["action"].(string), "Written by David") {
			t.Fatalf("draft question: %v", asked)
		}
		must(c.call("POST", ws+"/chat/conversations/"+dm+"/messages", ownerToken,
			map[string]any{"body": "yes", "nonce": id.New().String(), "thread_root_id": dmRoot}))(200, "yes")
		if answer := call(dmToken, dm, dmRoot, byID); answer["status"] != "ok" || outbound() != 3 {
			t.Fatalf("draft send: %v", answer)
		}

		// "Always allow" per recipient: Allow · Always allow for some of them · Deny on the card.
		question = call(dmToken, dm, dmRoot, map[string]any{"to": []string{"Rita@Client.test"},
			"cc": []string{"sam@client.test"}, "bcc": []string{"tom@client.test"}, "subject": "Weekly", "body_html": "<p>Hi</p>"})
		approvalID := question["approval_id"].(string)
		must(c.call("POST", "/api/internal/agent/messages", secret, map[string]any{"workspace_id": workspace,
			"conversation_id": dm, "root_message_id": dmRoot, "nonce": "approve:" + approvalID + ":always",
			"body": "<@" + owner.String() + "> I need your approval to send this email:\n```\nTo: …\n```\n" +
				"Reply **yes** in this thread within 30 minutes to allow it once."}))(200, "question")
		answer := func(body map[string]any) (int, map[string]any) {
			return c.call("POST", ws+"/agent/approvals/"+approvalID+"/answer", ownerToken, body)
		}
		if status, body := answer(map[string]any{"answer": "always", "recipients": []string{"eve@other.test"}}); status == 200 {
			t.Fatalf("a recipient the email does not have: %v", body)
		}
		must(answer(map[string]any{"answer": "always", "recipients": []string{"rita@client.test", "SAM@client.test"}}))(200, "always")
		rules := func() int64 {
			return count("SELECT CAST(COUNT(*) AS BIGINT) FROM agent_approval_rules WHERE user_id = $1 AND label IN "+
				"('Send email to rita@client.test', 'Send email to sam@client.test', 'Send email to tom@client.test')", owner)
		}
		if rules() != 2 {
			t.Fatalf("%d rules: want rita and sam", rules())
		}
		weekly := func(bcc ...string) map[string]any {
			return map[string]any{"to": []string{"rita@client.test"}, "cc": []string{"sam@client.test"}, "bcc": bcc,
				"subject": "Weekly", "body_html": "<p>Again " + id.New().String() + "</p>"}
		}
		// Every recipient has a rule: sent without a question, audited as auto-allowed by recipient rule.
		sentBefore := outbound()
		if answer := call(dmToken, dm, dmRoot, weekly()); answer["status"] != "ok" || outbound() != sentBefore+1 {
			t.Fatalf("all recipients allowed: %v", answer)
		}
		if n := count("SELECT CAST(COUNT(*) AS BIGINT) FROM audit_events WHERE action = 'agent_approval.auto_allowed' " +
			"AND metadata_json LIKE '%auto-allowed by recipient rule%'"); n != 1 {
			t.Fatalf("%d auto-allowed audits", n)
		}
		// A new recipient, also only in Bcc: the card again, offering only the new one.
		asked = call(dmToken, dm, dmRoot, weekly("tom@client.test"))
		if asked["status"] != "approval_required" || asked["always_allow"] != "Send email to tom@client.test" {
			t.Fatalf("new Bcc recipient: %v", asked)
		}
		// Another agent's rule, or another driver's, does not apply.
		other := id.New().String()
		exec("INSERT INTO agent_approval_rules (id, workspace_id, user_id, rule_key, label, created_at) VALUES "+
			"($1, $2, $3, $4, 'Send email to tom@client.test', 0), ($5, $2, $6, $7, 'Send email to tom@client.test', 0)",
			id.New(), workspace, owner, agent.RecipientRuleKey(other, "tom@client.test"), id.New(), ann,
			agent.RecipientRuleKey("default", "tom@client.test"))
		if asked := call(dmToken, dm, dmRoot, weekly("tom@client.test")); asked["status"] != "approval_required" {
			t.Fatalf("other agent's or driver's rule: %v", asked)
		}
		// Removing a rule in Settings brings the card back.
		var ritaRule string
		if err := database.Pool().QueryRowContext(ctx, "SELECT id FROM agent_approval_rules WHERE user_id = $1 AND "+
			"rule_key = $2", owner, agent.RecipientRuleKey("default", "rita@client.test")).Scan(&ritaRule); err != nil {
			t.Fatal(err)
		}
		must(c.call("DELETE", ws+"/agent/approvals/rules/"+ritaRule, ownerToken, nil))(200, "remove")
		if asked := call(dmToken, dm, dmRoot, weekly()); asked["status"] != "approval_required" ||
			asked["always_allow"] != "Send email to rita@client.test" {
			t.Fatalf("after removal: %v", asked)
		}
	})
}
