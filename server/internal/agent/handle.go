package agent

// The @handle of an agent's bot user. People see the part of a member's email before `@` as
// their handle, so an agent's bot user has the email `<handle>@agents.orbit.invalid`, with the handle made from the
// agent's name: `Research Bot` is `@research-bot`. A handle is unique in the agent's workspace (`-2`, `-3` … on a
// clash with another member) and across all agents (the email is unique). Mentions, DMs and MCP use the user id,
// never the handle, so a new handle breaks nothing.

import (
	"context"
	"strconv"
	"strings"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// handleDomain never receives mail (RFC 2606).
const (
	handleDomain = "agents.orbit.invalid"
	handleMaxLen = 32
)

// Slug is the handle that name gives before a clash: lowercase ASCII letters and digits, other characters as one
// `-`. `agent` when nothing is left.
func Slug(name string) string {
	var slug strings.Builder
	for _, r := range name {
		for _, lower := range lowerRunes(r) {
			if lower < 128 && (unicode.IsLetter(lower) || unicode.IsDigit(lower)) {
				slug.WriteRune(lower)
			} else if slug.Len() > 0 && !strings.HasSuffix(slug.String(), "-") {
				slug.WriteByte('-')
			}
		}
	}
	text := slug.String()
	if len(text) > handleMaxLen {
		text = text[:handleMaxLen]
	}
	text = strings.TrimRight(text, "-")
	if text == "" {
		return "agent"
	}
	return text
}

// lowerRunes is the full Unicode lower-case mapping (one rune for all but a few; İ gives i + U+0307), which
// unicode.ToLower lacks; stored handles depend on it.
func lowerRunes(r rune) []rune {
	if r == 'İ' {
		return []rune{'i', '̇'}
	}
	return []rune{unicode.ToLower(r)}
}

// HandleEmail is the email of the bot user userID with a handle from name that no other member of workspaceID and
// no other agent has.
func HandleEmail(ctx context.Context, q db.Querier, workspaceID, userID id.ID, name string) (string, error) {
	base := Slug(name)
	for number := 1; ; number++ {
		handle := base
		if number > 1 {
			handle = base + "-" + strconv.Itoa(number)
		}
		email := handle + "@" + handleDomain
		var taken int64
		if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM users u WHERE u.id <> $1 AND (u.normalized_email = $2 "+
			"OR (lower(u.email) LIKE $3 AND EXISTS (SELECT 1 FROM memberships m "+
			"WHERE m.user_id = u.id AND m.workspace_id = $4)))", userID, email, handle+"@%", workspaceID).
			Scan(&taken); err != nil {
			return "", err
		}
		if taken == 0 {
			return email, nil
		}
	}
}

// SyncHandle gives the bot user userID the handle of name (after a create or a rename). Writes nothing when its
// email already is the one it gets.
func SyncHandle(ctx context.Context, q db.Querier, workspaceID, userID id.ID, name string, now timestamp.Millis) error {
	email, err := HandleEmail(ctx, q, workspaceID, userID, name)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, "UPDATE users SET email = $1, normalized_email = $1, updated_at = $2, "+
		"version = version + 1 WHERE id = $3 AND normalized_email <> $1", email, now, userID)
	return err
}

// BackfillHandles gives a handle to every agent bot user that still has an email of the form
// `agent-<user id>@orbit.invalid` (agents made before handles). Runs at each start; returns the changed users.
func BackfillHandles(ctx context.Context, database *db.Database) (int, error) {
	rows, err := database.Pool().QueryContext(ctx, "SELECT p.workspace_id, p.user_id, u.display_name FROM agent_profiles p "+
		"JOIN users u ON u.id = p.user_id WHERE u.normalized_email LIKE 'agent-%@orbit.invalid' "+
		"ORDER BY CASE WHEN p.deleted_at IS NULL THEN 0 ELSE 1 END, p.created_at, p.id")
	if err != nil {
		return 0, err
	}
	type agentRow struct {
		workspace, user string
		name            string
	}
	var list []agentRow
	for rows.Next() {
		var row agentRow
		if err := rows.Scan(&row.workspace, &row.user, &row.name); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	changed := 0
	for _, row := range list {
		workspaceID, errW := id.Parse(row.workspace)
		userID, errU := id.Parse(row.user)
		if errW != nil || errU != nil {
			continue
		}
		// a deleted agent keeps its name with " (deleted)"; its handle is the name it had
		name := strings.TrimSuffix(row.name, " (deleted)")
		if err := func() error {
			tx, err := database.ImmediateTransaction(ctx)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if err := SyncHandle(ctx, tx, workspaceID, userID, name, timestamp.Now()); err != nil {
				return err
			}
			return tx.Commit()
		}(); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}
