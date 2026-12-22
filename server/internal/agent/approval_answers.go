package agent

// The driver's answer on the agent's question (chat/fork_approval.go): the question is the agent's message with the
// nonce `approve:<id>[:always]` (apps/agent/src/integrations.ts). A typed "yes" or "no" in its thread, or a button
// (POST …/agent/approvals/{approval_id}/answer, which sends that reply), writes the answer on the question in the
// reply's transaction: the apps show it on every device, and the old iPhone app loses its buttons, because the body
// no longer starts with the driver's mention. The first answer counts: a button on an answered or expired question
// is refused, and a typed reply then is only a message. A "no" also closes the approval, so a later "yes" does not
// allow it (Approve).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// The refusals of a button.
var (
	errQuestionAnswered = errors.New("this question already has an answer")
	errQuestionExpired  = errors.New("this question expired")
	// errNoRuleOffered: a question asked before risky actions offered "Always allow" stored no rule.
	errNoRuleOffered = errors.New("this question offers no rule")
)

// IsNo: the first word after any mentions is no, deny or denied.
func IsNo(body string) bool {
	switch firstWord(body) {
	case "no", "deny", "denied":
		return true
	}
	return false
}

// replyTail is the question's reply instructions, which an answer replaces.
var replyTail = regexp.MustCompile(`\n+Reply \*\*yes\*\* in this thread within 30 minutes to allow it once\.(?s:.*)$`)

// markdownSpecial escapes a name for Markdown.
var markdownSpecial = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "`", "\\`", "[", `\[`, "]", `\]`, "<", `\<`)

// answeredBody is the question with its answer as the first line (`answeredText` in @orbit/api/agentApprovals reads
// it), without its reply instructions.
func answeredBody(body, answer, by string) string {
	line := map[string]string{
		"allowed": "✅ **Allowed once**",
		"always":  "✅ **Always allowed**",
		"denied":  "🚫 **Denied**",
	}[answer] + " by " + markdownSpecial.Replace(by)
	return line + "\n\n" + replyTail.ReplaceAllString(body, "")
}

// approvalRow is one approval, from either table.
type approvalRow struct {
	id, table                       string
	user                            string
	ruleKey, ruleLabel, integration sql.NullString
	// ruleRisky is why the rule's action is risky (agent_approval_rules.risky).
	ruleRisky sql.NullString
	// recipients is an email's offer (RecipientOffer as JSON); the Drive's table only.
	recipients sql.NullString
	expiresAt  int64
}

// loadApproval is the approval approvalID of the workspace for conversationID; nil when there is none.
func loadApproval(ctx context.Context, q db.Querier, workspaceID, conversationID id.ID, approvalID string) (*approvalRow, error) {
	row := approvalRow{id: approvalID}
	err := q.QueryRowContext(ctx, "SELECT 'agent_integration_approvals', q.user_id, q.rule_key, q.rule_label, "+
		"q.rule_risky, q.integration_id, CAST(NULL AS TEXT), q.expires_at FROM agent_integration_approvals q "+
		"JOIN agent_integrations i ON i.id = q.integration_id "+
		"WHERE q.id = $1 AND i.workspace_id = $2 AND q.conversation_id = $3 "+
		"UNION ALL SELECT 'agent_drive_approvals', d.user_id, d.rule_key, d.rule_label, d.rule_risky, "+
		"CAST(NULL AS TEXT), d.mail_recipients, d.expires_at FROM agent_drive_approvals d WHERE d.id = $1 "+
		"AND d.workspace_id = $2 AND d.conversation_id = $3", approvalID, workspaceID, conversationID).Scan(&row.table,
		&row.user, &row.ruleKey, &row.ruleLabel, &row.ruleRisky, &row.integration, &row.recipients, &row.expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// approvalIDOf is the approval of a question's nonce.
func approvalIDOf(nonce string) string {
	rest, ok := strings.CutPrefix(nonce, "approve:")
	if !ok {
		return ""
	}
	return strings.TrimSuffix(rest, ":always")
}

// AnswerApproval is chat.AnswerApproval: the questions of the agent in the reply's thread that its driver answers
// with it. A button answers its own question or fails; a typed "yes" or "no" answers every open one of that driver.
func AnswerApproval(ctx context.Context, tx *sql.Tx, input chat.AgentInput) ([]chat.AnsweredQuestion, error) {
	message := input.Message
	answer := ""
	switch {
	case input.Answer != nil:
		answer = map[string]string{"allow": "allowed", "always": "always", "deny": "denied"}[input.Answer.Answer]
		if answer == "" {
			return nil, errors.New("unknown approval answer")
		}
	case IsYes(message.Body):
		answer = "allowed"
	case IsNo(message.Body):
		answer = "denied"
	default:
		return nil, nil
	}
	now := int64(message.CreatedAt)
	// A typed reply looks at the questions that are still open; a button finds its own, also an expired one.
	since := int64(0)
	if input.Answer == nil {
		since = now - ApprovalLifetimeMs
	}
	rows, err := tx.QueryContext(ctx, "SELECT id, author_id, nonce, body, blocks, created_at FROM chat_messages "+
		"WHERE conversation_id = $1 AND thread_root_id IS NOT DISTINCT FROM $2 AND kind = 'message' "+
		"AND deleted_at IS NULL AND nonce LIKE 'approve:%' AND created_at > $3 ORDER BY created_at, id",
		input.ConversationID, message.ThreadRootID, since)
	if err != nil {
		return nil, err
	}
	type question struct {
		messageID, author id.ID
		nonce, body       string
		blocks            sql.NullString
		createdAt         int64
	}
	var questions []question
	for rows.Next() {
		var q question
		if err := rows.Scan(&q.messageID, &q.author, &q.nonce, &q.body, &q.blocks, &q.createdAt); err != nil {
			rows.Close()
			return nil, err
		}
		if input.Answer == nil || approvalIDOf(q.nonce) == input.Answer.ApprovalID {
			questions = append(questions, q)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if input.Answer != nil && len(questions) == 0 {
		return nil, chat.ErrNotFound
	}
	var by string
	if err := tx.QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", message.AuthorID).Scan(&by); err != nil {
		return nil, err
	}
	var answered []chat.AnsweredQuestion
	for _, q := range questions {
		// Only an agent asks; only its driver answers, once, before it expires.
		if agent, _, err := CardOwner(ctx, tx, input.WorkspaceID, q.author); err != nil || !agent {
			if err == nil && input.Answer != nil {
				err = chat.ErrNotFound
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		row, err := loadApproval(ctx, tx, input.WorkspaceID, input.ConversationID, approvalIDOf(q.nonce))
		if err != nil {
			return nil, err
		}
		if row == nil || row.user != message.AuthorID.String() {
			if input.Answer != nil {
				return nil, chat.ErrNotFound
			}
			continue
		}
		var refusal error
		switch {
		case q.blocks.Valid && strings.Contains(q.blocks.String, `"agent_approval"`):
			refusal = errQuestionAnswered
		case row.expiresAt <= now || q.createdAt+ApprovalLifetimeMs <= now:
			refusal = errQuestionExpired
		case answer == "always" && (!row.ruleKey.Valid || !row.ruleLabel.Valid) && !row.recipients.Valid:
			refusal = errNoRuleOffered
		}
		if refusal != nil {
			if input.Answer != nil {
				return nil, refusal
			}
			continue
		}
		if answer == "denied" {
			// Closed: a later "yes" does not allow it; the agent asks again.
			if _, err := tx.ExecContext(ctx, "UPDATE "+row.table+" SET expires_at = $1 WHERE id = $2 AND used_at IS NULL",
				now, row.id); err != nil {
				return nil, err
			}
		}
		if answer == "always" {
			if err := saveApprovalRule(ctx, tx, input.WorkspaceID, message.AuthorID, row, input.Answer.Recipients,
				"chat-message:"+message.ID.String(), timestamp.Millis(now)); err != nil {
				return nil, err
			}
		}
		author := message.AuthorID.String()
		answered = append(answered, chat.AnsweredQuestion{MessageID: q.messageID, Body: answeredBody(q.body, answer, by),
			Answer: chat.ApprovalBlock{ApprovalID: row.id, Answer: answer, ByID: &author, ByName: &by, At: now}})
	}
	return answered, nil
}

// noRuleOffered answers "Always allow" on a question that offers no rule.
func noRuleOffered() error {
	return apiError(http.StatusConflict, "agent_approval_no_rule",
		"This older question offers no Always allow. Allow it once: the agent's next question offers it.")
}

// errRecipientNotOffered: an "Always allow" names an address that the email's question does not offer.
var errRecipientNotOffered = errors.New("the question does not offer this recipient")

// saveApprovalRule is the "Always allow" rule that the question offered, with its audit row when it is new. An
// email's question saves one rule per chosen recipient (chosen empty: every one it offers).
func saveApprovalRule(ctx context.Context, tx *sql.Tx, workspaceID, user id.ID, row *approvalRow, chosen []string,
	requestID string, now timestamp.Millis) error {
	if row.recipients.Valid {
		var offer RecipientOffer
		if err := json.Unmarshal([]byte(row.recipients.String), &offer); err != nil {
			return err
		}
		if len(chosen) == 0 {
			chosen = offer.Addresses
		}
		for _, address := range chosen {
			address = strings.ToLower(strings.TrimSpace(address))
			if !slices.Contains(offer.Addresses, address) {
				return errRecipientNotOffered
			}
			key, label := RecipientRuleKey(offer.Agent, address), RecipientRuleLabel(address)
			rule := &approvalRow{id: row.id, ruleKey: sql.NullString{String: key, Valid: true},
				ruleLabel: sql.NullString{String: label, Valid: true}}
			if err := saveApprovalRule(ctx, tx, workspaceID, user, rule, nil, requestID, now); err != nil {
				return err
			}
		}
		return nil
	}
	if rest, ok := strings.CutPrefix(row.ruleKey.String, browserSiteRulePrefix); ok {
		// a cloud browser site: the driver's allowed sites (as the desktop's Always allow), and the agent's use of
		// the browser, so the next run on the site asks nothing
		agentKey, site, _ := strings.Cut(rest, ":")
		if err := writeBrowserSite(ctx, tx, user, site, "allow", nil); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &user, Action: "agent_browser.site_allowed",
			Outcome: audit.Success, ResourceType: "agent_browser", RequestID: requestID, Now: now,
			Metadata: map[string]any{"host": site, "approval_id": row.id}}); err != nil {
			return err
		}
		name := "the agent"
		if agentKey != DefaultAgentKey {
			_ = tx.QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", agentKey).Scan(&name)
		} else if bot, err := botName(ctx, tx); err == nil && strings.TrimSpace(bot) != "" {
			name = bot
		}
		run := &approvalRow{id: row.id, ruleKey: sql.NullString{String: browserRunsRuleKey(agentKey), Valid: true},
			ruleLabel: sql.NullString{String: "Browser: " + name + " uses your Orbit browser", Valid: true}}
		return saveApprovalRule(ctx, tx, workspaceID, user, run, nil, requestID, now)
	}
	var integration *string
	if row.integration.Valid {
		integration = &row.integration.String
	}
	ruleID := id.New()
	made, err := tx.ExecContext(ctx, "INSERT INTO agent_approval_rules (id, workspace_id, user_id, integration_id, "+
		"rule_key, label, risky, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) "+
		"ON CONFLICT (workspace_id, user_id, rule_key) DO NOTHING", ruleID, workspaceID, user, integration,
		row.ruleKey.String, row.ruleLabel.String, nullString(row.ruleRisky), now)
	if err != nil {
		return err
	}
	if count, _ := made.RowsAffected(); count == 0 {
		return nil
	}
	return audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &user, Action: "agent_approval.rule_created",
		Outcome: audit.Success, ResourceType: "agent_approval", ResourceID: &ruleID, RequestID: requestID, Now: now,
		Metadata: map[string]any{"rule_key": row.ruleKey.String, "label": row.ruleLabel.String, "approval_id": row.id,
			"risky": row.ruleRisky.Valid}})
}

// answerApproval is a button on a question: it sends the driver's reply ("yes", or "no" for Deny) in the question's
// thread, with the answer, which goes on the question in the same transaction. 409 when the question has an answer
// already (from another device, or typed), 410 when it expired.
func (s *Service) answerApproval(c *httpx.Ctx) error {
	var body struct {
		Answer string `json:"answer"`
		// Recipients: Always allow on an email's question, for these of its recipients (all when absent).
		Recipients *[]string `json:"recipients"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if body.Answer != "allow" && body.Answer != "always" && body.Answer != "deny" {
		return invalid("The answer is allow, always or deny.")
	}
	var recipients []string
	if body.Recipients != nil {
		if body.Answer != "always" || len(*body.Recipients) == 0 || len(*body.Recipients) > 500 {
			return invalid("recipients go with always: one or more of the email's recipients.")
		}
		recipients = *body.Recipients
	}
	workspaceID, actor, _, err := s.approvalsMember(c)
	if err != nil {
		return err
	}
	approvalID := c.Path("approval_id")
	ctx := c.Context()
	var conversationID id.ID
	var root *id.ID
	err = s.db.Pool().QueryRowContext(ctx, "SELECT q.conversation_id, q.root_message_id FROM agent_integration_approvals q "+
		"JOIN agent_integrations i ON i.id = q.integration_id WHERE q.id = $1 AND i.workspace_id = $2 AND q.user_id = $3 "+
		"UNION ALL SELECT d.conversation_id, d.root_message_id FROM agent_drive_approvals d "+
		"WHERE d.id = $1 AND d.workspace_id = $2 AND d.user_id = $3", approvalID, workspaceID, actor.UserID).
		Scan(&conversationID, &root)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return unavailable(err)
	}
	reply := "yes"
	if body.Answer == "deny" {
		reply = "no"
	}
	message, err := s.chat.Send(ctx, workspaceID, actor.UserID, chat.SendInput{ConversationID: conversationID,
		ThreadRootID: root, Body: reply, Nonce: "answer:" + id.New().String(), TypedByPerson: true,
		Answer: &chat.ApprovalAnswer{ApprovalID: approvalID, Answer: body.Answer, Recipients: recipients}}, true)
	switch {
	case errors.Is(err, errQuestionAnswered):
		return apiError(http.StatusConflict, "agent_approval_answered", "This question already has an answer.")
	case errors.Is(err, errQuestionExpired):
		return apiError(http.StatusGone, "agent_approval_expired",
			"This question expired. The agent asks again if it still needs it.")
	case errors.Is(err, errNoRuleOffered):
		return noRuleOffered()
	case errors.Is(err, errRecipientNotOffered):
		return invalid("Choose recipients of this email.")
	case errors.Is(err, chat.ErrNotFound):
		return notFound()
	case err != nil:
		if chat.IsUnavailable(err) {
			return unavailable(err)
		}
		return apiError(http.StatusConflict, "agent_approval_refused", err.Error())
	}
	return c.OK(map[string]any{"message_id": message.ID})
}
