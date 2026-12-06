package files

import (
	"context"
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
