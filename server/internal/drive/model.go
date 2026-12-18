// Package drive is Orbit Drive of the fork (apps/server/src/drive.rs, repositories/drive.rs): the folder tree of a
// workspace's files (one drive per workspace, every member reads and writes). The one exception are the folders of
// chat (Repository.ChatFolder, and the huddle notes' Repository.MeetingsFolder): a node with a chat_conversation_id
// is seen only by the people who can read that conversation. Only names, the tree and object keys are here; the bytes are in S3 and move between the browser
// and the bucket with presigned URLs. Every function checks the caller's membership in its own transaction.
//
// Only the top node of a trashed tree has trashed_at: its descendants are hidden with it and come back with it. A
// node is live when neither it nor any ancestor is trashed.
package drive

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/previews"
)

const (
	dayMillis = 24 * 60 * 60 * 1000
	// TrashRetentionMillis: trashed items are deleted forever after this long.
	TrashRetentionMillis = 30 * dayMillis
	// StaleUploadMillis: uploads not completed within this time are cancelled (R2 drops incomplete multipart
	// uploads after 7 days).
	StaleUploadMillis = 6 * dayMillis
	MaxNameChars      = 255
	// MaxPageSize is the most items of one page of a list.
	MaxPageSize = 500
	// maxDepth stops a recursive walk on a broken tree (the API never makes a cycle).
	maxDepth = 10_000
	// maxNameSuffix free names are tried for "name (2).ext", "name (3).ext", ….
	maxNameSuffix = 1_000
	// UploadsFolder is the top-level folder of the chat folders.
	UploadsFolder = "Uploads"
	// MeetingsFolder is the top-level folder of the huddle notes' folders (one per conversation).
	MeetingsFolder = "Meetings"
	// MaxThumbBytes and MaxPosterBytes are the largest thumbnail and poster objects that are kept.
	MaxThumbBytes  = 1024 * 1024
	MaxPosterBytes = 4 * 1024 * 1024
)

const nodeColumns = "drive_nodes.id, drive_nodes.parent_id, drive_nodes.kind, drive_nodes.name, " +
	"drive_nodes.size, drive_nodes.mime, drive_nodes.created_by, drive_nodes.created_at, drive_nodes.updated_by, " +
	"drive_nodes.updated_at, drive_nodes.trashed_at, drive_media.width, drive_media.height, drive_media.duration_ms, " +
	"drive_media.status AS media_status, drive_media.thumb_key, drive_media.poster_key, drive_nodes.workspace_id, " +
	previews.Columns

// nodeFrom is the nodes with their media (images and videos the browser measured) and their preview.
const nodeFrom = "drive_nodes LEFT JOIN drive_media ON drive_media.blob_id = drive_nodes.blob_id " +
	"LEFT JOIN file_previews pv ON pv.drive_blob_id = drive_nodes.blob_id"

const uploadColumns = "id, r2_key, size, mime, upload_id, part_size, upload_parent_id, upload_name, " +
	"upload_conflict, created_by, created_at"

// Kind is folder or file.
type Kind string

const (
	Folder Kind = "folder"
	File   Kind = "file"
)

// Node is a folder or file of the drive (schema DriveNode).
type Node struct {
	ID           id.ID                 `json:"id"`
	ParentID     *id.ID                `json:"parent_id"`
	Kind         Kind                  `json:"kind"`
	Name         string                `json:"name"`
	Size         *int64                `json:"size"`
	Mime         *string               `json:"mime"`
	CreatedBy    *id.ID                `json:"created_by"`
	CreatedAt    timestamp.Millis      `json:"created_at"`
	UpdatedBy    *id.ID                `json:"updated_by"`
	UpdatedAt    timestamp.Millis      `json:"updated_at"`
	TrashedAt    *timestamp.Millis     `json:"trashed_at"`
	Media        *Media                `json:"media"`
	ThumbnailURL *string               `json:"thumbnail_url,omitempty"`
	PosterURL    *string               `json:"poster_url,omitempty"`
	Preview      *previews.FilePreview `json:"preview"`

	ThumbKey  *string `json:"-"`
	PosterKey *string `json:"-"`
}

// MediaStatus: pending (a browser is making the thumbnail), ready, failed.
type MediaStatus string

const (
	MediaPending MediaStatus = "pending"
	MediaReady   MediaStatus = "ready"
	MediaFailed  MediaStatus = "failed"
)

type Media struct {
	Width      *int64      `json:"width"`
	Height     *int64      `json:"height"`
	DurationMS *int64      `json:"duration_ms"`
	Status     MediaStatus `json:"status"`
}

// MediaFacts is what a browser measured of an image or video.
type MediaFacts struct {
	Width, Height, DurationMS *int64
}

// MediaTarget is where a browser puts the thumbnail and poster of a file.
type MediaTarget struct {
	BlobID              id.ID
	ThumbKey, PosterKey *string
}

// Crumb is one folder on the way from the top level to a node.
type Crumb struct {
	ID   id.ID  `json:"id"`
	Name string `json:"name"`
}

type NodeDetail struct {
	Node Node    `json:"node"`
	Path []Crumb `json:"path"`
}

// Entry is a node found below a folder or by a search, with the path of its folder ("" at the top level, else a/b).
type Entry struct {
	Node       Node   `json:"node"`
	FolderPath string `json:"folder_path"`
}

type NodePage struct {
	Items      []Node `json:"items"`
	NextOffset *int64 `json:"next_offset"`
}

type EntryPage struct {
	Items      []Entry `json:"items"`
	NextOffset *int64  `json:"next_offset"`
}

// Sort of a folder listing: name, updated_at, size.
type Sort string

const (
	SortName      Sort = "name"
	SortUpdatedAt Sort = "updated_at"
	SortSize      Sort = "size"
)

// OnConflict is what happens when the name is already used in the folder: fail (drive_name_taken), rename (the
// next free name) or replace (files only: the existing file goes to the trash).
type OnConflict string

const (
	ConflictFail    OnConflict = "fail"
	ConflictRename  OnConflict = "rename"
	ConflictReplace OnConflict = "replace"
)

func parseConflict(value string) OnConflict {
	switch OnConflict(value) {
	case ConflictRename, ConflictReplace:
		return OnConflict(value)
	}
	return ConflictFail
}

// Paging is a page of a list: Offset items skipped, at most Limit returned.
type Paging struct{ Offset, Limit int64 }

func NewPaging(offset, limit *int64) Paging {
	p := Paging{Offset: 0, Limit: 100}
	if offset != nil && *offset > 0 {
		p.Offset = *offset
	}
	if limit != nil {
		p.Limit = min(max(*limit, 1), MaxPageSize)
	}
	return p
}

type Search struct {
	Query         string
	Kind          Kind
	MimePrefix    string
	UpdatedAfter  *timestamp.Millis
	UpdatedBefore *timestamp.Millis
}

// Upload is a file that a member is uploading (schema DriveUpload).
type Upload struct {
	ID         id.ID            `json:"id"`
	R2Key      string           `json:"-"`
	UploadID   *string          `json:"-"`
	ParentID   *id.ID           `json:"parent_id"`
	Name       string           `json:"name"`
	Size       int64            `json:"size"`
	Mime       string           `json:"mime"`
	OnConflict OnConflict       `json:"on_conflict"`
	PartSize   *int64           `json:"part_size"`
	CreatedAt  timestamp.Millis `json:"created_at"`
	CreatedBy  *id.ID           `json:"-"`
}

// PartCount is the number of parts of a multipart upload (1 for a single PUT).
func (u Upload) PartCount() int64 {
	if u.PartSize != nil && u.Size > 0 {
		return (u.Size + *u.PartSize - 1) / *u.PartSize
	}
	return 1
}

func (u Upload) Multipart() bool { return u.PartSize != nil }

// NewUpload is what a new upload is for.
type NewUpload struct {
	BlobID     id.ID
	R2Key      string
	ParentID   *id.ID
	Name       string
	Size       int64
	Mime       string
	OnConflict OnConflict
	PartSize   *int64
}

// Object is a file to download: where its bytes are and the name to save them under.
type Object struct {
	NodeID id.ID
	R2Key  string
	Name   string
	Mime   string
}

// BlobDeletion is an object to delete from the bucket (and the upload to abort) before its blob row goes.
type BlobDeletion struct {
	BlobID      id.ID
	WorkspaceID id.ID
	R2Key       string
	UploadID    *string
	ExtraKeys   []string
}

var (
	// ErrNotFound: not a member, or no such live node (also used for nodes of other workspaces).
	ErrNotFound         = errors.New("drive item not found")
	ErrForbidden        = errors.New("the role may not do this")
	ErrInvalidName      = errors.New("invalid name")
	ErrNameTaken        = errors.New("the name is already used in this folder")
	ErrNotAFolder       = errors.New("the target is not a folder")
	ErrMoveCycle        = errors.New("a folder cannot move into itself or its own subfolder")
	ErrNotTrashed       = errors.New("only an item in the trash can be deleted forever")
	ErrUploadIncomplete = errors.New("the upload is not complete")
	ErrTooLarge         = errors.New("the file is too large")
	ErrInvalidPart      = errors.New("invalid part number")
	ErrTooManyItems     = errors.New("too many items in one request")
	ErrNotMedia         = errors.New("only images and videos have a thumbnail")
	ErrNoStorage        = errors.New("the workspace has no S3 storage for Drive")
)

// StorageError is a failed S3 request (502 drive_storage_failed).
type StorageError struct{ Err error }

func (e *StorageError) Error() string { return e.Err.Error() }
func (e *StorageError) Unwrap() error { return e.Err }

func storageError(err error) error {
	if err == nil {
		return nil
	}
	return &StorageError{Err: err}
}

// ValidName is the name without surrounding spaces, when it can be a file name: 1 to 255 characters, no /, \ or
// control characters, not . or ...
func ValidName(name string) (string, error) {
	name = strings.TrimFunc(name, unicode.IsSpace)
	length := utf8.RuneCountInString(name)
	if length == 0 || length > MaxNameChars || name == "." || name == ".." ||
		strings.ContainsFunc(name, func(c rune) bool { return c == '/' || c == '\\' || unicode.IsControl(c) }) {
		return "", ErrInvalidName
	}
	return name, nil
}

// likeEscape escapes %, _ and \ for LIKE … ESCAPE '\'.
func likeEscape(text string) string {
	return strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(text)
}

// lower is the Unicode lower case of every character.
func lower(text string) string { return strings.ToLower(text) }
