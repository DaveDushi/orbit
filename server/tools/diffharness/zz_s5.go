package main

// zz_s5.go is written by S5 (Drive): a presigned S3 URL (Drive downloads, uploads, thumbnails) holds the time it
// was signed and its signature, so it differs between the two sides. Both are masked; the rest of the URL (bucket,
// key with its ids, expiry, response-content-disposition) still compares.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"time"
)

var (
	amzDatePattern      = regexp.MustCompile(`X-Amz-Date=\d{8}T\d{6}Z`)
	amzCredentialDate   = regexp.MustCompile(`(X-Amz-Credential=[^&]*?%2F)\d{8}(%2F)`)
	amzSignaturePattern = regexp.MustCompile(`X-Amz-Signature=[0-9a-f]{64}`)
	ffmpegPointer       = regexp.MustCompile(`@ 0x[0-9a-f]+\]`)
	pdfCreationDate     = regexp.MustCompile(`(/(?:CreationDate|ModDate)\()[^)]*\)`)
	pdfFileID           = regexp.MustCompile(`/ID\s*\[\s*<[0-9A-Fa-f]*>\s*<[0-9A-Fa-f]*>\s*\]`)
	pdfDocChecksum      = regexp.MustCompile(`/DocChecksum /[0-9A-Fa-f]+`)
)

// s5Text masks the parts of a text that differ between two equal servers: a presigned S3 URL's date and signature,
// and the memory addresses ffmpeg prints in its errors ("[mov,mp4,… @ 0x55c1ed5a2400]", a failed preview's detail).
func s5Text(value string) string {
	return ffmpegPointer.ReplaceAllString(presignedQuery(value), "@ <pointer>]")
}

// pdfVolatile masks what LibreOffice writes new on every run of the same file (a preview PDF): the creation date and
// the random file id and the checksum over both. The rest of the PDF still compares byte for byte.
func pdfVolatile(data []byte) []byte {
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return data
	}
	data = pdfCreationDate.ReplaceAll(data, []byte("${1}<date>)"))
	data = pdfDocChecksum.ReplaceAll(data, []byte("/DocChecksum /<checksum>"))
	return pdfFileID.ReplaceAll(data, []byte("/ID [ <id> <id> ]"))
}

func presignedQuery(value string) string {
	value = amzDatePattern.ReplaceAllString(value, "X-Amz-Date=<amz-date>")
	value = amzCredentialDate.ReplaceAllString(value, "${1}<date>${2}")
	return amzSignaturePattern.ReplaceAllString(value, "X-Amz-Signature=<signature>")
}

// Until makes an `http` step wait for background work (a file preview job): the step is sent again while the value
// at Pointer in its JSON answer is Not, up to TimeoutMS (default 120 s). Only the last answer is compared, so two
// servers whose job runners start at other times still compare the finished state.
type Until struct {
	Pointer   string `json:"pointer"`
	Not       string `json:"not"`
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

func (s *Side) doHTTPUntil(step Step) *Observation {
	timeout := 120 * time.Second
	if step.Until != nil && step.Until.TimeoutMS > 0 {
		timeout = time.Duration(step.Until.TimeoutMS) * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	for {
		observation := s.doHTTP(step)
		if step.Until == nil || observation.Err != "" || observation.Payload.JSON == nil || time.Now().After(deadline) {
			return observation
		}
		var value any
		if json.Unmarshal(observation.Payload.JSON, &value) != nil {
			return observation
		}
		if found, ok := jsonPointer(value, step.Until.Pointer); !ok || fmt.Sprint(found) != step.Until.Not {
			return observation
		}
		time.Sleep(200 * time.Millisecond)
	}
}
