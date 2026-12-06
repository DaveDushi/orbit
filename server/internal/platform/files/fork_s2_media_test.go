package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// Rust download_metadata_allows_only_safe_images_inline_and_always_uses_nosniff: the stored type is served as is,
// only InlineImageTypes are inline.
func TestForkDownloadMetadataServesStoredTypeAndOnlyImagesInline(t *testing.T) {
	for _, mediaType := range InlineImageTypes {
		metadata := DownloadMetadataFor(mediaType, "photo")
		if metadata.Disposition != DispositionInline || metadata.ContentType != mediaType ||
			metadata.XContentTypeOptions != "nosniff" {
			t.Fatalf("%s: %+v", mediaType, metadata)
		}
	}
	for _, tc := range []struct{ mediaType, name string }{
		{"image/svg+xml", "report\".svg"}, {"text/html", "page.html"}, {"application/pdf", "a.pdf"},
		{"video/mp4", "clip.mp4"}, {"audio/mpeg", "song.mp3"}, {"text/csv", "list.csv"},
		{"application/octet-stream", "note.txt"}, {"application/octet-stream", "clip.mp4"},
	} {
		metadata := DownloadMetadataFor(tc.mediaType, tc.name)
		if metadata.Disposition != DispositionAttachment || metadata.ContentType != tc.mediaType ||
			metadata.XContentTypeOptions != "nosniff" || !strings.HasPrefix(metadata.ContentDisposition, "attachment; ") {
			t.Fatalf("%s %s: %+v", tc.mediaType, tc.name, metadata)
		}
	}
	if got := DownloadMetadataFor("image/svg+xml", "report\".svg").ContentDisposition; got != `attachment; filename="report_.svg"` {
		t.Fatalf("filename: %s", got)
	}
}

// Rust upload.rs tests: bytes decide, the name only tells apart look-alike containers and CSV text.
func TestForkDetectMediaTypeNamed(t *testing.T) {
	ftyp := func(brand string) []byte {
		return append(append([]byte{0, 0, 0, 0x20}, "ftyp"+brand...), make([]byte, 20)...)
	}
	zip := func(rest string) []byte { return append(append([]byte("PK\x03\x04"), make([]byte, 26)...), rest...) }
	ooxml := zip("[Content_Types].xml....xl/workbook.xml")
	ole := []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1\x00\x00")
	oldMov := []byte("\x00\x00\x00\x08wide\x00\x00\x00\x00mdat")
	for _, tc := range []struct {
		data []byte
		name string
		want string
	}{
		{ftyp("qt  "), "IMG_0001.MOV", "video/quicktime"},
		{ftyp("qt  "), "clip.bin", "video/quicktime"},
		{ftyp("isom"), "a.mp4", "video/mp4"},
		{ftyp("mp42"), "", "video/mp4"},
		{ftyp("3gp5"), "a.3gp", "video/3gpp"},
		{ftyp("M4A "), "a.m4a", "audio/mp4"},
		{ftyp("heic"), "a.heic", "image/heic"},
		{ftyp("avif"), "a.avif", "image/avif"},
		{oldMov, "old.MOV", "video/quicktime"},
		{oldMov, "old.txt", "application/octet-stream"},
		{[]byte("\x1a\x45\xdf\xa3\x9f\x42\x82\x84webm"), "a", "video/webm"},
		{[]byte("\x1a\x45\xdf\xa3\x9f\x42\x82\x88matroska"), "a", "video/x-matroska"},
		{[]byte("RIFF\x00\x00\x00\x00AVI LIST"), "a", "video/x-msvideo"},
		{[]byte("RIFF\x00\x00\x00\x00WAVEfmt "), "a", "audio/wav"},
		{[]byte("ID3\x04\x00\x00"), "song", "audio/mpeg"},
		{[]byte("just some text"), "fake.mov", "application/octet-stream"},
		{ooxml, "Budget.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
		{ooxml, "renamed.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{ooxml, "no-extension", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
		{zip("mimetypeapplication/vnd.oasis.opendocument.spreadsheetPK"), "x.zip", "application/vnd.oasis.opendocument.spreadsheet"},
		{zip("photos/1.jpg"), "photos.xlsx", "application/zip"},
		{ole, "old.XLS", "application/vnd.ms-excel"},
		{ole, "old.doc", "application/msword"},
		{ole, "old.ppt", "application/vnd.ms-powerpoint"},
		{ole, "old.msg", "application/octet-stream"},
		{[]byte("name;amount\nAnna;3\n"), "list.csv", "text/csv"},
		{[]byte("a\tb\n"), "list.tsv", "text/tab-separated-values"},
		{[]byte("a\x00b"), "list.csv", "application/octet-stream"},
		{[]byte("name;amount\n"), "list.txt", "application/octet-stream"},
		{[]byte("<!doctype html><p>"), "x.csv", "text/html"},
	} {
		if got := DetectMediaTypeNamed(tc.data, tc.name); got != tc.want {
			t.Errorf("%q %q: got %s, want %s", tc.data[:min(len(tc.data), 12)], tc.name, got, tc.want)
		}
	}
}

// The local store checks the staged bytes again with the same name-based detection (Rust local.rs): a staged CSV
// or video installs, a changed file does not.
func TestForkLocalInstallUsesNamedDetection(t *testing.T) {
	store := NewLocalBlobStore(t.TempDir())
	install := func(name, mediaType string, data []byte) error {
		path, err := store.CreateTemporary()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		_, err = store.Install(context.Background(), &StagedUpload{ID: id.New(), WorkspaceID: id.New(), OwnerID: id.New(),
			SHA256: hex.EncodeToString(sum[:]), SizeBytes: uint64(len(data)), DisplayName: name,
			DetectedMediaType: mediaType, temporaryPath: path})
		return err
	}
	if err := install("list.csv", "text/csv", []byte("a,b\n1,2\n")); err != nil {
		t.Fatalf("csv: %v", err)
	}
	if err := install("clip.mov", "video/quicktime", []byte("\x00\x00\x00\x20ftypqt  \x00\x00\x00\x00")); err != nil {
		t.Fatalf("video: %v", err)
	}
	if err := install("list.csv", "application/octet-stream", []byte("a,b\n")); err != ErrStagedContentChanged {
		t.Fatalf("changed: %v", err)
	}
}
