package external

// Voice notes to external agents: the event waits for the transcript (at most voiceWaitMillis) and its text is the
// transcript; the audio file's download_path follows chat:read.

import (
	"context"
	"testing"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

func TestVoiceNoteLines(t *testing.T) {
	text, pending := "Look at this", "pending"
	cases := []struct {
		body  string
		voice voiceNote
		want  string
	}{
		{"", voiceNote{status: "ready", transcript: ptr(" Send the offer. "), durationMS: ptr(int64(42_400))},
			"🎤 Voice note (0:42): Send the offer."},
		{"", voiceNote{status: pending, durationMS: ptr(int64(125_000))}, "🎤 Voice note (2:05): (transcript not ready)"},
		{"", voiceNote{status: "skipped", durationMS: ptr(int64(3_000))}, "🎤 Voice note (0:03): (no transcript)"},
		{text, voiceNote{status: "ready", transcript: ptr("Hi"), durationMS: ptr(int64(1_000))},
			"Look at this\n\n🎤 Voice note (0:01): Hi"},
	}
	for _, c := range cases {
		if got := withVoiceNote(c.body, &c.voice); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestExternalAgentsGetVoiceNotesAsTranscripts(t *testing.T) {
	for _, scopes := range []string{"chat:read chat:write", "chat:write"} {
		testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
			ctx := context.Background()
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := database.Pool().ExecContext(ctx, query, args...); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
			}
			f := newAgent(t, database, scopes)
			store := chat.NewStore(database)
			service := New(database, store)
			exec("UPDATE agent_profiles SET allow_dms = 1 WHERE id = $1", f.profile)
			dm, err := store.OpenDm(ctx, f.workspace, f.owner, []id.ID{f.bot})
			if err != nil {
				t.Fatal(err)
			}
			principal, err := service.Authenticate(ctx, f.token)
			if err != nil || principal == nil {
				t.Fatal(err)
			}
			// A voice note: a message without text and one audio file whose transcript is pending.
			voice := func() (id.ID, id.ID) {
				t.Helper()
				written, err := store.SendMessage(ctx, f.workspace, f.owner, chat.SendInput{
					ConversationID: dm.Value.ID, Body: "x", Nonce: id.New().String()})
				if err != nil {
					t.Fatal(err)
				}
				message, blob, now := written.Value, id.New(), int64(timestamp.Now())
				exec("UPDATE chat_messages SET body = '' WHERE id = $1", message.ID)
				exec("INSERT INTO attachment_blobs (id, workspace_id, sha256, byte_size, storage_key, created_at, "+
					"quarantine_until) VALUES ($1, $2, $3, 100, $4, $5, $5)", blob, f.workspace, blob.String(),
					"blobs/"+blob.String(), now)
				exec("INSERT INTO chat_message_files (id, workspace_id, blob_id, file_name, mime_type, size_bytes, "+
					"uploaded_by, created_at, message_id, conversation_id, voice_duration_ms) VALUES ($1, $2, $3, "+
					"'Voice note.m4a', 'audio/mp4', 100, $4, $5, $6, $7, 42000)", id.New(), f.workspace, blob, f.owner,
					now, message.ID, dm.Value.ID)
				exec("INSERT INTO chat_voice_notes (source_blob_id, workspace_id, status, created_at, updated_at) "+
					"VALUES ($1, $2, 'pending', $3, $3)", blob, f.workspace, now)
				exec("INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, author_id, kind, "+
					"created_at, agent_user_id) VALUES ($1, $2, $3, $4, $5, 'instruction', $6, $7)", message.ID,
					f.workspace, dm.Value.ID, message.ID.String(), f.owner, message.CreatedAt, f.bot)
				return message.ID, blob
			}
			pending := func() map[bool][]Event {
				t.Helper()
				out := map[bool][]Event{}
				for _, push := range []*PushDue{nil, {Since: 0, MaxAttempts: 4, Now: int64(timestamp.Now()) + 1}} {
					events, err := service.Pending(ctx, principal, principal.Agent, push)
					if err != nil {
						t.Fatal(err)
					}
					out[push != nil] = events
				}
				return out
			}

			// Held while the transcript is pending, for pull and push.
			first, blob := voice()
			for push, events := range pending() {
				if len(events) != 0 {
					t.Fatalf("%s push %v: an event before its transcript: %+v", scopes, push, events)
				}
			}
			exec("UPDATE chat_voice_notes SET status = 'ready', transcript = 'Please send the offer to Acme', "+
				"duration_ms = 41600 WHERE source_blob_id = $1", blob)
			for push, events := range pending() {
				if len(events) != 1 || events[0].EventID != "Ev"+first.String() {
					t.Fatalf("%s push %v: events %+v", scopes, push, events)
				}
				event := &events[0]
				want := "🎤 Voice note (0:42): Please send the offer to Acme"
				if event.Text != want {
					t.Errorf("%s push %v: text %q", scopes, push, event.Text)
				}
				if got := payload(f.workspace, f.profile, event)["event"].(map[string]any)["text"]; got != want {
					t.Errorf("%s: push payload text %q", scopes, got)
				}
				// The audio's download path only for an agent that may read chat files.
				path := ""
				if scopes == "chat:read chat:write" {
					path = "/mcp/files/" + event.Files[0].FileID
				}
				if len(event.Files) != 1 || event.Files[0].DownloadPath != path || event.Files[0].MimeType != "audio/mp4" {
					t.Errorf("%s: files %+v", scopes, event.Files)
				}
			}
			exec("UPDATE agent_inputs SET acked_at = 1 WHERE message_id = $1", first)

			// A transcript that takes longer than voiceWaitMillis no longer holds the event.
			second, blob := voice()
			exec("UPDATE chat_voice_notes SET created_at = $1 WHERE source_blob_id = $2",
				int64(timestamp.Now())-voiceWaitMillis-1_000, blob)
			for push, events := range pending() {
				if len(events) != 1 || events[0].EventID != "Ev"+second.String() ||
					events[0].Text != "🎤 Voice note (0:42): (transcript not ready)" {
					t.Fatalf("%s push %v: after the wait: %+v", scopes, push, events)
				}
			}
		})
	}
}
