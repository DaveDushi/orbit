package httpx

// Fork (S2): the fork's request rules (security headers, log path redaction) that upstream lacks.

import (
	"net/http"
	"sort"
	"strings"
)

// appHostBrowserWrites are the browser writes the app host's sign-in page sends with the app host as Origin.
var appHostBrowserWrites = [...]string{"/api/v1/auth/login", "/api/v1/auth/login/two-factor"}

// appHostCookieRoute is the one route that reads the session cookie on the app host (Sign in with Orbit).
const appHostCookieRoute = "/oauth/authorize"

// withAppOrigin sets the phone app's public origin (ORBIT_PUBLIC_APP_URL); "" for none.
func (p *originPolicy) withAppOrigin(origin string) {
	origin = strings.ToLower(strings.TrimRight(origin, "/"))
	_, authority, ok := strings.Cut(origin, "://")
	if origin == "" || !ok {
		p.appOrigin, p.appAuthority = "", ""
		return
	}
	p.appOrigin, p.appAuthority = origin, authority
}

func (p *originPolicy) onAppHost(host string) bool {
	return p.appAuthority != "" && strings.EqualFold(host, p.appAuthority)
}

// isAppHostLogin: the app host's sign-in page posts the password with its own origin.
func (p *originPolicy) isAppHostLogin(method, path, host, origin string) bool {
	if method != http.MethodPost || p.appOrigin == "" || !strings.EqualFold(origin, p.appOrigin) || !p.onAppHost(host) {
		return false
	}
	for _, write := range appHostBrowserWrites {
		if path == write {
			return true
		}
	}
	return false
}

// stripAppHostCookies drops the cookies of a request on the app host, except on appHostCookieRoute: a page on the
// app host must not act with the session of Orbit's own host. header is already the handlers' copy.
func (p *originPolicy) stripAppHostCookies(path, host string, header http.Header) http.Header {
	if path == appHostCookieRoute || !p.onAppHost(host) || header["Cookie"] == nil {
		return header
	}
	header = header.Clone()
	header.Del("Cookie")
	return header
}

// isNativeOwnOrigin: React Native's WebSocket always sends an Origin made of the socket URL. A bearer request
// without a cookie whose Origin is its own Host is the app, not a cross-site page.
func isNativeOwnOrigin(origin, host string, header http.Header) bool {
	if len(header.Values("Cookie")) > 0 || host == "" {
		return false
	}
	if _, bearer := BearerToken(header); !bearer {
		return false
	}
	_, originHost, ok := strings.Cut(origin, "://")
	return ok && strings.EqualFold(host, originHost)
}

// bucketSources is the CSP sources of the bucket origins, each as " origin": only https origins with a plain
// authority, lowercased, sorted and once each; "" for none.
func bucketSources(origins []string) string {
	var kept []string
	for _, origin := range origins {
		authority, ok := strings.CutPrefix(origin, "https://")
		if !ok || authority == "" || strings.IndexFunc(authority, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune(".-:[]", c))
		}) >= 0 {
			continue
		}
		kept = append(kept, strings.ToLower(origin))
	}
	sort.Strings(kept)
	var sources strings.Builder
	for i, origin := range kept {
		if i > 0 && origin == kept[i-1] {
			continue
		}
		sources.WriteString(" " + origin)
	}
	return sources.String()
}

const redacted = "[redacted]"

// redactPath is the path to write in logs: the request path with each secret segment (a hook secret, a share
// token) replaced by [redacted]. Routing still sees the real path.
func redactPath(path string) string {
	segments := strings.Split(path, "/")
	at := func(i int) string {
		if i < len(segments) {
			return segments[i]
		}
		return ""
	}
	has := func(n int, prefix ...string) bool {
		if len(segments) < n {
			return false
		}
		for i, want := range prefix {
			if segments[i] != want {
				return false
			}
		}
		return true
	}
	secret := -1
	switch {
	// Inbound support email: /api/v1/hooks/support/{mailbox_id}/{secret}
	case has(7, "", "api", "v1", "hooks", "support"):
		secret = 6
	// Routine trigger: /api/v1/hooks/routines/{trigger_id}/{token}
	case has(7, "", "api", "v1", "hooks", "routines"):
		secret = 6
	// The agent in huddles: Cloudflare's adapter socket /api/v1/huddle-voice/{token}
	case has(5, "", "api", "v1", "huddle-voice"):
		secret = 4
	// Chat interaction response URL: /api/v1/hooks/chat/{webhook_id}/responses/{token}
	case has(8, "", "api", "v1", "hooks", "chat") && at(6) == "responses":
		secret = 7
	// Chat incoming webhook: /api/v1/hooks/chat/{webhook_id}/{secret}
	case has(7, "", "api", "v1", "hooks", "chat") && at(6) != "messages" && at(6) != "responses":
		secret = 6
	// Public Drive share: /api/v1/public/drive/shares/{token}[/unlock|/folder|/download]
	case has(7, "", "api", "v1", "public", "drive", "shares"):
		secret = 6
	// Push device: /api/v1/push/devices/{token}
	case has(6, "", "api", "v1", "push", "devices"):
		secret = 5
	// Public share page of the web app: /s/{token}
	case has(3, "", "s"):
		secret = 2
	}
	if secret >= 0 {
		segments[secret] = redacted
	}
	return strings.Join(segments, "/")
}
