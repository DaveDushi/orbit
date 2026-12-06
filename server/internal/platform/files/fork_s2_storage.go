package files

// Fork (S2): storage behavior of the Rust fork (crates/platform/src/files/{tiered,s3}.rs) that upstream lacks.

import (
	"context"
	"strings"
)

// listAttachments is the attachments in bucket. Their keys are `blobs/{workspace_id}/…`: other objects under
// `blobs/` (such as the wellrox-cloud Worker's `blobs/<id>`, which Drive imports) are not Orbit's to move or
// delete.
func listAttachments(ctx context.Context, bucket *S3Bucket) ([]S3Object, error) {
	all, err := bucket.List(ctx, "blobs/")
	if err != nil {
		return nil, err
	}
	objects := all[:0]
	for _, object := range all {
		if rest, ok := strings.CutPrefix(object.Key, "blobs/"); ok && strings.Contains(rest, "/") {
			objects = append(objects, object)
		}
	}
	return objects, nil
}

// Origin is the origin a browser reaches the bucket's objects at (presigned URLs).
func (b *S3Bucket) Origin() string {
	if b.config.PathStyle {
		return b.scheme + "://" + b.authority
	}
	return b.scheme + "://" + b.config.Bucket + "." + b.authority
}

// CSPOrigins is the origin of every bucket a browser may get a presigned URL of: the installation's and every
// workspace's, also one being removed while its files move back. The HTTP layer filters and adds them to the
// Content Security Policy of each response, so saved settings apply without a restart.
func (o *ObjectStorage) CSPOrigins() []string {
	state := o.Current()
	var origins []string
	if state.Bucket != nil {
		origins = append(origins, state.Bucket.Origin())
	}
	for _, own := range state.WorkspaceBuckets {
		origins = append(origins, own.Bucket.Origin())
	}
	return origins
}
