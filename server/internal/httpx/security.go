package httpx

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// originPolicy is the same-origin browser policy and the trusted reverse-proxy networks.
type originPolicy struct {
	allowedOrigin      string
	allowAnyHTTPOrigin bool
	trustedProxies     []netip.Prefix
	// Fork: the phone app's public host (ORBIT_PUBLIC_APP_URL): its origin lowercased without a trailing slash,
	// and its authority. Empty when not set.
	appOrigin, appAuthority string
}

func (p *originPolicy) isTrustedIP(ip netip.Addr) bool {
	// Peers and hops are canonical IPv4, but a network can be written as ::ffff:a.b.c.d/n.
	for _, network := range p.trustedProxies {
		if network.Contains(ip) || (ip.Is4() && network.Contains(netip.AddrFrom16(ip.As16()))) {
			return true
		}
	}
	return false
}

// permits is whether a request may reach the handlers. path is the raw path, query the raw query, host the
// request's Host.
func (p *originPolicy) permits(method, path, query, host string, header http.Header) bool {
	switch path {
	// Fork: /oauth/userinfo (Apps OIDC) is machine-to-machine too.
	case "/api/public/v1/integrations/discord/events", "/api/v1/integrations/github/webhook",
		"/api/v1/billing/stripe/webhook", "/oauth/register", "/oauth/token", "/oauth/revoke", "/oauth/userinfo":
		// Machine-to-machine: the secret in the path is the credential, and no cookie is read.
		return true
	}
	// Fork: the inbound support email hook.
	if strings.HasPrefix(path, "/api/v1/hooks/chat/") || strings.HasPrefix(path, "/api/v1/hooks/support/") ||
		strings.HasPrefix(path, "/api/v1/hooks/routines/") {
		return true
	}
	// Fork: Cloudflare Realtime's adapter sockets of the agent in huddles (.ai/huddle-voice.md): the token in the path
	// is the credential, and no cookie is read.
	if strings.HasPrefix(path, "/api/v1/huddle-voice/") {
		return true
	}
	// Fork: a project VM's model calls (codevm/proxy.go): the task's model token is the credential, no cookie is read.
	if method == http.MethodPost && path == "/api/v1/code-vm/anthropic/v1/messages" {
		return true
	}
	if strings.HasPrefix(path, "/api/v1/mail/inbound/") || strings.HasPrefix(path, "/api/v1/mail/events/") {
		// Webhooks from servers (inbound mail, send route events): no Origin, and the handler checks their signature.
		return true
	}
	upgrade := len(header.Values("Upgrade")) > 0
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		if !upgrade {
			return true
		}
	}
	if isTicketSocket(method, path, query, header) {
		return true
	}
	origins := header.Values("Origin")
	if len(origins) == 0 {
		// Browsers send Origin on every POST and WebSocket upgrade, so a request without one is not a browser.
		// Without cookies it carries no ambient authority to forge: MCP clients and native apps send a bearer
		// secret, and native sign-in sends a password.
		if path == "/mcp" {
			return true
		}
		if len(header.Values("Cookie")) > 0 {
			return false
		}
		_, bearer := BearerToken(header)
		return bearer || (method == http.MethodPost && isNativeSignIn(path))
	}
	origin := origins[0]
	if len(origins) > 1 || !visibleASCII(origin) || !isValidHTTPOrigin(origin) {
		return false
	}
	// Fork: a native app's socket or call with its own host as Origin, and the app host's sign-in page.
	return p.allowAnyHTTPOrigin || origin == p.allowedOrigin || isNativeOwnOrigin(origin, host, header) ||
		p.isAppHostLogin(method, path, host, origin)
}

// isNativeSignIn: the sign-in POSTs a native app sends before it has a session.
// Fork: password and passkey sign-in; the fork has no provider or browser-handoff app passkey sign-in.
func isNativeSignIn(path string) bool {
	switch path {
	case "/api/v1/auth/login", "/api/v1/auth/login/two-factor",
		// Fork: the iPhone app's passkey sign-in (the signed challenge is the credential).
		"/api/v1/auth/passkey/login/start", "/api/v1/auth/passkey/login/finish":
		return true
	}
	return false
}

// isTicketSocket: a co-editing socket opened with a socket ticket and no cookie, from any or no Origin. The ticket
// is a short-lived secret the page obtained with the session; the socket verifies it.
func isTicketSocket(method, path, query string, header http.Header) bool {
	if method != http.MethodGet || len(header.Values("Upgrade")) == 0 || len(header.Values("Cookie")) > 0 ||
		!strings.HasSuffix(path, "/collab") {
		return false
	}
	for pair := range strings.SplitSeq(query, "&") {
		if strings.HasPrefix(pair, "ticket=") {
			return true
		}
	}
	return false
}

// isValidHTTPOrigin accepts an origin of the form `scheme://authority[/]`: an http or https
// scheme (any case), a host, an optional numeric port, no credentials, no path other than "/" and no query.
func isValidHTTPOrigin(origin string) bool {
	var rest string
	switch {
	case len(origin) >= 7 && strings.EqualFold(origin[:7], "http://"):
		rest = origin[7:]
	case len(origin) >= 8 && strings.EqualFold(origin[:8], "https://"):
		rest = origin[8:]
	default:
		return false
	}
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority, tail := rest[:end], rest[end:]
	tail, _, _ = strings.Cut(tail, "#")
	if authority == "" || (tail != "" && tail != "/") {
		return false
	}
	for i := 0; i < len(authority); i++ {
		b := authority[i]
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' ||
			strings.IndexByte("!$&'()*+,-.:;=[]_~", b) >= 0) {
			return false // also '@' (credentials) and '%'
		}
	}
	host, port := authority, ""
	if strings.HasPrefix(authority, "[") {
		closing := strings.IndexByte(authority, ']')
		if closing < 0 {
			return false
		}
		host, port = authority[:closing+1], authority[closing+1:]
		if strings.ContainsAny(host[1:], "[") || strings.ContainsAny(port, "[]") {
			return false
		}
	} else if strings.ContainsAny(authority, "[]") {
		return false
	} else if colon := strings.IndexByte(authority, ':'); colon >= 0 {
		host, port = authority[:colon], authority[colon:]
	}
	if host == "" {
		return false
	}
	if port == "" {
		return true
	}
	digits, ok := strings.CutPrefix(port, ":")
	digits = strings.TrimPrefix(digits, "+") // A leading + is accepted, as earlier Orbit servers did.
	if !ok || digits == "" || len(digits) > 5 {
		return false
	}
	value := 0
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
		value = value*10 + int(digits[i]-'0')
	}
	return value <= 65535
}

// inspected is what the proxy policy tells about a request.
type inspected struct {
	requestID string
	clientIP  netip.Addr
	secure    bool
}

// inspectRequest applies the trusted proxy headers; false when a trusted proxy sent invalid ones.
func (p *originPolicy) inspectRequest(header http.Header, peer netip.Addr) (inspected, bool) {
	result := inspected{requestID: id.New().String(), clientIP: netip.IPv4Unspecified()}
	if peer.IsValid() {
		result.clientIP = peer
	}
	// The listener is plain TCP: only a trusted proxy can say the request came over HTTPS.
	if !peer.IsValid() || !p.isTrustedIP(peer) {
		return result, true
	}
	chain, ok := forwardedFor(header)
	if !ok {
		return result, false
	}
	if len(chain) > 0 {
		result.clientIP = chain[0]
		for i := len(chain) - 1; i >= 0; i-- {
			if !p.isTrustedIP(chain[i]) {
				result.clientIP = chain[i]
				break
			}
		}
	}
	// Proxies pass the client's X-Request-Id on unchanged, so it is untrusted input: a value Orbit cannot use
	// gets a server-generated ID instead of failing the request (issue #52).
	if values := header.Values("X-Request-Id"); len(values) > 0 && allEqual(values) && visibleASCII(values[0]) &&
		validRequestID(values[0]) {
		result.requestID = values[0]
	}
	secure, set, ok := forwardedTransport(header)
	if !ok {
		return result, false
	}
	if set {
		result.secure = secure
	}
	return result, true
}

func allEqual(values []string) bool {
	for _, value := range values[1:] {
		if value != values[0] {
			return false
		}
	}
	return true
}

// validRequestID reports whether a trusted proxy's request ID header can be used as the request ID: 1 to 128
// characters of letters, digits and "-._:/".
func validRequestID(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for i := 0; i < len(value); i++ {
		b := value[i]
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.IndexByte("-._:/", b) >= 0) {
			return false
		}
	}
	return true
}

func forwardedFor(header http.Header) ([]netip.Addr, bool) {
	var chain []netip.Addr
	for _, value := range header.Values("X-Forwarded-For") {
		if !visibleASCII(value) {
			return nil, false
		}
		for hop := range strings.SplitSeq(value, ",") {
			ip, err := netip.ParseAddr(strings.TrimSpace(hop))
			if err != nil || ip.Zone() != "" {
				return nil, false
			}
			// A dual-stack proxy writes IPv4 hops as ::ffff:a.b.c.d.
			chain = append(chain, ip.Unmap())
		}
	}
	return chain, true
}

// forwardedTransport is the X-Forwarded-Proto transport: set is false without the header, ok is false when a value
// is unknown or the values disagree.
func forwardedTransport(header http.Header) (secure, set, ok bool) {
	for _, value := range header.Values("X-Forwarded-Proto") {
		if !visibleASCII(value) {
			return false, false, false
		}
		for candidate := range strings.SplitSeq(value, ",") {
			var https bool
			switch strings.TrimSpace(candidate) {
			case "https", "wss":
				https = true
			case "http", "ws":
			default:
				return false, false, false
			}
			if set && https != secure {
				return false, false, false
			}
			secure, set = https, true
		}
	}
	return secure, set, true
}

// stripForwardingHeaders is header without the proxy headers that inspectRequest read.
func stripForwardingHeaders(header http.Header) http.Header {
	if header["X-Request-Id"] == nil && header["X-Forwarded-For"] == nil && header["X-Forwarded-Proto"] == nil {
		return header
	}
	header = header.Clone()
	header.Del("X-Request-Id")
	header.Del("X-Forwarded-For")
	header.Del("X-Forwarded-Proto")
	return header
}

// cspSources are the sources the app's own policy adds for this server.
type cspSources struct {
	scriptHash   string
	frameSources []string
	// Fork: the object storage origins (Drive's presigned URLs), read on each response.
	buckets func() []string
}

// Fork: the fork's policy (crates/platform/src/http/security.rs): bucket origins in img-src, connect-src and
// media-src, frame-src for YouTube and the mail content origin (csp.frameSources: the installation's
// ORBIT_MAIL_CONTENT_ORIGIN or app host, which frames mail on another host than the web app), and
// `same-origin-allow-popups`. The fork has no custom pages, so a handler's own frame sources are not used.
func addSecurityHeaders(header http.Header, secure bool, csp cspSources, _ []string) {
	scriptSource := "script-src 'self'; "
	if csp.scriptHash != "" {
		scriptSource = "script-src 'self' '" + csp.scriptHash + "'; "
	}
	frames := ""
	for _, origin := range csp.frameSources {
		origin = strings.ToLower(strings.TrimRight(origin, "/"))
		if isValidHTTPOrigin(origin) {
			frames += " " + origin
		}
	}
	buckets := ""
	if csp.buckets != nil {
		buckets = bucketSources(csp.buckets())
	}
	// A handler that sets its own policy keeps it and decides its framing (the app host's sign-in pages).
	_, handlerPolicy := header["Content-Security-Policy"]
	if handlerPolicy {
		header.Del("X-Frame-Options")
	} else {
		header.Set("Content-Security-Policy", "default-src 'self'; "+scriptSource+
			"style-src 'self' 'sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU='; style-src-attr 'unsafe-inline'; "+
			"img-src 'self' data: blob: https:"+buckets+"; connect-src 'self'"+buckets+
			"; frame-src 'self'"+frames+" https://www.youtube-nocookie.com; media-src 'self' blob: https://video.twimg.com"+
			buckets+"; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self' https://github.com")
		header.Set("X-Frame-Options", "DENY")
	}
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
	if _, ok := header["Referrer-Policy"]; !ok {
		header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	}
	// Fork: the microphone for Orbit's own pages (voice notes, voice input), and with it the camera and the screen
	// for huddles; frames and other origins get none.
	header.Set("Permissions-Policy", "camera=(self), microphone=(self), display-capture=(self), geolocation=(), payment=()")
	if secure {
		header.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
}
