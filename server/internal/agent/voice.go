package agent

// voice.go: voice notes for agents (docs/chat-voice-notes.md). A voice note's transcript names an agent as a typed
// @mention would ("Donna, can you …"); the chat.voice job gives the message to that agent when the transcript is
// ready (chat.VoiceAgentMentions). A queued voice note waits for its transcript (pendingInputs), so the agent reads
// what was said.

import (
	"context"
	"database/sql"
	"regexp"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// voiceWaitMillis is how long an agent's input waits for its voice note's transcript; after it, the agent gets the
// message without one (a stuck transcriber must not stop the agent).
const voiceWaitMillis = 10 * 60 * 1000

// VoiceMentions is the agents that transcript names by name or @handle, among the default agent and the custom
// agents authorID may use in the workspace, in the order they are named.
func VoiceMentions(ctx context.Context, tx *sql.Tx, workspaceID, authorID id.ID, transcript string) ([]id.ID, error) {
	donna, err := BotUserID(ctx, tx)
	if err != nil {
		return nil, err
	}
	candidates, err := usableAgents(ctx, tx, workspaceID, authorID)
	if err != nil {
		return nil, err
	}
	if donna != nil {
		candidates = append([]id.ID{*donna}, candidates...)
	}
	type named struct {
		userID id.ID
		at     int
	}
	var found []named
	for _, agent := range candidates {
		var name string
		if err := tx.QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", agent).Scan(&name); err != nil {
			if isNoRows(err) {
				continue
			}
			return nil, err
		}
		if at := NameAt(transcript, name); at >= 0 {
			found = append(found, named{agent, at})
		}
	}
	for i := 1; i < len(found); i++ {
		for j := i; j > 0 && found[j].at < found[j-1].at; j-- {
			found[j], found[j-1] = found[j-1], found[j]
		}
	}
	agents := make([]id.ID, len(found))
	for i, f := range found {
		agents[i] = f.userID
	}
	return agents, nil
}

// NameAt is where text names an agent called name (as words, any case, also as its @handle: "Research Bot" is
// "research bot" or "@research-bot"); -1 when it does not.
func NameAt(text, name string) int {
	words := strings.Fields(strings.ToLower(name))
	if len(words) == 0 {
		return -1
	}
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = regexp.QuoteMeta(word)
	}
	pattern, err := regexp.Compile(`(?i)(?:^|[^\pL\pN])@?(` + strings.Join(quoted, `[\s-]+`) + `)(?:[^\pL\pN]|$)`)
	if err != nil {
		return -1
	}
	match := pattern.FindStringSubmatchIndex(text)
	if match == nil {
		return -1
	}
	return match[2]
}

// voiceWaitSQL leaves out inputs whose voice note is still being transcribed ($3: the time before which a pending
// transcript no longer holds an input).
const voiceWaitSQL = "NOT EXISTS (SELECT 1 FROM chat_message_files vf JOIN chat_voice_notes vn " +
	"ON vn.source_blob_id = vf.blob_id WHERE vf.message_id = i.message_id AND vn.status = 'pending' " +
	"AND vn.created_at > $3)"
