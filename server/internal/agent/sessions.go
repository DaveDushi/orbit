package agent

// Short sessions for the agent to act as one person in one workspace. They are normal
// sessions rows, so the whole API judges them like the person's browser; agent_sessions marks them for the scope
// layer (scope.go).

import (
	"context"
	"errors"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
)

// SessionLifetimeMs is how long an agent session lives; the sidecar asks for a new one before it ends.
const SessionLifetimeMs = 15 * 60 * 1_000

// IssuedSession is a new agent session.
type IssuedSession struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	// DryRun: Orbit refuses this session's writes (a test run).
	DryRun bool `json:"dry_run"`
}

var (
	errNotMember = errors.New("the person is not an active member of the workspace")
	errNoRun     = errors.New("the person drives no agent run in the workspace")
)

// issueSession is a new agent session for userID in workspaceID: only for an active member who drives a running
// or waiting agent thread there (threadKey: that thread). It is a dry run when its thread is a routine run that may
// not write or a huddle's voice thread; without threadKey (an older sidecar) whenever the person drives such a run.
func issueSession(ctx context.Context, database *db.Database, userID, workspaceID id.ID, agent, threadKey *id.ID) (*IssuedSession, error) {
	now := timestamp.Now().Int64()
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var member string
	err = tx.QueryRowContext(ctx, "SELECT memberships.id FROM memberships JOIN users ON users.id = memberships.user_id "+
		"JOIN workspaces ON workspaces.id = memberships.workspace_id WHERE memberships.user_id = $1 "+
		"AND memberships.workspace_id = $2 AND memberships.role <> 'guest' AND users.suspended_at IS NULL "+
		"AND workspaces.deleted_at IS NULL", userID, workspaceID).Scan(&member)
	if err != nil {
		if isNoRows(err) {
			return nil, errNotMember
		}
		return nil, err
	}
	if agent != nil {
		live, err := liveAgent(ctx, tx, workspaceID, *agent)
		if err != nil {
			return nil, err
		}
		if live == nil {
			return nil, errNoRun
		}
	}
	thread := ""
	if threadKey != nil {
		thread = threadKey.String()
	}
	// Fork: the agent's thread of a huddle (huddles/voice_turns.go) is read-only too: what people say in a call
	// never makes it write.
	rows, err := tx.QueryContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_routine_runs r WHERE r.thread_key = t.thread_key "+
		"AND r.writes = 'dry') OR EXISTS (SELECT 1 FROM huddle_voice_turns vt WHERE vt.thread_key = t.thread_key) "+
		"AS dry FROM agent_threads t WHERE t.workspace_id = $1 AND t.driver_user_id = $2 "+
		"AND t.status IN ('running', 'waiting') AND t.agent_user_id IS NOT DISTINCT FROM $3 "+
		"AND ($4 = '' OR t.thread_key = $4)", workspaceID, userID, agent, thread)
	if err != nil {
		return nil, err
	}
	driving, dryRun := false, false
	for rows.Next() {
		var dry db.Flag
		if err := rows.Scan(&dry); err != nil {
			rows.Close()
			return nil, err
		}
		driving = true
		dryRun = dryRun || bool(dry)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !driving {
		return nil, errNoRun
	}
	// Ended agent sessions go here; the session rows go with them (and expire anyway).
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE id IN (SELECT session_id FROM agent_sessions "+
		"WHERE expires_at < $1)", now); err != nil {
		return nil, err
	}
	sessionID := id.New()
	token := agentctx.TokenPrefix + identity.GenerateOpaqueToken()
	expiresAt := now + SessionLifetimeMs
	if _, err := tx.ExecContext(ctx, "INSERT INTO sessions (id, token_hash, user_id, created_at, last_activity_at, "+
		"idle_expires_at, absolute_expires_at) VALUES ($1, $2, $3, $4, $4, $5, $5)",
		sessionID, session.TokenHash(token), userID, now, expiresAt); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_sessions (session_id, user_id, workspace_id, expires_at, "+
		"agent_user_id, dry_run) VALUES ($1, $2, $3, $4, $5, $6)",
		sessionID, userID, workspaceID, expiresAt, agent, boolFlag(dryRun)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &IssuedSession{Token: token, ExpiresAt: expiresAt, DryRun: dryRun}, nil
}

func boolFlag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
