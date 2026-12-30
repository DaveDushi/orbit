package huddles

// voice.go: the agent that listens in a huddle (.ai/huddle-voice.md): the workspace's choice, the Workers AI account
// of the installation, the month's use and its cap, and the switch in the huddle (anyone in it can turn the agent on
// or off, or make it quiet). The media and the decisions are in voice_room.go and voice_turns.go.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
	"github.com/coollabsio/orbit/server/internal/previews"
)

var aiTokenAAD = []byte("huddle-settings:ai-token")

// DefaultVoiceCapCents is a workspace's monthly Workers AI limit when it set none (USD 10).
const DefaultVoiceCapCents = 1000

// VoiceOn is the agent that listens in a huddle, in the huddle state.
type VoiceOn struct {
	// DriverID is the person whose agent it is (who turned it on, or started the huddle).
	DriverID    id.ID `json:"driver_id"`
	AgentUserID id.ID `json:"agent_user_id"`
	// AgentName is its display name ("Donna Agent"): the clients say its first word.
	AgentName string `json:"agent_name"`
	// State: on (listening), paused (the monthly limit, or Workers AI failed: Detail says why).
	State  string  `json:"state"`
	Detail *string `json:"detail"`
	// Quiet: it answers when asked, but makes no comment of its own.
	Quiet     bool             `json:"quiet"`
	StartedAt timestamp.Millis `json:"started_at"`
}

// Voice is what the listening agent needs besides the huddles.
type Voice struct {
	AI *AIClient
	// Origin is the public https origin that Cloudflare's adapters reach (the app host); "" turns the agent off.
	Origin string
	// Decide asks the workspace's decision model (agent.Service.Decide); nil: the agent only answers when asked.
	Decide Decider
	// Answer is the team agent's spoken answer (agent.Service.AnswerInHuddle); nil: the agent cannot answer.
	Answer Answerer
	// Runner names this server for the lease of a huddle's adapters.
	Runner string
}

// VoiceOffError: the agent cannot listen now, with a reason for the people.
type VoiceOffError struct{ Detail string }

func (e *VoiceOffError) Error() string { return e.Detail }

// SetVoice gives the store what the listening agent needs. Without it the agent cannot listen.
func (s *Store) SetVoice(voice Voice) {
	s.voice = newVoiceRuntime(s, voice)
}

// VoiceSettings is a workspace's choice about the agent in huddles.
type VoiceSettings struct {
	// Enabled: the agent listens in new huddles (and may be turned on in one).
	Enabled bool `json:"enabled"`
	// Comments: it may speak without being asked.
	Comments bool `json:"comments"`
	// Language: en, multi or he.
	Language        string `json:"language"`
	MonthlyCapCents int64  `json:"monthly_cap_cents"`
	// Usage is this month's Workers AI use of the workspace.
	Usage VoiceUsage `json:"usage"`
	// Available: the team agent can listen in this workspace; else Reason says why not.
	Available bool    `json:"available"`
	Reason    *string `json:"reason"`
	// AgentName is the team agent that listens ("Nora"); null without one.
	AgentName *string `json:"agent_name"`
	CanEdit   bool    `json:"can_edit"`
}

// VoiceUsage is a month's Workers AI use of a workspace.
type VoiceUsage struct {
	Month        string `json:"month"`
	AudioSeconds int64  `json:"audio_seconds"`
	TTSChars     int64  `json:"tts_chars"`
	CostMicros   int64  `json:"cost_micros"`
}

type voiceChoice struct {
	enabled, comments bool
	language          string
	capCents          int64
}

func voiceChoiceOf(ctx context.Context, q db.Querier, workspaceID id.ID) (voiceChoice, error) {
	choice := voiceChoice{enabled: true, comments: true, language: "en", capCents: DefaultVoiceCapCents}
	var enabled, comments int64
	err := q.QueryRowContext(ctx, "SELECT enabled, comments, language, monthly_cap_cents FROM huddle_voice_settings "+
		"WHERE workspace_id = $1", workspaceID).Scan(&enabled, &comments, &choice.language, &choice.capCents)
	if errors.Is(err, sql.ErrNoRows) {
		return choice, nil
	}
	choice.enabled, choice.comments = enabled == 1, comments == 1
	return choice, err
}

func voiceUsageOf(ctx context.Context, q db.Querier, workspaceID id.ID, at time.Time) (VoiceUsage, error) {
	usage := VoiceUsage{Month: month(at)}
	var audioMs int64
	err := q.QueryRowContext(ctx, "SELECT audio_ms, tts_chars, cost_micros FROM huddle_voice_usage "+
		"WHERE workspace_id = $1 AND month = $2", workspaceID, usage.Month).Scan(&audioMs, &usage.TTSChars,
		&usage.CostMicros)
	if errors.Is(err, sql.ErrNoRows) {
		return usage, nil
	}
	usage.AudioSeconds = audioMs / 1000
	return usage, err
}

// addVoiceUsage counts Workers AI use of a workspace in the current month (one atomic statement).
func addVoiceUsage(ctx context.Context, q db.Querier, workspaceID id.ID, audioMs, ttsChars, costMicros int64) error {
	if audioMs == 0 && ttsChars == 0 && costMicros == 0 {
		return nil
	}
	_, err := q.ExecContext(ctx, "INSERT INTO huddle_voice_usage (workspace_id, month, audio_ms, tts_chars, "+
		"cost_micros) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (workspace_id, month) DO UPDATE SET "+
		"audio_ms = huddle_voice_usage.audio_ms + excluded.audio_ms, "+
		"tts_chars = huddle_voice_usage.tts_chars + excluded.tts_chars, "+
		"cost_micros = huddle_voice_usage.cost_micros + excluded.cost_micros",
		workspaceID, month(time.Now()), audioMs, ttsChars, costMicros)
	return err
}

// overVoiceCap is whether the workspace spent its monthly Workers AI limit.
func overVoiceCap(ctx context.Context, q db.Querier, workspaceID id.ID) (bool, error) {
	choice, err := voiceChoiceOf(ctx, q, workspaceID)
	if err != nil {
		return false, err
	}
	usage, err := voiceUsageOf(ctx, q, workspaceID, time.Now())
	return usage.CostMicros >= choice.capCents*10_000, err
}

// aiAccount is the installation's Workers AI account; nil when none is saved.
func (s *Store) aiAccount(ctx context.Context) (*AI, error) {
	if s.appKey == nil {
		return nil, nil
	}
	var (
		accountID *string
		sealed    []byte
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT ai_account_id, ai_token_sealed FROM huddle_settings WHERE id = 1").
		Scan(&accountID, &sealed)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (accountID == nil || len(sealed) == 0) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	token, err := secretbox.Open(s.appKey, aiTokenAAD, sealed)
	if err != nil {
		return nil, errors.New("the saved Workers AI token cannot be opened with this app key")
	}
	return &AI{AccountID: *accountID, Token: string(token)}, nil
}

// voiceReady is whether the agent can listen on this server at all (a public address and a Workers AI account).
func (s *Store) voiceReady(ctx context.Context) bool {
	if s.voice == nil || s.voice.cfg.Origin == "" || s.voice.cfg.Answer == nil {
		return false
	}
	ai, err := s.aiAccount(ctx)
	return err == nil && ai != nil
}

// teamAgent is the workspace's team agent (Team PA) when it is set and live; nil without one. The listening agent is
// always this one: everybody in the call hears it, and a person's own agent has that person's private memory, mail
// and DMs (.ai/huddle-voice.md).
func teamAgent(ctx context.Context, q db.Querier, workspaceID id.ID) (*id.ID, error) {
	var teamPA id.ID
	err := q.QueryRowContext(ctx, "SELECT agent_user_id FROM agent_team_pa WHERE workspace_id = $1", workspaceID).
		Scan(&teamPA)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	live, err := agent.LiveAgentOf(ctx, q, workspaceID, teamPA)
	if err != nil || live == nil {
		return nil, err
	}
	return &live.UserID, nil
}

// voiceUnavailable is why the team agent cannot listen in a workspace; "" when it can.
func (s *Store) voiceUnavailable(ctx context.Context, workspaceID id.ID) (string, error) {
	if !s.voiceReady(ctx) {
		return "An administrator must add a Workers AI account in Admin → Huddles.", nil
	}
	pool := s.db.Pool()
	agentID, err := teamAgent(ctx, pool, workspaceID)
	if err != nil {
		return "", err
	}
	if agentID == nil {
		return "This workspace has no team agent: choose one in Settings → Agents (Team PA).", nil
	}
	var key db.Flag
	if err := pool.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_model_keys WHERE workspace_id = $1 "+
		"AND provider = 'anthropic')", workspaceID).Scan(&key); err != nil {
		return "", err
	}
	if !key {
		return "The team agent needs the workspace's Anthropic key (Settings → Agents → Models & billing).", nil
	}
	return "", nil
}

// GetVoiceSettings is the workspace's choice and use, for its members.
func (s *Store) GetVoiceSettings(ctx context.Context, workspaceID, actorID id.ID) (*VoiceSettings, error) {
	actor, err := access.ChatActor(ctx, s.db.Pool(), workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	if actor == nil {
		return nil, ErrNotFound
	}
	choice, err := voiceChoiceOf(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return nil, err
	}
	usage, err := voiceUsageOf(ctx, s.db.Pool(), workspaceID, time.Now())
	if err != nil {
		return nil, err
	}
	reason, err := s.voiceUnavailable(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	settings := &VoiceSettings{Enabled: choice.enabled, Comments: choice.comments, Language: choice.language,
		MonthlyCapCents: choice.capCents, Usage: usage, Available: reason == "", CanEdit: actor.Can(policy.ChatManage)}
	if reason != "" {
		settings.Reason = &reason
	}
	if agentID, err := teamAgent(ctx, s.db.Pool(), workspaceID); err == nil && agentID != nil {
		var name string
		if s.db.Pool().QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", *agentID).Scan(&name) == nil {
			settings.AgentName = &name
		}
	}
	return settings, nil
}

// VoiceSettingsInput is a save of the workspace's choice.
type VoiceSettingsInput struct {
	Enabled         bool   `json:"enabled"`
	Comments        bool   `json:"comments"`
	Language        string `json:"language"`
	MonthlyCapCents int64  `json:"monthly_cap_cents"`
}

// SaveVoiceSettings changes the workspace's choice: owners and admins (chat.manage).
func (s *Store) SaveVoiceSettings(ctx context.Context, workspaceID, actorID id.ID, input VoiceSettingsInput,
	requestID string) (*VoiceSettings, error) {
	if input.Language != "en" && input.Language != "multi" && input.Language != "he" {
		return nil, &InvalidError{"language"}
	}
	if input.MonthlyCapCents < 0 || input.MonthlyCapCents > 100000 {
		return nil, &InvalidError{"monthly_cap_cents"}
	}
	actor, err := access.ChatActor(ctx, s.db.Pool(), workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	if actor == nil {
		return nil, ErrNotFound
	}
	if !actor.Can(policy.ChatManage) {
		return nil, &ForbiddenError{"Only owners and admins can change the agent in huddles."}
	}
	now := timestamp.Now()
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO huddle_voice_settings (workspace_id, enabled, comments, language, "+
		"monthly_cap_cents, updated_at) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (workspace_id) DO UPDATE SET "+
		"enabled = excluded.enabled, comments = excluded.comments, language = excluded.language, "+
		"monthly_cap_cents = excluded.monthly_cap_cents, updated_at = excluded.updated_at", workspaceID,
		flag(input.Enabled), flag(input.Comments), input.Language, input.MonthlyCapCents, int64(now)); err != nil {
		return nil, err
	}
	if err := record(ctx, tx, workspaceID, &actorID, "huddle.voice_settings", workspaceID, requestID,
		map[string]any{"enabled": input.Enabled, "comments": input.Comments, "language": input.Language,
			"monthly_cap_cents": input.MonthlyCapCents}, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.voiceKick()
	return s.GetVoiceSettings(ctx, workspaceID, actorID)
}

// AIView is the Workers AI part of Admin → Huddles (no token).
type AIView struct {
	AccountID *string `json:"account_id"`
	// TokenSaved: a token is saved (write-only).
	TokenSaved bool `json:"token_saved"`
}

// AISettings is the saved Workers AI account for Admin → Huddles.
func (s *Store) AISettings(ctx context.Context) (*AIView, error) {
	view := &AIView{}
	var sealed []byte
	err := s.db.Pool().QueryRowContext(ctx, "SELECT ai_account_id, ai_token_sealed FROM huddle_settings WHERE id = 1").
		Scan(&view.AccountID, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return view, nil
	}
	view.TokenSaved = len(sealed) > 0
	return view, err
}

// SaveAISettings saves the Workers AI account (Huddles must be set up first). A nil token keeps the saved one; an
// empty account id removes both. The token is checked against Workers AI first.
func (s *Store) SaveAISettings(ctx context.Context, actorID id.ID, accountID string, token *string, requestID string) error {
	if s.appKey == nil {
		return ErrNoAppKey
	}
	accountID = strings.TrimSpace(accountID)
	if len(accountID) > 64 || strings.ContainsAny(accountID, "/?#% ") {
		return &InvalidError{"account_id"}
	}
	if enabled, err := s.Enabled(ctx); err != nil || !enabled {
		return cmpOr(err, ErrOff)
	}
	var accountValue, sealedValue any
	if accountID != "" {
		ai := AI{AccountID: accountID}
		switch saved, _ := s.aiAccount(ctx); {
		case token != nil && strings.TrimSpace(*token) != "":
			ai.Token = strings.TrimSpace(*token)
		case saved != nil && saved.AccountID == accountID:
			ai.Token = saved.Token
		default:
			return &InvalidError{"token"}
		}
		// Before the transaction: a network call.
		if err := s.voiceAI().Check(ctx, ai); err != nil {
			return err
		}
		sealed, err := secretbox.Seal(s.appKey, aiTokenAAD, []byte(ai.Token))
		if err != nil {
			return err
		}
		accountValue, sealedValue = accountID, sealed
	}
	now := timestamp.Now()
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE huddle_settings SET ai_account_id = $1, ai_token_sealed = $2, "+
		"updated_at = $3 WHERE id = 1", accountValue, sealedValue, int64(now)); err != nil {
		return err
	}
	if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &actorID, Action: "instance.huddles_ai_updated",
		Outcome: audit.Success, ResourceType: "instance", RequestID: requestID,
		Metadata: map[string]any{"account_id": accountID}, Now: now}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.voiceKick()
	return nil
}

// voiceAI is the Workers AI client (a default one before SetVoice, for the admin's check).
func (s *Store) voiceAI() *AIClient {
	if s.voice != nil && s.voice.cfg.AI != nil {
		return s.voice.cfg.AI
	}
	return NewAIClient()
}

// autoVoice turns the agent on in a new huddle when the workspace chose so. Failures only skip it.
func (s *Store) autoVoice(ctx context.Context, workspaceID, starterID, huddleID id.ID) {
	if reason, err := s.voiceUnavailable(ctx, workspaceID); err != nil || reason != "" {
		return
	}
	choice, err := voiceChoiceOf(ctx, s.db.Pool(), workspaceID)
	if err != nil || !choice.enabled {
		return
	}
	if err := s.startVoice(ctx, workspaceID, starterID, huddleID, ""); err != nil {
		var off *VoiceOffError
		if !errors.As(err, &off) {
			s.voice.log("turning the agent on in a new huddle", err)
		}
	}
}

// StartVoice turns the team agent on in the caller's huddle (anyone in it may).
func (s *Store) StartVoice(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, requestID string) error {
	if _, _, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID); err != nil {
		return err
	}
	if reason, err := s.voiceUnavailable(ctx, workspaceID); err != nil || reason != "" {
		return cmpOr(err, &VoiceOffError{reason})
	}
	choice, err := voiceChoiceOf(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return err
	}
	if !choice.enabled {
		return &VoiceOffError{"The agent in huddles is off in this workspace (Settings → General → Huddle notes)."}
	}
	return s.startVoice(ctx, workspaceID, actorID, huddleID, requestID)
}

func (s *Store) startVoice(ctx context.Context, workspaceID, driverID, huddleID id.ID, requestID string) error {
	pool := s.db.Pool()
	if over, err := overVoiceCap(ctx, pool, workspaceID); err != nil || over {
		return cmpOr(err, &VoiceOffError{"The agent reached this month's limit for huddles (Settings → General → Huddle notes)."})
	}
	var conversationID id.ID
	err := pool.QueryRowContext(ctx, "SELECT conversation_id FROM huddles WHERE id = $1 AND workspace_id = $2",
		huddleID, workspaceID).Scan(&conversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	team, err := teamAgent(ctx, pool, workspaceID)
	if err != nil {
		return err
	}
	if team == nil {
		return &VoiceOffError{"This workspace has no team agent: choose one in Settings → Agents (Team PA)."}
	}
	agentID, custom := *team, team
	notesOn := s.notes != nil
	err = s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		now := timestamp.Now()
		result, err := tx.ExecContext(ctx, "INSERT INTO huddle_voices (huddle_id, workspace_id, driver_id, "+
			"agent_user_id, custom_agent_id, state, started_at, updated_at) SELECT $1, $2, $3, $4, $5, 'on', $6, $6 "+
			"WHERE EXISTS (SELECT 1 FROM huddles WHERE id = $1) ON CONFLICT (huddle_id) DO NOTHING",
			huddleID, workspaceID, driverID, agentID, custom, int64(now))
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return nil, err
		}
		if err := record(ctx, tx, workspaceID, &driverID, "huddle.voice_started", huddleID, requestID,
			map[string]any{"conversation_id": conversationID, "agent_user_id": agentID}, now); err != nil {
			return nil, err
		}
		// The transcript goes into the huddle's notes: they start with the agent.
		if enabled, _, err := notesSettingsOf(ctx, tx, workspaceID); err != nil {
			return nil, err
		} else if enabled && notesOn {
			if err := startNotesIn(ctx, tx, workspaceID, conversationID, huddleID, driverID, now); err != nil {
				return nil, err
			}
		}
		return s.huddleChanged(ctx, tx, workspaceID, conversationID, huddleID)
	})
	if err == nil {
		s.voiceKick()
	}
	return err
}

// startNotesIn starts notes in a huddle inside a write when none are live.
func startNotesIn(ctx context.Context, tx *sql.Tx, workspaceID, conversationID, huddleID, starterID id.ID,
	now timestamp.Millis) error {
	notesID, err := liveNotes(ctx, tx, huddleID)
	if err != nil || notesID != nil {
		return err
	}
	newID := id.New()
	if _, err := tx.ExecContext(ctx, "INSERT INTO huddle_notes (id, workspace_id, conversation_id, huddle_id, "+
		"started_by, started_at, status, updated_at) VALUES ($1, $2, $3, $4, $5, $6, 'live', $6)", newID,
		workspaceID, conversationID, huddleID, starterID, int64(now)); err != nil {
		return err
	}
	return addPeople(ctx, tx, newID, huddleID)
}

// huddleChanged is the huddle.updated event of a huddle inside a write.
func (s *Store) huddleChanged(ctx context.Context, tx *sql.Tx, workspaceID, conversationID, huddleID id.ID) ([]event, error) {
	huddle, err := loadHuddle(ctx, tx, workspaceID, huddleID)
	if err != nil || huddle == nil {
		return nil, err
	}
	readers, err := s.readers(ctx, tx, conversationID, huddleID)
	if err != nil {
		return nil, err
	}
	return []event{updated(readers, huddle)}, nil
}

// StopVoice turns the agent off in the caller's huddle (anyone in it may). The notes go on.
func (s *Store) StopVoice(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, requestID string) error {
	p, _, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return err
	}
	return s.stopVoice(ctx, workspaceID, p.conversationID, huddleID, &actorID, "stopped", requestID)
}

func (s *Store) stopVoice(ctx context.Context, workspaceID, conversationID, huddleID id.ID, actorID *id.ID,
	reason, requestID string) error {
	err := s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		result, err := tx.ExecContext(ctx, "DELETE FROM huddle_voices WHERE huddle_id = $1", huddleID)
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM huddle_participants WHERE huddle_id = $1 AND agent = 1",
			huddleID); err != nil {
			return nil, err
		}
		if err := record(ctx, tx, workspaceID, actorID, "huddle.voice_stopped", huddleID, requestID,
			map[string]any{"conversation_id": conversationID, "reason": reason}, timestamp.Now()); err != nil {
			return nil, err
		}
		return s.huddleChanged(ctx, tx, workspaceID, conversationID, huddleID)
	})
	if err == nil {
		s.voiceKick()
	}
	return err
}

// SetVoiceQuiet makes the agent quiet (no comments of its own) or lets it comment again; anyone in the huddle may.
func (s *Store) SetVoiceQuiet(ctx context.Context, workspaceID, actorID, huddleID, participantID id.ID, quiet bool,
	requestID string) error {
	p, _, err := s.acting(ctx, workspaceID, actorID, huddleID, participantID)
	if err != nil {
		return err
	}
	return s.setVoice(ctx, workspaceID, p.conversationID, huddleID, "quiet = $2", flag(quiet))
}

// setVoice changes a column of a huddle's voice row and tells the readers.
func (s *Store) setVoice(ctx context.Context, workspaceID, conversationID, huddleID id.ID, set string, args ...any) error {
	return s.write(ctx, workspaceID, func(ctx context.Context, tx *sql.Tx) ([]event, error) {
		result, err := tx.ExecContext(ctx, "UPDATE huddle_voices SET "+set+", updated_at = "+
			"$"+strconv.Itoa(len(args)+2)+" WHERE huddle_id = $1", append(append([]any{huddleID}, args...),
			timestamp.Now().Int64())...)
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return nil, cmpOr(err, ErrNotFound)
		}
		return s.huddleChanged(ctx, tx, workspaceID, conversationID, huddleID)
	})
}

// voiceKick asks the runner to look at the huddles now (a change of the state).
func (s *Store) voiceKick() {
	if s.voice != nil {
		s.voice.kick()
	}
}

// voiceListens is whether the agent listens in a huddle now (its live transcript replaces the clients' pieces).
func (s *Store) voiceListens(ctx context.Context, huddleID id.ID) bool {
	var on db.Flag
	err := s.db.Pool().QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM huddle_voices WHERE huddle_id = $1 "+
		"AND state = 'on')", huddleID).Scan(&on)
	return err == nil && bool(on)
}

// transcribeWithAI is Workers AI Whisper's text of a notes piece (input, decoded in directory); nil when the
// installation has no Workers AI or the workspace spent its limit, an error when Workers AI failed.
func (s *Store) transcribeWithAI(ctx context.Context, workspaceID id.ID, input, directory string) (*string, error) {
	ai, err := s.aiAccount(ctx)
	if err != nil || ai == nil {
		return nil, err
	}
	pool := s.db.Pool()
	if over, err := overVoiceCap(ctx, pool, workspaceID); err != nil || over {
		return nil, err
	}
	choice, err := voiceChoiceOf(ctx, pool, workspaceID)
	if err != nil {
		return nil, err
	}
	wav, millis, err := previews.DecodeChunk(ctx, s.notes.Speech, input, directory)
	if err != nil {
		return nil, err
	}
	audio, err := os.ReadFile(wav)
	if err != nil {
		return nil, err
	}
	language := choice.language
	if language == "multi" {
		language = ""
	}
	text, err := s.voiceAI().Transcribe(ctx, *ai, audio, language)
	cost := max(millis, 1000) * whisperMicrosPerMinute / 60000
	if usageErr := addVoiceUsage(context.WithoutCancel(ctx), pool, workspaceID, millis, 0, cost); usageErr != nil {
		slog.Warn("huddle notes: Workers AI use", "error", usageErr.Error())
	}
	if err != nil {
		slog.Warn("huddle notes: Workers AI Whisper, whisper.cpp instead", "error", err.Error())
		return nil, err
	}
	return &text, nil
}

func deref(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
