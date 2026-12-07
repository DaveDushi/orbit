package apps

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"
)

// webURL is an absolute http(s) URL in the WHATWG serialization that Rust's url crate gives (lower-case scheme
// and host, no default port, "/" for an empty path, the path, query and fragment percent-encode sets).
type webURL struct {
	scheme, username, password, host, port, path string
	query, fragment                              *string
	// ipHost: the host is an IP address (no plain-host check).
	ipHost bool
}

var errNotURL = errors.New("not an absolute URL")

func parseWebURL(raw string) (*webURL, error) {
	raw = strings.Trim(raw, " \t\n\r\f\x00")
	raw = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(raw)
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return nil, errNotURL
	}
	scheme := strings.ToLower(raw[:colon])
	for i := 0; i < len(scheme); i++ {
		c := scheme[i]
		if !(c >= 'a' && c <= 'z' || i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.')) {
			return nil, errNotURL
		}
	}
	u := &webURL{scheme: scheme}
	rest := raw[colon+1:]
	if scheme != "http" && scheme != "https" {
		// A non-special URL parses, but no rule here accepts it.
		u.path = rest
		return u, nil
	}
	rest = strings.ReplaceAll(rest, `\`, "/")
	rest = strings.TrimLeft(rest, "/")
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority, rest := rest[:end], rest[end:]
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		userinfo := authority[:at]
		authority = authority[at+1:]
		user, password, hasPassword := strings.Cut(userinfo, ":")
		u.username = encode(user, userinfoSet)
		if hasPassword && password != "" {
			u.password = encode(password, userinfoSet)
		}
	}
	host, port := authority, ""
	if strings.HasPrefix(host, "[") {
		close := strings.IndexByte(host, ']')
		if close < 0 {
			return nil, errNotURL
		}
		host, port = host[:close+1], strings.TrimPrefix(host[close+1:], ":")
	} else if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host, port = host[:i], host[i+1:]
	}
	if host == "" {
		return nil, errNotURL
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 0 || n > 65535 {
			return nil, errNotURL
		}
		if !(scheme == "http" && n == 80 || scheme == "https" && n == 443) {
			port = strconv.Itoa(n)
		} else {
			port = ""
		}
	}
	if strings.HasPrefix(host, "[") {
		addr, err := netip.ParseAddr(host[1 : len(host)-1])
		if err != nil || !addr.Is6() {
			return nil, errNotURL
		}
		host, u.ipHost = "["+addr.String()+"]", true
	} else {
		host = strings.ToLower(percentDecode(host))
		if strings.ContainsAny(host, " #%/:<>?@[\\]^|\x00") {
			return nil, errNotURL
		}
		if addr, err := netip.ParseAddr(host); err == nil && addr.Is4() {
			host, u.ipHost = addr.String(), true
		}
	}
	u.host, u.port = host, port
	pathEnd := strings.IndexAny(rest, "?#")
	if pathEnd < 0 {
		pathEnd = len(rest)
	}
	u.path, rest = normalizePath(rest[:pathEnd]), rest[pathEnd:]
	if strings.HasPrefix(rest, "?") {
		q := rest[1:]
		if hash := strings.IndexByte(q, '#'); hash >= 0 {
			q, rest = q[:hash], q[hash:]
		} else {
			rest = ""
		}
		q = encode(q, specialQuerySet)
		u.query = &q
	}
	if strings.HasPrefix(rest, "#") {
		f := encode(rest[1:], fragmentSet)
		u.fragment = &f
	}
	return u, nil
}

func normalizePath(path string) string {
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	out := []string{}
	for i, segment := range segments {
		last := i == len(segments)-1
		switch strings.ToLower(segment) {
		case ".", "%2e":
			if last {
				out = append(out, "")
			}
		case "..", ".%2e", "%2e.", "%2e%2e":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			if last {
				out = append(out, "")
			}
		default:
			out = append(out, encode(segment, pathSet))
		}
	}
	return "/" + strings.Join(out, "/")
}

// The WHATWG percent-encode sets (besides C0 controls and non-ASCII bytes).
const (
	fragmentSet     = " \"<>`"
	specialQuerySet = " \"#<>'"
	pathSet         = " \"#<>?`{}"
	userinfoSet     = " \"#<>?`{}/:;=@[\\]^|"
)

func encode(value, set string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c < 0x20 || c >= 0x7f || strings.IndexByte(set, c) >= 0 {
			b.WriteString("%" + strings.ToUpper(strconv.FormatInt(int64(c)+0x100, 16)[1:]))
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func percentDecode(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '%' && i+2 < len(value) {
			if n, err := strconv.ParseUint(value[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		b.WriteByte(value[i])
	}
	return b.String()
}

func (u *webURL) origin() string {
	origin := u.scheme + "://" + u.host
	if u.port != "" {
		origin += ":" + u.port
	}
	return origin
}

func (u *webURL) String() string {
	if u.scheme != "http" && u.scheme != "https" {
		return u.scheme + ":" + u.path
	}
	s := u.scheme + "://"
	if u.username != "" || u.password != "" {
		s += u.username
		if u.password != "" {
			s += ":" + u.password
		}
		s += "@"
	}
	s += u.host
	if u.port != "" {
		s += ":" + u.port
	}
	s += u.path
	if u.query != nil {
		s += "?" + *u.query
	}
	if u.fragment != nil {
		s += "#" + *u.fragment
	}
	return s
}

// plainHost: a host safe to write into a CSP header and an HTML attribute.
func (u *webURL) plainHost() bool {
	if u.ipHost {
		return true
	}
	if u.host == "" {
		return false
	}
	for i := 0; i < len(u.host); i++ {
		c := u.host[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func sameOrigin(u *webURL, origin string) bool {
	orbit, err := parseWebURL(origin)
	return err == nil && orbit.origin() == u.origin()
}

// checkAppURL checks an address an app is opened at and returns it normalized; detail is the problem.
func checkAppURL(raw, orbitOrigin string, allowHTTP bool) (*webURL, string) {
	u, err := parseWebURL(strings.TrimSpace(raw))
	if err != nil {
		return nil, "Enter an absolute URL, with https://."
	}
	if len(raw) > 2048 {
		return nil, "The URL is too long."
	}
	if !(u.scheme == "https" || allowHTTP && u.scheme == "http") {
		return nil, "The URL must start with https://."
	}
	if !u.plainHost() {
		return nil, "The URL has no valid host name."
	}
	if u.username != "" || u.password != "" {
		return nil, "The URL must not contain a user name or a password."
	}
	if sameOrigin(u, orbitOrigin) {
		return nil, "An app cannot run on Orbit's own address. Give it its own host name."
	}
	return u, ""
}

// checkRedirectURI checks a redirect URI of an app's sign-in client; it is compared exactly at sign-in.
func checkRedirectURI(raw, orbitOrigin string, allowHTTP bool) string {
	u, detail := checkAppURL(raw, orbitOrigin, allowHTTP)
	if detail != "" {
		return "Each redirect URI must be an https:// address that is not on Orbit's own origin."
	}
	if u.String() != raw {
		return "Write each redirect URI in its normal form, with a path (for example https://app.example.com/callback)."
	}
	if u.fragment != nil {
		return "A redirect URI has no fragment and no code, state, iss or error parameter."
	}
	if u.query != nil {
		for _, pair := range strings.Split(*u.query, "&") {
			name, _, _ := strings.Cut(pair, "=")
			switch formDecode(name) {
			case "code", "state", "iss", "error":
				return "A redirect URI has no fragment and no code, state, iss or error parameter."
			}
		}
	}
	return ""
}

func formDecode(value string) string { return percentDecode(strings.ReplaceAll(value, "+", " ")) }
