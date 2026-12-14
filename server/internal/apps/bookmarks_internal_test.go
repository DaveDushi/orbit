package apps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFramingFollowsCSPFrameAncestorsThenXFrameOptions(t *testing.T) {
	const orbit = "https://orbit.example.com"
	for _, c := range []struct {
		headers map[string]string
		allowed bool
	}{
		{nil, true},
		{map[string]string{"X-Frame-Options": "DENY"}, false},
		{map[string]string{"X-Frame-Options": "sameorigin"}, false},
		{map[string]string{"X-Frame-Options": "ALLOW-FROM https://orbit.example.com"}, true},
		{map[string]string{"Content-Security-Policy": "default-src 'self'; frame-ancestors 'none'"}, false},
		{map[string]string{"Content-Security-Policy": "frame-ancestors 'self'"}, false},
		{map[string]string{"Content-Security-Policy": "frame-ancestors 'self' https://orbit.example.com"}, true},
		{map[string]string{"Content-Security-Policy": "frame-ancestors *.example.com"}, true},
		{map[string]string{"Content-Security-Policy": "frame-ancestors https://*.example.org"}, false},
		{map[string]string{"Content-Security-Policy": "frame-ancestors https:"}, true},
		{map[string]string{"Content-Security-Policy": "frame-ancestors *"}, true},
		{map[string]string{"Content-Security-Policy": "frame-ancestors orbit.example.com:8443"}, false},
		// CSP wins over X-Frame-Options
		{map[string]string{"Content-Security-Policy": "frame-ancestors https://orbit.example.com", "X-Frame-Options": "DENY"}, true},
		// a CSP without frame-ancestors leaves it to X-Frame-Options
		{map[string]string{"Content-Security-Policy": "script-src 'self'", "X-Frame-Options": "DENY"}, false},
		// two policies: both must allow
		{map[string]string{"Content-Security-Policy": "frame-ancestors *, frame-ancestors 'none'"}, false},
	} {
		header := http.Header{}
		for name, value := range c.headers {
			header.Set(name, value)
		}
		if got := FrameAllowed(header, orbit); got != c.allowed {
			t.Errorf("%v: %v, want %v", c.headers, got, c.allowed)
		}
	}
}

func TestTheServerChecksTheFinalPageOfARedirect(t *testing.T) {
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
	}))
	defer blocked.Close()
	open := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer open.Close()
	s := New(nil, nil, "http://127.0.0.1:1", nil, true)
	if got := s.checkFraming(context.Background(), blocked.URL+"/start"); got == nil || *got {
		t.Fatalf("login page with DENY: %v", got)
	}
	if got := s.checkFraming(context.Background(), open.URL); got == nil || !*got {
		t.Fatalf("no headers: %v", got)
	}
	if got := s.checkFraming(context.Background(), "http://127.0.0.1:1/"); got != nil {
		t.Fatalf("no answer is unknown: %v", *got)
	}
	// Production: never this server's own network.
	public := New(nil, nil, "https://orbit.example.com", nil, false)
	if got := public.checkFraming(context.Background(), open.URL); got != nil {
		t.Fatalf("a local address was fetched: %v", *got)
	}
}
