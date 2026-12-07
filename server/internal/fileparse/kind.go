// Package fileparse reads and edits the content of stored files for the preview panel and the agent (the fork's
// apps/server/src/file_parse.rs). kind.go: how a file is read, from its name and type.
package fileparse

import (
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/files"
)

// Kind is how a file is read: sheet (xlsx, xlsm), legacy_sheet (xls), delimited (csv, tsv), text, pdf, docx,
// image, other.
type Kind string

const (
	Sheet       Kind = "sheet"
	LegacySheet Kind = "legacy_sheet"
	Delimited   Kind = "delimited"
	Text        Kind = "text"
	PDF         Kind = "pdf"
	Docx        Kind = "docx"
	Image       Kind = "image"
	Other       Kind = "other"
)

const (
	// MaxEditBytes is the largest text or delimited file that is edited here; MaxEditWorkbookBytes the largest
	// workbook.
	MaxEditBytes         = 2 * 1024 * 1024
	MaxEditWorkbookBytes = 25 * 1024 * 1024
)

// Editable: text, delimited files and workbooks can be saved.
func (k Kind) Editable() bool { return k == Delimited || k == Text || k == Sheet }

// MaxEditBytes is the largest file of this kind that is edited.
func (k Kind) MaxEditBytes() uint64 {
	if k == Sheet {
		return MaxEditWorkbookBytes
	}
	return MaxEditBytes
}

var textExtensions = []string{"txt", "text", "md", "markdown", "log", "json", "jsonl", "yaml", "yml", "xml", "toml",
	"ini", "cfg", "conf", "sql", "py", "js", "ts", "tsx", "jsx", "css", "sh", "rs", "go", "java", "c", "h", "cpp"}

// Classify is how a stored file is read, from its name and (sniffed) type.
func Classify(fileName, mimeType string) Kind {
	// The fork serves only these images inline (UploadService::download_metadata); upstream Go also serves video,
	// audio and plain text inline, which must not make a text file an image here.
	if slices.Contains(files.InlineImageTypes[:], mimeType) {
		return Image
	}
	// HTML and SVG never open as a page of Orbit's origin, and are not text to edit here.
	if mimeType == "application/pdf" {
		return PDF
	}
	for _, prefix := range []string{"image/", "video/", "audio/", "text/html"} {
		if strings.HasPrefix(mimeType, prefix) {
			return Other
		}
	}
	extension := ""
	if dot := strings.LastIndexByte(fileName, '.'); dot >= 0 {
		extension = strings.ToLower(fileName[dot+1:])
	}
	switch extension {
	case "xlsx", "xlsm":
		return Sheet
	case "xls":
		return LegacySheet
	case "csv", "tsv":
		return Delimited
	case "docx":
		return Docx
	}
	for _, text := range textExtensions {
		if extension == text {
			return Text
		}
	}
	return Other
}
