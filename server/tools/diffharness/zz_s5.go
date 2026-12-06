package main

// zz_s5.go is written by S5 (Drive): a presigned S3 URL (Drive downloads, uploads, thumbnails) holds the time it
// was signed and its signature, so it differs between the two sides. Both are masked; the rest of the URL (bucket,
// key with its ids, expiry, response-content-disposition) still compares.

import "regexp"

var (
	amzDatePattern      = regexp.MustCompile(`X-Amz-Date=\d{8}T\d{6}Z`)
	amzCredentialDate   = regexp.MustCompile(`(X-Amz-Credential=[^&]*?%2F)\d{8}(%2F)`)
	amzSignaturePattern = regexp.MustCompile(`X-Amz-Signature=[0-9a-f]{64}`)
)

func presignedQuery(value string) string {
	value = amzDatePattern.ReplaceAllString(value, "X-Amz-Date=<amz-date>")
	value = amzCredentialDate.ReplaceAllString(value, "${1}<date>${2}")
	return amzSignaturePattern.ReplaceAllString(value, "X-Amz-Signature=<signature>")
}
