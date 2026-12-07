package external

// Agents' presence (agent/presence.rs). Agents hold no live connection, so Orbit decides what the members see of
// them: an agent shows as online while it can answer, and as offline when it cannot:
//
//   - an internal agent whose last run failed on the model provider's usage limit (agent_usage_limits, until a run
//     succeeds or the limit's reset time passes), or a custom agent past its model tokens for this month;
//   - an external agent with a connection error: no live credential (every agent token revoked or expired and no
//     OAuth connection left), or the newest push to its Push URL failed.
//
// The live socket's hello frame lists the agents that are online (S4: live calls OnlineAgents through a hook); a
// change goes to every member as a presence frame (Announce). The sidecar's health report that sets usage limits
// is S7's (/api/internal/agent/health); it uses UsageLimit and Announce.

import (
	"context"
	"database/sql"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// LongestResetTimerMillis is the longest wait for a usage limit's reset that a timer announces.
const LongestResetTimerMillis = 7 * 24 * 60 * 60 * 1000

// facts are what decide an agent's presence.
type facts struct {
	external bool
	// usageLimited: its last run failed on a usage limit; resetsAt, if the provider said it.
	usageLimited bool
	resetsAt     *int64
	tokensSpent  bool
	connected    bool
	pushFailed   bool
	// budgetSpent (fork: workspace agents): the workspace pays for the agent and its monthly model budget is used.
	budgetSpent bool
}

// online is online: online unless the agent cannot answer.
func online(f facts, now int64) bool {
	if f.external {
		return f.connected && !f.pushFailed
	}
	limited := f.usageLimited && (f.resetsAt == nil || *f.resetsAt > now)
	return !limited && !f.tokensSpent && !f.budgetSpent
}

var usageSigns = []string{"usage limit", "usage_limit", "usage_not_included", "insufficient_quota", "quota exceeded",
	"exceeded your current quota", "out of budget", "rate limit", "rate_limit", "too many requests"}

// UsageLimit is usage_limit: whether a run's error says that the model provider's usage limit, quota or rate
// limit was reached (limited), with the reset time when the error says it ("Try again in ~42 min.").
func UsageLimit(message string, now int64) (limited bool, resetsAt *int64) {
	message = strings.ToLower(message)
	for _, sign := range usageSigns {
		if strings.Contains(message, sign) {
			if after, ok := resetAfter(message); ok {
				at := now + after
				return true, &at
			}
			return true, nil
		}
	}
	return false, nil
}

// resetAfter is reset_after: "try again in ~42 min" (or seconds, hours, days) in milliseconds.
func resetAfter(message string) (int64, bool) {
	at := strings.Index(message, "try again in")
	if at < 0 {
		return 0, false
	}
	rest := strings.TrimLeft(message[at+len("try again in"):], " ~")
	digits := 0
	for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
		digits++
	}
	amount, err := strconv.ParseInt(rest[:digits], 10, 64)
	if err != nil {
		return 0, false
	}
	unitText := strings.TrimLeftFunc(rest[digits:], unicode.IsSpace)
	if unitText == "" {
		return 0, false
	}
	var unit int64
	switch unitText[0] {
	case 's':
		unit = 1_000
	case 'm':
		unit = 60_000
	case 'h':
		unit = 3_600_000
	case 'd':
		unit = 86_400_000
	default:
		return 0, false
	}
	if amount > (1<<63-1)/unit {
		return 0, false
	}
	return amount * unit, true
}

// month is sandbox::month: the UTC month of a time, as YYYY-MM.
func month(now int64) string { return time.UnixMilli(now).UTC().Format("2006-01") }

type agentPresence struct {
	userID id.ID
	online bool
}

// agentsOf: the agents of a workspace and whether each is online.
func agentsOf(ctx context.Context, database *db.Database, workspaceID id.ID) ([]agentPresence, error) {
	now := int64(timestamp.Now())
	rows, err := database.Pool().QueryContext(ctx, "SELECT u.id AS user_id, p.kind, l.agent_user_id AS limited, "+
		"l.resets_at, ss.model_tokens_month, COALESCE(su.model_tokens, 0) AS model_tokens, "+
		"(EXISTS (SELECT 1 FROM agent_tokens t WHERE t.agent_id = p.id AND t.revoked_at IS NULL "+
		"AND t.expires_at > $2) "+
		"OR EXISTS (SELECT 1 FROM oauth_grants g WHERE g.agent_profile_id = p.id "+
		"AND g.revoked_at IS NULL)) AS connected, "+
		"(SELECT CAST(CASE WHEN d.status BETWEEN 200 AND 299 THEN 0 ELSE 1 END AS BIGINT) "+
		"FROM agent_push_deliveries d WHERE d.agent_id = p.id AND p.push_url IS NOT NULL "+
		"ORDER BY d.created_at DESC, d.id DESC LIMIT 1) AS push_failed, "+
		"(SELECT CAST(CASE WHEN COALESCE(p.billing, dp.billing) = 'workspace' AND k.budget_micros IS NOT NULL "+
		"AND (SELECT COALESCE(SUM(mu.cost_micros), 0) FROM agent_model_usage mu WHERE mu.workspace_id = $1 "+
		"AND mu.month = $3) >= k.budget_micros THEN 1 ELSE 0 END AS BIGINT) FROM agent_model_keys k "+
		"WHERE k.workspace_id = $1 AND k.provider = 'anthropic') AS budget_spent "+
		"FROM memberships m "+
		"JOIN users u ON u.id = m.user_id AND u.suspended_at IS NULL "+
		"LEFT JOIN agent_profiles p ON p.user_id = u.id "+
		"LEFT JOIN agent_usage_limits l ON l.agent_user_id = u.id "+
		"LEFT JOIN agent_sandbox_settings ss ON ss.agent_user_id = u.id "+
		"LEFT JOIN agent_sandbox_usage su ON su.agent_user_id = u.id AND su.month = $3 "+
		"LEFT JOIN agent_default_profiles dp ON dp.workspace_id = $1 AND p.id IS NULL "+
		"WHERE m.workspace_id = $1 "+
		"AND ((p.id IS NOT NULL AND p.deleted_at IS NULL AND p.workspace_id = $1) "+
		"OR u.id IN (SELECT user_id FROM agent_bot))", workspaceID, now, month(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []agentPresence
	for rows.Next() {
		var (
			rawUser                     string
			kind, limited               sql.NullString
			resetsAt, tokensMonth, push sql.NullInt64
			budgetSpent                 sql.NullInt64
			tokens                      int64
			connected                   db.Flag
		)
		if err := rows.Scan(&rawUser, &kind, &limited, &resetsAt, &tokensMonth, &tokens, &connected,
			&push, &budgetSpent); err != nil {
			return nil, err
		}
		userID, err := id.Parse(rawUser)
		if err != nil {
			continue
		}
		f := facts{external: kind.Valid && kind.String == "external", usageLimited: limited.Valid,
			tokensSpent: tokensMonth.Valid && tokens >= tokensMonth.Int64, connected: bool(connected),
			pushFailed: push.Valid && push.Int64 == 1, budgetSpent: budgetSpent.Valid && budgetSpent.Int64 == 1}
		if resetsAt.Valid {
			f.resetsAt = &resetsAt.Int64
		}
		out = append(out, agentPresence{userID: userID, online: online(f, now)})
	}
	return out, rows.Err()
}

// OnlineAgents is online_agents: the agents of a workspace that show as online.
func OnlineAgents(ctx context.Context, database *db.Database, workspaceID id.ID) ([]id.ID, error) {
	agents, err := agentsOf(ctx, database, workspaceID)
	if err != nil {
		return nil, err
	}
	out := []id.ID{}
	for _, agent := range agents {
		if agent.online {
			out = append(out, agent.userID)
		}
	}
	return out, nil
}

// AgentShown is Shown::agent: an agent that can answer: online, with no custom status.
func AgentShown(userID id.ID) live.Shown { return live.Shown{UserID: userID, Status: "online"} }

// Announce is announce: tells the members of every workspace of the agent whether it is online now. A failure
// only costs the frame: the next connection gets the right list.
func Announce(ctx context.Context, database *db.Database, userID id.ID) {
	err := func() error {
		rows, err := database.Pool().QueryContext(ctx, "SELECT m.workspace_id FROM memberships m "+
			"JOIN workspaces w ON w.id = m.workspace_id WHERE m.user_id = $1 AND w.deleted_at IS NULL", userID)
		if err != nil {
			return err
		}
		var workspaces []id.ID
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				rows.Close()
				return err
			}
			if parsed, err := id.Parse(raw); err == nil {
				workspaces = append(workspaces, parsed)
			}
		}
		if err := rows.Close(); err != nil {
			return err
		}
		hub := live.Of(database)
		for _, workspaceID := range workspaces {
			agents, err := agentsOf(ctx, database, workspaceID)
			if err != nil {
				return err
			}
			isOnline := false
			for _, agent := range agents {
				isOnline = isOnline || (agent.userID == userID && agent.online)
			}
			hub.Signal(workspaceID, live.Workspace(), "presence", presenceFrame(userID, isOnline))
		}
		return nil
	}()
	if err != nil {
		slog.Warn("agent presence", "error", err.Error(), "agent", userID.String())
	}
}

// presenceFrame is LiveHub::agent_presence's event: the shown agent or offline, with "type" (keys sorted, as
// serde_json writes a Value).
func presenceFrame(userID id.ID, isOnline bool) map[string]any {
	if !isOnline {
		return map[string]any{"type": "presence", "user_id": userID, "status": "offline"}
	}
	return map[string]any{"type": "presence", "user_id": userID, "status": "online", "emoji": nil, "text": nil,
		"expires_at": nil}
}

// AnnounceProfile is announce_profile: Announce for an agent profile (an external agent's credential changed).
func AnnounceProfile(ctx context.Context, database *db.Database, profileID id.ID) {
	var raw string
	err := database.Pool().QueryRowContext(ctx, "SELECT user_id FROM agent_profiles WHERE id = $1", profileID).
		Scan(&raw)
	if err == sql.ErrNoRows {
		return
	}
	if err != nil {
		slog.Warn("agent presence", "error", err.Error(), "agent", profileID.String())
		return
	}
	if userID, err := id.Parse(raw); err == nil {
		Announce(ctx, database, userID)
	}
}
