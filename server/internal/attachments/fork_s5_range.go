package attachments

// Fork (S5b drive): downloads with one HTTP Range (attachment_routes.rs ranged_download_response), for chat
// files, page files and preview outputs: video players seek with it, and Safari plays no video without it.

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/files"
)

// WriteRangedDownload is WriteDownload for a blob of size bytes, with one `Range: bytes=…` answered by 206. A
// deleted file is 410 without ranges.
func WriteRangedDownload(c *httpx.Ctx, download *files.BlobDownload, size uint64) error {
	start, end, ranged := ByteRange(c.R.Header.Get("Range"), size)
	if download.Deleted || !ranged {
		if !download.Deleted {
			c.W.Header().Set("Accept-Ranges", "bytes")
			c.W.Header().Set("Content-Length", strconv.FormatUint(size, 10))
		}
		return WriteDownload(c, download)
	}
	defer download.Reader.Close()
	metadata := download.Metadata
	if !validHeaderValue(metadata.ContentType) || !validHeaderValue(metadata.ContentDisposition) {
		return httpx.Internal(errors.New("invalid stored file headers"))
	}
	if _, err := io.CopyN(io.Discard, download.Reader, int64(start)); err != nil {
		return httpx.Internal(err)
	}
	length := end - start + 1
	header := c.W.Header()
	header.Set("Content-Type", metadata.ContentType)
	header.Set("Content-Disposition", metadata.ContentDisposition)
	header.Set("Accept-Ranges", "bytes")
	header.Set("Content-Length", strconv.FormatUint(length, 10))
	header.Set("Content-Range", "bytes "+strconv.FormatUint(start, 10)+"-"+strconv.FormatUint(end, 10)+"/"+
		strconv.FormatUint(size, 10))
	header.Set("X-Content-Type-Options", metadata.XContentTypeOptions)
	c.W.WriteHeader(http.StatusPartialContent)
	_, _ = io.CopyN(c.W, download.Reader, int64(length))
	return nil
}

// ByteRange is byte_range: the first and last byte of one `bytes=a-b`, `bytes=a-` or `bytes=-n` range within
// size; false for other ranges (several ranges, out of the file), which get the whole file.
func ByteRange(value string, size uint64) (uint64, uint64, bool) {
	spec, ok := strings.CutPrefix(strings.TrimSpace(value), "bytes=")
	if !ok || strings.Contains(spec, ",") || size == 0 {
		return 0, 0, false
	}
	first, last, ok := strings.Cut(spec, "-")
	if !ok {
		return 0, 0, false
	}
	var start, end uint64
	if strings.TrimSpace(first) == "" {
		suffix, err := strconv.ParseUint(strings.TrimSpace(last), 10, 64)
		if err != nil || suffix == 0 {
			return 0, 0, false
		}
		start, end = size-min(suffix, size), size-1
	} else {
		var err error
		if start, err = strconv.ParseUint(strings.TrimSpace(first), 10, 64); err != nil {
			return 0, 0, false
		}
		if strings.TrimSpace(last) == "" {
			end = size - 1
		} else {
			parsed, err := strconv.ParseUint(strings.TrimSpace(last), 10, 64)
			if err != nil {
				return 0, 0, false
			}
			end = min(parsed, size-1)
		}
	}
	return start, end, start <= end && start < size
}
