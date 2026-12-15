package agent

// The driver's "yes" to one write of the agent (Rust integrations.rs approve, is_yes, canonical, hash): bound to
// the driver, the thread, the integration (or the workspace's Drive, routines, send later, Trash), the tool and the
// hash of the arguments.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// ApprovalLifetimeMs is how long the driver has to answer "yes", and how long that answer counts.
const ApprovalLifetimeMs = 30 * 60 * 1_000

// Canonical is JSON with object keys in sorted order, as serde_json writes it, so equal arguments always hash the
// same.
func Canonical(value any) string {
	data, err := jsonx.Marshal(value)
	if err != nil {
		return "null"
	}
	return string(data)
}

// Readable is Canonical, one key per line, for the driver to read (serde_json's pretty printer).
func Readable(value any) string {
	data := Canonical(value)
	var out bytes.Buffer
	if json.Indent(&out, []byte(data), "", "  ") != nil {
		return data
	}
	return out.String()
}

// Hash is the hex SHA-256 of text.
func Hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// firstWord is the lowercase first word of body after any leading mentions (<@…>).
func firstWord(body string) string {
	text := strings.TrimSpace(body)
	for strings.HasPrefix(text, "<@") {
		_, after, found := strings.Cut(text[2:], ">")
		if !found {
			text = ""
			break
		}
		text = strings.TrimLeftFunc(after, unicode.IsSpace)
	}
	end := strings.IndexFunc(text, func(r rune) bool { return !unicode.IsLetter(r) })
	if end >= 0 {
		text = text[:end]
	}
	return strings.ToLower(text)
}

// IsYes: the first word after any mentions is yes or approve(d).
func IsYes(body string) bool {
	switch firstWord(body) {
	case "yes", "approve", "approved":
		return true
	}
	return false
}

// IsStop: the first word after any mentions is stop or cancel (a job stops).
func IsStop(body string) bool {
	switch firstWord(body) {
	case "stop", "cancel":
		return true
	}
	return false
}

// Approves is what an approval belongs to.
type Approves struct {
	// Kind is integration, drive, scheduled or trash.
	Kind string
	// ID is the integration's id or the workspace's id.
	ID string
}

func approvesIntegration(integrationID string) Approves {
	return Approves{"integration", integrationID}
}

// ApprovesDrive, ApprovesScheduled and ApprovesTrash belong to a workspace.
func ApprovesDrive(workspaceID string) Approves     { return Approves{"drive", workspaceID} }
func ApprovesScheduled(workspaceID string) Approves { return Approves{"scheduled", workspaceID} }
func ApprovesTrash(workspaceID string) Approves     { return Approves{"trash", workspaceID} }

// table is the table and the column that names what the approval belongs to (fixed names, never input).
func (a Approves) table() (string, string) {
	if a.Kind == "integration" {
		return "agent_integration_approvals", "integration_id"
	}
	// Routines, send later and the Trash share the Drive's table: all are per workspace, and the tool tells them
	// apart.
	return "agent_drive_approvals", "workspace_id"
}

// Approval is the answer to "may this write run now?": Granted (the approval is used) or the open one to ask about.
type Approval struct {
	Granted   bool
	ID        string
	ExpiresAt int64
}

// ApprovedScriptRun is scheduled runs' approved_script_run: a run of a routine's saved script that its creator
// approved needs no new yes. Set by the routines port; nil: none.
var ApprovedScriptRun = func(ctx context.Context, q db.Querier, conversationID string, root *string, user id.ID) (*string, error) {
	return nil, nil
}

// Approve is the approval of one write. It is granted (and used up, once) only when the driver posted a "yes" in
// that thread after it was made, and before it expired. Else a new one is made, or the open one is returned. Before
// that, the driver's "Never ask", approval mode and "Always allow" rules may let a write run without a question
// (policy, approval_policy.go); the question stores the rule it offers.
func Approve(ctx context.Context, database *db.Database, subject Approves, user id.ID, conversationID string,
	root *string, tool, argumentsHash string, policy *Policy) (Approval, error) {
	table, column := subject.table()
	now := int64(timestamp.Now())
	if subject.Kind != "scheduled" {
		run, err := ApprovedScriptRun(ctx, database.Pool(), conversationID, root, user)
		if err != nil {
			return Approval{}, err
		}
		if run != nil {
			return Approval{Granted: true, ID: "script-run:" + *run}, nil
		}
	}
	if by, err := autoAllow(ctx, database, policy, user, tool); err != nil || by != "" {
		return Approval{Granted: by != "", ID: by}, err
	}
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return Approval{}, err
	}
	defer tx.Rollback()
	var (
		openID               string
		createdAt, expiresAt int64
	)
	err = tx.QueryRowContext(ctx, "SELECT id, created_at, expires_at FROM "+table+" WHERE "+column+" = $1 "+
		"AND user_id = $2 AND conversation_id = $3 AND root_message_id IS NOT DISTINCT FROM $4 AND tool = $5 "+
		"AND arguments_hash = $6 AND used_at IS NULL AND expires_at > $7 ORDER BY created_at DESC LIMIT 1",
		subject.ID, user, conversationID, root, tool, argumentsHash, now).Scan(&openID, &createdAt, &expiresAt)
	if err == nil {
		replies, err := scanStrings(ctx, tx, "SELECT body FROM chat_messages WHERE conversation_id = $1 "+
			"AND thread_root_id IS NOT DISTINCT FROM $2 AND author_id = $3 AND kind = 'message' AND deleted_at IS NULL "+
			"AND created_at >= $4 ORDER BY created_at LIMIT 50", conversationID, root, user, createdAt)
		if err != nil {
			return Approval{}, err
		}
		for _, body := range replies {
			if IsYes(body) {
				if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET used_at = $1 WHERE id = $2 AND used_at IS NULL",
					now, openID); err != nil {
					return Approval{}, err
				}
				return Approval{Granted: true, ID: openID}, tx.Commit()
			}
		}
		return Approval{ID: openID, ExpiresAt: expiresAt}, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Approval{}, err
	}
	newID := id.New().String()
	expiresAt = now + ApprovalLifetimeMs
	var ruleKey, ruleLabel, ruleRisky *string
	if policy != nil {
		ruleKey, ruleLabel, ruleRisky = policy.offered()
	}
	args := []any{newID, subject.ID, user, conversationID, root, tool, argumentsHash, now, expiresAt, ruleKey, ruleLabel,
		ruleRisky}
	// An email's recipient offer (only the Drive's table has the column).
	recipientsColumn, recipientsValue := "", ""
	if offer := policy.recipientsJSON(); offer != nil && table == "agent_drive_approvals" {
		recipientsColumn, recipientsValue = ", mail_recipients", ", $13"
		args = append(args, *offer)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+table+" (id, "+column+", user_id, conversation_id, root_message_id, "+
		"tool, arguments_hash, created_at, expires_at, rule_key, rule_label, rule_risky"+recipientsColumn+") VALUES ($1, "+
		"$2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12"+recipientsValue+")", args...); err != nil {
		return Approval{}, err
	}
	return Approval{ID: newID, ExpiresAt: expiresAt}, tx.Commit()
}
