package agent

// thread_suggest.go: the related-messages check of Move into thread (chat/thread_moves.go). After a move, a cheap
// model (the heartbeat check's model, apps/agent/src/thread-suggest.ts) reads the thread and the next messages of
// the main list, and answers which ones belong to the thread. It runs on the caller's own ChatGPT sign-in and reads
// only what chat gives it: messages of one conversation that the caller can read. It moves nothing.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// suggestTimeout bounds the check: the person waits for its answer after a move.
const suggestTimeout = 30 * time.Second

type suggestLine struct {
	ID     string `json:"id,omitempty"`
	Author string `json:"author"`
	Body   string `json:"body"`
}

// SuggestThreadMessages is chat.SuggestThreadMessages: chat.ErrSuggestionsOff without the sidecar or without the
// caller's ChatGPT sign-in.
func (s *Service) SuggestThreadMessages(ctx context.Context, input chat.ThreadSuggestInput) ([]id.ID, error) {
	if s.config == nil {
		return nil, chat.ErrSuggestionsOff
	}
	var signedIn db.Flag
	if err := s.db.Pool().QueryRowContext(ctx,
		"SELECT EXISTS(SELECT 1 FROM agent_credentials WHERE user_id = $1 AND invalid_at IS NULL)",
		input.UserID).Scan(&signedIn); err != nil {
		return nil, err
	}
	if !signedIn {
		return nil, chat.ErrSuggestionsOff
	}
	lines := func(list []chat.SuggestionLine, withID bool) []suggestLine {
		out := make([]suggestLine, 0, len(list))
		for _, line := range list {
			item := suggestLine{Author: line.Author, Body: line.Body}
			if withID {
				item.ID = line.ID.String()
			}
			out = append(out, item)
		}
		return out
	}
	payload, err := json.Marshal(map[string]any{"user_id": input.UserID.String(),
		"thread": lines(input.Thread, false), "candidates": lines(input.Candidates, true)})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, suggestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.config.URL+"/thread-suggest", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set(SecretHeader, s.config.Secret)
	request.Header.Set("Content-Type", "application/json")
	response, err := s.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode == http.StatusConflict {
		return nil, chat.ErrSuggestionsOff
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sidecar thread-suggest: status %d", response.StatusCode)
	}
	var answer struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, err
	}
	ids := []id.ID{}
	for _, text := range answer.IDs {
		if parsed, err := id.Parse(text); err == nil {
			ids = append(ids, parsed)
		}
	}
	return ids, nil
}
