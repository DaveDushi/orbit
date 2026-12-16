package objectstorage

import (
	"context"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/config"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// Production's storage settings (2026-12-06): the installation's bucket holds the backups only (attachments on
// disk), and S0 recorded that bucket as the attachment files bucket (upstream's backfill). Go must start on these
// settings, keep the files on disk, never move the wellrox-cloud Worker's blobs/<id> objects, and forget the record
// only once no attachment file is left in the bucket (nothing else reads the record, so forgetting it is safe).
func TestForkProductionSettingsKeepFilesOnDisk(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		s3Config, stop := files.StartFakeS3()
		defer stop()
		appKey := config.AppKey{7}
		secret, err := secretbox.EncryptSecret((*[32]byte)(&appKey), s3Config.SecretAccessKey)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.Pool().ExecContext(ctx, "UPDATE instance_settings SET s3_endpoint = $1, s3_region = $2, "+
			"s3_bucket = $3, s3_prefix = '', s3_access_key_id = $4, s3_secret_access_key = $5, s3_path_style = 1, "+
			"attachments_in_s3 = 0, backups_in_s3 = 1, backup_schedule = 'daily', files_s3_endpoint = $1, "+
			"files_s3_bucket = $3, files_s3_prefix = '' WHERE id = 1", s3Config.Endpoint, s3Config.Region,
			s3Config.Bucket, s3Config.AccessKeyID, secret); err != nil {
			t.Fatal(err)
		}
		// The startup check accepts the record: it is the saved bucket.
		if err := CheckEnvironmentBucket(ctx, database, &config.InstanceConfig{}, &appKey); err != nil {
			t.Fatal(err)
		}
		storage := files.NewObjectStorage()
		applied := NewApplied(database, storage, &config.InstanceConfig{}, &appKey)
		saved, err := LoadSaved(ctx, database, &config.InstanceConfig{})
		if err != nil {
			t.Fatal(err)
		}
		if err := applied.ApplyAndKeep(&saved); err != nil {
			t.Fatal(err)
		}
		state := storage.Current()
		if state.Bucket == nil || state.Attachments || !state.Backups || storage.BackupBucket() == nil {
			t.Fatalf("%+v", state)
		}
		bucket := state.Bucket
		const worker = "blobs/AbCdEfGhIjKlMnOpQr_-09"
		for _, key := range []string{"backups/one.tar", worker} {
			if err := bucket.PutBytes(ctx, key, []byte(key)); err != nil {
				t.Fatal(err)
			}
		}
		root := t.TempDir()
		mutations := files.NewAttachmentMutationCoordinator()
		store := files.NewTieredBlobStore(files.NewLocalBlobStore(root), storage, mutations)
		mover := &Mover{Database: database, Uploads: files.NewUploadService(database, store, mutations,
			files.DefaultUploadLimits()), Store: store, Storage: storage, Applied: applied,
			Environment: &config.InstanceConfig{}}
		pass := func() {
			t.Helper()
			if _, err := store.MoveBlobs(ctx); err != nil {
				t.Fatal(err)
			}
			if err := mover.trackFilesBucket(ctx); err != nil {
				t.Fatal(err)
			}
		}
		// A Worker object counts as "may hold files": the record stays, and the object stays where it is.
		pass()
		if recorded, err := readFilesBucket(ctx, database); err != nil || recorded == nil {
			t.Fatal("the record went while blobs/ is not empty", err)
		}
		if _, found, err := bucket.GetBytes(ctx, worker); err != nil || !found {
			t.Fatal("the Worker's object moved", found, err)
		}
		// Without it, the record goes; the backups stay.
		if err := bucket.Delete(ctx, worker); err != nil {
			t.Fatal(err)
		}
		pass()
		if recorded, err := readFilesBucket(ctx, database); err != nil || recorded != nil {
			t.Fatal("the record stayed", recorded, err)
		}
		if _, found, err := bucket.GetBytes(ctx, "backups/one.tar"); err != nil || !found {
			t.Fatal("the backup went", found, err)
		}
	})
}
