package files

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// The wellrox-cloud Worker keeps its files as blobs/<id> in the installation's bucket (Drive imports them): the
// mover and reconcile must never move or list them as attachments (Rust list_attachments).
func TestForkWorkerKeysAreNotAttachments(t *testing.T) {
	ctx := context.Background()
	storage := NewObjectStorage()
	store := NewTieredBlobStore(NewLocalBlobStore(t.TempDir()), storage, NewAttachmentMutationCoordinator())
	config, stop := StartFakeS3()
	defer stop()
	bucket, err := NewS3Bucket(config)
	if err != nil {
		t.Fatal(err)
	}
	storage.Configure(ObjectStorageState{Bucket: bucket, Attachments: true, KeepReleasedMillis: 1})
	attachment, err := store.Install(ctx, stage(t, store, id.New(), []byte("attachment")))
	if err != nil {
		t.Fatal(err)
	}
	const worker = "blobs/AbCdEfGhIjKlMnOpQr_-09"
	if err := bucket.PutBytes(ctx, worker, []byte("worker file")); err != nil {
		t.Fatal(err)
	}
	blobs, err := store.Blobs(ctx)
	if err != nil || len(blobs) != 1 || blobs[0].StorageKey != attachment.StorageKey {
		t.Fatalf("reconcile lists %+v %v", blobs, err)
	}
	// Attachments off: the attachment moves back to disk, the Worker's file stays in the bucket.
	storage.Configure(ObjectStorageState{Bucket: bucket, KeepReleasedMillis: 1})
	if moved, err := store.MoveBlobs(ctx); err != nil || moved != 1 {
		t.Fatal(moved, err)
	}
	if data, found, err := bucket.GetBytes(ctx, worker); err != nil || !found || string(data) != "worker file" {
		t.Fatal("the Worker's file was moved", found, err)
	}
	if left, err := bucket.Any(ctx, attachment.StorageKey); err != nil || left {
		t.Fatal("the attachment stayed in S3", left, err)
	}
}

func TestForkBucketOriginsForTheCSP(t *testing.T) {
	storage := NewObjectStorage()
	if origins := storage.CSPOrigins(); len(origins) != 0 {
		t.Fatal(origins)
	}
	virtualHost, err := NewS3Bucket(S3Config{Endpoint: "https://ACCOUNT.r2.cloudflarestorage.com", Bucket: "files",
		AccessKeyID: "k", SecretAccessKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	pathStyle, err := NewS3Bucket(S3Config{Endpoint: "https://s3.example.com:8443/", Bucket: "own",
		AccessKeyID: "k", SecretAccessKey: "s", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	storage.Configure(ObjectStorageState{Bucket: virtualHost,
		WorkspaceBuckets: map[string]WorkspaceBucket{"w": {Bucket: pathStyle}}})
	origins := storage.CSPOrigins()
	if len(origins) != 2 || origins[0] != "https://files.ACCOUNT.r2.cloudflarestorage.com" && origins[0] != "https://files.account.r2.cloudflarestorage.com" ||
		origins[1] != "https://s3.example.com:8443" {
		t.Fatal(origins)
	}
}

// Admin and workspace storage show checking (status not known) while the first pass waits for S3, and once it failed
// the error in Rust's (reqwest's) words: on a production copy without network Rust took ~5 s per failed request
// and showed checking=true where Go had already failed (round 3, S2c).
func TestForkMoveStatusWhileS3HangsThenFails(t *testing.T) {
	ctx := context.Background()
	release := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		panic(http.ErrAbortHandler) // no answer: the connection closes
	}))
	defer hanging.Close()
	bucket, err := NewS3Bucket(S3Config{Endpoint: hanging.URL, Bucket: "b", AccessKeyID: "key", SecretAccessKey: "s",
		PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	own, err := NewS3Bucket(S3Config{Endpoint: hanging.URL, Bucket: "own", AccessKeyID: "key", SecretAccessKey: "s",
		PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	storage := NewObjectStorage()
	store := NewTieredBlobStore(NewLocalBlobStore(t.TempDir()), storage, NewAttachmentMutationCoordinator())
	storage.Configure(ObjectStorageState{Bucket: bucket, KeepReleasedMillis: 1,
		WorkspaceBuckets: map[string]WorkspaceBucket{"w": {Bucket: own, Active: false}}})
	if _, known := store.Status(); known {
		t.Fatal("known before a pass")
	}
	done := make(chan error)
	go func() { _, err := store.MoveBlobs(ctx); done <- err }()
	for range 20 {
		if _, known := store.Status(); known {
			t.Fatal("known while the pass waits for S3")
		}
		if _, known := store.WorkspaceStatus("w"); known {
			t.Fatal("workspace known while the pass waits for S3")
		}
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("the pass did not fail")
	}
	status, known := store.Status()
	if !known || status.Error == nil {
		t.Fatal(status, known)
	}
	want := "object storage request failed: error sending request for url (" + hanging.URL + "/b?list-type=2"
	if !strings.HasPrefix(*status.Error, want) {
		t.Fatalf("error %q, want prefix %q", *status.Error, want)
	}
	if status, known := store.WorkspaceStatus("w"); !known || status.Error == nil ||
		!strings.Contains(*status.Error, "error sending request for url (") {
		t.Fatal(status, known)
	}
}
