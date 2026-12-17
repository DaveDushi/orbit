package files

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServeObjectStreamsTheBucketAnswer(t *testing.T) {
	var seen *http.Request
	bucketHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Range", "bytes 0-3/10")
		w.Header().Set("X-Amz-Request-Id", "private")
		w.WriteHeader(http.StatusPartialContent)
		io.WriteString(w, "abcd")
	}))
	defer bucketHost.Close()
	bucket, err := NewS3Bucket(S3Config{Endpoint: bucketHost.URL, Bucket: "b", AccessKeyID: "key", SecretAccessKey: "s", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/w/chat/files/f", nil)
	request.Header.Set(NoRedirectHeader, "1")
	request.Header.Set("Range", "bytes=0-3")
	request.Header.Set("CF-Access-Client-Id", "id.access")
	request.Header.Set("CF-Access-Client-Secret", "secret")
	request.Header.Set("Authorization", "Bearer session")
	answer := httptest.NewRecorder()
	if !WantsNoRedirect(request) {
		t.Fatal("the header asks for the bytes")
	}
	if err := bucket.ServeObject(answer, request, "objects/f", ""); err != nil {
		t.Fatal(err)
	}

	if answer.Code != http.StatusPartialContent || answer.Body.String() != "abcd" || answer.Header().Get("Content-Range") != "bytes 0-3/10" ||
		answer.Header().Get("Content-Type") != "video/mp4" {
		t.Fatalf("answer = %d %q %v", answer.Code, answer.Body.String(), answer.Header())
	}
	if answer.Header().Get("X-Amz-Request-Id") != "" {
		t.Fatal("a bucket header went to the client")
	}
	if seen.URL.Path != "/b/objects/f" || !strings.Contains(seen.URL.RawQuery, "X-Amz-Signature=") || seen.Header.Get("Range") != "bytes=0-3" {
		t.Fatalf("bucket request = %s %v", seen.URL, seen.Header)
	}
	// the session and the proxy's service token stay with Orbit
	for _, name := range []string{"CF-Access-Client-Id", "CF-Access-Client-Secret", "Authorization", NoRedirectHeader} {
		if seen.Header.Get(name) != "" {
			t.Fatalf("%s went to the bucket", name)
		}
	}
}

func TestServeObjectReportsABucketErrorBeforeWriting(t *testing.T) {
	bucketHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer bucketHost.Close()
	bucket, err := NewS3Bucket(S3Config{Endpoint: bucketHost.URL, Bucket: "b", AccessKeyID: "key", SecretAccessKey: "s", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	answer := httptest.NewRecorder()
	if err := bucket.ServeObject(answer, httptest.NewRequest(http.MethodGet, "/", nil), "gone", ""); err == nil {
		t.Fatal("a missing object is an error")
	}
	if answer.Body.Len() != 0 || len(answer.Header()) != 0 {
		t.Fatal("nothing is written on an error")
	}
}
