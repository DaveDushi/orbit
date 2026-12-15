package agent

// Agent sandboxes, Orbit's side (Rust agent/sandbox.rs, docs/agent-sandbox-design.md sections 3-5): call tickets
// for the broker, call ends, the egress proxy's checks and reports, model token usage, budget notices and the sweep.
// The broker and the proxy authenticate with a bearer derived from the broker key (ORBIT_AGENT_SANDBOX_KEY_FILE);
// without it, or with ORBIT_AGENT_SANDBOX=off, every route answers sandbox_off. The answers to egress cards, typed
// yeses and the settings page are in egress.go.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/idna"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
)

const (
	ticketLifetimeMs  = 5 * 60 * 1_000
	maxTimeoutSeconds = 15 * 60
	sandboxMemoryMB   = 1024
	sandboxDiskMB     = 4096
	// lostAfterMs: a call without an end after its timeout and this long is closed as lost.
	lostAfterMs = 5 * 60 * 1_000
	// AllowOnceMs is how long an "Allow once" lasts; AskWaitMs how long a card's question waits.
	AllowOnceMs = 30 * 60 * 1_000
	AskWaitMs   = 30 * 60 * 1_000
	// maxCallHosts: at most this many named hosts per call.
	maxCallHosts = 10
)

// noticeLevels are the shares of a monthly limit (percent) at which budget notices go out.
var noticeLevels = []int64{80, 100}

// riskyHosts always ask, also with an "Allow always" rule; each also covers its subdomains.
var riskyHosts = []string{"webhook.site", "requestbin.com", "requestbin.net", "pipedream.net", "ngrok.io", "ngrok.app",
	"ngrok-free.app", "ngrok.dev", "trycloudflare.com", "localtunnel.me", "pastebin.com", "paste.ee", "hastebin.com",
	"transfer.sh", "file.io", "0x0.st", "bit.ly", "tinyurl.com", "is.gd", "t.co", "dropbox.com", "dropboxusercontent.com",
	"drive.google.com", "wetransfer.com", "we.tl", "s3.amazonaws.com", "storage.googleapis.com", "blob.core.windows.net",
	"gist.github.com", "gist.githubusercontent.com", "uploads.github.com"}

// AnnouncePresence tells the workspace that an agent's presence changed (external.Announce, set by the mount).
var AnnouncePresence = func(ctx context.Context, database *db.Database, userID id.ID) {}

// SandboxKeys are the broker key's derived keys (one per use).
type SandboxKeys struct {
	seal, ticket [32]byte
	service      string
}

func hmacOf(key []byte, parts ...[]byte) [32]byte {
	mac := hmac.New(sha256.New, key)
	for _, part := range parts {
		mac.Write(part)
	}
	var out [32]byte
	copy(out[:], mac.Sum(nil))
	return out
}

// NewSandboxKeys is the keys from the contents of the broker key file (at least 32 characters, white space around
// it ignored).
func NewSandboxKeys(key []byte) (*SandboxKeys, error) {
	key = []byte(strings.TrimSpace(string(key)))
	if len(key) < 32 {
		return nil, errors.New("the agent sandbox key must have at least 32 characters")
	}
	service := hmacOf(key, []byte("orbit-sandbox/service"))
	return &SandboxKeys{seal: hmacOf(key, []byte("orbit-sandbox/seal")), ticket: hmacOf(key, []byte("orbit-sandbox/ticket")),
		service: hex.EncodeToString(service[:])}, nil
}

// SandboxKeysFromEnv is ORBIT_AGENT_SANDBOX_KEY_FILE; nil when it is not set or ORBIT_AGENT_SANDBOX=off.
func SandboxKeysFromEnv() (*SandboxKeys, error) {
	if strings.TrimSpace(os.Getenv("ORBIT_AGENT_SANDBOX")) == "off" {
		return nil, nil
	}
	path := strings.TrimSpace(os.Getenv("ORBIT_AGENT_SANDBOX_KEY_FILE"))
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("ORBIT_AGENT_SANDBOX_KEY_FILE %s: %w", path, err)
	}
	return NewSandboxKeys(data)
}

// sealText is encrypt-then-MAC with HMAC-SHA256 only (the broker is Python without crypto packages): an HMAC counter
// keystream under the seal key; the ticket MAC covers the result.
func (k *SandboxKeys) sealText(plain []byte) string {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	sealed := append([]byte{}, nonce[:]...)
	for index := 0; index*32 < len(plain); index++ {
		var counter [4]byte
		binary.BigEndian.PutUint32(counter[:], uint32(index))
		block := hmacOf(k.seal[:], nonce[:], counter[:])
		chunk := plain[index*32 : min((index+1)*32, len(plain))]
		for i, b := range chunk {
			sealed = append(sealed, b^block[i])
		}
	}
	return base64.RawURLEncoding.EncodeToString(sealed)
}

func (k *SandboxKeys) sign(claims any) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(Canonical(claims)))
	mac := hmacOf(k.ticket[:], []byte("v1."), []byte(payload))
	return "v1." + payload + "." + base64.RawURLEncoding.EncodeToString(mac[:])
}

func (k *SandboxKeys) serviceAllows(header http.Header) bool {
	given, _ := httpx.BearerToken(header)
	return subtle.ConstantTimeCompare([]byte(given), []byte(k.service)) == 1
}

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/internal/agent/sandbox/calls", s.issueCall)
		r.HandleUndocumented("POST /api/internal/agent/sandbox/calls/{call_id}/end", s.endCall)
		r.HandleUndocumented("POST /api/internal/agent/egress/check", s.checkEgress)
		r.HandleUndocumented("POST /api/internal/agent/egress/done", s.egressDone)
		r.HandleUndocumented("POST /api/internal/agent/runs/{run_id}/usage", s.runUsage)
	})
}

func (s *Service) sandboxKeys() (*SandboxKeys, error) {
	if s.sandboxKeysValue == nil {
		return nil, apiError(http.StatusNotFound, "sandbox_off", "Agent sandboxes are off on this server.")
	}
	return s.sandboxKeysValue, nil
}

// serviceOnly is the broker and the egress proxy: the service bearer derived from the broker key.
func (s *Service) serviceOnly(c *httpx.Ctx) error {
	keys, err := s.sandboxKeys()
	if err != nil {
		return err
	}
	if !keys.serviceAllows(c.R.Header) {
		return apiError(http.StatusUnauthorized, "authentication_required", "The sandbox service key is missing or wrong.")
	}
	return nil
}

// isBot: agent is the default agent's bot user.
func isBot(ctx context.Context, q db.Querier, agent id.ID) (bool, error) {
	bot, err := BotUserID(ctx, q)
	return bot != nil && *bot == agent, err
}

// defaultSandboxOn: the default agent's Code sandbox switch is on in the workspace.
func defaultSandboxOn(ctx context.Context, q db.Querier, workspaceID id.ID) (bool, error) {
	var on db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_default_profiles WHERE workspace_id = $1 "+
		"AND sandbox_shell = 1)", workspaceID).Scan(&on)
	return bool(on), err
}

// defaultSandboxUsage is the default agent's sandbox CPU time and internet traffic this month in one workspace: the
// bot serves every workspace, so its use is counted from the workspace's calls, not from agent_sandbox_usage.
func defaultSandboxUsage(ctx context.Context, q db.Querier, workspaceID, agent any, now int64) (int64, int64, error) {
	start := time.UnixMilli(now).UTC()
	monthStart := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	var cpu, egress int64
	err := q.QueryRowContext(ctx, "SELECT CAST(COALESCE(SUM(cpu_ms), 0) AS BIGINT) AS cpu_ms, "+
		"CAST(COALESCE(SUM(egress_bytes), 0) AS BIGINT) AS egress_bytes FROM agent_sandbox_calls "+
		"WHERE agent_user_id = $1 AND workspace_id = $2 AND started_at >= $3", agent, workspaceID, monthStart).
		Scan(&cpu, &egress)
	return cpu, egress, err
}

// workID is the thread sandbox of one agent, thread and driver: nothing is shared between them.
func workID(agent id.ID, threadKey string, driver id.ID) string {
	digest := sha256.Sum256([]byte(agent.String() + ":" + threadKey + ":" + driver.String()))
	return hex.EncodeToString(digest[:16])
}

// NextMonthText is the month after now's, as people read it ("1 December 2026"): when the monthly limits start again.
func NextMonthText(now int64) string {
	t := time.UnixMilli(now).UTC()
	first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
	return first.Format("2 January 2006")
}

// closeLostCalls: calls without an end long after their timeout become lost; their tokens go.
func closeLostCalls(ctx context.Context, q db.Querier, now int64) (int64, error) {
	if _, err := q.ExecContext(ctx, "DELETE FROM sessions WHERE id IN (SELECT session_id FROM agent_sandbox_calls "+
		"WHERE status = 'running' AND started_at + timeout_seconds * 1000 + $1 < $2)", lostAfterMs, now); err != nil {
		return 0, err
	}
	result, err := q.ExecContext(ctx, "UPDATE agent_sandbox_calls SET status = 'lost', ended_at = $2, session_id = NULL "+
		"WHERE status = 'running' AND started_at + timeout_seconds * 1000 + $1 < $2", lostAfterMs, now)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// SandboxSweep is the scheduler's job (every round of the routines service): closes lost calls, and with agent
// sandboxes off on this server ends every running call. A cheap read first: the write transaction runs only when
// there is work.
func (s *Service) SandboxSweep(ctx context.Context, now int64) (lost, interrupted int64, err error) {
	off := s.sandboxKeysValue == nil
	var due db.Flag
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_sandbox_calls WHERE status = 'running' "+
		"AND ($3 = 1 OR started_at + timeout_seconds * 1000 + $1 < $2))", lostAfterMs, now, boolFlag(off)).Scan(&due); err != nil {
		return 0, 0, err
	}
	if !due {
		return 0, 0, nil
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	if lost, err = closeLostCalls(ctx, tx, now); err != nil {
		return 0, 0, err
	}
	if off {
		if interrupted, err = interruptCalls(ctx, tx, nil, "agent sandboxes are off on this server", now); err != nil {
			return 0, 0, err
		}
	}
	return lost, interrupted, tx.Commit()
}

// NoticeLevel is the highest notice level (80 or 100 %) that used has reached of limit. A limit of 0 sends none.
func NoticeLevel(used, limit int64) (int64, bool) {
	if limit <= 0 {
		return 0, false
	}
	for index := len(noticeLevels) - 1; index >= 0; index-- {
		level := noticeLevels[index]
		// Compared in 128 bits in Rust; used*100 and limit*level fit int64 for every stored limit.
		if float64(used)*100 >= float64(limit)*float64(level) {
			return level, true
		}
	}
	return 0, false
}

func bytesText(bytes int64) string {
	mib := float64(bytes) / (1024 * 1024)
	if mib >= 1024 {
		return strconv.FormatFloat(mib/1024, 'f', 1, 64) + " GiB"
	}
	return strconv.FormatFloat(mib, 'f', 0, 64) + " MiB"
}

// minutesText is CPU time in minutes: whole minutes, with one decimal under 10.
func minutesText(ms int64) string {
	if ms < 600_000 && ms%60_000 != 0 {
		return strconv.FormatFloat(float64(ms)/60_000, 'f', 1, 64)
	}
	return strconv.FormatInt(ms/60_000, 10)
}

// UsageText is a counter's use and limit, as the notice says them.
func UsageText(counter string, used, limit int64) string {
	switch counter {
	case "cpu":
		return minutesText(used) + " of " + minutesText(limit) + " CPU minutes"
	case "egress":
		return bytesText(used) + " of " + bytesText(limit)
	}
	return fmt.Sprintf("%d of %d tokens", used, limit)
}

func noticeText(agentName, counter string, level, used, limit, now int64) string {
	what, effect := "model tokens", "I cannot start new runs"
	switch counter {
	case "cpu":
		what, effect = "sandbox CPU time", "my sandbox commands are refused"
	case "egress":
		what, effect = "internet traffic", "my sandbox cannot reach the internet"
	}
	monthName := time.UnixMilli(now).UTC().Format("January 2006")
	usage, next := UsageText(counter, used, limit), NextMonthText(now)
	change := "Owners and admins can change the limit in Settings → Agentic → Agents → " + agentName + "."
	if level >= 100 {
		return fmt.Sprintf("I used all of my %s for %s (%s): %s until %s (UTC). %s", what, monthName, usage, effect, next, change)
	}
	return fmt.Sprintf("Heads-up: I used %d %% of my %s for %s (%s). At 100 %%, %s until %s (UTC). %s", level, what,
		monthName, usage, effect, next, change)
}

// SendBudgetNotices: after a counter of agent grew, the notices it reached this month, each once, as a DM from the
// agent to each owner and admin of its workspace. Never fails the count: errors are logged.
func (s *Service) SendBudgetNotices(ctx context.Context, agent string, now int64) {
	if err := s.budgetNotices(ctx, agent, now); err != nil {
		slog.Warn("agent sandbox budget notice", "error", err.Error())
	}
}

func (s *Service) budgetNotices(ctx context.Context, agent string, now int64) error {
	monthKey := month(now)
	var (
		workspace, name          string
		cpuLimit, egressLimit    int64
		tokensLimit, cpu, egress int64
		tokens                   int64
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT s.workspace_id, s.cpu_minutes_month, s.egress_bytes_month, "+
		"s.model_tokens_month, COALESCE(u.cpu_ms, 0) AS cpu_ms, COALESCE(u.egress_bytes, 0) AS egress_bytes, "+
		"COALESCE(u.model_tokens, 0) AS model_tokens, a.display_name FROM agent_sandbox_settings s "+
		"JOIN users a ON a.id = s.agent_user_id JOIN agent_profiles p ON p.user_id = s.agent_user_id AND p.deleted_at IS NULL "+
		"LEFT JOIN agent_sandbox_usage u ON u.agent_user_id = s.agent_user_id AND u.month = $2 WHERE s.agent_user_id = $1",
		agent, monthKey).Scan(&workspace, &cpuLimit, &egressLimit, &tokensLimit, &cpu, &egress, &tokens, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	type reached struct {
		counter            string
		level, used, limit int64
	}
	var all []reached
	for _, counter := range []reached{{"cpu", 0, cpu, cpuLimit * 60_000}, {"egress", 0, egress, egressLimit},
		{"tokens", 0, tokens, tokensLimit}} {
		if level, ok := NoticeLevel(counter.used, counter.limit); ok {
			counter.level = level
			all = append(all, counter)
		}
	}
	if len(all) == 0 {
		return nil
	}
	// A jump past 100 % marks 80 % as sent too; only the highest new level is sent.
	var due []reached
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range all {
		highestNew := false
		for _, notice := range noticeLevels {
			if notice > item.level {
				continue
			}
			result, err := tx.ExecContext(ctx, "INSERT INTO agent_sandbox_notices (agent_user_id, month, counter, level, "+
				"sent_at) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING", agent, monthKey, item.counter, notice, now)
			if err != nil {
				return err
			}
			written, _ := result.RowsAffected()
			highestNew = written == 1 && notice == item.level
		}
		if highestNew {
			due = append(due, item)
		}
	}
	admins, err := scanStrings(ctx, tx, "SELECT m.user_id FROM memberships m JOIN users u ON u.id = m.user_id "+
		"WHERE m.workspace_id = $1 AND m.role IN ('owner', 'admin') AND u.suspended_at IS NULL ORDER BY m.user_id", workspace)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	workspaceID, errW := id.Parse(workspace)
	agentID, errA := id.Parse(agent)
	if errW != nil || errA != nil {
		return nil
	}
	for _, item := range due {
		body := noticeText(name, item.counter, item.level, item.used, item.limit, now)
		for _, admin := range admins {
			adminID, err := id.Parse(admin)
			if err != nil {
				continue
			}
			dm, err := s.chat.OpenDm(ctx, workspaceID, agentID, []id.ID{adminID})
			if err != nil {
				slog.Warn("agent sandbox budget notice DM", "error", err.Error())
				continue
			}
			if _, err := s.chat.Send(ctx, workspaceID, agentID, chat.SendInput{ConversationID: dm, Body: body,
				Nonce: fmt.Sprintf("budget:%s:%s:%d", monthKey, item.counter, item.level)}, true); err != nil {
				slog.Warn("agent sandbox budget notice", "error", err.Error())
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------------------------
// Ticket and call token.

type issueBody struct {
	WorkspaceID  id.ID    `json:"workspace_id"`
	UserID       id.ID    `json:"user_id"`
	AgentUserID  id.ID    `json:"agent_user_id"`
	ThreadKey    string   `json:"thread_key"`
	ScriptSHA256 *string  `json:"script_sha256"`
	Timeout      *int64   `json:"timeout_seconds"`
	Hosts        []string `json:"hosts" default:""`
}

func (s *Service) issueCall(c *httpx.Ctx) error {
	var body issueBody
	if !axumJSONLoose(c, &body) {
		return nil
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	keys, err := s.sandboxKeys()
	if err != nil {
		return err
	}
	timeout := int64(120)
	if body.Timeout != nil {
		timeout = min(max(*body.Timeout, 1), maxTimeoutSeconds)
	}
	var script *string
	if body.ScriptSHA256 != nil && len(*body.ScriptSHA256) == 64 {
		if _, err := hex.DecodeString(*body.ScriptSHA256); err == nil {
			script = body.ScriptSHA256
		}
	}
	var hosts []string
	for _, raw := range body.Hosts {
		if host, ok := NormalizeHost(raw); ok && len(hosts) < maxCallHosts && !containsString(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	var hostsText *string
	if len(hosts) > 0 {
		text := Canonical(hosts)
		hostsText = &text
	}
	answer, refused, used, limit, err := s.issue(c.Context(), keys, body.WorkspaceID, body.UserID, body.AgentUserID,
		body.ThreadKey, timeout, script, hostsText)
	if err != nil {
		return unavailable(err)
	}
	switch refused {
	case "off":
		return apiError(http.StatusForbidden, "sandbox_off", "The sandbox is off for this agent.")
	case "budget":
		return httpx.NewError(http.StatusForbidden, "sandbox_budget_spent", "Forbidden",
			"This agent used its sandbox CPU time for this month ("+UsageText("cpu", used, limit)+"): sandbox commands "+
				"are refused until "+NextMonthText(int64(timestamp.Now()))+" (UTC). Chat tools still work. Owners and admins "+
				"can raise the limit on the agent's card.")
	case "not_allowed":
		return apiError(http.StatusForbidden, "sandbox_refused", "The person cannot use this agent's sandbox in this thread now.")
	}
	return c.OK(answer)
}

func (s *Service) issue(ctx context.Context, keys *SandboxKeys, workspaceID, driver, agent id.ID, threadKey string,
	timeout int64, script, hosts *string) (map[string]any, string, int64, int64, error) {
	now := int64(timestamp.Now())
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, "", 0, 0, err
	}
	defer tx.Rollback()
	if _, err := closeLostCalls(ctx, tx, now); err != nil {
		return nil, "", 0, 0, err
	}
	// The driver: an active member (not a guest) of a live workspace.
	var one int64
	err = tx.QueryRowContext(ctx, "SELECT 1 FROM memberships JOIN users ON users.id = memberships.user_id "+
		"JOIN workspaces ON workspaces.id = memberships.workspace_id WHERE memberships.user_id = $1 "+
		"AND memberships.workspace_id = $2 AND memberships.role <> 'guest' AND users.suspended_at IS NULL "+
		"AND workspaces.deleted_at IS NULL", driver, workspaceID).Scan(&one)
	member := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", 0, 0, err
	}
	// The agent: a live custom agent of this workspace with the sandbox tool, or the default agent (the bot) with
	// its Code sandbox switch on in this workspace. The default agent's threads and sessions have no agent user.
	isDefault, err := isBot(ctx, tx, agent)
	if err != nil {
		return nil, "", 0, 0, err
	}
	var ticked bool
	var threadAgent *id.ID
	if isDefault {
		if ticked, err = defaultSandboxOn(ctx, tx, workspaceID); err != nil {
			return nil, "", 0, 0, err
		}
	} else {
		threadAgent = &agent
		var tools sql.NullString
		err = tx.QueryRowContext(ctx, "SELECT tools FROM agent_profiles WHERE workspace_id = $1 AND user_id = $2 "+
			"AND deleted_at IS NULL", workspaceID, agent).Scan(&tools)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, "", 0, 0, err
		}
		ticked = containsString(decodeTools(tools), SandboxTool)
	}
	// The thread: running now, for this agent, driven by this person.
	var dry db.Flag
	err = tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_routine_runs r WHERE r.thread_key = t.thread_key "+
		"AND r.writes = 'dry') AS dry FROM agent_threads t WHERE t.thread_key = $1 AND t.workspace_id = $2 "+
		"AND t.driver_user_id = $3 AND t.agent_user_id IS NOT DISTINCT FROM $4 AND t.status = 'running'", threadKey,
		workspaceID, driver, threadAgent).Scan(&dry)
	running := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", 0, 0, err
	}
	if isDefault && member && running && !ticked {
		return nil, "off", 0, 0, nil
	}
	if !member || !ticked || !running {
		return nil, "not_allowed", 0, 0, nil
	}
	dryRun := bool(dry)
	var idle, cpuLimit, used int64
	if isDefault {
		// The default agent has the default limits in each workspace, against this workspace's use.
		idle, cpuLimit = defaultIdleMinutes, defaultCPUMinutes
		if used, _, err = defaultSandboxUsage(ctx, tx, workspaceID, agent, now); err != nil {
			return nil, "", 0, 0, err
		}
	} else {
		err = tx.QueryRowContext(ctx, "SELECT s.idle_minutes, s.cpu_minutes_month, COALESCE(u.cpu_ms, 0) AS cpu_ms "+
			"FROM agent_sandbox_settings s LEFT JOIN agent_sandbox_usage u ON u.agent_user_id = s.agent_user_id "+
			"AND u.month = $3 WHERE s.agent_user_id = $1 AND s.workspace_id = $2 AND s.enabled = 1", agent, workspaceID,
			month(now)).Scan(&idle, &cpuLimit, &used)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "off", 0, 0, nil
		}
		if err != nil {
			return nil, "", 0, 0, err
		}
	}
	if limit := cpuLimit * 60_000; used >= limit {
		return nil, "budget", used, limit, nil
	}
	// The call token: an agent session that the scope layer judges like any other, bound to this call.
	callID, sessionID := id.New(), id.New()
	token := agentctx.TokenPrefix + identity.GenerateOpaqueToken()
	proxyPassword := identity.GenerateOpaqueToken()
	passwordHash := sha256.Sum256([]byte(proxyPassword))
	tokenExpires := now + (timeout+60)*1_000
	if _, err := tx.ExecContext(ctx, "INSERT INTO sessions (id, token_hash, user_id, created_at, last_activity_at, "+
		"idle_expires_at, absolute_expires_at) VALUES ($1, $2, $3, $4, $4, $5, $5)", sessionID, session.TokenHash(token),
		driver, now, tokenExpires); err != nil {
		return nil, "", 0, 0, err
	}
	// The default agent's call token is a default agent session: its scope is the default agent's.
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_sessions (session_id, user_id, workspace_id, expires_at, "+
		"agent_user_id, dry_run, sandbox_call_id) VALUES ($1, $2, $3, $4, $5, $6, $7)", sessionID, driver, workspaceID,
		tokenExpires, threadAgent, boolFlag(dryRun), callID); err != nil {
		return nil, "", 0, 0, err
	}
	work := workID(agent, threadKey, driver)
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_sandbox_calls (id, workspace_id, agent_user_id, driver_user_id, "+
		"thread_key, work_id, session_id, proxy_password_hash, script_sha256, dry_run, status, timeout_seconds, started_at, "+
		"hosts) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'running', $11, $12, $13)", callID, workspaceID, agent,
		driver, threadKey, work, sessionID, passwordHash[:], script, boolFlag(dryRun), timeout, now, hosts); err != nil {
		return nil, "", 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", 0, 0, err
	}
	limits := map[string]any{"timeout_s": timeout, "memory_mb": sandboxMemoryMB, "cpu": 1, "disk_mb": sandboxDiskMB,
		"idle_minutes": idle}
	sealed := keys.sealText([]byte(Canonical(map[string]any{"token": token, "proxy_password": proxyPassword})))
	expiresAt := now + ticketLifetimeMs
	ticket := keys.sign(map[string]any{"call": callID.String(), "agent": agent.String(), "workspace": workspaceID.String(),
		"work": work, "exp": expiresAt, "limits": limits, "sealed": sealed})
	return map[string]any{"call_id": callID.String(), "ticket": ticket, "expires_at": expiresAt, "dry_run": dryRun,
		"limits": limits}, "", 0, 0, nil
}

// ---------------------------------------------------------------------------------------------
// Call end.

type endBody struct {
	Exit        *int64  `json:"exit"`
	TimedOut    bool    `json:"timed_out" default:""`
	Interrupted *string `json:"interrupted"`
	CPUMs       int64   `json:"cpu_ms" default:""`
}

func (s *Service) endCall(c *httpx.Ctx) error {
	var body endBody
	if !axumJSONLoose(c, &body) {
		return nil
	}
	keys, err := s.sandboxKeys()
	if err != nil {
		return err
	}
	// The sidecar ends a call only as interrupted: the broker alone knows its exit and CPU time.
	broker := keys.serviceAllows(c.R.Header)
	if !broker {
		if err := s.sidecarOnly(c); err != nil {
			return err
		}
		reason := "the run stopped the call"
		if body.Interrupted != nil {
			reason = *body.Interrupted
		}
		body = endBody{Interrupted: &reason}
	}
	callID, err := pathID(c, "call_id")
	if err != nil {
		return err
	}
	ctx := c.Context()
	now := int64(timestamp.Now())
	var interrupted *string
	if body.Interrupted != nil {
		text := truncateRunes(*body.Interrupted, 200)
		interrupted = &text
	}
	cpuMs := max(body.CPUMs, 0)
	var answer map[string]any
	var counted string
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var (
			workspace, agent, driver, thread, status string
			sessionID, hostsText                     sql.NullString
			cpuCounted                               int64
		)
		err = tx.QueryRowContext(ctx, "SELECT workspace_id, agent_user_id, driver_user_id, thread_key, session_id, status, "+
			"cpu_counted, hosts FROM agent_sandbox_calls WHERE id = $1", callID).Scan(&workspace, &agent, &driver, &thread,
			&sessionID, &status, &cpuCounted, &hostsText)
		if errors.Is(err, sql.ErrNoRows) {
			return errSaveNotFound
		}
		if err != nil {
			return err
		}
		// Only the first end ends the call (the broker may retry; a lost or interrupted call stays as it is).
		if status == "running" {
			if sessionID.Valid {
				if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE id = $1", sessionID.String); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE agent_sandbox_calls SET status = 'done', session_id = NULL, ended_at = $2, "+
				"exit_code = $3, timed_out = $4, interrupted = $5 WHERE id = $1", callID, now, body.Exit,
				boolFlag(body.TimedOut), interrupted); err != nil {
				return err
			}
		}
		// The broker's CPU time counts once, also when the sidecar, the off switch or the lost-call job ended it first.
		if broker && cpuCounted == 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE agent_sandbox_calls SET cpu_ms = $2, cpu_counted = 1 WHERE id = $1",
				callID, cpuMs); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO agent_sandbox_usage (agent_user_id, month, cpu_ms) VALUES ($1, $2, $3) "+
				"ON CONFLICT (agent_user_id, month) DO UPDATE SET cpu_ms = agent_sandbox_usage.cpu_ms + $3", agent, month(now),
				cpuMs); err != nil {
				return err
			}
			counted = agent
		}
		// The hosts the model named for this call join its card once it asked for one: one card asks for all.
		var named []string
		if hostsText.Valid {
			_ = json.Unmarshal([]byte(hostsText.String), &named)
		}
		if len(named) > 0 {
			var asked db.Flag
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_egress_request_calls l "+
				"JOIN agent_egress_requests r ON r.id = l.request_id WHERE l.call_id = $1 AND r.status = 'pending' "+
				"AND (r.expires_at IS NULL OR r.expires_at > $2))", callID, now).Scan(&asked); err != nil {
				return err
			}
			if asked {
				own := s.ownHost()
				for _, host := range named {
					if host == "orbit.internal" || host == own {
						continue
					}
					decision, _, _, err := hostDecision(ctx, tx, agent, workspace, driver, thread, host, 443, now)
					if err != nil {
						return err
					}
					if decision == "ask" {
						if _, err := askEgress(ctx, tx, callID.String(), workspace, agent, driver, thread, host, 443, now); err != nil {
							return err
						}
					}
				}
			}
		}
		pending, err := egressRows(ctx, tx, "SELECT r.id, r.host, r.port, r.expires_at FROM agent_egress_request_calls l "+
			"JOIN agent_egress_requests r ON r.id = l.request_id WHERE l.call_id = $1 AND r.status = 'pending' "+
			"AND (r.expires_at IS NULL OR r.expires_at > $2) ORDER BY r.created_at, r.id", callID, now)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT host, port, MIN(reason) AS reason FROM agent_egress_log WHERE call_id = $1 "+
			"AND decision IN ('deny', 'blocked') GROUP BY host, port ORDER BY host, port LIMIT 10", callID)
		if err != nil {
			return err
		}
		denied := []any{}
		for rows.Next() {
			var host, reason string
			var port int64
			if err := rows.Scan(&host, &port, &reason); err != nil {
				rows.Close()
				return err
			}
			denied = append(denied, map[string]any{"host": host, "port": port, "reason": reason})
		}
		rows.Close()
		answer = map[string]any{"egress_pending": pending, "egress_denied": denied}
		return tx.Commit()
	}()
	if errors.Is(err, errSaveNotFound) {
		return notFound()
	}
	if err != nil {
		return unavailable(err)
	}
	if counted != "" {
		s.SendBudgetNotices(ctx, counted, now)
	}
	return c.OK(answer)
}

// egressRows is id, host, port, expires_at rows of agent_egress_requests.
func egressRows(ctx context.Context, q db.Querier, query string, args ...any) ([]any, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []any{}
	for rows.Next() {
		var requestID, host string
		var port int64
		var expiresAt sql.NullInt64
		if err := rows.Scan(&requestID, &host, &port, &expiresAt); err != nil {
			return nil, err
		}
		list = append(list, map[string]any{"id": requestID, "host": host, "port": port, "expires_at": nullInt(expiresAt)})
	}
	return list, rows.Err()
}

// ---------------------------------------------------------------------------------------------
// Egress decisions.

var hostProfile = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.BidiRule())

// NormalizeHost is a host as rules see it: lower case, punycode, no trailing dot. False for IP literals and invalid
// names: no rule can allow them.
func NormalizeHost(raw string) (string, bool) {
	host := strings.TrimRight(strings.TrimSpace(raw), ".")
	if host == "" || strings.HasPrefix(host, "[") {
		return "", false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return "", false
	}
	ascii, err := hostProfile.ToASCII(host)
	if err != nil || ascii == "" || !strings.Contains(ascii, ".") || strings.ContainsAny(ascii, " /\\?#@:%<>[]^|") {
		return "", false
	}
	// The WHATWG host parser reads a name whose last label is a number as IPv4 (1.2, 0x7f.1).
	labels := strings.Split(ascii, ".")
	last := labels[len(labels)-1]
	if last != "" && looksNumeric(last) {
		return "", false
	}
	return ascii, true
}

func looksNumeric(label string) bool {
	lower := strings.ToLower(label)
	if strings.HasPrefix(lower, "0x") {
		_, err := strconv.ParseUint(lower[2:]+"0", 16, 64)
		return err == nil
	}
	_, err := strconv.ParseUint(lower, 10, 64)
	return err == nil
}

// RuleMatches: api.example.com matches only itself; *.example.com any subdomain at any depth, never example.com.
func RuleMatches(rule, host string) bool {
	if base, ok := strings.CutPrefix(rule, "*."); ok {
		rest, found := strings.CutSuffix(host, base)
		return found && len(rest) > 1 && strings.HasSuffix(rest, ".")
	}
	return rule == host
}

// IsRisky: on the risky list, itself or a subdomain of a listed host.
func IsRisky(host string) bool {
	for _, risky := range riskyHosts {
		if host == risky || RuleMatches("*."+risky, host) {
			return true
		}
	}
	return false
}

// ownHost is Orbit's own public host: never an egress target.
func (s *Service) ownHost() string {
	parsed, err := url.Parse(s.publicOrigin)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

type checkBody struct {
	CallID        id.ID  `json:"call_id"`
	ProxyPassword string `json:"proxy_password"`
	Host          string `json:"host"`
	Port          int64  `json:"port"`
}

func (s *Service) checkEgress(c *httpx.Ctx) error {
	var body checkBody
	if !axumJSONLoose(c, &body) {
		return nil
	}
	if err := s.serviceOnly(c); err != nil {
		return err
	}
	decision, err := s.decide(c.Context(), &body)
	if err != nil {
		return unavailable(err)
	}
	if decision == nil {
		return apiError(http.StatusForbidden, "egress_call_unknown", "No such call, or a wrong proxy password.")
	}
	return c.OK(decision)
}

// decide is section 4's decision order: (1) agent off or budget spent → deny; (2) deny rule, or a Deny for this
// thread and driver → deny; (3) risky host → ask, unless Allowed once here; (4) allow rule → allow; (5) Allowed once
// for this thread and driver → allow; (6) else ask. nil: the call or its password is wrong.
func (s *Service) decide(ctx context.Context, body *checkBody) (map[string]any, error) {
	now := int64(timestamp.Now())
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var (
		workspace, agent, driver, thread, status string
		passwordHash                             []byte
		enabled, cpuLimit, egressLimit, deleted  sql.NullInt64
		cpu, egress                              int64
	)
	err = tx.QueryRowContext(ctx, "SELECT c.workspace_id, c.agent_user_id, c.driver_user_id, c.thread_key, c.status, "+
		"c.proxy_password_hash, s.enabled, s.cpu_minutes_month, s.egress_bytes_month, p.deleted_at, "+
		"COALESCE(u.cpu_ms, 0) AS cpu_ms, COALESCE(u.egress_bytes, 0) AS egress_bytes FROM agent_sandbox_calls c "+
		"LEFT JOIN agent_sandbox_settings s ON s.agent_user_id = c.agent_user_id "+
		"LEFT JOIN agent_profiles p ON p.user_id = c.agent_user_id "+
		"LEFT JOIN agent_sandbox_usage u ON u.agent_user_id = c.agent_user_id AND u.month = $2 WHERE c.id = $1",
		body.CallID, month(now)).Scan(&workspace, &agent, &driver, &thread, &status, &passwordHash, &enabled, &cpuLimit,
		&egressLimit, &deleted, &cpu, &egress)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	given := sha256.Sum256([]byte(body.ProxyPassword))
	if subtle.ConstantTimeCompare(given[:], passwordHash) != 1 {
		return nil, nil
	}
	// The default agent: its switch in the call's workspace, the default limits and this workspace's use.
	if agentID, err := id.Parse(agent); err == nil {
		isDefault, err := isBot(ctx, tx, agentID)
		if err != nil {
			return nil, err
		}
		if isDefault {
			workspaceID, err := id.Parse(workspace)
			if err != nil {
				return nil, err
			}
			on, err := defaultSandboxOn(ctx, tx, workspaceID)
			if err != nil {
				return nil, err
			}
			enabled = sql.NullInt64{Int64: boolFlag(on), Valid: true}
			cpuLimit = sql.NullInt64{Int64: defaultCPUMinutes, Valid: true}
			egressLimit = sql.NullInt64{Int64: defaultEgressBytes, Valid: true}
			if cpu, egress, err = defaultSandboxUsage(ctx, tx, workspace, agent, now); err != nil {
				return nil, err
			}
		}
	}
	host, isHost := NormalizeHost(body.Host)
	port := body.Port
	decision, reason, rule := "deny", "", (*string)(nil)
	switch {
	case status != "running":
		reason = "the call ended"
	case !(enabled.Valid && enabled.Int64 == 1 && !deleted.Valid):
		reason = "the sandbox is off for this agent"
	case egress >= egressLimit.Int64:
		reason = "the agent's internet traffic for this month is spent"
	case cpu >= cpuLimit.Int64*60_000:
		reason = "the agent's sandbox CPU time for this month is spent"
	case !isHost:
		reason = "not a host name (IP addresses are never allowed)"
	case port < 1 || port > 65_535:
		reason = "not a port"
	case host == "orbit.internal" || host == s.ownHost():
		reason = "Orbit is reached through orbit.internal only"
	default:
		if decision, reason, rule, err = hostDecision(ctx, tx, agent, workspace, driver, thread, host, port, now); err != nil {
			return nil, err
		}
		if decision == "allow" && rule != nil {
			if _, err := tx.ExecContext(ctx, "UPDATE agent_egress_rules SET last_used_at = $2 WHERE id = $1", *rule, now); err != nil {
				return nil, err
			}
		}
	}
	var requestID *string
	if decision == "ask" && isHost {
		asked, err := askEgress(ctx, tx, body.CallID.String(), workspace, agent, driver, thread, host, port, now)
		if err != nil {
			return nil, err
		}
		requestID = &asked
	}
	// The log keeps what was asked: the normalized host, or the raw value cut short when it is not one.
	logged := host
	if !isHost {
		logged = truncateRunes(body.Host, 100)
	}
	logID := id.New().String()
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_egress_log (id, call_id, workspace_id, agent_user_id, driver_user_id, "+
		"host, port, decision, reason, rule_id, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)", logID,
		body.CallID, workspace, agent, driver, logged, port, decision, reason, rule, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	var hostValue any
	if isHost {
		hostValue = host
	}
	return map[string]any{"decision": decision, "reason": reason, "host": hostValue, "rule_id": rule,
		"request_id": requestID, "log_id": logID}, nil
}

// hostDecision is steps 2 to 6 of the decision order for one host name. Changes nothing.
func hostDecision(ctx context.Context, q db.Querier, agent, workspace, driver, thread, host string, port, now int64) (string,
	string, *string, error) {
	rows, err := q.QueryContext(ctx, "SELECT id, host, action FROM agent_egress_rules WHERE agent_user_id = $1 "+
		"AND workspace_id = $2 AND port = $3 ORDER BY action DESC, id", agent, workspace, port)
	if err != nil {
		return "", "", nil, err
	}
	type rule struct{ id, host, action string }
	var rules []rule
	for rows.Next() {
		var r rule
		if err := rows.Scan(&r.id, &r.host, &r.action); err != nil {
			rows.Close()
			return "", "", nil, err
		}
		rules = append(rules, r)
	}
	rows.Close()
	matching := func(action string) *string {
		for _, r := range rules {
			// A risky host is allowed only by a rule that names it (Always allow on its own card), never by a
			// wildcard made for other hosts.
			wildcardOnRisky := action == "allow" && strings.HasPrefix(r.host, "*.") && IsRisky(host)
			if r.action == action && RuleMatches(r.host, host) && !wildcardOnRisky {
				found := r.id
				return &found
			}
		}
		return nil
	}
	if found := matching("deny"); found != nil {
		return "deny", "a deny rule", found, nil
	}
	answers, err := scanStrings(ctx, q, "SELECT status FROM agent_egress_requests WHERE agent_user_id = $1 "+
		"AND thread_key = $2 AND driver_user_id = $3 AND host = $4 AND port = $5 AND status IN ('allowed', 'denied') "+
		"AND (expires_at IS NULL OR expires_at > $6)", agent, thread, driver, host, port, now)
	if err != nil {
		return "", "", nil, err
	}
	if containsString(answers, "denied") {
		return "deny", "denied in this thread", nil, nil
	}
	allowedOnce := containsString(answers, "allowed")
	if found := matching("allow"); found != nil {
		return "allow", "an allow rule", found, nil
	}
	if allowedOnce {
		return "allow", "allowed once in this thread", nil, nil
	}
	return "ask", "no rule for this host", nil, nil
}

// askEgress is the request that waits for host:port in this thread for this driver (one at most; a new one when none
// waits), linked to call: every call that asked keeps its card on the request.
func askEgress(ctx context.Context, q db.Querier, call, workspace, agent, driver, thread, host string, port, now int64) (string,
	error) {
	var requestID string
	err := q.QueryRowContext(ctx, "SELECT id FROM agent_egress_requests WHERE agent_user_id = $1 AND thread_key = $2 "+
		"AND driver_user_id = $3 AND host = $4 AND port = $5 AND status = 'pending' AND (expires_at IS NULL OR expires_at > $6)",
		agent, thread, driver, host, port, now).Scan(&requestID)
	if errors.Is(err, sql.ErrNoRows) {
		requestID = id.New().String()
		if _, err := q.ExecContext(ctx, "INSERT INTO agent_egress_requests (id, workspace_id, agent_user_id, driver_user_id, "+
			"thread_key, call_id, host, port, status, created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, "+
			"'pending', $9, $10)", requestID, workspace, agent, driver, thread, call, host, port, now, now+AskWaitMs); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	_, err = q.ExecContext(ctx, "INSERT INTO agent_egress_request_calls (request_id, call_id) VALUES ($1, $2) "+
		"ON CONFLICT (request_id, call_id) DO NOTHING", requestID, call)
	return requestID, err
}

type doneBody struct {
	LogID      id.ID   `json:"log_id"`
	CallID     id.ID   `json:"call_id"`
	BytesUp    int64   `json:"bytes_up"`
	BytesDown  int64   `json:"bytes_down"`
	DurationMs int64   `json:"duration_ms"`
	Blocked    *string `json:"blocked"`
}

// egressDone is the proxy's report of one allowed connection. Counts once per log row: the bytes go into the row,
// the call and the agent's month.
func (s *Service) egressDone(c *httpx.Ctx) error {
	var body doneBody
	if !axumJSONLoose(c, &body) {
		return nil
	}
	if err := s.serviceOnly(c); err != nil {
		return err
	}
	ctx := c.Context()
	now := int64(timestamp.Now())
	up, down := max(body.BytesUp, 0), max(body.BytesDown, 0)
	var blocked *string
	if body.Blocked != nil {
		text := truncateRunes(*body.Blocked, 200)
		blocked = &text
	}
	var counted string
	err := func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		err = tx.QueryRowContext(ctx, "UPDATE agent_egress_log SET bytes_up = $3, bytes_down = $4, duration_ms = $5, "+
			"done_at = $6, decision = CASE WHEN $7 = 1 THEN 'blocked' ELSE decision END, reason = COALESCE($8, reason) "+
			"WHERE id = $1 AND call_id = $2 AND decision = 'allow' AND done_at IS NULL RETURNING agent_user_id",
			body.LogID, body.CallID, up, down, max(body.DurationMs, 0), now, boolFlag(blocked != nil), blocked).Scan(&counted)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE agent_sandbox_calls SET egress_bytes = egress_bytes + $2 WHERE id = $1",
			body.CallID, up+down); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_sandbox_usage (agent_user_id, month, egress_bytes) VALUES ($1, $2, $3) "+
			"ON CONFLICT (agent_user_id, month) DO UPDATE SET egress_bytes = agent_sandbox_usage.egress_bytes + $3", counted,
			month(now), up+down); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	if counted != "" {
		s.SendBudgetNotices(ctx, counted, now)
	}
	return c.OK(map[string]any{"counted": counted != ""})
}

type usageBody struct {
	AgentUserID id.ID `json:"agent_user_id"`
	Tokens      int64 `json:"tokens"`
}

// runUsage is the sidecar's report of one agent run's model tokens. Counts once per run id into the agent's month;
// only custom agents have a limit.
func (s *Service) runUsage(c *httpx.Ctx) error {
	var body usageBody
	if !axumJSONLoose(c, &body) {
		return nil
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	runID, err := pathID(c, "run_id")
	if err != nil {
		return err
	}
	ctx := c.Context()
	now := int64(timestamp.Now())
	agent := body.AgentUserID.String()
	tokens := max(body.Tokens, 0)
	custom, counted := false, false
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var exists db.Flag
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_profiles WHERE user_id = $1)", agent).
			Scan(&exists); err != nil {
			return err
		}
		if custom = bool(exists); !custom {
			return nil
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO agent_run_usage (run_id, agent_user_id, month, tokens, created_at) "+
			"VALUES ($1, $2, $3, $4, $5) ON CONFLICT (run_id) DO NOTHING", runID, agent, month(now), tokens, now)
		if err != nil {
			return err
		}
		written, _ := result.RowsAffected()
		if counted = written == 1; counted {
			if _, err := tx.ExecContext(ctx, "INSERT INTO agent_sandbox_usage (agent_user_id, month, model_tokens) "+
				"VALUES ($1, $2, $3) ON CONFLICT (agent_user_id, month) DO UPDATE SET model_tokens = "+
				"agent_sandbox_usage.model_tokens + $3", agent, month(now), tokens); err != nil {
				return err
			}
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	if !custom {
		return apiError(http.StatusNotFound, "not_found", "No such custom agent.")
	}
	if counted {
		s.SendBudgetNotices(ctx, agent, now)
		AnnouncePresence(ctx, s.db, body.AgentUserID)
	}
	return c.OK(map[string]any{"counted": counted})
}
