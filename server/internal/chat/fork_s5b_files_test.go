package chat_test

// Fork (S5b drive): chat files with previews, content and ranged downloads (chat_routes/files.rs).

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/coollabsio/orbit/server/internal/fileparse"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/previews"
)

func TestS5bChatFilesHavePreviewsContentAndRanges(t *testing.T) {
	fileparse.SetShared(fileparse.NewReader(fileparse.Program{}))
	c2Each(t, func(t *testing.T, database *db.Database) {
		w, owner := c2World(t, database, nil)
		ada := w.c2Join("ada", "member")
		channel := owner.channel("files", "private", ada)

		sheet := owner.c2File("Plan.csv", []byte("a,b\n1,2\n"))
		preview := sheet["preview"].(map[string]any)
		a1Eq(t, "preview kind", preview["kind"], "document")
		a1Eq(t, "preview status", preview["status"], "pending")
		a1Eq(t, "drive node", sheet["drive_node_id"], nil)
		a1Eq(t, "preview jobs", c2Count(t, database, "SELECT COUNT(*) FROM jobs WHERE kind = 'file.preview'"), int64(1))
		url := sheet["url"].(string)

		// One Range is answered with 206.
		request, _ := http.NewRequest("GET", w.server.URL+url, nil)
		request.Header.Set("Authorization", "Bearer "+owner.token)
		request.Header.Set("Range", "bytes=0-2")
		status, header, body := c2Do(t, request)
		a1Eq(t, "range status", status, http.StatusPartialContent)
		a1Eq(t, "range body", string(body), "a,b")
		a1Eq(t, "content range", header.Get("Content-Range"), "bytes 0-2/8")
		status, header, _ = owner.c2Get(url)
		a1Eq(t, "whole status", status, http.StatusOK)
		a1Eq(t, "accept ranges", header.Get("Accept-Ranges"), "bytes")

		// The content of an upload that waits for its message is not found.
		content := "/chat/files/" + sheet["id"].(string) + "/content"
		owner.c2Expect(http.StatusNotFound, "chat_not_found", "GET", content, nil)
		owner.send(channel, "", map[string]any{"file_ids": []any{sheet["id"]}})
		read := ada.must(http.StatusOK, "GET", content, nil)
		rows, _ := json.Marshal(read["rows"])
		a1Eq(t, "rows", string(rows), `[["a","b"],["1","2"]]`)
		a1Eq(t, "kind", read["file"].(map[string]any)["kind"], "delimited")

		// The preview job without LibreOffice skips the preview.
		var previewID id.ID
		if err := database.Pool().QueryRowContext(context.Background(), "SELECT id FROM file_previews").
			Scan(&previewID); err != nil {
			t.Fatal(err)
		}
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		settings := previews.DefaultSettings()
		settings.Soffice = "/no/such/soffice"
		if err := previews.NewService(database, uploads, nil, settings).Run(context.Background(), previewID); err != nil {
			t.Fatal(err)
		}
		got := ada.must(http.StatusOK, "GET", "/chat/files/"+sheet["id"].(string)+"/preview", nil)
		a1Eq(t, "skipped", got["status"], "skipped")
		ada.c2Expect(http.StatusNotFound, "chat_not_found", "GET", "/chat/files/"+sheet["id"].(string)+"/preview/pdf", nil)
		ada.c2Expect(http.StatusNotFound, "chat_not_found", "GET", "/chat/files/"+sheet["id"].(string)+"/preview/x", nil)

		// A text file gets no preview.
		text := owner.c2File("notes.txt", []byte("hello"))
		a1Eq(t, "no preview", text["preview"], nil)
		owner.c2Expect(http.StatusNotFound, "chat_not_found", "POST", "/chat/files/"+text["id"].(string)+"/preview", nil)
		// A Drive file needs the uploader's own file in the conversation's Drive folder.
		owner.c2Expect(http.StatusNotFound, "chat_not_found", "POST", "/chat/files/drive",
			map[string]any{"node_id": id.New().String()})
	})
}
