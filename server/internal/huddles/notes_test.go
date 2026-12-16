package huddles_test

// Huddle notes (.ai/huddle-notes.md) on SQLite and Postgres: only a live participant adds segments, and only as
// themselves; the transcript is in time order; readers are the conversation's readers and the notes' people; rough
// notes stay private; the end of notes starts the agent's run and posts one message; retention deletes; no audio is
// kept. whisper.cpp is a fake script; ffmpeg is the real one (the test skips without it).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/huddles"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/previews"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// fakeWhisper is a whisper-cli that writes a fixed transcript for every piece, and counts its runs in a file.
func fakeWhisper(t *testing.T, text string) previews.Settings {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "whisper-cli")
	body := fmt.Sprintf(`#!/bin/sh
prefix=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-of" ]; then prefix="$2"; fi
  shift
done
echo run >> %q
printf '{"result":{"language":"en"},"transcription":[{"text":%q}]}' > "$prefix.json"
`, filepath.Join(dir, "runs"), text)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(dir, "model.bin")
	if err := os.WriteFile(model, []byte("model"), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := previews.DefaultSettings()
	settings.Whisper, settings.WhisperModel = script, model
	return settings
}

// tone is a short Opus WebM of a sine tone, as a browser's MediaRecorder sends.
func tone(t *testing.T) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "tone.webm")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-c:a", "libopus", "-b:a", "32k", "-f", "webm", "-y", out)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot make Opus: %v %s", err, output)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// notesWorld is a world with huddles set up, notes ready and the default agent.
func notesWorld(t *testing.T, database *db.Database) (*world, user) {
	t.Helper()
	w, owner := newWorld(t, database)
	w.setUp(owner)
	w.store.SetNotes(huddles.Notes{Speech: fakeWhisper(t, " we decided to ship on Friday "), SpeechReady: true,
		AgentEnabled: func() bool { return true }, PublicOrigin: "https://orbit.test"})
	bot, err := agent.EnsureBot(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	testdb.Member(t, database, w.workspace, bot, "member")
	return w, owner
}

// audio sends one audio piece as the seat's person.
func (s seat) audio(data []byte, at time.Time) (int, map[string]any) {
	s.w.t.Helper()
	path := fmt.Sprintf("%s/api/v1/workspaces/%s/chat/huddles/%s/notes/audio?participant_id=%s&started_at=%d&ended_at=%d",
		s.w.server.URL, s.w.workspace, s.huddle, s.participant, at.UnixMilli(), at.Add(2*time.Second).UnixMilli())
	request, err := http.NewRequest("POST", path, bytes.NewReader(data))
	if err != nil {
		s.w.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "audio/webm;codecs=opus")
	request.Header.Set("Authorization", "Bearer "+s.token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		s.w.t.Fatal(err)
	}
	defer response.Body.Close()
	text, _ := io.ReadAll(response.Body)
	decoded := map[string]any{}
	_ = json.Unmarshal(text, &decoded)
	return response.StatusCode, decoded
}

func (s seat) said(text string, at time.Time) (int, map[string]any) {
	s.w.t.Helper()
	return s.post("notes/segments", map[string]any{"segments": []any{map[string]any{"text": text,
		"started_at": at.UTC().Format("2006-01-02T15:04:05.000Z07:00"), "ended_at": at.Add(time.Second).UTC().Format("2006-01-02T15:04:05.000Z07:00")}}})
}

func (w *world) scalar(query string, args ...any) string {
	w.t.Helper()
	var value *string
	if err := w.database.Pool().QueryRowContext(context.Background(), query, args...).Scan(&value); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
	if value == nil {
		return ""
	}
	return *value
}

func TestNotesTakeATranscriptAndTheAgentWritesThemIntoOneMessage(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		w, owner := notesWorld(t, database)
		anna := w.join("anna", "member")
		room := owner.channel("room", "public", anna)
		ownerSeat, annaSeat := owner.enter(room), anna.enter(room)

		// Before notes start, nothing is taken.
		if status, problem := annaSeat.said("too early", time.Now()); status != http.StatusConflict {
			t.Fatalf("a segment without notes: %d %v", status, problem)
		}
		started := annaSeat.mustPost(http.StatusOK, "notes", nil)["notes"].(map[string]any)
		notesID := started["id"].(string)
		// Everybody sees "Notes on" in the huddle, a second start keeps the same notes.
		for _, u := range []user{owner, anna} {
			if notes := u.huddles()[0]["notes"]; notes == nil || notes.(map[string]any)["id"] != notesID {
				t.Fatalf("huddle state of %s: %v", u.id, u.huddles()[0])
			}
		}
		if again := ownerSeat.mustPost(http.StatusOK, "notes", nil)["notes"].(map[string]any); again["id"] != notesID {
			t.Fatal("a second start made new notes")
		}

		// Desktop text, and an audio piece that the server transcribes; the transcript is in the speakers' time.
		base := time.Now().Add(-30 * time.Second)
		if status, _ := ownerSeat.said("Let us talk about the billing page", base); status != http.StatusOK {
			t.Fatalf("segments: %d", status)
		}
		status, answer := annaSeat.audio(tone(t), base.Add(5*time.Second))
		if status != http.StatusOK || answer["segment"] == nil {
			t.Fatalf("audio: %d %v", status, answer)
		}
		if status, _ := ownerSeat.said("Anna writes the release notes by Thursday", base.Add(10*time.Second)); status != http.StatusOK {
			t.Fatal("second segment")
		}
		// Rough notes of the starter go into the agent's instruction; another person's stay private.
		anna.must(http.StatusOK, "PUT", "/huddle-notes/"+notesID+"/draft", map[string]any{"body": "billing page: ship?"})
		owner.must(http.StatusOK, "PUT", "/huddle-notes/"+notesID+"/draft", map[string]any{"body": "owner's secret thought"})
		if draft := owner.must(http.StatusOK, "GET", "/huddle-notes/"+notesID+"/draft", nil); draft["body"] != "owner's secret thought" {
			t.Fatalf("own draft: %v", draft)
		}

		// No audio is kept: no temporary folder, no stored file.
		entries, _ := os.ReadDir(tmp)
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "orbit-huddle-notes-") {
				t.Fatalf("a temporary audio folder stayed: %s", entry.Name())
			}
		}
		if n := w.scalar("SELECT CAST(COUNT(*) AS TEXT) FROM attachment_blobs"); n != "0" {
			t.Fatalf("stored blobs: %s", n)
		}

		annaSeat.mustPost(http.StatusNoContent, "notes/stop", nil)
		if notes := owner.huddles()[0]["notes"]; notes != nil {
			t.Fatalf("notes still on after stop: %v", notes)
		}
		view := owner.must(http.StatusOK, "GET", "/huddle-notes/"+notesID, nil)
		if view["status"] != "writing" {
			t.Fatalf("status after stop: %v", view["status"])
		}
		segments := view["segments"].([]any)
		texts := []string{}
		for _, segment := range segments {
			texts = append(texts, segment.(map[string]any)["text"].(string))
		}
		if strings.Join(texts, "|") != "Let us talk about the billing page|we decided to ship on Friday|Anna writes the release notes by Thursday" {
			t.Fatalf("transcript order: %v", texts)
		}
		if segments[1].(map[string]any)["user_id"] != anna.id.String() {
			t.Fatal("the audio piece is not Anna's")
		}

		// The run: an instruction of the starter (Anna) for the default agent, its text the notes' prompt.
		prompt := w.scalar("SELECT prompt FROM huddle_notes WHERE id = $1", notesID)
		for _, want := range []string{"#room", "billing page: ship?", "anna@example.com: we decided to ship on Friday", "<huddle-transcript>"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("prompt lacks %q:\n%s", want, prompt)
			}
		}
		if strings.Contains(prompt, "secret thought") {
			t.Fatal("another person's rough notes are in the prompt")
		}
		if author := w.scalar("SELECT author_id FROM agent_inputs WHERE message_id = $1 AND kind = 'instruction'", notesID); author != anna.id.String() {
			t.Fatalf("input author: %q", author)
		}
		runMessage := w.scalar("SELECT run_message_id FROM huddle_notes WHERE id = $1", notesID)
		message := w.scalar("SELECT message_id FROM huddle_notes WHERE id = $1", notesID)
		if runMessage == "" || message == "" {
			t.Fatalf("run message %q, message %q", runMessage, message)
		}
		if body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", message); !strings.Contains(body, "is writing them") ||
			!strings.Contains(body, "/chat/huddle-notes/"+notesID) {
			t.Fatalf("message while writing: %s", body)
		}

		// The agent's answer becomes the notes and the message.
		w.store.AgentAnswered(context.Background(), w.workspace, id.MustParse(runMessage), "**Summary**: ship on Friday.")
		view = anna.must(http.StatusOK, "GET", "/huddle-notes/"+notesID, nil)
		if view["status"] != "done" || view["summary"] != "**Summary**: ship on Friday." {
			t.Fatalf("notes after the answer: %v %v", view["status"], view["summary"])
		}
		if body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", message); !strings.Contains(body, "ship on Friday") {
			t.Fatalf("message after the answer: %s", body)
		}
		if w.scalar("SELECT prompt FROM huddle_notes WHERE id = $1", notesID) != "" {
			t.Fatal("the prompt stayed after the notes were written")
		}
		// Chat search finds the message by a word of the transcript only.
		found := owner.must(http.StatusOK, "GET", "/search?query=thursday", nil)
		if !strings.Contains(fmt.Sprint(found), message) {
			t.Fatalf("search by the transcript: %v", found)
		}
		// Listed for the conversation.
		listed := owner.must(http.StatusOK, "GET", "/huddle-notes?conversation_id="+room, nil)["items"].([]any)
		if len(listed) != 1 || listed[0].(map[string]any)["id"] != notesID {
			t.Fatalf("list: %v", listed)
		}
	})
}

func TestOnlyLiveParticipantsAddTheirOwnSegmentsAndReadersFollowTheConversation(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := notesWorld(t, database)
		anna, ben, carl := w.join("anna", "member"), w.join("ben", "member"), w.join("carl", "member")
		room := owner.channel("secret", "private", anna)
		ownerSeat, annaSeat := owner.enter(room), anna.enter(room)
		notesID := ownerSeat.mustPost(http.StatusOK, "notes", nil)["notes"].(map[string]any)["id"].(string)

		// Another person's participant id, an unknown one, and an outsider: the same 404.
		for name, s := range map[string]seat{
			"another participant": {anna, ownerSeat.huddle, ownerSeat.participant},
			"unknown participant": {anna, ownerSeat.huddle, id.New().String()},
			"outsider":            {ben, ownerSeat.huddle, id.New().String()},
		} {
			if status, problem := s.said("not mine", time.Now()); status != http.StatusNotFound || problem["code"] != "huddle_not_found" {
				t.Fatalf("%s: %d %v", name, status, problem)
			}
			if status, _ := s.audio([]byte("x"), time.Now()); status != http.StatusNotFound && status != http.StatusUnprocessableEntity {
				t.Fatalf("%s audio: %d", name, status)
			}
		}
		// Times far from now are refused.
		if status, _ := annaSeat.said("old", time.Now().Add(-time.Hour)); status != http.StatusUnprocessableEntity {
			t.Fatalf("an old segment: %d", status)
		}
		// Ben is invited from outside the channel and joins: he may read these notes, not the channel.
		ownerSeat.mustPost(http.StatusNoContent, "invite", map[string]any{"user_ids": []string{ben.id.String()}})
		joined := ben.must(http.StatusOK, "POST", "/huddles/"+ownerSeat.huddle+"/join", nil)
		benSeat := seat{ben, ownerSeat.huddle, joined["participant_id"].(string)}
		if status, _ := benSeat.said("hello from Ben", time.Now()); status != http.StatusOK {
			t.Fatalf("an invited participant's segment: %d", status)
		}
		benSeat.mustPost(http.StatusNoContent, "leave", nil)
		ownerSeat.mustPost(http.StatusNoContent, "notes/stop", nil)

		notFound := func(u user, path string) {
			t.Helper()
			status, problem := u.call("GET", path, nil)
			statusRandom, problemRandom := u.call("GET", "/huddle-notes/"+id.New().String(), nil)
			if status != http.StatusNotFound || statusRandom != http.StatusNotFound || problem["code"] != problemRandom["code"] ||
				problem["detail"] != problemRandom["detail"] {
				t.Fatalf("%s for %s: %d %v", path, u.id, status, problem)
			}
		}
		ben.must(http.StatusOK, "GET", "/huddle-notes/"+notesID, nil)
		if listed := ben.must(http.StatusOK, "GET", "/huddle-notes", nil)["items"].([]any); len(listed) != 1 {
			t.Fatalf("Ben's list: %v", listed)
		}
		notFound(carl, "/huddle-notes/"+notesID)
		notFound(carl, "/huddle-notes/"+notesID+"/draft")
		if listed := carl.must(http.StatusOK, "GET", "/huddle-notes", nil)["items"].([]any); len(listed) != 0 {
			t.Fatalf("an outsider lists notes: %v", listed)
		}
		if status, _ := ben.call("GET", "/conversations/"+room+"/messages", nil); status != http.StatusNotFound {
			t.Fatalf("Ben reads the channel: %d", status)
		}
		// Removed from the workspace, Ben reads nothing.
		if _, err := database.Pool().ExecContext(context.Background(), "DELETE FROM memberships WHERE user_id = $1", ben.id); err != nil {
			t.Fatal(err)
		}
		if status, _ := ben.call("GET", "/huddle-notes/"+notesID, nil); status != http.StatusNotFound {
			t.Fatalf("a former member reads the notes: %d", status)
		}
	})
}

func TestNotesEndWithTheHuddleAndSilenceGivesNoRun(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := notesWorld(t, database)
		room := owner.channel("quiet", "public")
		ownerSeat := owner.enter(room)
		notesID := ownerSeat.mustPost(http.StatusOK, "notes", nil)["notes"].(map[string]any)["id"].(string)
		ownerSeat.mustPost(http.StatusNoContent, "leave", nil)
		if status := w.scalar("SELECT status FROM huddle_notes WHERE id = $1", notesID); status != "empty" {
			t.Fatalf("status: %s", status)
		}
		if n := w.scalar("SELECT CAST(COUNT(*) AS TEXT) FROM agent_inputs WHERE message_id = $1", notesID); n != "0" {
			t.Fatal("a run for silence")
		}
		message := w.scalar("SELECT message_id FROM huddle_notes WHERE id = $1", notesID)
		if body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", message); !strings.Contains(body, "nothing was transcribed") {
			t.Fatalf("message: %s", body)
		}
	})
}

func TestARunWithoutAnswerFailsAndRetentionDeletesOldNotes(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		w, owner := notesWorld(t, database)
		anna := w.join("anna", "member")
		room := owner.channel("room", "public", anna)
		ownerSeat := owner.enter(room)
		notesID := ownerSeat.mustPost(http.StatusOK, "notes", nil)["notes"].(map[string]any)["id"].(string)
		ownerSeat.said("something", time.Now())
		ownerSeat.mustPost(http.StatusNoContent, "notes/stop", nil)
		message := w.scalar("SELECT message_id FROM huddle_notes WHERE id = $1", notesID)
		runMessage := w.scalar("SELECT run_message_id FROM huddle_notes WHERE id = $1", notesID)
		// Off in the workspace: notes do not start.
		owner.rawMust(http.StatusOK, "PUT", "/api/v1/workspaces/"+w.workspace.String()+"/settings/huddle-notes",
			map[string]any{"enabled": false, "retention_days": nil})
		if status, problem := ownerSeat.post("notes", nil); status != http.StatusConflict || problem["code"] != "huddle_notes_off" {
			t.Fatalf("start while off: %d %v", status, problem)
		}

		if err := w.store.Sweep(context.Background(), time.Now().Add(16*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if status := w.scalar("SELECT status FROM huddle_notes WHERE id = $1", notesID); status != "failed" {
			t.Fatalf("a run without answer: %s", status)
		}
		if body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", message); !strings.Contains(body, "did not answer") {
			t.Fatalf("message: %s", body)
		}

		// Only owners and admins set the retention.
		if status, _, _ := anna.raw("PUT", "/api/v1/workspaces/"+w.workspace.String()+"/settings/huddle-notes",
			map[string]any{"enabled": true, "retention_days": 1}); status != http.StatusForbidden {
			t.Fatalf("a member sets the retention: %d", status)
		}
		owner.rawMust(http.StatusOK, "PUT", "/api/v1/workspaces/"+w.workspace.String()+"/settings/huddle-notes",
			map[string]any{"enabled": true, "retention_days": 1})
		if err := w.store.Sweep(context.Background(), time.Now().Add(20*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if n := w.scalar("SELECT CAST(COUNT(*) AS TEXT) FROM huddle_notes"); n != "1" {
			t.Fatal("notes younger than the retention were deleted")
		}
		if err := w.store.Sweep(context.Background(), time.Now().Add(49*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if n := w.scalar("SELECT CAST(COUNT(*) AS TEXT) FROM huddle_notes"); n != "0" {
			t.Fatal("old notes stayed")
		}
		if n := w.scalar("SELECT CAST(COUNT(*) AS TEXT) FROM huddle_note_segments"); n != "0" {
			t.Fatal("old segments stayed")
		}
		if body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", message); !strings.Contains(body, "deleted after") {
			t.Fatalf("message after retention: %s", body)
		}
		if body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", runMessage); !strings.Contains(body, "deleted after") {
			t.Fatalf("run message after retention: %s", body)
		}

	})
}
