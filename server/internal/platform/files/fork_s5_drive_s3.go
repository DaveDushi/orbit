package files

// Fork (S5 drive): the S3 calls of Orbit Drive (crates/platform/src/files/s3.rs): presigned URLs, multipart uploads
// and HEAD sizes. A new file in S2's package (no edit of s3.go); the bytes of Drive files go between the browser and
// the bucket, never through Orbit.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// MaxPresignExpiry: a presigned URL must expire within 7 days.
const MaxPresignExpiry = 7 * 24 * time.Hour

// S3MaxParts is the most parts of one multipart upload.
const S3MaxParts = 10_000

// S3Part is one uploaded part of a multipart upload. ETag is kept as S3 sent it (with its quotes).
type S3Part struct {
	PartNumber uint32
	ETag       string
	Size       uint64
}

// Size is the object's size; false when it does not exist.
func (b *S3Bucket) Size(ctx context.Context, key string) (uint64, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, smallRequestTimeout)
	defer cancel()
	response, err := b.send(b.request(ctx, http.MethodHead, key, nil, nil, nil))
	if err != nil {
		return 0, false, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return 0, false, nil
	}
	if err := expectSuccess(response); err != nil {
		return 0, false, err
	}
	size, err := strconv.ParseUint(response.Header.Get("Content-Length"), 10, 64)
	if err != nil {
		return 0, false, responseError("HEAD without Content-Length")
	}
	return size, true, nil
}

// CreateMultipartUpload starts a multipart upload of key and returns its upload id. contentType is stored with
// the object.
func (b *S3Bucket) CreateMultipartUpload(ctx context.Context, key, contentType string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, smallRequestTimeout)
	defer cancel()
	request := b.request(ctx, http.MethodPost, key, [][2]string{{"uploads", ""}},
		[][2]string{{"content-type", contentType}}, nil)
	request.ContentLength = 0
	request.Body = http.NoBody
	response, err := b.send(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if err := expectSuccess(response); err != nil {
		return "", err
	}
	body, err := readText(response, smallBodyBytes)
	if err != nil {
		return "", err
	}
	uploadID, found := xmlValue(body, "UploadId")
	if !found || uploadID == "" {
		return "", responseError("multipart upload without an UploadId")
	}
	return uploadID, nil
}

// UploadPart uploads one part from memory and returns its ETag (server-side uploads, such as an import).
func (b *S3Bucket) UploadPart(ctx context.Context, key, uploadID string, partNumber uint32, body []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, transferTimeout(uint64(len(body))))
	defer cancel()
	request := b.request(ctx, http.MethodPut, key, partQuery(uploadID, partNumber), nil, bytes.NewReader(body))
	request.ContentLength = int64(len(body))
	if len(body) == 0 {
		request.Body = http.NoBody
	}
	response, err := b.send(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if err := expectSuccess(response); err != nil {
		return "", err
	}
	etag := response.Header.Get("ETag")
	if etag == "" {
		return "", responseError("uploaded part without an ETag")
	}
	return etag, nil
}

// ListParts is the parts uploaded so far, by part number; false when the upload does not exist (completed, aborted
// or expired).
func (b *S3Bucket) ListParts(ctx context.Context, key, uploadID string) ([]S3Part, bool, error) {
	var parts []S3Part
	marker := ""
	for {
		query := [][2]string{{"uploadId", uploadID}, {"max-parts", pageSize}}
		if marker != "" {
			query = append(query, [2]string{"part-number-marker", marker})
		}
		body, found, err := b.listPartsPage(ctx, key, query)
		if err != nil || !found {
			return nil, found, err
		}
		for _, part := range xmlElements(body, "Part") {
			numberText, _ := xmlValue(part, "PartNumber")
			number, numberErr := strconv.ParseUint(numberText, 10, 32)
			etag, hasETag := xmlValue(part, "ETag")
			if numberErr != nil || !hasETag {
				return nil, false, responseError("listed part without a number or ETag")
			}
			var size uint64
			if value, found := xmlValue(part, "Size"); found {
				size, _ = strconv.ParseUint(value, 10, 64)
			}
			parts = append(parts, S3Part{PartNumber: uint32(number), ETag: etag, Size: size})
		}
		marker = ""
		if truncated, _ := xmlValue(body, "IsTruncated"); truncated == "true" {
			next, found := xmlValue(body, "NextPartNumberMarker")
			if !found {
				return nil, false, responseError("truncated part list without a marker")
			}
			marker = next
		}
		if marker == "" {
			sort.Slice(parts, func(i, j int) bool { return parts[i].PartNumber < parts[j].PartNumber })
			if parts == nil {
				parts = []S3Part{}
			}
			return parts, true, nil
		}
	}
}

func (b *S3Bucket) listPartsPage(ctx context.Context, key string, query [][2]string) (string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, smallRequestTimeout)
	defer cancel()
	response, err := b.send(b.request(ctx, http.MethodGet, key, query, nil, nil))
	if err != nil {
		return "", false, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return "", false, nil
	}
	if err := expectSuccess(response); err != nil {
		return "", false, err
	}
	body, err := readText(response, listBodyBytes)
	return body, err == nil, err
}

// CompleteMultipartUpload joins the parts (part number → ETag, in any order) into the object.
func (b *S3Bucket) CompleteMultipartUpload(ctx context.Context, key, uploadID string, parts []S3Part) error {
	sorted := append([]S3Part(nil), parts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].PartNumber < sorted[j].PartNumber })
	var builder strings.Builder
	builder.WriteString("<CompleteMultipartUpload>")
	for _, part := range sorted {
		fmt.Fprintf(&builder, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", part.PartNumber,
			xmlEscape(part.ETag))
	}
	builder.WriteString("</CompleteMultipartUpload>")
	body := builder.String()
	ctx, cancel := context.WithTimeout(ctx, smallRequestTimeout)
	defer cancel()
	request := b.request(ctx, http.MethodPost, key, [][2]string{{"uploadId", uploadID}}, nil, strings.NewReader(body))
	request.ContentLength = int64(len(body))
	request.Header.Set("Content-Type", "application/xml")
	response, err := b.send(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if err := expectSuccess(response); err != nil {
		return err
	}
	text, err := readText(response, smallBodyBytes)
	if err != nil {
		return err
	}
	return errorInBody(text)
}

// AbortMultipartUpload stops a multipart upload and deletes its parts. A missing upload is not an error.
func (b *S3Bucket) AbortMultipartUpload(ctx context.Context, key, uploadID string) error {
	ctx, cancel := context.WithTimeout(ctx, smallRequestTimeout)
	defer cancel()
	response, err := b.send(b.request(ctx, http.MethodDelete, key, [][2]string{{"uploadId", uploadID}}, nil, nil))
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusNotFound {
		response.Body.Close()
		return nil
	}
	return closeSuccess(response)
}

// CopyObject copies source to destination in this bucket on the server (up to 5 GiB); false when source does not
// exist.
func (b *S3Bucket) CopyObject(ctx context.Context, source, destination string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, smallRequestTimeout)
	defer cancel()
	copySource := "/" + b.config.Bucket + "/" + uriEncode(b.fullKey(source), false)
	request := b.request(ctx, http.MethodPut, destination, nil,
		[][2]string{{"x-amz-copy-source", copySource}, {"x-amz-metadata-directive", "REPLACE"}}, nil)
	request.Header.Set("Content-Type", "application/octet-stream")
	request.ContentLength = 0
	request.Body = http.NoBody
	response, err := b.send(request)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if err := expectSuccess(response); err != nil {
		return false, err
	}
	body, err := readText(response, smallBodyBytes)
	if err != nil {
		return false, err
	}
	if err := errorInBody(body); err != nil {
		if s3, ok := err.(*S3Error); ok && s3.Code == "NoSuchKey" {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// PresignGet is a URL that lets its holder read key until it expires. A non-empty downloadName makes the browser
// save the object under that name (`Content-Disposition: attachment`); empty lets it show the object inline.
func (b *S3Bucket) PresignGet(key string, expires time.Duration, downloadName string) (string, error) {
	var query [][2]string
	if downloadName != "" {
		query = [][2]string{{"response-content-disposition", attachmentDisposition(downloadName)}}
	}
	return b.presign(http.MethodGet, key, query, expires, time.Now())
}

// PresignPut is a URL that lets its holder write key with one PUT until it expires.
func (b *S3Bucket) PresignPut(key string, expires time.Duration) (string, error) {
	return b.presign(http.MethodPut, key, nil, expires, time.Now())
}

// PresignUploadPart is a URL that lets its holder upload one part of a multipart upload until it expires.
func (b *S3Bucket) PresignUploadPart(key, uploadID string, partNumber uint32, expires time.Duration) (string, error) {
	return b.presign(http.MethodPut, key, partQuery(uploadID, partNumber), expires, time.Now())
}

// presign is a query-string signed URL (Signature V4, only the host header signed, unsigned payload).
func (b *S3Bucket) presign(method, key string, query [][2]string, expires time.Duration, now time.Time) (string, error) {
	if key == "" {
		return "", configError("a presigned URL needs an object key")
	}
	if expires <= 0 || expires > MaxPresignExpiry {
		return "", configError("a presigned URL must expire within 7 days")
	}
	now = now.UTC()
	target := b.target(key)
	date := now.Format("20060102")
	scope := date + "/" + b.config.Region + "/s3/aws4_request"
	query = append(append([][2]string{}, query...),
		[2]string{"X-Amz-Algorithm", "AWS4-HMAC-SHA256"},
		[2]string{"X-Amz-Credential", b.config.AccessKeyID + "/" + scope},
		[2]string{"X-Amz-Date", now.Format("20060102T150405Z")},
		[2]string{"X-Amz-Expires", strconv.FormatInt(int64(expires/time.Second), 10)},
		[2]string{"X-Amz-SignedHeaders", "host"})
	encoded := make([][2]string, 0, len(query))
	for _, pair := range query {
		encoded = append(encoded, [2]string{uriEncode(pair[0], false), uriEncode(pair[1], false)})
	}
	sort.Slice(encoded, func(i, j int) bool {
		if encoded[i][0] != encoded[j][0] {
			return encoded[i][0] < encoded[j][0]
		}
		return encoded[i][1] < encoded[j][1]
	})
	parts := make([]string, 0, len(encoded))
	for _, pair := range encoded {
		parts = append(parts, pair[0]+"="+pair[1])
	}
	canonicalQuery := strings.Join(parts, "&")
	canonicalRequest := method + "\n" + target.path + "\n" + canonicalQuery + "\nhost:" + target.host + "\n\nhost\n" +
		unsignedPayload
	sum := sha256.Sum256([]byte(canonicalRequest))
	hashed := hex.EncodeToString(sum[:])
	stringToSign := "AWS4-HMAC-SHA256\n" + now.Format("20060102T150405Z") + "\n" + scope + "\n" + hashed
	signingKey := hmacSHA256([]byte("AWS4"+b.config.SecretAccessKey), []byte(date))
	for _, part := range []string{b.config.Region, "s3", "aws4_request"} {
		signingKey = hmacSHA256(signingKey, []byte(part))
	}
	return fmt.Sprintf("%s?%s&X-Amz-Signature=%x", target.url, canonicalQuery,
		hmacSHA256(signingKey, []byte(stringToSign))), nil
}

func partQuery(uploadID string, partNumber uint32) [][2]string {
	return [][2]string{{"partNumber", strconv.FormatUint(uint64(partNumber), 10)}, {"uploadId", uploadID}}
}

// attachmentDisposition is `attachment` with the name as a plain ASCII fallback and as RFC 5987 UTF-8.
func attachmentDisposition(name string) string {
	var fallback strings.Builder
	for _, c := range name {
		if c == ' ' || (c > ' ' && c < 0x7f && c != '"' && c != '\\' && c != ';' && c != '%') {
			fallback.WriteRune(c)
		} else {
			fallback.WriteByte('_')
		}
	}
	return "attachment; filename=\"" + fallback.String() + "\"; filename*=UTF-8''" + uriEncode(name, false)
}

// errorInBody is the error of a 200 response whose body is an S3 `<Error>` (copy and complete can fail this way).
func errorInBody(body string) error {
	if !strings.Contains(body, "<Error>") {
		return nil
	}
	code, _ := xmlValue(body, "Code")
	message, _ := xmlValue(body, "Message")
	return &S3Error{Kind: S3ErrorStatus, Status: 200, Code: code, Message: message}
}

func xmlEscape(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;").Replace(value)
}
