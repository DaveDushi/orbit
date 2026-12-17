package files

// Fork (Cloudflare Access, upstream fb37900e): a Drive object's bytes through Orbit for a client that must not follow
// a redirect to the bucket. The iPhone app behind Cloudflare Access sends its service token with every request, and
// iOS keeps such headers on a redirect, so a 307 to the bucket would hand the token to the bucket's host.

import (
	"fmt"
	"io"
	"net/http"
	"time"
)

// NoRedirectHeader: a request with it set to "1" gets an object's bytes, never a redirect to the bucket.
const NoRedirectHeader = "X-Orbit-No-Redirect"

// WantsNoRedirect reports whether r asks for the bytes instead of a redirect.
func WantsNoRedirect(r *http.Request) bool { return r.Header.Get(NoRedirectHeader) == "1" }

// The request headers passed on to the bucket (a video player reads ranges) and the answer headers sent back.
var (
	objectRequestHeaders = []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"}
	objectAnswerHeaders  = []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Content-Disposition", "ETag", "Last-Modified"}
)

// ServeObject writes the object at key to w, as a GET of a short presigned URL answers it (status, bytes and their
// headers); downloadName works as in PresignGet. An error is returned only before anything was written.
func (b *S3Bucket) ServeObject(w http.ResponseWriter, r *http.Request, key, downloadName string) error {
	url, err := b.PresignGet(key, time.Minute, downloadName)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	for _, name := range objectRequestHeaders {
		if value := r.Header.Get(name); value != "" {
			request.Header.Set(name, value)
		}
	}
	answer, err := b.client.Do(request)
	if err != nil {
		return err
	}
	defer answer.Body.Close()
	switch answer.StatusCode {
	case http.StatusOK, http.StatusPartialContent, http.StatusNotModified, http.StatusRequestedRangeNotSatisfiable:
	default:
		return fmt.Errorf("reading object %s: %s", key, answer.Status)
	}
	for _, name := range objectAnswerHeaders {
		if value := answer.Header.Get(name); value != "" {
			w.Header().Set(name, value)
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(answer.StatusCode)
	_, _ = io.Copy(w, answer.Body) // the client may go away: nothing left to tell it
	return nil
}
