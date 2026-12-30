// Package external is the fork's external agents: an agent profile with kind = 'external' that an outside client
// runs (Claude Code, Codex, a
// server, the Jean bridge). It is a bot user like the other agents, but Orbit never runs it: the client connects
// to /mcp as the bot user with an orb_agent_ token (or an OAuth grant "as agent"), pulls its inputs with
// wait_for_messages and answers with send_message.
//
// The agent core tables (agent_profiles, agent_inputs, agent_task_runs) and the recording of inputs belong to
// package agent; this package reads them and acknowledges inputs. Hooks lets the agent core plug in its calls.
package external

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/mcp"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// TokenPrefix is TOKEN_PREFIX.
const TokenPrefix = "orb_agent_"

const (
	// MaxEvents is the inputs one wait_for_messages returns at most.
	MaxEvents = 20
	// maxMessageFiles: files of one message, as for people.
	maxMessageFiles = 10
	// MaxWaitSeconds is the longest wait_for_messages.
	MaxWaitSeconds   = 50
	sendsPerMinute   = 60
	callsPerMinute   = 600
	statusMillis     = 2 * 60 * 1000
	refusalGraceMS   = 3_000
	lastSeenEveryMS  = 60_000
	maxTokenBytes    = 128
	maxAckIDs        = 100
	defaultWaitSecs  = 30
	waitPollInterval = 500
)

// Hooks are the agent core's calls from the external agents' tools; package agent sets them. A nil hook is skipped.
type Hooks struct {
	// StartQueuedTaskRuns is task_runs::start_queued_for: the agent's queued task runs become inputs. Never
	// fatal.
	StartQueuedTaskRuns func(ctx context.Context, agentUserID id.ID) error
	// ThreadReported is task_runs::thread_reported(key, Idle): an acknowledged task input ends its run.
	ThreadReported func(ctx context.Context, threadKey id.ID) error
	// RefuseMention is routes::refuse_mention: the refusal DM for a mention in a channel not on the card.
	// Without it, refused inputs stay for the sidecar.
	RefuseMention func(ctx context.Context, workspaceID, author, messageID, agentUserID id.ID, channel string)
	// Power runs a power call (mail, browser, routines) for the person who wrote the event
	// (agent.Service.ExternalPower); ErrPowerEvent when the event is not one the agent may act on.
	Power func(ctx context.Context, request PowerRequest) (*PowerAnswer, error)
	// RoutineAcked ends a routine run whose event the agent acknowledged (its header says it ran).
	RoutineAcked func(ctx context.Context, runID id.ID)
}

// Service is the external agents' MCP side: credentials, tools, files. One per server (Runtime state).
type Service struct {
	db      *db.Database
	chat    *chat.Store
	runtime *Runtime
	Hooks   Hooks
	// Reader reads the text of a document for get_message_file (S5 file reader); nil reads plain text only.
	Reader FileReader
}

func New(database *db.Database, chatStore *chat.Store) *Service {
	return &Service{db: database, chat: chatStore, runtime: NewRuntime()}
}

var _ mcp.AgentTools = (*Service)(nil)

func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// Authenticate is authenticate_token: the principal of an agent token that is not revoked or expired and whose
// agent is live. nil for every other token.
func (s *Service) Authenticate(ctx context.Context, token string) (*apitokens.Principal, error) {
	if !strings.HasPrefix(token, TokenPrefix) || len(token) > maxTokenBytes {
		return nil, nil
	}
	now := int64(timestamp.Now())
	var rawID, rawAgent string
	var lastUsed sql.NullInt64
	err := s.db.Pool().QueryRowContext(ctx, "SELECT id, agent_id, last_used_at FROM agent_tokens "+
		"WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > $2", hash(token), now).
		Scan(&rawID, &rawAgent, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tokenID, err1 := id.Parse(rawID)
	profileID, err2 := id.Parse(rawAgent)
	if err1 != nil || err2 != nil {
		return nil, nil
	}
	principal, err := s.Principal(ctx, profileID, tokenID)
	if err != nil || principal == nil {
		return principal, err
	}
	if !lastUsed.Valid || lastUsed.Int64 < now-lastSeenEveryMS {
		if _, err := s.db.Pool().ExecContext(ctx, "UPDATE agent_tokens SET last_used_at = $1 WHERE id = $2",
			now, tokenID); err != nil {
			return nil, err
		}
	}
	return principal, nil
}

// Principal is external::principal: the principal of a credential (token or OAuth grant) of the agent, and its
// "last seen" (at most one write a minute). nil when the agent is not live. S6: an OAuth grant "as agent"
// (oauth_grants.agent_profile_id) authenticates through this with the grant id as credentialID.
func (s *Service) Principal(ctx context.Context, profileID, credentialID id.ID) (*apitokens.Principal, error) {
	principal, err := s.PrincipalOf(ctx, profileID, credentialID)
	if err != nil || principal == nil {
		return principal, err
	}
	now := int64(timestamp.Now())
	_, err = s.db.Pool().ExecContext(ctx, "UPDATE agent_profiles SET last_seen_at = $1 WHERE id = $2 "+
		"AND (last_seen_at IS NULL OR last_seen_at < $3)", now, profileID, now-lastSeenEveryMS)
	return principal, err
}

// agentScopes are the scopes an agent's card gives a credential. A new scope stays off agents until it is added
// here: no manage scope, no deletes.
var agentScopes = []apitokens.Scope{apitokens.TasksRead, apitokens.TasksWrite, apitokens.DocsRead,
	apitokens.DocsWrite, apitokens.ChatRead, apitokens.DriveRead, apitokens.DriveWrite}

// PrincipalOf is principal_of: Principal without "last seen" (the push loop reads the card this way).
func (s *Service) PrincipalOf(ctx context.Context, profileID, credentialID id.ID) (*apitokens.Principal, error) {
	var rawWorkspace, rawUser, scopes string
	var allowDMs db.Flag
	err := s.db.Pool().QueryRowContext(ctx, "SELECT p.workspace_id, p.user_id, p.scopes, p.allow_dms "+
		"FROM agent_profiles p JOIN users u ON u.id = p.user_id "+
		"JOIN memberships m ON m.user_id = p.user_id AND m.workspace_id = p.workspace_id AND m.role <> 'guest' "+
		"JOIN workspaces w ON w.id = p.workspace_id "+
		"WHERE p.id = $1 AND p.kind = 'external' AND p.deleted_at IS NULL AND u.suspended_at IS NULL "+
		"AND w.deleted_at IS NULL", profileID).Scan(&rawWorkspace, &rawUser, &scopes, &allowDMs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	workspaceID, err1 := id.Parse(rawWorkspace)
	userID, err2 := id.Parse(rawUser)
	if err1 != nil || err2 != nil {
		return nil, nil
	}
	// The card's projects that the bot user sees: a private project needs the bot on its list.
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT projects.id FROM agent_profile_projects a "+
		"JOIN projects ON projects.id = a.project_id WHERE a.agent_id = $1 AND projects.workspace_id = $2 "+
		"AND projects.deleted_at IS NULL AND "+access.UserSeesProjectSQL("projects.id", "$3")+
		" ORDER BY projects.created_at, projects.id", profileID, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	projectIDs := []id.ID{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return nil, err
		}
		if parsed, err := id.Parse(raw); err == nil {
			projectIDs = append(projectIDs, parsed)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	granted := []apitokens.Scope{}
	for _, scope := range apitokens.ParseScopeList(scopes) {
		for _, allowed := range agentScopes {
			if scope == allowed {
				granted = append(granted, scope)
			}
		}
	}
	chatWrite := false
	powers := []string{}
	for _, name := range strings.Fields(scopes) {
		chatWrite = chatWrite || name == "chat:write"
		if contains(PowerScopes, name) {
			powers = append(powers, name)
		}
	}
	return &apitokens.Principal{TokenID: credentialID, WorkspaceID: workspaceID, ProjectIDs: projectIDs,
		CreatorID: userID, ActorID: userID, Scopes: granted,
		Agent: &apitokens.AgentLimits{ProfileID: profileID, UserID: userID, AllowDMs: bool(allowDMs),
			ChatWrite: chatWrite, Powers: powers}}, nil
}

// AllowCall counts one MCP call of the agent; false over 600 a minute.
func (s *Service) AllowCall(profileID id.ID) bool { return s.runtime.AllowCall(profileID) }

// AuditWrite is audit_write: external_agent.write in the audit log. Never fails the write it describes.
func (s *Service) AuditWrite(ctx context.Context, principal *apitokens.Principal, tool string, details map[string]any) {
	s.audit(ctx, principal, tool, details)
}

func (s *Service) audit(ctx context.Context, principal *apitokens.Principal, tool string, details any) {
	limits := principal.Agent
	if limits == nil {
		return
	}
	err := func() error {
		tx, err := s.db.ImmediateTransaction(context.WithoutCancel(ctx))
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := audit.Record(ctx, tx, principal.WorkspaceID, audit.Entry{ActorID: &limits.UserID,
			Action: "external_agent.write", Outcome: audit.Success, ResourceType: "agent_profile",
			ResourceID: &limits.ProfileID, RequestID: "mcp",
			Metadata: map[string]any{"tool": tool, "credential_id": principal.TokenID, "details": details},
			Now:      timestamp.Now()}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("external agent audit", "error", err.Error())
	}
}

// ConversationAllowed is agent_scope::conversation_allowed (apitokens.ConversationAllowed).
func ConversationAllowed(ctx context.Context, q apitokens.Querier, limits *apitokens.AgentLimits,
	conversationID id.ID) (bool, error) {
	return apitokens.ConversationAllowed(ctx, q, limits, conversationID)
}

// ConversationAllowed is the card check of a conversation, for the MCP chat tools.
func (s *Service) ConversationAllowed(ctx context.Context, limits *apitokens.AgentLimits, conversationID id.ID) (bool, error) {
	return apitokens.ConversationAllowed(ctx, s.db.Pool(), limits, conversationID)
}

// MessageAllowed is the card check of a message's conversation, for the MCP chat tools.
func (s *Service) MessageAllowed(ctx context.Context, limits *apitokens.AgentLimits, messageID id.ID) (bool, error) {
	return apitokens.MessageAllowed(ctx, s.db.Pool(), limits, messageID)
}

// Runtime is the per-server state of the agents' MCP tools: open waits, rate windows and "working" statuses.
type Runtime struct {
	mu       sync.Mutex
	waits    map[id.ID]uint64
	sends    map[id.ID]window
	calls    map[id.ID]window
	statuses map[statusKey]uint64
}

type window struct {
	minute int64
	count  int
}

// statusKey is a "working" status: (agent, conversation, thread).
type statusKey struct {
	agent, conversation id.ID
	thread              id.ID // zero: the main list
}

func NewRuntime() *Runtime {
	return &Runtime{waits: map[id.ID]uint64{}, sends: map[id.ID]window{}, calls: map[id.ID]window{},
		statuses: map[statusKey]uint64{}}
}

func (r *Runtime) counted(windows map[id.ID]window, agent id.ID, limit int) bool {
	minute := int64(timestamp.Now()) / 60_000
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := windows[agent]
	if entry.minute != minute {
		entry = window{minute: minute}
	}
	if entry.count >= limit {
		windows[agent] = entry
		return false
	}
	entry.count++
	windows[agent] = entry
	return true
}

func (r *Runtime) AllowCall(agent id.ID) bool { return r.counted(r.calls, agent, callsPerMinute) }

func (r *Runtime) allowSend(agent id.ID) bool { return r.counted(r.sends, agent, sendsPerMinute) }

func (r *Runtime) beginWait(credential id.ID) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.waits[credential]++
	return r.waits[credential]
}

func (r *Runtime) currentWait(credential id.ID, generation uint64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.waits[credential] == generation
}

func (r *Runtime) nextStatus(key statusKey) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.statuses[key]++
	return r.statuses[key]
}

func (r *Runtime) statusIs(key statusKey, generation uint64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statuses[key] == generation
}

func keyOf(limits *apitokens.AgentLimits, conversationID id.ID, thread *id.ID) statusKey {
	key := statusKey{agent: limits.ProfileID, conversation: conversationID}
	if thread != nil {
		key.thread = *thread
	}
	return key
}

// unavailable is the protocol error of a failed database call.
func unavailable(err error) *mcp.RPCError {
	slog.Warn("external agent tool", "error", err.Error())
	return mcp.InternalError("Service is unavailable")
}

func rawText(message string) (json.RawMessage, *mcp.RPCError) { return mcp.ToolRefusal(message), nil }
