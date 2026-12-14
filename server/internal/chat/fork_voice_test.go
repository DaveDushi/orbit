package chat_test

// fork_voice_test.go: voice notes: the upload's checks, the record (duration, waveform, transcript, play copy), who
// may read them, forwards, search, and the chat.voice job with ffmpeg and a stand-in for whisper.cpp.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/previews"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// fakeWebm is detected as WebM by its bytes (no job runs on it in these tests).
var fakeWebm = append([]byte("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\x82\x84webm"), make([]byte, 64)...)

// voiceWorld is newWorld with the store and the upload service at hand (the job needs them).
func voiceWorld(t *testing.T, database *db.Database) (*world, user, *chat.Store, *files.UploadService) {
	t.Helper()
	router := httpx.NewRouter()
	uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
		files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
	store := chat.NewStore(database).WithUploads(uploads)
	chat.Register(router, session.NewAuthenticator(database, session.SecureCookies()), store,
		chat.Services{PublicOrigin: "https://orbit.test", AppKey: &testAppKey, Development: true})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	ownerID := c2UserRow(t, database, "owner@example.com", "Owner")
	w := &world{t: t, database: database, server: server, workspace: testdb.Workspace(t, database, ownerID, "Acme")}
	return w, user{w, ownerID, testdb.Session(t, database, ownerID)}, store, uploads
}

// voiceUpload uploads content as a voice note with the query (voice_duration_ms, voice_waveform).
func (u user) voiceUpload(query, name string, content []byte) (int, map[string]any) {
	u.w.t.Helper()
	return u.c2Upload(u.w.path("/chat/files?"+query), name, content)
}

func voiceOf(t *testing.T, file map[string]any) map[string]any {
	t.Helper()
	voice, ok := file["voice"].(map[string]any)
	if !ok {
		t.Fatalf("no voice record: %v", file)
	}
	return voice
}

func TestVoiceNotesAreCheckedStoredAndReadOnlyByTheConversation(t *testing.T) {
	testdb.EachBackendNamed(t, "go_voice_", func(t *testing.T, database *db.Database) {
		w, owner, store, _ := voiceWorld(t, database)
		ada := w.c2Join("ada", "member")
		bob := w.c2Join("bob", "member")
		secret := owner.channel("secret", "private", ada)

		// The checks of the upload: a length in range, a small base64url waveform, and audio of a recorder.
		for _, query := range []string{"voice_duration_ms=0", "voice_duration_ms=305001", "voice_duration_ms=x",
			"voice_duration_ms=1000&voice_duration_ms=2000", "voice_waveform=AAEC",
			"voice_duration_ms=1000&voice_waveform=" + strings.Repeat("A", 90), "voice_duration_ms=1000&voice_waveform=a+b"} {
			if status, body := ada.voiceUpload(query, "note.webm", fakeWebm); status != http.StatusUnprocessableEntity {
				t.Fatalf("%s: %d %v", query, status, body)
			}
		}
		status, body := ada.voiceUpload("voice_duration_ms=1000", "note.png", c2PNG)
		if status != http.StatusUnprocessableEntity || body["code"] != "invalid_voice_note" {
			t.Fatalf("an image as a voice note: %d %v", status, body)
		}
		// A plain file is no voice note.
		if file := ada.c2File("plain.webm", append(fakeWebm, 1)); file["voice"] != nil || file["mime_type"] != "video/webm" {
			t.Fatalf("plain file: %v", file)
		}

		// A WebM recording is stored as audio/webm, with the uploader's length and waveform, and waits for its job.
		status, file := ada.voiceUpload("voice_duration_ms=42000&voice_waveform=AH-A", "Voice note.webm", fakeWebm)
		if status != http.StatusCreated {
			t.Fatalf("voice upload: %d %v", status, file)
		}
		a1Eq(t, "mime", file["mime_type"], "audio/webm")
		voice := voiceOf(t, file)
		a1Eq(t, "duration", voice["duration_ms"], float64(42000))
		a1Eq(t, "waveform", voice["waveform"], []any{float64(0), float64(127), float64(128)})
		a1Eq(t, "status", voice["transcript_status"], "pending")
		a1Eq(t, "play url", voice["play_url"], file["url"])
		a1Eq(t, "play mime", voice["play_mime"], "audio/webm")
		a1Eq(t, "jobs", c2Count(t, database, "SELECT COUNT(*) FROM jobs WHERE kind = 'chat.voice'"), int64(1))
		a1Eq(t, "no video preview", c2Count(t, database, "SELECT COUNT(*) FROM file_previews WHERE source_blob_id = "+
			"(SELECT blob_id FROM chat_message_files WHERE id = $1)", file["id"]), int64(0))

		sent := ada.send(secret, "", map[string]any{"file_ids": []any{file["id"]}})
		fileID := file["id"].(string)

		// The job's result: a transcript and an M4A copy (here another upload's blob).
		copyFile := ada.c2File("copy.m4a", append([]byte("\x00\x00\x00\x20ftypM4A \x00\x00\x00\x00"), make([]byte, 32)...))
		c2Exec(t, database, "UPDATE chat_voice_notes SET status = 'ready', transcript = 'Ship the quarterly report', "+
			"language = 'en', duration_ms = 41800, blob_id = (SELECT blob_id FROM chat_message_files WHERE id = $1)",
			copyFile["id"])
		_, page := a1Main(owner, secret, "")
		voice = voiceOf(t, objects(objects(page["items"])[0]["attachments"])[0])
		a1Eq(t, "measured duration", voice["duration_ms"], float64(41800))
		a1Eq(t, "transcript", voice["transcript"], "Ship the quarterly report")
		a1Eq(t, "language", voice["language"], "en")
		a1Eq(t, "copy url", voice["play_url"], file["url"].(string)+"/voice")
		a1Eq(t, "copy mime", voice["play_mime"], "audio/mp4")

		// The copy: members of the conversation only, as audio/mp4, with ranges.
		voicePath := w.path("/chat/files/" + fileID + "/voice")
		status, header, _ := owner.c2Get(voicePath)
		a1Eq(t, "member copy", status, http.StatusOK)
		a1Eq(t, "copy type", header.Get("Content-Type"), "audio/mp4")
		a1Eq(t, "copy ranges", header.Get("Accept-Ranges"), "bytes")
		a1Eq(t, "outsider copy", bob.c2Download(voicePath), http.StatusNotFound)
		a1Eq(t, "outsider original", bob.c2Download(file["url"].(string)), http.StatusNotFound)
		a1Eq(t, "a plain file has no copy", ada.c2Download(w.path("/chat/files/"+copyFile["id"].(string)+"/voice")),
			http.StatusNotFound)

		// Search finds the transcript for the conversation's members only.
		search := func(u user, query string, more ...string) []map[string]any {
			t.Helper()
			status, decoded := u.call("GET", "/chat/search?query="+url.QueryEscape(query)+strings.Join(more, ""), nil)
			if status != http.StatusOK {
				t.Fatalf("search %q: %d %v", query, status, decoded)
			}
			return objects(decoded.(map[string]any)["items"])
		}
		// On the unified index, on the older chat_search (until the fill job is done), and most relevant first.
		for _, done := range []int{1, 0} {
			c2Exec(t, database, "UPDATE search_fill SET done = $1 WHERE source = 'chat'", done)
			for _, more := range []string{"", "&relevant=true"} {
				hits := search(owner, "quarterly REPORT", more)
				if len(hits) != 1 || hits[0]["message"].(map[string]any)["id"] != sent["id"] {
					t.Fatalf("done=%d: transcript search%s: %v", done, more, hits)
				}
			}
			a1Eq(t, "outsider search", len(search(bob, "quarterly")), 0)
			a1Eq(t, "other words", len(search(owner, "quarterly invoice")), 0)
			a1Eq(t, "wildcards are text", len(search(owner, "quar%ly")), 0)
		}

		// A forward to a channel bob reads carries the voice note, with its transcript.
		open := owner.channel("open", "public")
		_, forwarded := ada.c2Forward(sent["id"].(string), open)
		voice = voiceOf(t, objects(result(forwarded)["attachments"])[0])
		a1Eq(t, "forward transcript", voice["transcript"], "Ship the quarterly report")
		a1Eq(t, "forward waveform", voice["waveform"], []any{float64(0), float64(127), float64(128)})
		a1Eq(t, "bob reads the forward", bob.c2Download(voiceOf(t, objects(result(forwarded)["attachments"])[0])["play_url"].(string)),
			http.StatusOK)

		// VoiceReady publishes without an error for a blob whose messages are deleted or gone.
		store.VoiceReady(context.Background(), w.workspace, id.New())
	})
}

// TestTheVoiceJobMakesACopyAndATranscript runs the job with ffmpeg and a stand-in for whisper.cpp.
func TestTheVoiceJobMakesACopyAndATranscript(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	directory := t.TempDir()
	recording := filepath.Join(directory, "note.webm")
	if output, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-c:a", "libopus", "-f", "webm", recording).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot write Opus: %v %s", err, output)
	}
	webm, err := os.ReadFile(recording)
	if err != nil {
		t.Fatal(err)
	}
	whisper := filepath.Join(directory, "whisper")
	if err := os.WriteFile(whisper, []byte("#!/bin/sh\nwhile [ $# -gt 0 ]; do [ \"$1\" = -of ] && out=$2; shift; done\n"+
		"printf '%s' '{\"result\":{\"language\":\"en\"},\"transcription\":[{\"text\":\" Hey Donna,\"},"+
		"{\"text\":\" ship it. [BLANK_AUDIO]\"}]}' > \"$out.json\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(directory, "model.bin")
	if err := os.WriteFile(model, []byte("model"), 0o644); err != nil {
		t.Fatal(err)
	}
	testdb.EachBackendNamed(t, "go_voice_job_", func(t *testing.T, database *db.Database) {
		w, owner, store, uploads := voiceWorld(t, database)
		channel := owner.channel("notes", "public")
		status, file := owner.voiceUpload("voice_duration_ms=2500", "note.webm", webm)
		if status != http.StatusCreated {
			t.Fatalf("upload: %d %v", status, file)
		}
		owner.send(channel, "", map[string]any{"file_ids": []any{file["id"]}})
		settings := previews.DefaultSettings()
		settings.Whisper, settings.WhisperModel = whisper, model
		var done []id.ID
		service := previews.NewService(database, uploads, nil, settings).WithVoiceDone(
			func(ctx context.Context, workspaceID, blobID id.ID) {
				done = append(done, blobID)
				store.VoiceReady(ctx, workspaceID, blobID)
			})
		var blobID id.ID
		if err := database.Pool().QueryRow("SELECT blob_id FROM chat_message_files WHERE id = $1", file["id"]).
			Scan(&blobID); err != nil {
			t.Fatal(err)
		}
		if err := service.RunVoice(context.Background(), blobID); err != nil {
			t.Fatal(err)
		}
		a1Eq(t, "done", done, []id.ID{blobID})
		_, page := a1Main(owner, channel, "")
		voice := voiceOf(t, objects(objects(page["items"])[0]["attachments"])[0])
		a1Eq(t, "status", voice["transcript_status"], "ready")
		a1Eq(t, "transcript", voice["transcript"], "Hey Donna, ship it.")
		if duration := voice["duration_ms"].(float64); duration < 1900 || duration > 2100 {
			t.Fatalf("measured duration: %v", duration)
		}
		a1Eq(t, "copy mime", voice["play_mime"], "audio/mp4")
		status, header, body := owner.c2Get(strings.TrimPrefix(voice["play_url"].(string), "https://orbit.test"))
		if status != http.StatusOK || header.Get("Content-Type") != "audio/mp4" || len(body) < 100 ||
			string(body[4:12]) != "ftypM4A " {
			t.Fatalf("copy: %d %v %q", status, header, body[:min(len(body), 16)])
		}
		// A second run leaves a finished note as it is.
		if err := service.RunVoice(context.Background(), blobID); err != nil {
			t.Fatal(err)
		}
		a1Eq(t, "one copy", c2Count(t, database, "SELECT COUNT(*) FROM chat_voice_notes WHERE blob_id IS NOT NULL"), int64(1))
		_ = w

		// Without whisper.cpp the note is skipped, and its copy is still made.
		status, second := owner.voiceUpload("voice_duration_ms=2500", "again.webm", append(webm, 0))
		if status != http.StatusCreated {
			t.Fatalf("second upload: %d %v", status, second)
		}
		settings.Whisper = filepath.Join(directory, "missing")
		var secondBlob id.ID
		if err := database.Pool().QueryRow("SELECT blob_id FROM chat_message_files WHERE id = $1", second["id"]).
			Scan(&secondBlob); err != nil {
			t.Fatal(err)
		}
		if err := previews.NewService(database, uploads, nil, settings).RunVoice(context.Background(), secondBlob); err != nil {
			t.Fatal(err)
		}
		var noteStatus string
		var copyBlob *string
		if err := database.Pool().QueryRow("SELECT status, blob_id FROM chat_voice_notes WHERE source_blob_id = $1",
			secondBlob).Scan(&noteStatus, &copyBlob); err != nil {
			t.Fatal(err)
		}
		if noteStatus != "skipped" || copyBlob == nil {
			t.Fatalf("without whisper: %s %v", noteStatus, copyBlob)
		}
		// Chrome's "audio/mp4" is Opus in MP4: stored as audio/mp4, it still gets an AAC copy.
		opusMP4 := filepath.Join(directory, "chrome.mp4")
		if output, err := exec.Command("ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i",
			"sine=frequency=330:duration=2", "-c:a", "libopus", "-f", "mp4", opusMP4).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg opus mp4: %v %s", err, output)
		}
		chrome, err := os.ReadFile(opusMP4)
		if err != nil {
			t.Fatal(err)
		}
		status, third := owner.voiceUpload("voice_duration_ms=2000", "Voice note.m4a", chrome)
		if status != http.StatusCreated || third["mime_type"] != "audio/mp4" {
			t.Fatalf("opus mp4 upload: %d %v", status, third)
		}
		var thirdBlob id.ID
		if err := database.Pool().QueryRow("SELECT blob_id FROM chat_message_files WHERE id = $1", third["id"]).
			Scan(&thirdBlob); err != nil {
			t.Fatal(err)
		}
		if err := previews.NewService(database, uploads, nil, settings).RunVoice(context.Background(), thirdBlob); err != nil {
			t.Fatal(err)
		}
		a1Eq(t, "opus mp4 copy", c2Count(t, database, "SELECT COUNT(*) FROM chat_voice_notes WHERE source_blob_id = $1 "+
			"AND blob_id IS NOT NULL", thirdBlob), int64(1))

		// The copy is a blob reference: reconcile keeps it (both notes are the same sound, so they share one copy).
		var references int64
		if err := database.Pool().QueryRow(files.BlobReferenceCount, *copyBlob, *copyBlob).Scan(&references); err != nil {
			t.Fatal(err)
		}
		a1Eq(t, "copy referenced", references, int64(2))
	})
}
