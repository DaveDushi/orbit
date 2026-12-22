package drive

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	mib = 1024 * 1024
	// SinglePutMaxBytes: larger files are sent in parts (R2 wants every part but the last to have one size).
	SinglePutMaxBytes = 32 * mib
	MinPartBytes      = 16 * mib
	// MaxFileBytes: R2 takes objects up to 4.995 TiB.
	MaxFileBytes        = 4 * 1024 * 1024 * mib
	DownloadURLLifetime = 5 * time.Minute
	UploadURLLifetime   = time.Hour
	// MaxURLs is the most URLs signed by one request.
	MaxURLs = 100
	// MaxReadBytes is the largest file an agent reads (drive_read); MaxTextUploadBytes the largest text file it
	// writes (drive_upload_text): an MCP request body has at most 64 KiB.
	MaxReadBytes       = 16 * 1024 * 1024
	MaxTextUploadBytes = 48 * 1024
	// deletionsPerPass is the most blobs deleted from the bucket by one pass.
	deletionsPerPass = 500
)

// Service is DriveService: the repository and the S3 calls around it.
type Service struct {
	repo    *Repository
	storage *files.ObjectStorage
}

func NewService(database *db.Database, storage *files.ObjectStorage) *Service {
	return &Service{repo: NewRepository(database), storage: storage}
}

func (s *Service) Repository() *Repository { return s.repo }

// Bucket is the bucket of the workspace's Drive: its own bucket while it is active, else the installation's.
func (s *Service) Bucket(workspaceID id.ID) (*files.S3Bucket, error) {
	state := s.storage.Current()
	if own, ok := state.WorkspaceBuckets[workspaceID.String()]; ok && own.Active && own.Bucket != nil {
		return own.Bucket, nil
	}
	if state.Bucket == nil {
		return nil, ErrNoStorage
	}
	return state.Bucket, nil
}

// StartUpload is a new upload, as the browser asks for it.
type StartUpload struct {
	ParentID   *id.ID
	Name       string
	Size       int64
	Mime       string
	OnConflict OnConflict
}

// StartedUpload: a single-PUT upload has its URL; a multipart upload asks for part URLs.
type StartedUpload struct {
	Upload Upload
	URL    *string
}

func (s *Service) StartUpload(ctx context.Context, workspaceID, userID id.ID, request StartUpload,
	now timestamp.Millis) (StartedUpload, error) {
	if err := s.repo.RequireMember(ctx, workspaceID, userID); err != nil {
		return StartedUpload{}, err
	}
	if request.Size < 0 || request.Size > MaxFileBytes {
		return StartedUpload{}, ErrTooLarge
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return StartedUpload{}, err
	}
	blobID := id.New()
	upload, err := s.repo.BeginUpload(ctx, workspaceID, userID, NewUpload{BlobID: blobID,
		R2Key: fmt.Sprintf("drive/%s/%s", workspaceID, blobID), ParentID: request.ParentID, Name: request.Name,
		Size: request.Size, Mime: request.Mime, OnConflict: request.OnConflict, PartSize: PartSize(request.Size)}, now)
	if err != nil {
		return StartedUpload{}, err
	}
	if !upload.Multipart() {
		url, err := bucket.PresignPut(upload.R2Key, UploadURLLifetime)
		if err != nil {
			return StartedUpload{}, storageError(err)
		}
		return StartedUpload{Upload: upload, URL: &url}, nil
	}
	uploadID, err := bucket.CreateMultipartUpload(ctx, upload.R2Key, upload.Mime)
	if err != nil {
		if cancelErr := s.repo.CancelUpload(ctx, workspaceID, userID, blobID, now); cancelErr != nil {
			return StartedUpload{}, cancelErr
		}
		return StartedUpload{}, storageError(err)
	}
	if err := s.repo.SetMultipartID(ctx, blobID, uploadID); err != nil {
		return StartedUpload{}, err
	}
	upload.UploadID = &uploadID
	return StartedUpload{Upload: upload}, nil
}

// PartURL is the URL of one part of a multipart upload.
type PartURL struct {
	PartNumber uint32 `json:"part_number"`
	URL        string `json:"url"`
}

// PartURLs signs parts of a multipart upload (numbers from 1 to the part count, at most MaxURLs).
func (s *Service) PartURLs(ctx context.Context, workspaceID, userID, blobID id.ID, partNumbers []uint32) ([]PartURL, error) {
	upload, err := s.repo.Upload(ctx, workspaceID, userID, blobID)
	if err != nil {
		return nil, err
	}
	if upload.UploadID == nil {
		return nil, ErrInvalidPart
	}
	count := upload.PartCount()
	if len(partNumbers) == 0 || len(partNumbers) > MaxURLs {
		return nil, ErrInvalidPart
	}
	for _, number := range partNumbers {
		if number == 0 || int64(number) > count {
			return nil, ErrInvalidPart
		}
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return nil, err
	}
	urls := make([]PartURL, 0, len(partNumbers))
	for _, number := range partNumbers {
		url, err := bucket.PresignUploadPart(upload.R2Key, *upload.UploadID, number, UploadURLLifetime)
		if err != nil {
			return nil, storageError(err)
		}
		urls = append(urls, PartURL{PartNumber: number, URL: url})
	}
	return urls, nil
}

// UploadStatus is the upload and the parts that the bucket has (for a single PUT: part 1 once the object is there).
func (s *Service) UploadStatus(ctx context.Context, workspaceID, userID, blobID id.ID) (Upload, []files.S3Part, error) {
	upload, err := s.repo.Upload(ctx, workspaceID, userID, blobID)
	if err != nil {
		return Upload{}, nil, err
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return Upload{}, nil, err
	}
	if upload.UploadID != nil {
		parts, _, err := bucket.ListParts(ctx, upload.R2Key, *upload.UploadID)
		if err != nil {
			return Upload{}, nil, storageError(err)
		}
		if parts == nil {
			parts = []files.S3Part{}
		}
		return upload, parts, nil
	}
	size, found, err := bucket.Size(ctx, upload.R2Key)
	if err != nil {
		return Upload{}, nil, storageError(err)
	}
	parts := []files.S3Part{}
	if found {
		parts = append(parts, files.S3Part{PartNumber: 1, Size: size})
	}
	return upload, parts, nil
}

// CompleteUpload checks that the bucket has every byte of the upload, joins the parts and adds the file.
func (s *Service) CompleteUpload(ctx context.Context, workspaceID, userID, blobID id.ID, now timestamp.Millis) (Node, error) {
	upload, err := s.repo.Upload(ctx, workspaceID, userID, blobID)
	if err != nil {
		return Node{}, err
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return Node{}, err
	}
	objectHasSize := func() error {
		size, found, err := bucket.Size(ctx, upload.R2Key)
		if err != nil {
			return storageError(err)
		}
		if !found || size > 1<<63-1 || int64(size) != upload.Size {
			return ErrUploadIncomplete
		}
		return nil
	}
	if upload.UploadID != nil {
		parts, found, err := bucket.ListParts(ctx, upload.R2Key, *upload.UploadID)
		if err != nil {
			return Node{}, storageError(err)
		}
		if found {
			complete, err := completeParts(upload, parts)
			if err != nil {
				return Node{}, err
			}
			if err := bucket.CompleteMultipartUpload(ctx, upload.R2Key, *upload.UploadID, complete); err != nil {
				return Node{}, storageError(err)
			}
		} else if err := objectHasSize(); err != nil {
			// Completed before, but Orbit did not record it: only when the object has the size.
			return Node{}, err
		}
	} else if err := objectHasSize(); err != nil {
		return Node{}, err
	}
	return s.repo.FinishUpload(ctx, workspaceID, userID, blobID, now)
}

func (s *Service) CancelUpload(ctx context.Context, workspaceID, userID, blobID id.ID, now timestamp.Millis) error {
	if err := s.repo.CancelUpload(ctx, workspaceID, userID, blobID, now); err != nil {
		return err
	}
	s.deleteObjectsLater()
	return nil
}

// DownloadURL is the download URL of a live file.
type DownloadURL struct {
	NodeID id.ID  `json:"node_id"`
	URL    string `json:"url"`
}

// DownloadURLs signs download URLs of live files (at most MaxURLs); other ids are left out. inline lets the browser
// show the file instead of saving it.
func (s *Service) DownloadURLs(ctx context.Context, workspaceID, userID id.ID, nodeIDs []id.ID, inline bool) ([]DownloadURL, error) {
	if len(nodeIDs) > MaxURLs {
		return nil, ErrTooManyItems
	}
	objects, err := s.repo.Objects(ctx, workspaceID, userID, nodeIDs)
	if err != nil {
		return nil, err
	}
	urls := []DownloadURL{}
	if len(objects) == 0 {
		return urls, nil
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return nil, err
	}
	for _, object := range objects {
		name := object.Name
		if inline {
			name = ""
		}
		url, err := bucket.PresignGet(object.R2Key, DownloadURLLifetime, name)
		if err != nil {
			return nil, storageError(err)
		}
		urls = append(urls, DownloadURL{NodeID: object.NodeID, URL: url})
	}
	return urls, nil
}

// BeginMedia records what the browser measured of an image or video and returns PUT URLs for its thumbnail and
// (for a video) poster; with failed, it records that the browser could not read the file and returns none.
func (s *Service) BeginMedia(ctx context.Context, workspaceID, userID, nodeID id.ID, facts MediaFacts, failed bool,
	now timestamp.Millis) (*string, *string, error) {
	target, err := s.repo.BeginMedia(ctx, workspaceID, userID, nodeID, facts, failed, now)
	if err != nil || failed {
		return nil, nil, err
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	sign := func(key *string) (*string, error) {
		if key == nil {
			return nil, nil
		}
		url, err := bucket.PresignPut(*key, UploadURLLifetime)
		if err != nil {
			return nil, storageError(err)
		}
		return &url, nil
	}
	thumb, err := sign(target.ThumbKey)
	if err != nil {
		return nil, nil, err
	}
	poster, err := sign(target.PosterKey)
	return thumb, poster, err
}

// FinishMedia keeps the thumbnail and poster the browser sent when they are in the bucket and small enough (an
// object that is too large is deleted), and returns the node with their URLs.
func (s *Service) FinishMedia(ctx context.Context, workspaceID, userID, nodeID id.ID, now timestamp.Millis) (Node, error) {
	target, err := s.repo.MediaTargetOf(ctx, workspaceID, userID, nodeID)
	if err != nil {
		return Node{}, err
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return Node{}, err
	}
	kept := make([]*string, 0, 2)
	for _, candidate := range []struct {
		key   *string
		limit uint64
	}{{target.ThumbKey, MaxThumbBytes}, {target.PosterKey, MaxPosterBytes}} {
		if candidate.key == nil {
			kept = append(kept, nil)
			continue
		}
		size, found, err := bucket.Size(ctx, *candidate.key)
		if err != nil {
			return Node{}, storageError(err)
		}
		switch {
		case found && size > 0 && size <= candidate.limit:
			kept = append(kept, candidate.key)
		case found:
			if err := bucket.Delete(ctx, *candidate.key); err != nil {
				return Node{}, storageError(err)
			}
			kept = append(kept, nil)
		default:
			kept = append(kept, nil)
		}
	}
	node, err := s.repo.FinishMedia(ctx, workspaceID, userID, nodeID, kept[0], kept[1], now)
	if err != nil {
		return Node{}, err
	}
	nodes := []Node{node}
	s.SignMedia(workspaceID, nodes)
	return nodes[0], nil
}

// FileBytes is the bytes of a live file (at most MaxReadBytes), with the node, for an agent to read. The bytes go
// through the server here: only small files, never user downloads.
func (s *Service) FileBytes(ctx context.Context, workspaceID, userID, nodeID id.ID) (Node, []byte, error) {
	detail, err := s.repo.Node(ctx, workspaceID, userID, nodeID)
	if err != nil {
		return Node{}, nil, err
	}
	node := detail.Node
	if node.Kind != File {
		return Node{}, nil, ErrNotAFolder
	}
	if node.Size != nil && *node.Size > MaxReadBytes {
		return Node{}, nil, ErrTooLarge
	}
	objects, err := s.repo.Objects(ctx, workspaceID, userID, []id.ID{nodeID})
	if err != nil {
		return Node{}, nil, err
	}
	if len(objects) == 0 {
		return Node{}, nil, ErrNotFound
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return Node{}, nil, err
	}
	bytes, found, err := bucket.GetBytes(ctx, objects[0].R2Key)
	if err != nil {
		return Node{}, nil, storageError(err)
	}
	if !found {
		return Node{}, nil, ErrNotFound
	}
	return node, bytes, nil
}

// PutText writes a small text file into a folder from the server (an agent's drive_upload_text).
func (s *Service) PutText(ctx context.Context, workspaceID, userID id.ID, parentID *id.ID, name, mime, text string,
	onConflict OnConflict, now timestamp.Millis) (Node, error) {
	if len(text) > MaxTextUploadBytes {
		return Node{}, ErrTooLarge
	}
	return s.PutFile(ctx, workspaceID, userID, parentID, name, mime, []byte(text), onConflict, now)
}

// PutFile writes a file the server made (at most SinglePutMaxBytes) into a folder, as userID: one PUT to the bucket
// between the upload's two transactions.
func (s *Service) PutFile(ctx context.Context, workspaceID, userID id.ID, parentID *id.ID, name, mime string, data []byte,
	onConflict OnConflict, now timestamp.Millis) (Node, error) {
	if len(data) > SinglePutMaxBytes {
		return Node{}, ErrTooLarge
	}
	if err := s.repo.RequireMember(ctx, workspaceID, userID); err != nil {
		return Node{}, err
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return Node{}, err
	}
	blobID := id.New()
	upload, err := s.repo.BeginUpload(ctx, workspaceID, userID, NewUpload{BlobID: blobID,
		R2Key: fmt.Sprintf("drive/%s/%s", workspaceID, blobID), ParentID: parentID, Name: name,
		Size: int64(len(data)), Mime: mime, OnConflict: onConflict}, now)
	if err != nil {
		return Node{}, err
	}
	if err := bucket.PutBytes(ctx, upload.R2Key, data); err != nil {
		if cancelErr := s.repo.CancelUpload(ctx, workspaceID, userID, blobID, now); cancelErr != nil {
			return Node{}, cancelErr
		}
		return Node{}, storageError(err)
	}
	return s.repo.FinishUpload(ctx, workspaceID, userID, blobID, now)
}

// ObjectURL is a 5-minute URL of an object of the workspace's Drive; a downloadName makes the browser save it.
func (s *Service) ObjectURL(workspaceID id.ID, key, downloadName string) (string, error) {
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return "", err
	}
	url, err := bucket.PresignGet(key, DownloadURLLifetime, downloadName)
	return url, storageError(err)
}

// SendObject answers with an object of the workspace's Drive: a 307 to its 5-minute URL, or its bytes through Orbit
// for a client that asks for no redirect (files.WantsNoRedirect). A downloadName makes the browser save it.
func (s *Service) SendObject(w http.ResponseWriter, r *http.Request, workspaceID id.ID, key, downloadName string) error {
	if files.WantsNoRedirect(r) {
		bucket, err := s.Bucket(workspaceID)
		if err != nil {
			return err
		}
		return storageError(bucket.ServeObject(w, r, key, downloadName))
	}
	url, err := s.ObjectURL(workspaceID, key, downloadName)
	if err != nil {
		return err
	}
	w.Header().Set("Location", url)
	w.WriteHeader(http.StatusTemporaryRedirect)
	return nil
}

// SignMedia adds 5-minute URLs of ready thumbnails and posters to nodes. Without a bucket the nodes stay without.
func (s *Service) SignMedia(workspaceID id.ID, nodes []Node) {
	any := false
	for _, node := range nodes {
		any = any || node.ThumbKey != nil
	}
	if !any {
		return
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return
	}
	sign := func(key *string) *string {
		if key == nil {
			return nil
		}
		url, err := bucket.PresignGet(*key, DownloadURLLifetime, "")
		if err != nil {
			return nil
		}
		return &url
	}
	for i := range nodes {
		if nodes[i].Media == nil || nodes[i].Media.Status != MediaReady {
			continue
		}
		nodes[i].ThumbnailURL = sign(nodes[i].ThumbKey)
		nodes[i].PosterURL = sign(nodes[i].PosterKey)
	}
}

func (s *Service) Purge(ctx context.Context, workspaceID, userID, nodeID id.ID, requestID string, now timestamp.Millis) error {
	if err := s.repo.Purge(ctx, workspaceID, userID, nodeID, requestID, now); err != nil {
		return err
	}
	s.deleteObjectsLater()
	return nil
}

func (s *Service) EmptyTrash(ctx context.Context, workspaceID, userID id.ID, requestID string, now timestamp.Millis) (uint64, error) {
	deleted, err := s.repo.EmptyTrash(ctx, workspaceID, userID, requestID, now)
	if err != nil {
		return 0, err
	}
	s.deleteObjectsLater()
	return deleted, nil
}

// Maintain is the hourly job: it deletes old trash, cancels stale uploads and deletes the objects of deleted blobs.
func (s *Service) Maintain(ctx context.Context, now timestamp.Millis) error {
	nodes, uploads, err := s.repo.Expire(ctx, now)
	if err != nil {
		return err
	}
	if nodes > 0 || uploads > 0 {
		slog.Info("Drive trash and stale uploads expired", "nodes", nodes, "uploads", uploads)
	}
	return s.DeleteObjects(ctx)
}

// DeleteObjectsLater deletes the objects of deleted blobs in the background (after a purge or a cancel).
func (s *Service) DeleteObjectsLater() { s.deleteObjectsLater() }

func (s *Service) deleteObjectsLater() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if err := s.DeleteObjects(ctx); err != nil {
			slog.Warn("Drive objects could not be deleted; the hourly job retries", "error", err)
		}
	}()
}

// DeleteObjects deletes the objects of deleted blobs from the bucket, then their rows. A blob whose bucket fails
// stays for the next pass.
func (s *Service) DeleteObjects(ctx context.Context) error {
	deletions, err := s.repo.Deletions(ctx, deletionsPerPass)
	if err != nil {
		return err
	}
	for _, deletion := range deletions {
		if err := s.deleteBlobObjects(ctx, deletion); err != nil {
			slog.Warn("Drive object delete failed; retried later", "error", err, "blob_id", deletion.BlobID.String())
			continue
		}
		if err := s.repo.ForgetBlob(ctx, deletion.BlobID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) deleteBlobObjects(ctx context.Context, deletion BlobDeletion) error {
	bucket, err := s.Bucket(deletion.WorkspaceID)
	if err != nil {
		return err
	}
	if deletion.UploadID != nil {
		if err := bucket.AbortMultipartUpload(ctx, deletion.R2Key, *deletion.UploadID); err != nil {
			return err
		}
	}
	if err := bucket.Delete(ctx, deletion.R2Key); err != nil {
		return err
	}
	for _, key := range deletion.ExtraKeys {
		if err := bucket.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

// PartSize is the part size of a file: nil for a single PUT, else at least MinPartBytes and large enough for
// S3MaxParts parts, in whole MiB.
func PartSize(size int64) *int64 {
	if size <= SinglePutMaxBytes {
		return nil
	}
	needed := (size + files.S3MaxParts - 1) / files.S3MaxParts
	needed = (needed + mib - 1) / mib * mib
	needed = max(needed, MinPartBytes)
	return &needed
}

// completeParts is the part list to complete the upload with, when the bucket has parts 1 to n with the planned
// sizes; else ErrUploadIncomplete.
func completeParts(upload Upload, parts []files.S3Part) ([]files.S3Part, error) {
	count := upload.PartCount()
	if upload.PartSize == nil || int64(len(parts)) != count {
		return nil, ErrUploadIncomplete
	}
	partSize := *upload.PartSize
	for index, part := range parts {
		number := int64(index) + 1
		expected := partSize
		if number == count {
			expected = upload.Size - partSize*(count-1)
		}
		if int64(part.PartNumber) != number || part.Size > 1<<63-1 || int64(part.Size) != expected {
			return nil, ErrUploadIncomplete
		}
	}
	return parts, nil
}

// OpenFile is a live file's content as userID may read it (the caller closes it): an agent's browser upload copies it
// to the cloud browser.
func (s *Service) OpenFile(ctx context.Context, workspaceID, userID, nodeID id.ID) (io.ReadCloser, error) {
	objects, err := s.repo.Objects(ctx, workspaceID, userID, []id.ID{nodeID})
	if err != nil {
		return nil, err
	}
	if len(objects) == 0 {
		return nil, ErrNotFound
	}
	bucket, err := s.Bucket(workspaceID)
	if err != nil {
		return nil, err
	}
	body, found, err := bucket.Get(ctx, objects[0].R2Key)
	if err != nil {
		return nil, storageError(err)
	}
	if !found {
		return nil, ErrNotFound
	}
	return body, nil
}
