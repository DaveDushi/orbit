package external

// The card of an external agent (agent/external.rs, external_push.rs "The card"): its checks, its projects, its push
// settings, its view and the revocation of its credentials. The routes are in package agent
// (fork_s8b_external.go), next to the profiles they build on.

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// Scopes are SCOPES: the scopes an external agent's card may have. tasks:read is always on.
var Scopes = []string{"tasks:read", "tasks:write", "docs:read", "docs:write", "chat:read", "chat:write", "drive:read",
	"drive:write"}

const (
	// DefaultScopes: a new external agent reads and answers in chat, nothing else.
	DefaultScopes = "tasks:read chat:read chat:write"
	dayMillis     = 24 * 60 * 60 * 1000
	maxProjects   = 100
	noAppKey      = "Push needs the server's app key (ORBIT_APP_KEY)."
)

// TokenDays are the lifetimes of an agent token.
var TokenDays = []int64{30, 90, 365}

// Invalid is a refusal of a card's input: 422 validation_failed with this text.
type Invalid string

func (e Invalid) Error() string { return string(e) }

// ErrNotFound: the agent is not a live external agent of the workspace, or the credential is not its own.
var ErrNotFound = errors.New("external agent not found")

// CheckedScopes is checked_scopes: the card's scopes in canonical order, tasks:read always in.
func CheckedScopes(raw []string) (string, error) {
	for _, scope := range raw {
		if !contains(Scopes, scope) {
			return "", Invalid("An external agent can have only these permissions: tasks, docs, chat and Drive.")
		}
	}
	var out []string
	for _, scope := range Scopes {
		if scope == "tasks:read" || contains(raw, scope) {
			out = append(out, scope)
		}
	}
	return strings.Join(out, " "), nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// IsExternal is is_external: whether the profile is an external agent (deleted ones too).
func IsExternal(ctx context.Context, q db.Querier, profileID id.ID) (bool, error) {
	var found db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_profiles WHERE id = $1 AND kind = 'external')",
		profileID).Scan(&found)
	return bool(found), err
}

// SetProjects is set_projects: the agent's projects, live projects of the workspace that the caller sees.
func SetProjects(ctx context.Context, q db.Querier, workspaceID, actor, profileID id.ID, projectIDs []id.ID) error {
	if len(projectIDs) > maxProjects {
		return Invalid("An agent can have at most 100 projects.")
	}
	for _, project := range projectIDs {
		var visible db.Flag
		if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND workspace_id = $2 "+
			"AND deleted_at IS NULL AND "+access.UserSeesProjectSQL("projects.id", "$3")+")",
			project, workspaceID, actor).Scan(&visible); err != nil {
			return err
		}
		if !visible {
			return Invalid("One of the projects does not exist or is not yours to pick.")
		}
	}
	if _, err := q.ExecContext(ctx, "DELETE FROM agent_profile_projects WHERE agent_id = $1", profileID); err != nil {
		return err
	}
	for _, project := range projectIDs {
		if _, err := q.ExecContext(ctx, "INSERT INTO agent_profile_projects (agent_id, project_id) VALUES ($1, $2) "+
			"ON CONFLICT (agent_id, project_id) DO NOTHING", profileID, project); err != nil {
			return err
		}
	}
	return nil
}

// PushAllowsLocal: pushes may reach http and local URLs. The server refuses to start with the setting outside
// development (AllowLocalFromEnv), so a 1 here is development.
func PushAllowsLocal() bool { return strings.TrimSpace(os.Getenv(AllowLocalEnv)) == "1" }

// PushURL is a card body's Push URL, checked (checked_push_url): Set false leaves it; URL nil turns push off.
type PushURL struct {
	Set bool
	URL *string
}

// CheckedPushURL is checked_push_url.
func CheckedPushURL(raw *string, appKey *[32]byte) (PushURL, error) {
	if raw == nil {
		return PushURL{}, nil
	}
	value := strings.TrimSpace(*raw)
	if value == "" {
		return PushURL{Set: true}, nil
	}
	if appKey == nil {
		return PushURL{}, Invalid(noAppKey)
	}
	cleaned, ok := chat.CleanRequestURL(value, PushAllowsLocal())
	if !ok {
		return PushURL{}, Invalid("The Push URL must be an https address on a public host.")
	}
	return PushURL{Set: true, URL: &cleaned}, nil
}

// CheckedPushSigning is checked_push_signing: the push format and a pasted signing secret; nil leaves each.
func CheckedPushSigning(format, secret *string, appKey *[32]byte) (*string, *string, error) {
	if format != nil && *format != "orbit" && *format != "logicpair" {
		return nil, nil, Invalid("The push format must be orbit or logicpair.")
	}
	var pasted *string
	if secret != nil {
		if trimmed := strings.TrimSpace(*secret); trimmed != "" {
			pasted = &trimmed
		}
	}
	if pasted != nil {
		if appKey == nil {
			return nil, nil, Invalid(noAppKey)
		}
		if len(*pasted) < 16 || len(*pasted) > 256 {
			return nil, nil, Invalid("The signing secret must be 16 to 256 characters, with no spaces.")
		}
		for i := 0; i < len(*pasted); i++ {
			if c := (*pasted)[i]; c < '!' || c > '~' {
				return nil, nil, Invalid("The signing secret must be 16 to 256 characters, with no spaces.")
			}
		}
	}
	return format, pasted, nil
}

// Seal is the sealed form of a signing secret.
func Seal(key *[32]byte, secret string) ([]byte, error) {
	sealed, err := secretbox.EncryptSecret(key, secret)
	if err != nil {
		return nil, Invalid("The signing secret could not be stored.")
	}
	return sealed, nil
}

// SetPushSigning is set_push_signing, in the card's write transaction after the Push URL. A card that turns
// LogicPair on must bring LogicPair's secret.
func SetPushSigning(ctx context.Context, q db.Querier, appKey *[32]byte, profileID id.ID, format, secret *string) error {
	if format != nil {
		var before string
		if err := q.QueryRowContext(ctx, "SELECT push_format FROM agent_profiles WHERE id = $1", profileID).
			Scan(&before); err != nil {
			return err
		}
		if *format == "logicpair" && before != "logicpair" && secret == nil {
			return Invalid("Paste the event signing secret from LogicPair's Tenant Console.")
		}
		if _, err := q.ExecContext(ctx, "UPDATE agent_profiles SET push_format = $1 WHERE id = $2", *format,
			profileID); err != nil {
			return err
		}
	}
	if secret != nil && appKey != nil {
		sealed, err := Seal(appKey, *secret)
		if err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, "UPDATE agent_profiles SET push_secret = $1 WHERE id = $2", sealed,
			profileID); err != nil {
			return err
		}
	}
	return nil
}

// SetPushURL is set_push_url: a new URL pushes only inputs from now on; the first one makes the signing secret.
func SetPushURL(ctx context.Context, q db.Querier, appKey *[32]byte, profileID id.ID, url *string,
	now timestamp.Millis) error {
	if _, err := q.ExecContext(ctx, "UPDATE agent_profiles SET push_since = CASE WHEN push_url IS NOT DISTINCT FROM $1 "+
		"THEN push_since ELSE $2 END, push_url = $1 WHERE id = $3", url, now, profileID); err != nil {
		return err
	}
	if url != nil && appKey != nil {
		sealed, err := Seal(appKey, identity.GenerateOpaqueToken())
		if err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, "UPDATE agent_profiles SET push_secret = $1 WHERE id = $2 AND push_secret IS NULL",
			sealed, profileID); err != nil {
			return err
		}
	}
	return nil
}

// NewToken is a new agent token, shown once: orb_agent_ and 43 random characters, and its prefix.
func NewToken() (token, prefix string) {
	token = TokenPrefix + identity.GenerateOpaqueToken()
	return token, token[:len(TokenPrefix)+4]
}

// TokenHash is the stored hash of an agent token.
func TokenHash(token string) []byte { return hash(token) }

// ExpiresAt is the end of a token made now for days.
func ExpiresAt(now timestamp.Millis, days int64) int64 { return int64(now) + days*dayMillis }

// RevokeAll is revoke_all: in the delete's transaction, every grant and token of the agent stops at once.
func RevokeAll(ctx context.Context, q db.Querier, profileID id.ID, now timestamp.Millis) error {
	for _, statement := range []string{
		"UPDATE oauth_grants SET revoked_at = $1 WHERE agent_profile_id = $2 AND revoked_at IS NULL",
		"UPDATE agent_tokens SET revoked_at = $1 WHERE agent_id = $2 AND revoked_at IS NULL",
	} {
		if _, err := q.ExecContext(ctx, statement, now, profileID); err != nil {
			return err
		}
	}
	_, err := q.ExecContext(ctx, "UPDATE agent_profiles SET push_url = NULL, push_secret = NULL WHERE id = $1",
		profileID)
	return err
}

// View is view: the external part of an agent's card (keys as serde_json's sorted map writes them); nil for an
// internal agent. Tokens, connections and push are for owners and admins only (the profiles list clears them).
func View(ctx context.Context, q db.Querier, profileID string) (map[string]any, error) {
	var (
		workspaceID, scopes string
		allowDMs            db.Flag
		lastSeen            sql.NullInt64
		pushURL, pushFormat sql.NullString
	)
	err := q.QueryRowContext(ctx, "SELECT workspace_id, scopes, allow_dms, last_seen_at, push_url, push_format FROM agent_profiles "+
		"WHERE id = $1 AND kind = 'external'", profileID).Scan(&workspaceID, &scopes, &allowDMs, &lastSeen, &pushURL, &pushFormat)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	projects, err := rowsOf(ctx, q, "SELECT p.id, p.name FROM agent_profile_projects a JOIN projects p ON p.id = a.project_id "+
		"WHERE a.agent_id = $1 AND p.deleted_at IS NULL ORDER BY p.name, p.id", []any{profileID},
		func(rows *sql.Rows) (map[string]any, error) {
			var projectID, name string
			err := rows.Scan(&projectID, &name)
			return map[string]any{"id": projectID, "name": name}, err
		})
	if err != nil {
		return nil, err
	}
	tokens, err := rowsOf(ctx, q, "SELECT id, token_prefix, created_at, expires_at, last_used_at FROM agent_tokens "+
		"WHERE agent_id = $1 AND revoked_at IS NULL AND expires_at > $2 ORDER BY created_at DESC",
		[]any{profileID, int64(timestamp.Now())}, func(rows *sql.Rows) (map[string]any, error) {
			var (
				tokenID, prefix      string
				createdAt, expiresAt int64
				lastUsed             sql.NullInt64
			)
			err := rows.Scan(&tokenID, &prefix, &createdAt, &expiresAt, &lastUsed)
			return map[string]any{"id": tokenID, "prefix": prefix, "created_at": createdAt, "expires_at": expiresAt,
				"last_used_at": nullInt(lastUsed)}, err
		})
	if err != nil {
		return nil, err
	}
	// One row per connection: the first grant of its group.
	connections, err := rowsOf(ctx, q, "SELECT g.id, c.name AS client_name, a.display_name AS approved_by, g.created_at "+
		"FROM oauth_grants g JOIN oauth_clients c ON c.id = g.client_id LEFT JOIN users a ON a.id = g.approved_by "+
		"WHERE g.agent_profile_id = $1 AND g.revoked_at IS NULL AND g.id = g.group_id ORDER BY g.created_at DESC",
		[]any{profileID}, func(rows *sql.Rows) (map[string]any, error) {
			var (
				grantID, client string
				approvedBy      sql.NullString
				createdAt       int64
			)
			err := rows.Scan(&grantID, &client, &approvedBy, &createdAt)
			return map[string]any{"id": grantID, "client_name": client, "approved_by": nullString(approvedBy),
				"created_at": createdAt}, err
		})
	if err != nil {
		return nil, err
	}
	deliveries, err := rowsOf(ctx, q, "SELECT event_id, attempt, status, error, duration_ms, created_at FROM agent_push_deliveries "+
		"WHERE agent_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2", []any{profileID, maxDeliveries},
		func(rows *sql.Rows) (map[string]any, error) {
			var (
				eventID                        string
				attempt, durationMS, createdAt int64
				status                         sql.NullInt64
				failure                        sql.NullString
			)
			err := rows.Scan(&eventID, &attempt, &status, &failure, &durationMS, &createdAt)
			return map[string]any{"event_id": eventID, "attempt": attempt, "status": nullInt(status),
				"error": nullString(failure), "duration_ms": durationMS, "created_at": createdAt}, err
		})
	if err != nil {
		return nil, err
	}
	// push_state: after the newest try, ok, retrying, or failing (it was the last try of its input).
	var pushState any
	if len(deliveries) > 0 {
		newest := deliveries[0]
		status, _ := newest["status"].(int64)
		switch {
		case newest["status"] != nil && status >= 200 && status < 300:
			pushState = "ok"
		case newest["attempt"].(int64) >= MaxPushes:
			pushState = "failing"
		default:
			pushState = "retrying"
		}
	}
	return map[string]any{"workspace_id": workspaceID, "agent_id": profileID,
		"scopes": strings.Fields(scopes), "allow_dms": bool(allowDMs), "projects": projects,
		"last_seen_at": nullInt(lastSeen), "tokens": tokens, "connections": connections,
		"push_url": nullString(pushURL), "push_format": nullString(pushFormat), "push_state": pushState,
		"deliveries": deliveries}, nil
}

func rowsOf(ctx context.Context, q db.Querier, query string, args []any,
	scan func(*sql.Rows) (map[string]any, error)) ([]map[string]any, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func nullInt(value sql.NullInt64) any {
	if !value.Valid {
		return nil
	}
	return value.Int64
}

func nullString(value sql.NullString) any {
	if !value.Valid {
		return nil
	}
	return value.String
}

// Open reads a sealed signing secret.
func Open(key *[32]byte, sealed []byte) (string, error) { return secretbox.DecryptSecret(key, sealed) }
