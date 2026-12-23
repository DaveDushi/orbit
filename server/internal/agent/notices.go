package agent

// The job agent.sign_in_notices: emails workspace admins when the team's sign-in of a
// connected MCP server ends within 14 days, or stopped working; and a person when their own
// sign-in (Connectors) does.

import (
	"context"
	"database/sql"

	"github.com/coollabsio/orbit/server/internal/mailer"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// expiryWarningMs: admins hear of a sign-in that ends within this time.
const expiryWarningMs = 14 * 24 * 60 * 60 * 1_000

// SendSignInNotices sends each due notice once (one server claims each row).
func SendSignInNotices(ctx context.Context, database *db.Database, mail *mailer.Mailer) error {
	enabled, err := mail.Enabled(ctx)
	if err != nil || !enabled {
		return err
	}
	now := timestamp.Now().Int64()
	rows, err := database.Pool().QueryContext(ctx, "SELECT i.id, i.workspace_id, i.name, i.oauth_grant_expires_at, "+
		"i.oauth_invalid_at, w.name AS workspace FROM agent_integrations i JOIN workspaces w ON w.id = i.workspace_id "+
		"WHERE i.oauth_sealed_connection IS NOT NULL AND i.oauth_expiry_notice_at IS NULL "+
		"AND (i.oauth_invalid_at IS NOT NULL OR i.oauth_grant_expires_at <= $1)", now+expiryWarningMs)
	if err != nil {
		return err
	}
	type due struct {
		id, workspaceID, tool, workspace string
		expiresAt, invalidAt             sql.NullInt64
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.workspaceID, &d.tool, &d.expiresAt, &d.invalidAt, &d.workspace); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, d := range list {
		claimed, err := database.Pool().ExecContext(ctx, "UPDATE agent_integrations SET oauth_expiry_notice_at = $1 "+
			"WHERE id = $2 AND oauth_expiry_notice_at IS NULL", now, d.id)
		if err != nil {
			return err
		}
		if n, _ := claimed.RowsAffected(); n == 0 {
			continue
		}
		admins, err := emails(ctx, database.Pool(), "SELECT u.email FROM memberships m JOIN users u ON u.id = m.user_id "+
			"WHERE m.workspace_id = $1 AND m.role IN ('owner', 'admin') AND u.suspended_at IS NULL", d.workspaceID)
		if err != nil {
			return err
		}
		var daysLeft *int64
		if d.expiresAt.Valid && !d.invalidAt.Valid {
			days := (max(d.expiresAt.Int64-now, 0) + 86_399_999) / 86_400_000
			daysLeft = &days
		}
		link := mail.Link("/settings/connectors")
		for _, email := range admins {
			mail.SendLater(mailer.AgentToolSignIn(email, d.workspace, d.tool, daysLeft, link, false))
		}
	}
	return sendPersonalNotices(ctx, database, mail, now)
}

// sendPersonalNotices: each person's own sign-in that ends within 14 days or stopped working, to that person, once.
func sendPersonalNotices(ctx context.Context, database *db.Database, mail *mailer.Mailer, now int64) error {
	rows, err := database.Pool().QueryContext(ctx, "SELECT c.integration_id, c.user_id, i.name, c.oauth_grant_expires_at, "+
		"c.oauth_invalid_at, w.name AS workspace, u.email FROM agent_integration_user_connections c "+
		"JOIN agent_integrations i ON i.id = c.integration_id JOIN workspaces w ON w.id = i.workspace_id "+
		"JOIN users u ON u.id = c.user_id "+
		"WHERE c.oauth_expiry_notice_at IS NULL AND u.suspended_at IS NULL "+
		"AND (c.oauth_invalid_at IS NOT NULL OR c.oauth_grant_expires_at <= $1)", now+expiryWarningMs)
	if err != nil {
		return err
	}
	type due struct {
		integrationID, userID, tool, workspace, email string
		expiresAt, invalidAt                          sql.NullInt64
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.integrationID, &d.userID, &d.tool, &d.expiresAt, &d.invalidAt, &d.workspace, &d.email); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, d := range list {
		claimed, err := database.Pool().ExecContext(ctx, "UPDATE agent_integration_user_connections "+
			"SET oauth_expiry_notice_at = $1 WHERE integration_id = $2 AND user_id = $3 AND oauth_expiry_notice_at IS NULL",
			now, d.integrationID, d.userID)
		if err != nil {
			return err
		}
		if n, _ := claimed.RowsAffected(); n == 0 {
			continue
		}
		var daysLeft *int64
		if d.expiresAt.Valid && !d.invalidAt.Valid {
			days := (max(d.expiresAt.Int64-now, 0) + 86_399_999) / 86_400_000
			daysLeft = &days
		}
		mail.SendLater(mailer.AgentToolSignIn(d.email, d.workspace, d.tool, daysLeft, mail.Link("/settings/connectors"), true))
	}
	return nil
}

func emails(ctx context.Context, q db.Querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return nil, err
		}
		out = append(out, email)
	}
	return out, rows.Err()
}
