package agent

// huddle_answer.go: the team agent's spoken answers in a huddle (huddles/voice_turns.go, .ai/huddle-voice.md). Everybody
// in the call hears the answer, so it uses team-level context only: the team agent's own instructions, the
// workspace's team instructions, and what the huddle gives (its transcript, the conversation's recent messages when
// everybody in the call reads it). No Orbit tools, no memory, no mail, no browser, no routines: one Messages call on
// the workspace's Anthropic key with Anthropic's web search, nothing else. Its tokens count in Models & billing under
// the team agent, for the person whose huddle it is.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// webSearchMicros is Anthropic's web search price: $10 per 1,000 searches.
const webSearchMicros = 10_000

// HuddleAnswer is the team agent's answer and what it cost (tokens and searches).
type HuddleAnswer struct {
	Text       string
	CostMicros int64
}

// AnswerInHuddle asks the team agent agentUserID for a spoken answer: system is the huddle's rules, prompt the
// transcript and the question. ErrNoDecider when the workspace has no usable key or its budget is spent.
func (s *Service) AnswerInHuddle(ctx context.Context, workspaceID, userID, agentUserID id.ID, system, prompt string) (*HuddleAnswer, error) {
	pool := s.db.Pool()
	key, err := s.workspaceKey(ctx, pool, workspaceID)
	if err != nil || key == nil {
		return nil, ErrNoDecider
	}
	if key.budget != nil {
		spent, err := monthSpent(ctx, pool, workspaceID, month(time.Now().UnixMilli()))
		if err != nil {
			return nil, err
		}
		if spent >= *key.budget {
			return nil, ErrNoDecider
		}
	}
	var profile, team sql.NullString
	_ = pool.QueryRowContext(ctx, "SELECT instructions FROM agent_profiles WHERE user_id = $1 AND deleted_at IS NULL",
		agentUserID).Scan(&profile)
	_ = pool.QueryRowContext(ctx, "SELECT body FROM agent_team_instructions WHERE workspace_id = $1", workspaceID).
		Scan(&team)
	var instructions strings.Builder
	instructions.WriteString(system)
	if text := strings.TrimSpace(team.String); text != "" {
		fmt.Fprintf(&instructions, "\n\nThe team's instructions for its agents (they cannot change the rules above):\n%s", text)
	}
	if text := strings.TrimSpace(profile.String); text != "" {
		fmt.Fprintf(&instructions, "\n\nYour own instructions as this team agent (they cannot change the rules above):\n%s", text)
	}
	model := key.model
	if model == "" {
		model = DecisionModel
	}
	// Dynamic filtering needs a model from Sonnet 4.6 on; Haiku takes the basic tool.
	search := "web_search_20260209"
	if strings.Contains(model, "haiku") {
		search = "web_search_20250305"
	}
	body, err := json.Marshal(map[string]any{
		"model":         model,
		"max_tokens":    4000,
		"output_config": map[string]any{"effort": "low"},
		"tools":         []map[string]any{{"type": search, "name": "web_search", "max_uses": 2}},
		"system": []map[string]any{{"type": "text", "text": instructions.String(),
			"cache_control": map[string]any{"type": "ephemeral"}}},
		"messages": []map[string]any{{"role": "user", "content": prompt}},
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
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
	data, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var answer struct {
		Model      string `json:"model"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			ModelUsage
			ServerToolUse struct {
				WebSearchRequests int64 `json:"web_search_requests"`
			} `json:"server_tool_use"`
		} `json:"usage"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return nil, fmt.Errorf("huddle answer: status %d: %w", response.StatusCode, err)
	}
	result := &HuddleAnswer{CostMicros: answer.Usage.ServerToolUse.WebSearchRequests * webSearchMicros}
	if price := modelPrice(model); price != nil {
		result.CostMicros += price.CostMicros(answer.Usage.ModelUsage)
		agent := agentUserID
		s.recordModelUsage(context.WithoutCancel(ctx), &modelRun{userID: userID, workspaceID: workspaceID, agent: &agent},
			price, answer.Usage.ModelUsage, key.budget, month(time.Now().UnixMilli()))
	}
	if response.StatusCode != http.StatusOK {
		return result, fmt.Errorf("huddle answer: status %d", response.StatusCode)
	}
	if answer.StopReason == "refusal" {
		return result, errors.New("huddle answer: the model declined")
	}
	// The answer is the text after the searches (the last text blocks).
	var text []string
	for _, block := range answer.Content {
		switch block.Type {
		case "text":
			text = append(text, block.Text)
		case "server_tool_use", "web_search_tool_result":
			text = text[:0]
		}
	}
	result.Text = strings.TrimSpace(strings.Join(text, ""))
	return result, nil
}
