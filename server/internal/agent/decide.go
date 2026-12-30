package agent

// decide.go: decisions by a small model. A decision is one request with a stable question (the system prompt) and the
// variable state, answered only with JSON that fits a strict schema: no prose, no thinking, few output tokens. The
// first user is Move into thread's related-messages check (thread_suggest.go); the heartbeat's triage can move here.
//
// The provider is an installation setting (agent_model_settings.decision_provider, NULL: "anthropic"): another
// provider (a decisions API of another vendor) is one more entry in `deciders`. "anthropic" asks Claude Haiku with
// the workspace's own Anthropic key (model_access.go): one forced call of a strict tool whose input is the answer,
// thinking off, the question and the schema cached. Its tokens and cost count in the workspace's model use, as the
// default agent's calls for the person who asked, and count against the monthly budget.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// ErrNoDecider: the workspace has no provider that can decide (no key, an unreadable key, the budget is spent, or an
// unknown provider). The caller falls back or decides nothing.
var ErrNoDecider = errors.New("no decision model for this workspace")

// DecisionProviderAnthropic is the default provider.
const DecisionProviderAnthropic = "anthropic"

// DecisionModel is the Anthropic model of decisions (the platform docs, 2026-12-17: Claude Haiku 5.5, $0.10 input,
// $0.50 output, $0.01 cache read, $0.125 cache write per million tokens up to 100,000 prompt tokens).
const DecisionModel = "claude-haiku-5-5"

// decisionTimeout bounds one decision: a person waits for it.
const decisionTimeout = 20 * time.Second

// Decision is what to decide: the stable question and the JSON Schema of the answer (an object; strict: every
// object closed with additionalProperties false and all its properties required).
type Decision struct {
	// Name of the answer's tool: lowercase letters and _.
	Name        string
	Description string
	// Question is the stable instructions (cached); the state of one call goes in Decide's state.
	Question string
	Schema   map[string]any
	// MaxTokens bounds the answer.
	MaxTokens int
}

// DecisionResult is the answer (the JSON that fits the schema; the caller still checks its values) and its cost.
type DecisionResult struct {
	Answer     json.RawMessage
	Provider   string
	Model      string
	Usage      ModelUsage
	CostMicros int64
	// budget is the workspace's monthly budget (nil: none), for the budget notices.
	budget *int64
}

// decider answers one decision for a workspace.
type decider interface {
	decide(ctx context.Context, s *Service, workspaceID id.ID, d Decision, state string) (*DecisionResult, error)
}

var deciders = map[string]decider{DecisionProviderAnthropic: anthropicDecider{}}

// decisionProvider is the installation's provider of decisions.
func decisionProvider(ctx context.Context, q db.Querier) (string, error) {
	var provider sql.NullString
	err := q.QueryRowContext(ctx, "SELECT decision_provider FROM agent_model_settings WHERE id = 1").Scan(&provider)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !provider.Valid {
		return DecisionProviderAnthropic, nil
	}
	return provider.String, err
}

// Decide asks the installation's provider for a decision for userID in workspaceID, records its tokens and cost, and
// logs them. ErrNoDecider when the workspace cannot pay for one.
func (s *Service) Decide(ctx context.Context, workspaceID, userID id.ID, d Decision, state string) (*DecisionResult, error) {
	provider, err := decisionProvider(ctx, s.db.Pool())
	if err != nil {
		return nil, err
	}
	decide, ok := deciders[provider]
	if !ok {
		return nil, ErrNoDecider
	}
	ctx, cancel := context.WithTimeout(ctx, decisionTimeout)
	defer cancel()
	started := time.Now()
	result, err := decide.decide(ctx, s, workspaceID, d, state)
	if err != nil {
		return nil, err
	}
	result.Provider = provider
	slog.Info("agent decision", "decision", d.Name, "provider", provider, "model", result.Model,
		"input_tokens", result.Usage.Input, "output_tokens", result.Usage.Output,
		"cache_read_tokens", result.Usage.CacheRead, "cache_write_tokens", result.Usage.CacheWrite,
		"cost_usd", float64(result.CostMicros)/1e6, "ms", time.Since(started).Milliseconds())
	if price := modelPrice(result.Model); price != nil && result.Usage != (ModelUsage{}) {
		s.recordModelUsage(context.WithoutCancel(ctx), &modelRun{userID: userID, workspaceID: workspaceID}, price,
			result.Usage, result.budget, month(time.Now().UnixMilli()))
	}
	return result, nil
}

type anthropicDecider struct{}

func (anthropicDecider) decide(ctx context.Context, s *Service, workspaceID id.ID, d Decision, state string) (*DecisionResult, error) {
	key, err := s.workspaceKey(ctx, s.db.Pool(), workspaceID)
	if err != nil || key == nil {
		return nil, ErrNoDecider
	}
	if key.budget != nil {
		spent, err := monthSpent(ctx, s.db.Pool(), workspaceID, month(time.Now().UnixMilli()))
		if err != nil {
			return nil, err
		}
		if spent >= *key.budget {
			return nil, ErrNoDecider
		}
	}
	// Tools, then system, then messages: the breakpoint on the system prompt caches the tool (the schema) and the
	// question; the state comes last. Thinking off (Haiku 5.5 accepts it at the default effort); no temperature
	// (Haiku 5.5 refuses a non-default one): the forced strict tool is what keeps the answer to the schema.
	// Opus 5.6 and Sonnet 5.6 refuse both thinking off and a forced tool_choice, so DecisionModel stays Haiku 5.5
	// whatever model the workspace key runs agents on.
	body, err := json.Marshal(map[string]any{
		"model":      DecisionModel,
		"max_tokens": d.MaxTokens,
		"thinking":   map[string]any{"type": "disabled"},
		"tools": []map[string]any{{"name": d.Name, "description": d.Description, "strict": true,
			"input_schema": d.Schema}},
		"tool_choice": map[string]any{"type": "tool", "name": d.Name, "disable_parallel_tool_use": true},
		"system": []map[string]any{{"type": "text", "text": d.Question,
			"cache_control": map[string]any{"type": "ephemeral"}}},
		"messages": []map[string]any{{"role": "user", "content": state}},
	})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, anthropicURL()+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("x-api-key", key.key)
	request.Header.Set("anthropic-version", "2023-06-01")
	response, err := proxyClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var answer struct {
		Model      string     `json:"model"`
		StopReason string     `json:"stop_reason"`
		Usage      ModelUsage `json:"usage"`
		Content    []struct {
			Type  string          `json:"type"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return nil, fmt.Errorf("anthropic decision: status %d: %w", response.StatusCode, err)
	}
	result := &DecisionResult{Model: DecisionModel, Usage: answer.Usage, budget: key.budget}
	if price := modelPrice(DecisionModel); price != nil {
		result.CostMicros = price.CostMicros(answer.Usage)
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anthropic decision: status %d", response.StatusCode)
	}
	for _, block := range answer.Content {
		if block.Type == "tool_use" && block.Name == d.Name {
			result.Answer = block.Input
			return result, nil
		}
	}
	return nil, fmt.Errorf("anthropic decision: no answer (stop reason %q)", answer.StopReason)
}
