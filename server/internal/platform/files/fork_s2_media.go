package files

// Fork: the fork's detect_media_type(bytes, name) (crates/platform/src/files/upload.rs): the basic sniff, then
// video, audio, office and CSV types by their magic bytes and the file name's extension. Uploads (stage, shrink,
// prepared bytes), the local store's content check and the support desk's email attachments all use it.

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// DetectMediaTypeNamed is the media type of a file from its bytes and its name.
func DetectMediaTypeNamed(data []byte, name string) string {
	if known := detectMediaType(data); known != "application/octet-stream" {
		return known
	}
	extension := ""
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		extension = strings.ToLower(name[dot+1:])
	}
	at := func(offset int, magic string) bool {
		return len(data) >= offset+len(magic) && string(data[offset:offset+len(magic)]) == magic
	}
	if at(4, "ftyp") {
		brand := ""
		if len(data) >= 12 {
			brand = string(data[8:12])
		}
		switch {
		case brand == "qt  ":
			return "video/quicktime"
		case brand == "M4A " || brand == "M4B ":
			return "audio/mp4"
		case brand == "heic" || brand == "heix" || brand == "hevc" || brand == "heim" || brand == "heis" ||
			brand == "mif1" || brand == "msf1":
			return "image/heic"
		case strings.HasPrefix(brand, "3g"):
			return "video/3gpp"
		}
		return "video/mp4"
	}
	if extension == "mov" || extension == "qt" {
		for _, atom := range []string{"moov", "mdat", "wide", "free", "skip", "pnot"} {
			if at(4, atom) {
				return "video/quicktime"
			}
		}
	}
	if at(0, "\x1a\x45\xdf\xa3") {
		if bytes.Contains(data[:min(len(data), 64)], []byte("webm")) {
			return "video/webm"
		}
		return "video/x-matroska"
	}
	if at(0, "RIFF") && at(8, "AVI ") {
		return "video/x-msvideo"
	}
	if at(0, "RIFF") && at(8, "WAVE") {
		return "audio/wav"
	}
	if at(0, "OggS") {
		if extension == "ogv" {
			return "video/ogg"
		}
		return "audio/ogg"
	}
	if at(0, "fLaC") {
		return "audio/flac"
	}
	if at(0, "ID3") || extension == "mp3" && len(data) > 1 && data[0] == 0xff && data[1]&0xe0 == 0xe0 {
		return "audio/mpeg"
	}
	if at(0, "PK\x03\x04") {
		return zipMediaType(data, extension)
	}
	if at(0, "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1") {
		switch extension {
		case "xls":
			return "application/vnd.ms-excel"
		case "doc":
			return "application/msword"
		case "ppt":
			return "application/vnd.ms-powerpoint"
		}
		return "application/octet-stream"
	}
	if (extension == "csv" || extension == "tsv") && isText(data) {
		if extension == "csv" {
			return "text/csv"
		}
		return "text/tab-separated-values"
	}
	return "application/octet-stream"
}

func zipMediaType(data []byte, extension string) string {
	if len(data) >= 38 && string(data[30:38]) == "mimetype" {
		rest := data[38:min(len(data), 38+80)]
		for _, kind := range []string{"application/vnd.oasis.opendocument.text",
			"application/vnd.oasis.opendocument.spreadsheet", "application/vnd.oasis.opendocument.presentation"} {
			if bytes.HasPrefix(rest, []byte(kind)) {
				return kind
			}
		}
	}
	contains := func(needle string) bool { return bytes.Contains(data, []byte(needle)) }
	if contains("[Content_Types].xml") || contains("_rels/.rels") {
		switch {
		case extension == "xlsx" || extension == "xlsm":
			return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		case extension == "docx":
			return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
		case extension == "pptx":
			return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
		case contains("xl/"):
			return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		case contains("word/"):
			return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
		case contains("ppt/"):
			return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
		}
		return "application/zip"
	}
	return "application/zip"
}

// isText: UTF-8 without NUL bytes; a character cut at the end of the sniffed bytes is fine.
func isText(data []byte) bool {
	if bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	if utf8.Valid(data) {
		return true
	}
	if len(data) < sniffBytes-4 {
		return false
	}
	// Only an incomplete sequence at the very end is allowed.
	for cut := 1; cut <= 3 && cut <= len(data); cut++ {
		if utf8.Valid(data[:len(data)-cut]) {
			return true
		}
	}
	return false
}
