package agent_test

// Voice notes for agents: a voice note to the agent waits for its transcript and carries it; a voice note in a
// channel that names the agent becomes its input when the transcript is ready.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestAgentsReadVoiceNotesByTheirTranscript(t *testing.T) {
	record, mentions := chat.RecordAgentInput, chat.VoiceAgentMentions
	chat.RecordAgentInput, chat.VoiceAgentMentions = agent.RecordInput, agent.VoiceMentions
	t.Cleanup(func() { chat.RecordAgentInput, chat.VoiceAgentMentions = record, mentions })
	testdb.EachBackendNamed(t, "go_agent_voice_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		service := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test"})
		agent.Register(router, service)
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}
		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		token := testdb.Session(t, database, owner)
		ws := "/api/v1/workspaces/" + workspace.String()
		inputs := func() []map[string]any {
			t.Helper()
			status, body := c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil)
			if status != 200 {
				t.Fatalf("inputs: %d %v", status, body)
			}
			var list []map[string]any
			for _, input := range body["inputs"].([]any) {
				list = append(list, input.(map[string]any))
			}
			return list
		}
		inputs()
		bot, err := agent.BotUserID(ctx, database.Pool())
		if err != nil || bot == nil {
			t.Fatalf("bot: %v", err)
		}
		var botName string
		if err := database.Pool().QueryRow("SELECT display_name FROM users WHERE id = $1", *bot).Scan(&botName); err != nil {
			t.Fatal(err)
		}
		nonce := 0
		sendVoice := func(conversation string, sound byte) (string, id.ID) {
			t.Helper()
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			part, _ := form.CreateFormFile("file", "Voice note.webm")
			part.Write(append([]byte("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\x82\x84webm"), make([]byte, 40+int(sound))...))
			form.Close()
			request, _ := http.NewRequest("POST", server.URL+ws+"/chat/files?voice_duration_ms=3000", &body)
			request.Header.Set("Content-Type", form.FormDataContentType())
			request.Header.Set("Authorization", "Bearer "+token)
			response, err := http.DefaultClient.Do(request)
			if err != nil || response.StatusCode != 201 {
				t.Fatalf("upload: %v %v", err, response)
			}
			var file map[string]any
			decodeJSON(t, response, &file)
			nonce++
			status, sent := c.call("POST", ws+"/chat/conversations/"+conversation+"/messages", token,
				map[string]any{"body": "", "nonce": fmt.Sprintf("v%d", nonce), "file_ids": []any{file["id"]}})
			if status != 200 {
				t.Fatalf("send: %d %v", status, sent)
			}
			var blob id.ID
			if err := database.Pool().QueryRow("SELECT blob_id FROM chat_message_files WHERE id = $1", file["id"]).
				Scan(&blob); err != nil {
				t.Fatal(err)
			}
			return sent["result"].(map[string]any)["id"].(string), blob
		}
		transcribe := func(blob id.ID, text string) {
			t.Helper()
			if _, err := database.Pool().Exec("UPDATE chat_voice_notes SET status = 'ready', transcript = $1, "+
				"duration_ms = 2900 WHERE source_blob_id = $2", text, blob); err != nil {
				t.Fatal(err)
			}
			store.VoiceReady(ctx, workspace, blob)
		}

		// In the DM with the agent, the voice note is its input at once, but it waits for the transcript.
		_, dm := c.call("POST", ws+"/chat/dms", token, map[string]any{"user_ids": []string{bot.String()}})
		dmID := dm["result"].(map[string]any)["id"].(string)
		message, blob := sendVoice(dmID, 1)
		if list := inputs(); len(list) != 0 {
			t.Fatalf("an input before its transcript: %v", list)
		}
		transcribe(blob, "Please send the offer to Acme")
		list := inputs()
		if len(list) != 1 || list[0]["message_id"] != message {
			t.Fatalf("inputs after the transcript: %v", list)
		}
		file := list[0]["files"].([]any)[0].(map[string]any)
		if file["transcript"] != "Please send the offer to Acme" || file["voice_duration_ms"] != float64(2900) {
			t.Fatalf("input file: %v", file)
		}
		if status, _ := c.call("POST", "/api/internal/agent/inputs/"+message+"/ack", secret, nil); status != 204 {
			t.Fatalf("ack: %d", status)
		}

		// In a channel, a voice note that does not name the agent is nobody's input; one that names it is the
		// agent's once its transcript is ready, as a typed mention would be.
		_, channel := c.call("POST", ws+"/chat/conversations", token, map[string]any{"name": "sales", "kind": "public",
			"member_ids": []string{}})
		channelID := channel["result"].(map[string]any)["id"].(string)
		_, quiet := sendVoice(channelID, 2)
		transcribe(quiet, "Lunch is at noon")
		named, namedBlob := sendVoice(channelID, 3)
		if list := inputs(); len(list) != 0 {
			t.Fatalf("channel inputs before: %v", list)
		}
		transcribe(namedBlob, "Hey "+botName+", what did Acme order last month?")
		list = inputs()
		if len(list) != 1 || list[0]["message_id"] != named || list[0]["kind"] != "instruction" {
			t.Fatalf("channel inputs: %v", list)
		}
		// Ready again (a second job run) queues nothing twice.
		store.VoiceReady(ctx, workspace, namedBlob)
		var count int64
		if err := database.Pool().QueryRow("SELECT COUNT(*) FROM agent_inputs WHERE message_id = $1", named).
			Scan(&count); err != nil || count != 1 {
			t.Fatalf("inputs of the note: %d %v", count, err)
		}
	})
}

func decodeJSON(t *testing.T, response *http.Response, into any) {
	t.Helper()
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(into); err != nil {
		t.Fatal(err)
	}
}
