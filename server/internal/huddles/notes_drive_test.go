package huddles_test

// Huddle notes in Drive (.ai/huddle-notes.md, 3.7) on SQLite and Postgres: done notes become one Markdown file in
// Drive › Meetings › <conversation>, seen only by the conversation's readers (everyone for a public channel, the
// members of a private channel or a DM); one folder per conversation, made once; the message links it; the
// workspace setting turns it off; a failed bucket is tried again by the sweeper; retention trashes the file.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/huddles"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// fakeBucket keeps objects by path (PUT, HEAD, GET); while failing is set, every request answers 500.
type fakeBucket struct {
	bucket  *files.S3Bucket
	failing atomic.Bool
}

func newFakeBucket(t *testing.T) *fakeBucket {
	t.Helper()
	f := &fakeBucket{}
	var mu sync.Mutex
	objects := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.failing.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = body
		case http.MethodHead, http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
		default:
			w.WriteHeader(http.StatusNotImplemented)
		}
	}))
	t.Cleanup(server.Close)
	bucket, err := files.NewS3Bucket(files.S3Config{Endpoint: server.URL, Bucket: "b", AccessKeyID: "key",
		SecretAccessKey: "s", Region: "auto", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	f.bucket = bucket
	return f
}

// driveWorld is notesWorld with Drive on a fake bucket.
func driveWorld(t *testing.T, database *db.Database) (*world, user, *drive.Service, *fakeBucket) {
	t.Helper()
	w, owner := notesWorld(t, database)
	bucket := newFakeBucket(t)
	storage := files.NewObjectStorage()
	storage.Configure(files.ObjectStorageState{Bucket: bucket.bucket})
	service := drive.NewService(database, storage)
	w.store.SetNotes(huddles.Notes{Speech: fakeWhisper(t, " hello "), SpeechReady: true,
		AgentEnabled: func() bool { return true }, PublicOrigin: "https://orbit.test", Drive: service})
	return w, owner, service, bucket
}

// takeNotes runs notes in the seat's huddle: one segment, stop, the agent's answer. It returns the notes id.
func takeNotes(w *world, s seat, said, answer string) string {
	w.t.Helper()
	notesID := s.mustPost(http.StatusOK, "notes", nil)["notes"].(map[string]any)["id"].(string)
	if status, _ := s.said(said, time.Now()); status != http.StatusOK {
		w.t.Fatalf("segment: %d", status)
	}
	s.mustPost(http.StatusNoContent, "notes/stop", nil)
	runMessage := w.scalar("SELECT run_message_id FROM huddle_notes WHERE id = $1", notesID)
	w.store.AgentAnswered(context.Background(), w.workspace, id.MustParse(runMessage), answer)
	return notesID
}

func (w *world) driveNode(notesID string) id.ID {
	w.t.Helper()
	value := w.scalar("SELECT drive_node_id FROM huddle_notes WHERE id = $1", notesID)
	if value == "" {
		w.t.Fatalf("notes %s have no Drive file (state %q)", notesID,
			w.scalar("SELECT drive_state FROM huddle_notes WHERE id = $1", notesID))
	}
	return id.MustParse(value)
}

func TestNotesGoToMeetingsInDriveForTheConversationsReadersOnly(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		w, owner, service, _ := driveWorld(t, database)
		repo := service.Repository()
		anna, ben, carl := w.join("anna", "member"), w.join("ben", "member"), w.join("carl", "member")

		// A public channel: the file is in Meetings › #room, every member sees it, also one outside the channel.
		room := owner.channel("room", "public", anna)
		roomSeat := owner.enter(room)
		notesID := takeNotes(w, roomSeat, "Anna ships the billing page on Friday", "**Summary**: ship on Friday.")
		node := w.driveNode(notesID)
		detail, err := repo.Node(ctx, w.workspace, carl.id, node)
		if err != nil {
			t.Fatalf("a member outside a public channel: %v", err)
		}
		path := []string{}
		for _, crumb := range detail.Path {
			path = append(path, crumb.Name)
		}
		if strings.Join(path, "/") != "Meetings/#room" || !strings.HasPrefix(detail.Node.Name, "#room — ") ||
			!strings.HasSuffix(detail.Node.Name, " UTC.md") || detail.Node.Mime == nil || *detail.Node.Mime != "text/markdown" {
			t.Fatalf("file %q in %v", detail.Node.Name, path)
		}
		_, data, err := service.FileBytes(ctx, w.workspace, anna.id, node)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		summaryAt, transcriptAt := strings.Index(text, "**Summary**: ship on Friday."), strings.Index(text, "## Transcript")
		for _, want := range []string{"# #room — ", "- **When:** ", "- **People:** owner@example.com",
			"https://orbit.test/chat/" + room + "?m=", "https://orbit.test/chat/huddle-notes/" + notesID,
			"owner@example.com:** Anna ships the billing page on Friday"} {
			if !strings.Contains(text, want) {
				t.Fatalf("file lacks %q:\n%s", want, text)
			}
		}
		if summaryAt < 0 || transcriptAt < summaryAt {
			t.Fatalf("the notes must come before the transcript:\n%s", text)
		}
		message := w.scalar("SELECT message_id FROM huddle_notes WHERE id = $1", notesID)
		body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", message)
		if !strings.Contains(body, "[Saved to Drive › Meetings › #room](https://orbit.test/drive/") ||
			!strings.Contains(body, "/chat/huddle-notes/"+notesID) || !strings.Contains(body, "ship on Friday") {
			t.Fatalf("message: %s", body)
		}
		view := carl.must(http.StatusOK, "GET", "/huddle-notes/"+notesID, nil)
		file, _ := view["drive_file"].(map[string]any)
		if file == nil || file["node_id"] != node.String() || strings.Join(toStrings(file["path"]), "/") != "Meetings/#room" {
			t.Fatalf("drive_file: %v", view["drive_file"])
		}

		// A second huddle of the room uses the same folder; the room's chat uploads have their own folder.
		second := w.driveNode(takeNotes(w, roomSeat, "again", "**Summary**: again."))
		secondDetail, err := repo.Node(ctx, w.workspace, owner.id, second)
		if err != nil || *secondDetail.Node.ParentID != *detail.Node.ParentID {
			t.Fatalf("second notes not in the same folder: %v", err)
		}
		if n := w.scalar("SELECT CAST(COUNT(*) AS TEXT) FROM drive_nodes WHERE parent_id IS NULL AND name = 'Meetings'"); n != "1" {
			t.Fatalf("Meetings folders: %s", n)
		}
		uploads, err := repo.ChatFolder(ctx, w.workspace, owner.id, id.MustParse(room), timestamp.Now())
		if err != nil || uploads.ID == *detail.Node.ParentID {
			t.Fatalf("the uploads folder is the meetings folder: %v", err)
		}
		meetingsAgain, err := repo.MeetingsFolder(ctx, w.workspace, owner.id, id.MustParse(room), timestamp.Now())
		if err != nil || meetingsAgain.ID != *detail.Node.ParentID {
			t.Fatalf("the meetings folder changed: %v", err)
		}

		// A private channel: its members see the file; another member sees neither the file nor the folder.
		secret := owner.channel("secret", "private", anna)
		secretSeat := owner.enter(secret)
		secretNotes := secretSeat.mustPost(http.StatusOK, "notes", nil)["notes"].(map[string]any)["id"].(string)
		secretSeat.said("the secret plan", time.Now())
		// Ben is invited from outside the channel: he reads the notes, not the Drive file.
		secretSeat.mustPost(http.StatusNoContent, "invite", map[string]any{"user_ids": []string{ben.id.String()}})
		joined := ben.must(http.StatusOK, "POST", "/huddles/"+secretSeat.huddle+"/join", nil)
		benSeat := seat{ben, secretSeat.huddle, joined["participant_id"].(string)}
		benSeat.said("hello from Ben", time.Now())
		benSeat.mustPost(http.StatusNoContent, "leave", nil)
		secretSeat.mustPost(http.StatusNoContent, "notes/stop", nil)
		w.store.AgentAnswered(ctx, w.workspace, id.MustParse(w.scalar("SELECT run_message_id FROM huddle_notes WHERE id = $1",
			secretNotes)), "**Summary**: the secret plan.")
		secretNode := w.driveNode(secretNotes)
		if _, err := repo.Node(ctx, w.workspace, anna.id, secretNode); err != nil {
			t.Fatalf("a member of the private channel: %v", err)
		}
		for _, outsider := range []user{carl, ben} {
			if _, err := repo.Node(ctx, w.workspace, outsider.id, secretNode); !errors.Is(err, drive.ErrNotFound) {
				t.Fatalf("an outsider reads the private notes file: %v", err)
			}
			listed, err := repo.Children(ctx, w.workspace, outsider.id, id.Ptr(detail.Path[0].ID), drive.SortName, false, drive.NewPaging(nil, nil))
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range listed.Items {
				if item.Name == "#secret" {
					t.Fatal("an outsider sees the private channel's meetings folder")
				}
			}
			found, err := repo.Search(ctx, w.workspace, outsider.id, drive.Search{Query: "secret"}, drive.NewPaging(nil, nil))
			if err != nil || len(found.Items) != 0 {
				t.Fatalf("an outsider finds the private notes: %v %v", found.Items, err)
			}
		}
		if view := ben.must(http.StatusOK, "GET", "/huddle-notes/"+secretNotes, nil); view["drive_file"] != nil {
			t.Fatalf("Ben gets the Drive file: %v", view["drive_file"])
		}

		// A file moved into the private channel's folder: the room's message no longer names that folder.
		secretFolder, err := repo.Node(ctx, w.workspace, owner.id, secretNode)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Move(ctx, w.workspace, owner.id, second, secretFolder.Node.ParentID, timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		secondNotes := w.scalar("SELECT id FROM huddle_notes WHERE drive_node_id = $1", second)
		w.store.AgentAnswered(ctx, w.workspace, id.MustParse(w.scalar("SELECT run_message_id FROM huddle_notes WHERE id = $1",
			secondNotes)), "**Summary**: again, edited.")
		if body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", w.scalar("SELECT message_id FROM huddle_notes WHERE id = $1",
			secondNotes)); !strings.Contains(body, "again, edited") || strings.Contains(body, "#secret") || strings.Contains(body, "Saved to Drive") {
			t.Fatalf("the room's message after a move into #secret: %s", body)
		}

		// A DM: only its people.
		dm := owner.dm(anna)
		dmNode := w.driveNode(takeNotes(w, owner.enter(dm), "just us", "**Summary**: just us."))
		dmDetail, err := repo.Node(ctx, w.workspace, anna.id, dmNode)
		if err != nil || dmDetail.Path[1].Name != "anna@example.com, owner@example.com" {
			t.Fatalf("DM file for Anna: %v %v", dmDetail.Path, err)
		}
		if _, err := repo.Node(ctx, w.workspace, carl.id, dmNode); !errors.Is(err, drive.ErrNotFound) {
			t.Fatalf("an outsider reads the DM notes file: %v", err)
		}
	})
}

func TestTheDriveCopyCanBeTurnedOffIsRetriedAndFollowsRetention(t *testing.T) {
	eachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		w, owner, _, bucket := driveWorld(t, database)
		room := owner.channel("room", "public")
		roomSeat := owner.enter(room)
		settings := "/api/v1/workspaces/" + w.workspace.String() + "/settings/huddle-notes"

		// Off: no file and no link. A client that does not send the field keeps the choice.
		if got := owner.rawMust(http.StatusOK, "GET", settings, nil); got["save_to_drive"] != true {
			t.Fatalf("default: %v", got)
		}
		owner.rawMust(http.StatusOK, "PUT", settings, map[string]any{"enabled": true, "retention_days": nil, "save_to_drive": false})
		if got := owner.rawMust(http.StatusOK, "PUT", settings, map[string]any{"enabled": true, "retention_days": nil}); got["save_to_drive"] != false {
			t.Fatalf("a body without the field changed it: %v", got)
		}
		off := takeNotes(w, roomSeat, "nothing for Drive", "**Summary**: off.")
		if state := w.scalar("SELECT drive_state FROM huddle_notes WHERE id = $1", off); state != "off" {
			t.Fatalf("state while off: %q", state)
		}
		if n := w.scalar("SELECT CAST(COUNT(*) AS TEXT) FROM drive_nodes"); n != "0" {
			t.Fatalf("Drive rows while off: %s", n)
		}
		if body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", w.scalar("SELECT message_id FROM huddle_notes WHERE id = $1", off)); strings.Contains(body, "Drive") {
			t.Fatalf("message while off: %s", body)
		}

		// On, but the bucket fails: the copy waits; the sweeper writes it later and the message gets the link.
		owner.rawMust(http.StatusOK, "PUT", settings, map[string]any{"enabled": true, "retention_days": nil, "save_to_drive": true})
		bucket.failing.Store(true)
		notesID := takeNotes(w, roomSeat, "the bucket is down", "**Summary**: retried.")
		message := w.scalar("SELECT message_id FROM huddle_notes WHERE id = $1", notesID)
		if body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", message); !strings.Contains(body, "retried") || strings.Contains(body, "Saved to Drive") {
			t.Fatalf("message while the bucket fails: %s", body)
		}
		if err := w.store.Sweep(ctx, time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if state := w.scalar("SELECT drive_state FROM huddle_notes WHERE id = $1", notesID); state != "saving" {
			t.Fatalf("a claimed copy was taken again too soon: %q", state)
		}
		bucket.failing.Store(false)
		if err := w.store.Sweep(ctx, time.Now().Add(6*time.Minute)); err != nil {
			t.Fatal(err)
		}
		node := w.driveNode(notesID)
		if body := w.scalar("SELECT body FROM chat_messages WHERE id = $1", message); !strings.Contains(body, "Saved to Drive › Meetings › #room") {
			t.Fatalf("message after the retry: %s", body)
		}
		// A second answer of the agent does not write a second file.
		w.store.AgentAnswered(ctx, w.workspace, id.MustParse(w.scalar("SELECT run_message_id FROM huddle_notes WHERE id = $1", notesID)), "**Summary**: edited.")
		if n := w.scalar("SELECT CAST(COUNT(*) AS TEXT) FROM drive_nodes WHERE kind = 'file'"); n != "1" {
			t.Fatalf("files after a second answer: %s", n)
		}

		// Retention deletes the notes and puts their file in the trash.
		owner.rawMust(http.StatusOK, "PUT", settings, map[string]any{"enabled": true, "retention_days": 1})
		if err := w.store.Sweep(ctx, time.Now().Add(49*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if trashed := w.scalar("SELECT CAST(trashed_at AS TEXT) FROM drive_nodes WHERE id = $1", node); trashed == "" {
			t.Fatal("the Drive file of deleted notes stayed")
		}
	})
}

func toStrings(value any) []string {
	out := []string{}
	list, _ := value.([]any)
	for _, item := range list {
		text, _ := item.(string)
		out = append(out, text)
	}
	return out
}
