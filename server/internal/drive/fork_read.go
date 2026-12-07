package drive

// fork_read.go (S5b): drive_read of MCP clients and the team agent (mcp_drive.rs read), and how a Drive file is
// read (drive_kind). Text, rows of a workbook or CSV, PDF and Word text through the file parser; an image as image
// content (made smaller when it is large).

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/coollabsio/orbit/server/internal/fileparse"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

const (
	// readChars is the characters of one drive_read answer by default; maxReadChars at most.
	readChars    = 20_000
	maxReadChars = 50_000
	// maxImageBytes is the largest image drive_read returns as image content (as get_message_file); a larger
	// JPEG, PNG or WebP is made smaller first.
	maxImageBytes = 3 * 1024 * 1024
)

// shownImageTypes are the images that MCP clients show to their model.
var shownImageTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// KindOf is how a Drive file is read. Drive keeps the real MIME type, while fileparse.Classify expects attachments
// (everything but PDF and images stored as application/octet-stream): the extension decides, and a text/* or JSON
// file without a known extension is text.
func KindOf(name, mime string) fileparse.Kind {
	if mime == "application/pdf" {
		return fileparse.PDF
	}
	if len(mime) >= 6 && mime[:6] == "image/" {
		return fileparse.Image
	}
	kind := fileparse.Classify(name, "application/octet-stream")
	if kind == fileparse.Other && (len(mime) >= 5 && mime[:5] == "text/" || mime == "application/json") {
		return fileparse.Text
	}
	return kind
}

// imageType is the image type from the first bytes: PNG, JPEG, GIF, WebP, AVIF or HEIC.
func imageType(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	switch mime := files.DetectMediaTypeNamed(data, ""); mime {
	case "image/avif", "image/heic":
		return mime
	}
	return ""
}

// isSVG: after an optional BOM, XML declaration, comments and DOCTYPE, the first element is <svg.
func isSVG(data []byte) bool {
	head := data[:min(len(data), 8192)]
	rest := bytes.TrimPrefix(head, []byte("\xef\xbb\xbf"))
	skipPast := func(rest []byte, end string) int {
		at := bytes.Index(rest, []byte(end))
		if at < 0 {
			return -1
		}
		return at + len(end)
	}
	for {
		rest = bytes.TrimLeft(rest, " \t\n\r\f")
		lower := bytes.ToLower(rest[:min(len(rest), 9)])
		var skipped int
		switch {
		case bytes.HasPrefix(lower, []byte("<?")):
			skipped = skipPast(rest, "?>")
		case bytes.HasPrefix(lower, []byte("<!--")):
			skipped = skipPast(rest, "-->")
		case bytes.HasPrefix(lower, []byte("<!doctype")):
			// A DOCTYPE with an internal subset ([ <!ENTITY …> ]) ends at ]>.
			bracket, closing := bytes.IndexByte(rest, '['), bytes.IndexByte(rest, '>')
			switch {
			case bracket >= 0 && closing >= 0 && bracket < closing:
				skipped = skipPast(rest, "]>")
			case closing >= 0:
				skipped = closing + 1
			default:
				skipped = -1
			}
		default:
			if !bytes.HasPrefix(lower, []byte("<svg")) {
				return false
			}
			if len(lower) <= 4 {
				return true
			}
			next := lower[4]
			return next == ' ' || next == '\t' || next == '\n' || next == '\r' || next == '\f' || next == '>' ||
				next == '/'
		}
		if skipped < 0 {
			return false
		}
		rest = rest[skipped:]
	}
}

func (s *Service) readTool(ctx context.Context, workspaceID, userID, nodeID id.ID, offset, limit *uint64,
	sheet *string) (ToolOutcome, error) {
	node, data, err := s.FileBytes(ctx, workspaceID, userID, nodeID)
	if err != nil {
		return toolFailure(err)
	}
	// The bytes decide, never the name: an SVG is read as text, and a file that is an image is shown.
	svg := isSVG(data)
	var kind fileparse.Kind
	switch {
	case svg:
		kind = fileparse.Text
	case imageType(data) != "":
		kind = fileparse.Image
	default:
		mime := ""
		if node.Mime != nil {
			mime = *node.Mime
		}
		kind = KindOf(node.Name, mime)
	}
	if kind == fileparse.Image {
		return s.imageTool(ctx, node, data), nil
	}
	if kind == fileparse.Other {
		return ToolOutcome{Failed: "This file has no text to read (an image or another binary file)"}, nil
	}
	rows := kind == fileparse.Sheet || kind == fileparse.LegacySheet || kind == fileparse.Delimited
	count, most := uint64(readChars), uint64(maxReadChars)
	if rows {
		count, most = 200, fileparse.MaxRowsPerRead
	}
	if limit != nil {
		count = *limit
	}
	count = min(max(count, 1), most)
	start := uint64(0)
	if offset != nil {
		start = *offset
	}
	size := uint64(MaxReadBytes)
	if node.Size != nil {
		size = uint64(max(*node.Size, 0))
	}
	parsed, err := fileparse.Shared().Read(ctx, kind, node.Name, size, fileparse.TextQuery(start, count, sheet),
		func(context.Context) ([]byte, error) { return data, nil })
	switch {
	case err == nil && parsed != nil:
		value := map[string]any{"file": itemOf(node, nil), "sheets": nonNil(parsed.Sheets), "sheet": parsed.Sheet,
			"rows": parsed.Rows, "text": parsed.Text, "next_offset": parsed.NextOffset, "no_text": parsed.NoText}
		if svg {
			value["format"] = "svg"
			value["note"] = "SVG source (XML text), not rendered: read its shapes and text from the source"
		}
		return ToolOutcome{Label: "drive:file", Value: value}, nil
	case err == nil:
		return ToolOutcome{Failed: "This file has no text to read"}, nil
	case errors.Is(err, fileparse.ErrBusy):
		return ToolOutcome{Failed: "The server is reading other files; try again in a moment"}, nil
	}
	return ToolOutcome{Failed: "This file cannot be read (damaged, protected, too large or too complex)"}, nil
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// imageTool is drive_read of an image: shown as it is up to maxImageBytes, made smaller when it is a larger JPEG,
// PNG or WebP, and otherwise its facts and why it is not shown.
func (s *Service) imageTool(ctx context.Context, node Node, data []byte) ToolOutcome {
	size := len(data)
	mime := imageType(data)
	var mimeValue any
	if mime != "" {
		mimeValue = mime
	}
	facts := func(image map[string]any) map[string]any {
		return map[string]any{"file": itemOf(node, nil), "image": image}
	}
	notShown := func(reason string) ToolOutcome {
		return ToolOutcome{Label: "drive:file", Value: facts(map[string]any{"mime_type": mimeValue,
			"size_bytes": size, "shown": false, "reason": reason})}
	}
	shown := false
	for _, kind := range shownImageTypes {
		shown = shown || kind == mime
	}
	if !shown {
		return notShown("Only PNG, JPEG, GIF and WebP images can be shown here (this one is AVIF, HEIC or " +
			"another type). Ask a member to save a PNG or JPEG copy in Drive.")
	}
	if size <= maxImageBytes {
		return ToolOutcome{Label: "drive:file", Value: facts(map[string]any{"mime_type": mime, "size_bytes": size,
			"shown": true}), Image: data, ImageMime: mime}
	}
	tooLarge := notShown(fmt.Sprintf("The image is %.1f MiB, over the %d MiB that can be shown here, and could not "+
		"be made smaller. Ask a member to save a smaller copy (for example a JPEG under 3 MiB) in Drive.",
		float64(size)/(1024*1024), maxImageBytes/(1024*1024)))
	// Decoding is CPU-heavy: it takes a place in the parse queue, as a document read does.
	release, err := fileparse.Shared().Permit(ctx)
	if err != nil {
		return ToolOutcome{Failed: "The server is reading other files; try again in a moment"}
	}
	defer release()
	smaller, ok := files.ShrinkImage(data)
	if !ok || len(smaller) > maxImageBytes {
		return tooLarge
	}
	return ToolOutcome{Label: "drive:file", Value: facts(map[string]any{"mime_type": "image/webp",
		"size_bytes": len(smaller), "original_mime_type": mime, "original_size_bytes": size, "resized": true,
		"shown": true}), Image: smaller, ImageMime: "image/webp"}
}

// fileContent is DriveFileContent: a Drive file and one part of its content (the fields of a chat file's content).
type fileContent struct {
	File Node           `json:"file"`
	Kind fileparse.Kind `json:"kind"`
	fileparse.Content
}

// content is one part of a Drive file, as rows or text, for the viewer's sheet grid. Read-only, with the checks of
// the file's download URL: a member of the workspace (not a guest), and a live file. Images and other files have
// no content here; files over 16 MiB are not read (file_over_limit).
func (h *routes) content(c *httpx.Ctx) error {
	query, err := fileparse.ParseQuery(c.R.URL.RawQuery)
	if err != nil {
		return err
	}
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	detail, err := h.drive.Repository().Node(c.Context(), caller.WorkspaceID, caller.UserID, nodeID)
	if err != nil {
		return Problem(err)
	}
	file := detail.Node
	mime := ""
	if file.Mime != nil {
		mime = *file.Mime
	}
	kind := KindOf(file.Name, mime)
	var parsed *fileparse.Parsed
	if kind != fileparse.Image && kind != fileparse.Other {
		// The same checks as the download URL (a live file of the caller's workspace), then the bytes.
		_, data, err := h.drive.FileBytes(c.Context(), caller.WorkspaceID, caller.UserID, nodeID)
		if errors.Is(err, ErrTooLarge) {
			return fileparse.Problem(fileparse.ErrLimit)
		}
		if err != nil {
			return Problem(err)
		}
		parsed, err = fileparse.Shared().Read(c.Context(), kind, file.Name, uint64(len(data)), query,
			func(context.Context) ([]byte, error) { return data, nil })
		if err != nil {
			return fileparse.Problem(err)
		}
	}
	return c.OK(fileContent{File: file, Kind: kind, Content: fileparse.ContentOf(parsed)})
}
