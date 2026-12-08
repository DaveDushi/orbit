package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// fakeS3 keeps objects by path: PUT, HEAD and GET (with Range); the signature is not checked.
func fakeS3(t *testing.T) *files.S3Bucket {
	var mu sync.Mutex
	objects := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	return bucket
}

// An MCP client downloads and uploads whole Drive files of any type through signed storage URLs: only files its
// member may read, only its own uploads, with Range on the download.
func TestAgentsDownloadAndUploadWholeDriveFilesThroughSignedURLs(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := setup(t, database)
		storage := files.NewObjectStorage()
		storage.Configure(files.ObjectStorageState{Bucket: fakeS3(t)})
		service := NewService(database, storage)
		run := func(user id.ID, name string, args map[string]any) ToolOutcome {
			t.Helper()
			raw := map[string]json.RawMessage{}
			for key, value := range args {
				raw[key], _ = json.Marshal(value)
			}
			outcome, err := service.RunTool(ctx, f.workspace, user, name, raw)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return outcome
		}
		value := func(outcome ToolOutcome) map[string]any {
			t.Helper()
			if outcome.Failed != "" {
				t.Fatalf("failed: %s", outcome.Failed)
			}
			encoded, _ := json.Marshal(outcome.Value)
			var out map[string]any
			_ = json.Unmarshal(encoded, &out)
			return out
		}
		do := func(method, url string, body []byte, header map[string]string) (int, []byte) {
			t.Helper()
			request, _ := http.NewRequest(method, url, bytes.NewReader(body))
			for key, value := range header {
				request.Header.Set(key, value)
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			data, _ := io.ReadAll(response.Body)
			return response.StatusCode, data
		}
		reels := f.folder(t, nil, "Reels")
		video := []byte("0123456789-not-really-an-mp4")

		// Upload: start (a single PUT under 32 MiB), PUT the bytes, complete.
		started := value(run(f.member, "drive_upload_start", map[string]any{"parent_id": reels.ID.String(),
			"name": "reel.mp4", "size": len(video)}))
		if started["mime"] != "video/mp4" || started["url"] == nil || started["parts"] != nil {
			t.Fatalf("start: %v", started)
		}
		uploadID := started["upload_id"].(string)
		// Completing before the bytes are there, or someone else's upload, is refused.
		if got := run(f.member, "drive_upload_complete", map[string]any{"upload_id": uploadID}); !strings.Contains(got.Failed, "not complete") {
			t.Fatalf("early complete: %+v", got)
		}
		if got := run(f.owner, "drive_upload_complete", map[string]any{"upload_id": uploadID}); got.Failed != "Drive item is not available" {
			t.Fatalf("another member's upload: %+v", got)
		}
		if status, _ := do(http.MethodPut, started["url"].(string), video, nil); status != http.StatusOK {
			t.Fatalf("PUT: %d", status)
		}
		created := value(run(f.member, "drive_upload_complete", map[string]any{"upload_id": uploadID}))["created"].(map[string]any)
		if created["name"] != "reel.mp4" || created["size"] != float64(len(video)) {
			t.Fatalf("created: %v", created)
		}
		nodeID := created["id"].(string)

		// Download: a signed URL of the whole file that takes a Range.
		download := value(run(f.owner, "drive_download", map[string]any{"node_id": nodeID}))
		url := download["url"].(string)
		if download["expires_in_seconds"] != float64(300) || !strings.Contains(url, "X-Amz-Signature=") {
			t.Fatalf("download: %v", download)
		}
		if status, body := do(http.MethodGet, url, nil, nil); status != http.StatusOK || !bytes.Equal(body, video) {
			t.Fatalf("GET: %d %q", status, body)
		}
		if status, body := do(http.MethodGet, url, nil, map[string]string{"Range": "bytes=2-5"}); status != http.StatusPartialContent || string(body) != "2345" {
			t.Fatalf("Range: %d %q", status, body)
		}

		// Only what the member may read: outsiders and guests, folders and unknown ids get no URL.
		for _, user := range []id.ID{f.x, f.guest} {
			if got := run(user, "drive_download", map[string]any{"node_id": nodeID}); got.Failed != "Drive item is not available" || got.Value != nil {
				t.Fatalf("not a member: %+v", got)
			}
			if got := run(user, "drive_upload_start", map[string]any{"name": "x.mp4", "size": 1}); got.Failed == "" {
				t.Fatalf("not a member uploads: %+v", got)
			}
		}
		if got := run(f.owner, "drive_download", map[string]any{"node_id": reels.ID.String()}); !strings.Contains(got.Failed, "not a folder") {
			t.Fatalf("a folder: %+v", got)
		}
		if got := run(f.owner, "drive_download", map[string]any{"node_id": id.New().String()}); got.Failed != "Drive item is not available" {
			t.Fatalf("unknown: %+v", got)
		}
		// A trashed file has no URL.
		if got := run(f.owner, "drive_trash", map[string]any{"node_id": nodeID}); got.Failed != "" {
			t.Fatal(got.Failed)
		}
		if got := run(f.owner, "drive_download", map[string]any{"node_id": nodeID}); got.Failed != "Drive item is not available" {
			t.Fatalf("trashed: %+v", got)
		}

		// A large file is a multipart upload: part URLs, more of them on request.
		if got := run(f.member, "drive_upload_parts", map[string]any{"upload_id": uploadID, "part_numbers": []int{1}}); got.Failed == "" {
			t.Fatalf("parts of a finished upload: %+v", got)
		}
	})
}

func TestUploadsGuessTheTypeFromTheName(t *testing.T) {
	given := "image/png"
	for name, want := range map[string]string{"a.mp4": "video/mp4", "B.PDF": "application/pdf", "x": "application/octet-stream"} {
		if got := guessMime(name, nil); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := guessMime("a.mp4", &given); got != given {
		t.Errorf("given: %s", got)
	}
}
