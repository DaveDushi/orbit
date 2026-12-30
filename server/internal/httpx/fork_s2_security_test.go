package httpx

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The fork's policy, byte for byte as crates/platform/src/http/security.rs writes it.
func TestForkContentSecurityPolicy(t *testing.T) {
	buckets := []string{"https://ACCOUNT.r2.cloudflarestorage.com", "https://files.example.com:8443",
		"http://minio.local:9000", "https://evil.example.com; script-src *", "https://", "https://files.example.com:8443"}
	handler := Platform(PlatformOptions{PublicOrigin: testOrigin, CSPScriptHash: "sha256-abc",
		CSPBuckets: func() []string { return buckets }}, ok204)
	recorder := serve(t, handler, httptest.NewRequest("GET", "/", nil))
	allowed := " https://account.r2.cloudflarestorage.com https://files.example.com:8443"
	want := "default-src 'self'; script-src 'self' 'sha256-abc'; style-src 'self' " +
		"'sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU='; style-src-attr 'unsafe-inline'; img-src 'self' data: " +
		"blob: https:" + allowed + "; connect-src 'self'" + allowed + "; frame-src 'self' " +
		"https://www.youtube-nocookie.com; media-src 'self' blob: https://video.twimg.com" + allowed +
		"; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self' https://github.com"
	if got := recorder.Header().Get("Content-Security-Policy"); got != want {
		t.Fatalf("csp\n%s\nwant\n%s", got, want)
	}
	if got := recorder.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin-allow-popups" {
		t.Fatal(got)
	}
	// A new bucket applies to the next response.
	buckets = nil
	if csp := serve(t, handler, httptest.NewRequest("GET", "/", nil)).Header().Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src 'self'; ") {
		t.Fatal(csp)
	}
}

func TestForkAppHostAndNativeOrigins(t *testing.T) {
	policy := originPolicy{allowedOrigin: testOrigin}
	policy.withAppOrigin("https://App.Orbit.test/")
	header := func(pairs ...string) http.Header {
		h := http.Header{}
		for i := 0; i < len(pairs); i += 2 {
			h.Add(pairs[i], pairs[i+1])
		}
		return h
	}
	cases := []struct {
		method, path, host string
		header             http.Header
		want               bool
	}{
		{"POST", "/api/v1/auth/login", "app.orbit.test", header("Origin", "https://app.orbit.test"), true},
		{"POST", "/api/v1/auth/login/two-factor", "APP.orbit.test", header("Origin", "https://app.orbit.test"), true},
		{"POST", "/api/v1/auth/login", "orbit.test", header("Origin", "https://app.orbit.test"), false},
		{"POST", "/api/v1/workspaces/w/tasks", "app.orbit.test", header("Origin", "https://app.orbit.test"), false},
		// React Native's WebSocket sends its own host as Origin: allowed with a bearer and no cookie.
		{"GET", "/api/v1/live", "app.orbit.test", header("Origin", "https://app.orbit.test", "Upgrade", "websocket",
			"Authorization", "Bearer t"), true},
		{"GET", "/api/v1/live", "app.orbit.test", header("Origin", "https://app.orbit.test", "Upgrade", "websocket",
			"Authorization", "Bearer t", "Cookie", "s=1"), false},
		{"GET", "/api/v1/live", "other.test", header("Origin", "https://app.orbit.test", "Upgrade", "websocket",
			"Authorization", "Bearer t"), false},
		{"POST", "/oauth/userinfo", "orbit.test", header("Cookie", "s=1"), true},
	}
	for _, tc := range cases {
		if got := policy.permits(tc.method, tc.path, "", tc.host, tc.header); got != tc.want {
			t.Errorf("%s %s on %s %v: %v", tc.method, tc.path, tc.host, tc.header, got)
		}
	}
	cookie := header("Cookie", "s=1")
	if got := policy.stripAppHostCookies("/api/v1/me", "app.orbit.test", cookie); got.Get("Cookie") != "" {
		t.Fatal("the app host kept the cookie")
	}
	if got := policy.stripAppHostCookies("/oauth/authorize", "app.orbit.test", cookie); got.Get("Cookie") == "" {
		t.Fatal("authorize lost the cookie")
	}
	if got := policy.stripAppHostCookies("/api/v1/me", "orbit.test", cookie); got.Get("Cookie") == "" {
		t.Fatal("the main host lost the cookie")
	}
	if cookie.Get("Cookie") == "" {
		t.Fatal("the request's own header changed")
	}
}

func TestForkLogPathsRedactSecrets(t *testing.T) {
	mailbox := "01a1ea06-bf79-7000-8000-000000000001"
	for path, logged := range map[string]string{
		"/api/v1/hooks/support/" + mailbox + "/s3cr3t":       "/api/v1/hooks/support/" + mailbox + "/[redacted]",
		"/api/v1/hooks/support/" + mailbox + "/s3cr3t/extra": "/api/v1/hooks/support/" + mailbox + "/[redacted]/extra",
		"/api/v1/hooks/routines/" + mailbox + "/t0k3n":       "/api/v1/hooks/routines/" + mailbox + "/[redacted]",
		"/api/v1/hooks/chat/hook-1/s3cr3t":                   "/api/v1/hooks/chat/hook-1/[redacted]",
		"/api/v1/hooks/chat/hook-1/responses/t0ken":          "/api/v1/hooks/chat/hook-1/responses/[redacted]",
		"/api/v1/public/drive/shares/t0ken":                  "/api/v1/public/drive/shares/[redacted]",
		"/api/v1/public/drive/shares/t0ken/download":         "/api/v1/public/drive/shares/[redacted]/download",
		"/api/v1/push/devices/t0ken":                         "/api/v1/push/devices/[redacted]",
		"/s/t0ken":                                           "/s/[redacted]",
		"/api/v1/huddle-voice/t0ken":                         "/api/v1/huddle-voice/[redacted]",
	} {
		if got := redactPath(path); got != logged {
			t.Errorf("%s: %s", path, got)
		}
	}
	for _, path := range []string{"/", "/api/v1/hooks/support/mailbox-1", "/api/v1/hooks/chat/hook-1",
		"/api/v1/hooks/chat/hook-1/messages", "/api/v1/hooks/chat/hook-1/responses", "/api/v1/public/drive/shares",
		"/api/v1/push/devices", "/api/v1/workspaces/ws-1/drive/shares/share-1/revoke", "/settings/s",
		"/assets/s/index.js"} {
		if got := redactPath(path); got != path {
			t.Errorf("%s: %s", path, got)
		}
	}
}

// A handler that maps a body read error to 500 (the MCP transport) still answers 413.
func TestForkBodyOverTheLimitIs413(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxOtherBodyBytes = 10
	handler := Platform(PlatformOptions{PublicOrigin: testOrigin, Limits: limits},
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := io.ReadAll(r.Body); err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
	request := httptest.NewRequest("POST", "/mcp", strings.NewReader(strings.Repeat("x", 100)))
	request.ContentLength = -1 // chunked: the size check before the handler cannot see it
	request.Header.Set("Authorization", "Bearer t")
	recorder := serve(t, handler, request)
	if problem := problemOf(t, recorder); recorder.Code != 413 || problem.Code != "request_too_large" {
		t.Fatalf("%d %+v", recorder.Code, problem)
	}
}

func TestForkBodyLimitsTimeoutsAndRateClasses(t *testing.T) {
	limits := Limits{MaxBodyBytes: 100 << 20, MaxOtherBodyBytes: 2 << 20, RequestTimeout: 60e9}
	for _, tc := range []struct {
		method, path string
		want         int64
	}{
		{"PUT", "/api/v1/workspaces/w/pages/p/files/f/content", limits.MaxBodyBytes},
		{"PUT", "/api/v1/workspaces/w/tasks/t", limits.MaxOtherBodyBytes},
		{"POST", "/api/v1/hooks/support/m/secret", limits.MaxBodyBytes},
		{"POST", "/api/v1/mail/inbound/cloudflare/p", limits.MaxBodyBytes},
		{"POST", "/api/v1/mail/events/cloudflare/r", limits.MaxOtherBodyBytes},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		if got := limits.bodyLimit(r, tc.path); got != tc.want {
			t.Errorf("%s %s: %d", tc.method, tc.path, got)
		}
	}
	for _, path := range []string{"/api/v1/workspaces/w/agent-tools/call", "/api/v1/workspaces/w/agent-integrations/i/test",
		"/api/v1/workspaces/w/agent-skills/install"} {
		if got := limits.requestTimeout(httptest.NewRequest("POST", path, nil), path); got != 0 {
			t.Errorf("%s: %v", path, got)
		}
	}
	for _, tc := range []struct {
		method, path string
		want         endpointClass
	}{
		{"POST", "/api/v1/hooks/support/m1/secret", classWebhook},
		{"GET", "/oauth/jwks", classGeneral},
		{"GET", "/oauth/userinfo", classGeneral},
		{"GET", "/.well-known/openid-configuration", classGeneral},
		{"POST", "/mcp/hooks", classTokenAPI},
		{"POST", "/api/v1/public/drive/shares/token/unlock", classAuthentication},
		{"GET", "/api/v1/public/drive/shares/xxsetupxxsessionxx/download", classGeneral},
		{"POST", "/api/v1/auth/passkey/login/start", classAuthentication},
		{"POST", "/api/v1/auth/passkey/register/start", classGeneral},
	} {
		if got, ok := endpointClassOf(tc.method, tc.path); !ok || got != tc.want {
			t.Errorf("%s %s: %v %v", tc.method, tc.path, got, ok)
		}
	}
	if got, ok := firstSegmentAfter("/api/v1/hooks/support/m1/secret", "/api/v1/hooks/support/"); !ok || got != "m1" {
		t.Fatal(got)
	}
}
