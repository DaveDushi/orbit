// Package egress is the egress proxy of agent sandboxes (`orbit egress-proxy`; docs/agent-sandbox-design.md,
// section 4; Rust agent/egress_proxy.rs). A thread sandbox has no DNS and no route except TCP to this proxy on its
// own /30. Per connection:
//
//  1. `Proxy-Authorization: Basic <call id>:<proxy password>`. The broker writes a call file for each running call
//     (`<calls dir>/<call id>`: the sandbox's address and the password's SHA-256) and deletes it at the call end. A
//     password of an ended call, or one used from another sandbox's address, gets 407. Open tunnels of a call close
//     within a second of its end.
//  2. `CONNECT host:port` only (plain HTTP gets 405). Orbit decides (`POST /api/internal/agent/egress/check`):
//     `allow`, `deny` or `ask`. Only after `allow` does the proxy resolve the name. Every address must be public,
//     and it connects to the address it checked (no DNS rebinding).
//  3. After `200`, the TLS ClientHello must name the same host (SNI). Then it relays and counts bytes, at most
//     CallMaxBytes and CallMaxConnections per call, and reports them to Orbit (`.../egress/done`).
//
// `orbit.internal` (plain HTTP only, `ORBIT_URL=http://orbit.internal`) goes to Orbit's internal address without an
// egress decision: Orbit checks the call token of each request itself. The proxy is the trusted proxy boundary there:
// it passes exactly one request per connection (the head, then `Content-Length` body bytes; chunked uploads get 411),
// only with the call token as the bearer, removes the sandbox's own forwarding headers and cookies, and sets
// `X-Forwarded-For` to the sandbox's address and `X-Forwarded-Proto: https`. A raw tunnel to Orbit
// (`CONNECT orbit.internal:…`) is refused like any other `orbit.internal` egress.
package egress

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// OrbitInternal is the fixed name of Orbit inside a sandbox (`ORBIT_URL=http://orbit.internal`).
const OrbitInternal = "orbit.internal"

const (
	headMax        = 8 * 1024
	headTimeout    = 10 * time.Second
	resolveTimeout = 5 * time.Second
	connectTimeout = 10 * time.Second
	helloTimeout   = 10 * time.Second
	// A TLS record holds at most 16 KiB of plaintext (plus a little).
	recordMax = 16*1024 + 256
	// All connections of the proxy together (sandboxes are few; this only bounds a flood).
	maxConnections = 512
	// How often open tunnels are checked against their call file.
	sweepEvery = time.Second
)

// Config is the proxy's configuration (the CLI flags).
type Config struct {
	// OrbitURL is Orbit's loopback URL for the egress routes. The proxy's calls say `X-Forwarded-Proto: https`:
	// production Orbit refuses plain requests from its trusted loopback proxy.
	OrbitURL string
	// ServiceToken is the service bearer derived from the broker key (not the key: the proxy cannot sign tickets).
	ServiceToken string
	CallsDir     string
	// OrbitInternal is where `orbit.internal` goes (host:port).
	OrbitInternal      string
	CallMaxBytes       uint64
	CallMaxConnections int
}

// Dialer does name lookups and outgoing connections; tests fake them.
type Dialer interface {
	Resolve(ctx context.Context, host string, port uint16) ([]netip.AddrPort, error)
	Connect(ctx context.Context, address netip.AddrPort) (net.Conn, error)
}

// SystemDialer is the real network.
type SystemDialer struct{}

func (SystemDialer) Resolve(ctx context.Context, host string, port uint16) ([]netip.AddrPort, error) {
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	out := make([]netip.AddrPort, 0, len(addresses))
	for _, address := range addresses {
		out = append(out, netip.AddrPortFrom(address, port))
	}
	return out, nil
}

func (SystemDialer) Connect(ctx context.Context, address netip.AddrPort) (net.Conn, error) {
	var dialer net.Dialer
	return dialer.DialContext(ctx, "tcp", address.String())
}

// ---------------------------------------------------------------------------------------------
// Calls: open connections and bytes per call, and the end of a call (its file is gone).

type call struct {
	bytes   atomic.Uint64
	open    atomic.Int64
	ended   chan struct{}
	endOnce sync.Once
}

func (c *call) end() { c.endOnce.Do(func() { close(c.ended) }) }

func (c *call) isEnded() bool {
	select {
	case <-c.ended:
		return true
	default:
		return false
	}
}

type calls struct {
	mu    sync.Mutex
	byID  map[id.ID]*call
	files string
}

func (cs *calls) open(callID id.ID, maxConnections int, maxBytes uint64) (*call, string) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c := cs.byID[callID]
	if c == nil {
		c = &call{ended: make(chan struct{})}
		cs.byID[callID] = c
	}
	if c.isEnded() {
		return nil, "the call ended"
	}
	if c.bytes.Load() >= maxBytes {
		return nil, "the call's egress bytes are used up"
	}
	if c.open.Add(1) > int64(maxConnections) {
		c.open.Add(-1)
		return nil, "the call has too many open connections"
	}
	return c, ""
}

// sweep ends the calls whose file is gone (their tunnels close) and forgets them once nothing is open.
func (cs *calls) sweep() {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	for callID, c := range cs.byID {
		if _, err := os.Stat(filepath.Join(cs.files, callID.String())); err != nil {
			c.end()
		}
		if c.isEnded() && c.open.Load() == 0 {
			delete(cs.byID, callID)
		}
	}
}

type callFile struct {
	Addr           string `json:"addr"`
	PasswordSHA256 string `json:"password_sha256"`
}

// ---------------------------------------------------------------------------------------------
// The request head.

type header struct{ name, value string }

type head struct {
	method, target, version string
	headers                 []header
}

func (h *head) header(name string) (string, bool) {
	for _, item := range h.headers {
		if strings.EqualFold(item.name, name) {
			return item.value, true
		}
	}
	return "", false
}

func parseHead(raw []byte) *head {
	if !utf8.Valid(raw) {
		return nil
	}
	text := string(raw)
	lines := strings.Split(text, "\r\n")
	// Only CRLF ends a line. Orbit's HTTP parser also ends one at a bare LF, so a bare CR or LF (or another control
	// byte) inside a line could add headers that the cleanup below never saw.
	for _, line := range lines {
		for _, r := range line {
			if unicode.IsControl(r) && r != '\t' {
				return nil
			}
		}
	}
	first := strings.Split(lines[0], " ")
	if len(first) != 3 || !strings.HasPrefix(first[2], "HTTP/1.") {
		return nil
	}
	out := &head{method: first[0], target: first[1], version: first[2]}
	for _, line := range lines[1:] {
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil
		}
		out.headers = append(out.headers, header{strings.TrimSpace(name), strings.TrimSpace(value)})
	}
	return out
}

// readHead reads the head and returns the bytes the client sent after it.
func readHead(conn net.Conn) (*head, []byte, error) {
	buffer := make([]byte, 0, 1024)
	chunk := make([]byte, 1024)
	for {
		n, err := conn.Read(chunk)
		if n == 0 && err != nil {
			return nil, nil, err
		}
		buffer = append(buffer, chunk[:n]...)
		if end := bytes.Index(buffer, []byte("\r\n\r\n")); end >= 0 {
			parsed := parseHead(buffer[:end])
			if parsed == nil {
				return nil, nil, errors.New("invalid head")
			}
			return parsed, append([]byte(nil), buffer[end+4:]...), nil
		}
		if len(buffer) > headMax {
			return nil, nil, errors.New("head too large")
		}
	}
}

// credentials reads `Proxy-Authorization: Basic base64(<call id>:<password>)`.
func credentials(h *head) (id.ID, string, bool) {
	value, ok := h.header("proxy-authorization")
	if !ok {
		return id.ID{}, "", false
	}
	scheme, encoded, ok := strings.Cut(value, " ")
	if !ok || !strings.EqualFold(scheme, "basic") {
		return id.ID{}, "", false
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(encoded))
	if err != nil || !utf8.Valid(decoded) {
		return id.ID{}, "", false
	}
	user, password, ok := strings.Cut(string(decoded), ":")
	if !ok {
		return id.ID{}, "", false
	}
	callID, err := id.Parse(user)
	if err != nil {
		return id.ID{}, "", false
	}
	return callID, password, true
}

// target is where a request goes: one plain HTTP request to orbit.internal (orbit), or a CONNECT tunnel.
type target struct {
	orbit bool
	host  string
	port  uint16
}

// parseUint is Rust's `str::parse` of an unsigned number: digits with at most one leading '+'.
func parseUint(value string, bits int) (uint64, bool) {
	digits := strings.TrimPrefix(value, "+")
	if digits == "" || strings.HasPrefix(digits, "+") || strings.HasPrefix(digits, "-") {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 10, bits)
	return n, err == nil
}

func targetOf(h *head) (target, bool) {
	if h.method == "CONNECT" {
		at := strings.LastIndex(h.target, ":")
		if at < 0 {
			return target{}, false
		}
		port, ok := parseUint(h.target[at+1:], 16)
		if !ok {
			return target{}, false
		}
		return target{host: h.target[:at], port: uint16(port)}, true
	}
	// Plain HTTP only to Orbit: `http://orbit.internal[:80]/…`, nothing else (no userinfo tricks).
	authority, _, ok := orbitPath(h.target)
	if !ok || !strings.EqualFold(authority, OrbitInternal) && !strings.EqualFold(authority, OrbitInternal+":80") {
		return target{}, false
	}
	return target{orbit: true}, true
}

// orbitPath splits `http://<authority><path>`; ok is false when it is not an absolute `http://` URL.
func orbitPath(raw string) (authority, path string, ok bool) {
	if len(raw) < 7 || !strings.EqualFold(raw[:7], "http://") {
		return "", "", false
	}
	rest := raw[7:]
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	return rest[:end], rest[end:], true
}

// dropped are the request headers that never reach Orbit (besides `proxy-*` and `x-forwarded-*`).
var dropped = map[string]bool{"connection": true, "keep-alive": true, "upgrade": true, "te": true, "forwarded": true,
	"x-real-ip": true, "x-request-id": true,
	// The call token goes as a bearer only (Orbit refuses an agent token in a cookie, too).
	"cookie": true}

// orbitRequest is the plain request for Orbit: origin form, one request per connection, none of the sandbox's proxy
// or forwarding headers, and the proxy's own: the sandbox's address and `https` (the proxy is the trusted boundary).
func orbitRequest(h *head, sandbox netip.Addr) []byte {
	_, path, ok := orbitPath(h.target)
	if !ok {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%s %s %s\r\n", h.method, path, h.version)
	for _, item := range h.headers {
		lower := strings.ToLower(item.name)
		if strings.HasPrefix(lower, "proxy-") || strings.HasPrefix(lower, "x-forwarded-") || dropped[lower] {
			continue
		}
		fmt.Fprintf(&out, "%s: %s\r\n", item.name, item.value)
	}
	fmt.Fprintf(&out, "X-Forwarded-For: %s\r\nX-Forwarded-Proto: https\r\nConnection: close\r\n\r\n", sandbox.Unmap())
	return []byte(out.String())
}

// agentBearer tells whether a request to Orbit carries an agent token (the call token) as its bearer. Orbit then
// judges it in its scope layer, which takes agent sessions only for their workspace's routes: sandbox code never
// reaches sign-in, registration, password reset or other routes without a session.
func agentBearer(h *head) bool {
	value, ok := h.header("authorization")
	if !ok {
		return false
	}
	scheme, token, ok := strings.Cut(value, " ")
	return ok && strings.EqualFold(scheme, "bearer") && strings.HasPrefix(strings.TrimSpace(token), agentctx.TokenPrefix)
}

// bodyLength is the body length of a request to Orbit: `Content-Length` (once) or none. ok is false for chunked or
// an invalid length.
func bodyLength(h *head) (uint64, bool) {
	if _, chunked := h.header("transfer-encoding"); chunked {
		return 0, false
	}
	var length uint64
	seen := false
	for _, item := range h.headers {
		if !strings.EqualFold(item.name, "content-length") {
			continue
		}
		if seen {
			return 0, false
		}
		n, ok := parseUint(item.value, 64)
		if !ok {
			return 0, false
		}
		length, seen = n, true
	}
	return length, true
}

// ---------------------------------------------------------------------------------------------
// TLS ClientHello.

func take(data []byte, at, n int) ([]byte, bool) {
	if at < 0 || n < 0 || at > len(data) || n > len(data)-at {
		return nil, false
	}
	return data[at : at+n], true
}

func u16At(data []byte, at int) (int, bool) {
	b, ok := take(data, at, 2)
	if !ok {
		return 0, false
	}
	return int(b[0])<<8 | int(b[1]), true
}

func byteAt(data []byte, at int) (int, bool) {
	if at < 0 || at >= len(data) {
		return 0, false
	}
	return int(data[at]), true
}

// ClientHelloSNI is the server name (SNI) of a TLS ClientHello that fits in its first record, lower case without a
// trailing dot.
func ClientHelloSNI(record []byte) (string, bool) {
	// Record: handshake (22), version, length.
	if len(record) == 0 || record[0] != 22 {
		return "", false
	}
	length, ok := u16At(record, 3)
	if !ok {
		return "", false
	}
	body, ok := take(record, 5, length)
	// Handshake: ClientHello (1), 24-bit length.
	if !ok || len(body) == 0 || body[0] != 1 {
		return "", false
	}
	high, ok1 := byteAt(body, 1)
	low, ok2 := u16At(body, 2)
	if !ok1 || !ok2 {
		return "", false
	}
	hello, ok := take(body, 4, high<<16|low)
	if !ok {
		return "", false
	}
	// Version (2), random (32), session id, cipher suites, compression methods, extensions.
	at := 34
	n, ok := byteAt(hello, at)
	if !ok {
		return "", false
	}
	at += 1 + n
	if n, ok = u16At(hello, at); !ok {
		return "", false
	}
	at += 2 + n
	if n, ok = byteAt(hello, at); !ok {
		return "", false
	}
	at += 1 + n
	if n, ok = u16At(hello, at); !ok {
		return "", false
	}
	extensions, ok := take(hello, at+2, n)
	if !ok {
		return "", false
	}
	at = 0
	for at+4 <= len(extensions) {
		kind, _ := u16At(extensions, at)
		size, _ := u16At(extensions, at+2)
		data, ok := take(extensions, at+4, size)
		if !ok {
			return "", false
		}
		at += 4 + len(data)
		if kind != 0 {
			continue
		}
		// server_name: list length, then entries of type (0 = host name), length, name.
		listLength, ok := u16At(data, 0)
		if !ok {
			return "", false
		}
		list, ok := take(data, 2, listLength)
		if !ok || len(list) == 0 || list[0] != 0 {
			return "", false
		}
		nameLength, ok := u16At(list, 1)
		if !ok {
			return "", false
		}
		name, ok := take(list, 3, nameLength)
		if !ok || !utf8.Valid(name) {
			return "", false
		}
		return strings.ToLower(strings.TrimRight(string(name), ".")), true
	}
	return "", false
}

// readRecord reads the first TLS record (after early, the bytes that came with the head) and any bytes after it.
func readRecord(conn net.Conn, early []byte) ([]byte, error) {
	buffer := early
	chunk := make([]byte, 4096)
	for {
		if len(buffer) > 0 && buffer[0] != 22 {
			return nil, errors.New("not a TLS handshake")
		}
		if len(buffer) >= 5 {
			length := int(buffer[3])<<8 | int(buffer[4])
			if length > recordMax {
				return nil, errors.New("TLS record too large")
			}
			if len(buffer) >= 5+length {
				return buffer, nil
			}
		}
		n, err := conn.Read(chunk)
		if n == 0 && err != nil {
			return nil, err
		}
		buffer = append(buffer, chunk[:n]...)
	}
}

// ---------------------------------------------------------------------------------------------
// The proxy.

type proxy struct {
	config Config
	dialer Dialer
	http   *http.Client
	calls  *calls
}

// outcome is what became of an allowed connection.
type outcome struct {
	up, down uint64
	blocked  string
}

// Serve serves the proxy on listener until ctx ends.
func Serve(ctx context.Context, config Config, dialer Dialer, listener net.Listener) error {
	p := &proxy{config: config, dialer: dialer,
		http:  &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: nil}},
		calls: &calls{byID: map[id.ID]*call{}, files: config.CallsDir}}
	go func() {
		ticker := time.NewTicker(sweepEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				p.calls.sweep()
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()
	slots := make(chan struct{}, maxConnections)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			slog.Warn("egress proxy accept", "error", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			defer conn.Close()
			p.handle(ctx, conn)
		}()
	}
}

func reply(conn net.Conn, status string, body map[string]any) {
	raw, _ := json.Marshal(body)
	challenge := ""
	if strings.HasPrefix(status, "407") {
		challenge = "Proxy-Authenticate: Basic realm=\"orbit-sandbox\"\r\n"
	}
	_, _ = fmt.Fprintf(conn, "HTTP/1.1 %s\r\n%sContent-Type: application/json\r\nContent-Length: %d\r\n"+
		"Connection: close\r\n\r\n%s", status, challenge, len(raw), raw)
	closeWrite(conn)
}

func closeWrite(conn net.Conn) {
	if tcp, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = tcp.CloseWrite()
	}
}

var established = []byte("HTTP/1.1 200 Connection established\r\n\r\n")

func peerAddr(conn net.Conn) netip.Addr {
	if address, err := netip.ParseAddrPort(conn.RemoteAddr().String()); err == nil {
		return address.Addr().Unmap()
	}
	return netip.Addr{}
}

func (p *proxy) handle(ctx context.Context, client net.Conn) {
	if tcp, ok := client.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	_ = client.SetReadDeadline(time.Now().Add(headTimeout))
	h, early, err := readHead(client)
	if err != nil {
		return
	}
	_ = client.SetReadDeadline(time.Time{})
	refused := map[string]any{"error": "proxy_auth_required"}
	callID, password, ok := credentials(h)
	if !ok {
		reply(client, "407 Proxy Authentication Required", refused)
		return
	}
	peer := peerAddr(client)
	if !p.knownCall(callID, password, peer) {
		slog.Warn("egress proxy: no running call with this password at this address", "call", callID, "peer", peer)
		reply(client, "407 Proxy Authentication Required", refused)
		return
	}
	t, ok := targetOf(h)
	if !ok {
		reply(client, "405 Method Not Allowed", map[string]any{"error": "connect_only", "detail": "Only HTTPS through CONNECT."})
		return
	}
	// Orbit traffic is not egress: no byte cap, but it ends with the call too.
	maxBytes := p.config.CallMaxBytes
	if t.orbit {
		maxBytes = ^uint64(0)
	}
	c, reason := p.calls.open(callID, p.config.CallMaxConnections, maxBytes)
	if c == nil {
		reply(client, "403 Forbidden", map[string]any{"error": "egress_limit", "detail": reason})
		return
	}
	defer c.open.Add(-1)
	if t.orbit {
		p.orbit(client, h, early, c, peer)
		return
	}
	p.connect(ctx, client, early, c, callID, password, t.host, t.port)
}

// knownCall tells whether a running call's file names this password and the peer's address.
func (p *proxy) knownCall(callID id.ID, password string, peer netip.Addr) bool {
	raw, err := os.ReadFile(filepath.Join(p.config.CallsDir, callID.String()))
	if err != nil {
		return false
	}
	var file callFile
	if json.Unmarshal(raw, &file) != nil {
		return false
	}
	address, err := netip.ParseAddr(file.Addr)
	if err != nil || address.Zone() != "" {
		return false
	}
	sum := sha256.Sum256([]byte(password))
	given := hex.EncodeToString(sum[:])
	passwordOK := subtle.ConstantTimeCompare([]byte(given), []byte(strings.ToLower(file.PasswordSHA256))) == 1
	return passwordOK && peer == address.Unmap()
}

// orbit passes one request to Orbit: the cleaned head, exactly its body, then Orbit's answer until it closes (or the
// call ends).
func (p *proxy) orbit(client net.Conn, h *head, early []byte, c *call, sandbox netip.Addr) {
	if !agentBearer(h) {
		reply(client, "401 Unauthorized", map[string]any{"error": "agent_token_required",
			"detail": "Send Authorization: Bearer $ORBIT_TOKEN."})
		return
	}
	length, ok := bodyLength(h)
	if !ok {
		reply(client, "411 Length Required", map[string]any{"error": "length_required",
			"detail": "Send a Content-Length body, not chunked."})
		return
	}
	upstream, err := net.DialTimeout("tcp", p.config.OrbitInternal, connectTimeout)
	if err != nil {
		reply(client, "502 Bad Gateway", map[string]any{"error": "orbit_unavailable"})
		return
	}
	defer upstream.Close()
	if tcp, ok := upstream.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	// Bytes past the body (a second, pipelined request) never reach Orbit.
	if uint64(len(early)) > length {
		early = early[:length]
	}
	rest := length - uint64(len(early))
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := upstream.Write(orbitRequest(h, sandbox)); err != nil {
			return
		}
		if _, err := upstream.Write(early); err != nil {
			return
		}
		_, _ = io.Copy(upstream, io.LimitReader(client, int64(min(rest, uint64(1<<62)))))
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(client, upstream)
	}()
	waitOrEnd(&wg, c, client, upstream)
}

// waitOrEnd waits for wg, or closes both connections when the call ends first (which ends the copies).
func waitOrEnd(wg *sync.WaitGroup, c *call, conns ...net.Conn) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-c.ended:
		for _, conn := range conns {
			_ = conn.Close()
		}
		<-done
	}
}

func (p *proxy) connect(ctx context.Context, client net.Conn, early []byte, c *call, callID id.ID, password,
	host string, port uint16) {
	answer, status := p.check(ctx, callID, password, host, port)
	switch status {
	case checkUnknown:
		reply(client, "407 Proxy Authentication Required", map[string]any{"error": "proxy_auth_required"})
		return
	case checkUnavailable:
		reply(client, "503 Service Unavailable", map[string]any{"error": "egress_unavailable",
			"detail": "Orbit did not answer; try again."})
		return
	}
	named := host
	if value, ok := answer["host"].(string); ok {
		named = value
	}
	switch decision, _ := answer["decision"].(string); decision {
	case "allow":
	case "ask":
		reply(client, "403 Forbidden", map[string]any{"error": "egress_approval_required", "host": named, "port": port})
		return
	default:
		reply(client, "403 Forbidden", map[string]any{"error": "egress_denied", "host": named, "port": port,
			"reason": answer["reason"]})
		return
	}
	logID, ok1 := answer["log_id"].(string)
	checked, ok2 := answer["host"].(string)
	if !ok1 || !ok2 {
		reply(client, "503 Service Unavailable", map[string]any{"error": "egress_unavailable"})
		return
	}
	started := time.Now()
	result := p.tunnel(ctx, client, early, c, checked, port)
	if result.blocked != "" {
		slog.Warn("egress proxy: blocked after the yes", "call", callID, "host", checked, "reason", result.blocked)
	}
	p.report(ctx, logID, callID, result, time.Since(started))
}

const (
	checkAnswer = iota
	// checkUnknown: no such running call, or a wrong password.
	checkUnknown
	checkUnavailable
)

func (p *proxy) post(ctx context.Context, path string, body any) (*http.Response, error) {
	raw, _ := json.Marshal(body)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.config.OrbitURL+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+p.config.ServiceToken)
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("Content-Type", "application/json")
	return p.http.Do(request)
}

func (p *proxy) check(ctx context.Context, callID id.ID, password, host string, port uint16) (map[string]any, int) {
	response, err := p.post(ctx, "/api/internal/agent/egress/check",
		map[string]any{"call_id": callID, "proxy_password": password, "host": host, "port": port})
	if err != nil {
		slog.Warn("egress proxy: Orbit's check failed", "error", err)
		return nil, checkUnavailable
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode >= 200 && response.StatusCode < 300:
		var answer map[string]any
		if json.NewDecoder(response.Body).Decode(&answer) != nil || answer == nil {
			return nil, checkUnavailable
		}
		return answer, checkAnswer
	case response.StatusCode == http.StatusForbidden:
		return nil, checkUnknown
	default:
		slog.Warn("egress proxy: Orbit's check failed", "status", response.StatusCode)
		return nil, checkUnavailable
	}
}

// tunnel runs after Orbit's yes: resolve, refuse non-public addresses, connect to a checked address, check the SNI,
// relay.
func (p *proxy) tunnel(ctx context.Context, client net.Conn, early []byte, c *call, host string, port uint16) outcome {
	resolveCtx, cancel := context.WithTimeout(ctx, resolveTimeout)
	addresses, err := p.dialer.Resolve(resolveCtx, host, port)
	cancel()
	if err != nil || len(addresses) == 0 {
		reply(client, "502 Bad Gateway", map[string]any{"error": "egress_unresolved", "host": host})
		return outcome{}
	}
	for _, address := range addresses {
		if !files.IsPublicIP(address.Addr()) {
			const reason = "the host has a non-public address"
			reply(client, "403 Forbidden", map[string]any{"error": "egress_blocked", "host": host, "reason": reason})
			return outcome{blocked: reason}
		}
	}
	var upstream net.Conn
	for i, address := range addresses {
		if i == 4 {
			break
		}
		connectCtx, cancel := context.WithTimeout(ctx, connectTimeout)
		conn, err := p.dialer.Connect(connectCtx, address)
		cancel()
		if err == nil {
			upstream = conn
			break
		}
	}
	if upstream == nil {
		reply(client, "502 Bad Gateway", map[string]any{"error": "egress_connect_failed", "host": host})
		return outcome{}
	}
	defer upstream.Close()
	if tcp, ok := upstream.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	if _, err := client.Write(established); err != nil {
		return outcome{}
	}
	type read struct {
		hello []byte
		err   error
	}
	got := make(chan read, 1)
	_ = client.SetReadDeadline(time.Now().Add(helloTimeout))
	go func() {
		hello, err := readRecord(client, early)
		got <- read{hello, err}
	}()
	var hello []byte
	select {
	case r := <-got:
		if r.err != nil {
			return outcome{blocked: "no TLS ClientHello"}
		}
		hello = r.hello
	case <-c.ended:
		_ = client.Close()
		return outcome{}
	}
	_ = client.SetReadDeadline(time.Time{})
	if sni, ok := ClientHelloSNI(hello); !ok || sni != host {
		return outcome{blocked: "the TLS server name (SNI) is missing or not the host"}
	}
	sent := uint64(len(hello))
	c.bytes.Add(sent)
	if _, err := upstream.Write(hello); err != nil {
		return outcome{up: sent}
	}
	up, down := relay(client, upstream, c, p.config.CallMaxBytes)
	return outcome{up: up + sent, down: down}
}

func (p *proxy) report(ctx context.Context, logID string, callID id.ID, result outcome, elapsed time.Duration) {
	var blocked any
	if result.blocked != "" {
		blocked = result.blocked
	}
	response, err := p.post(ctx, "/api/internal/agent/egress/done", map[string]any{"log_id": logID, "call_id": callID,
		"bytes_up": result.up, "bytes_down": result.down, "duration_ms": elapsed.Milliseconds(), "blocked": blocked})
	if err == nil {
		_ = response.Body.Close()
	}
	if err != nil || response.StatusCode < 200 || response.StatusCode >= 300 {
		slog.Warn("egress proxy: the byte report failed", "call", callID)
	}
}

// relay copies both ways until both sides close, the call ends, or the call's bytes pass limit. It returns the bytes
// sent up and down.
func relay(client, upstream net.Conn, c *call, limit uint64) (uint64, uint64) {
	var up, down atomic.Uint64
	var wg sync.WaitGroup
	var failed sync.Once
	stop := func() {
		failed.Do(func() {
			_ = client.Close()
			_ = upstream.Close()
		})
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		if pump(client, upstream, &up, c, limit) != nil {
			stop()
		}
	}()
	go func() {
		defer wg.Done()
		if pump(upstream, client, &down, c, limit) != nil {
			stop()
		}
	}()
	waitOrEnd(&wg, c, client, upstream)
	return up.Load(), down.Load()
}

var errBytesUsedUp = errors.New("the call's egress bytes are used up")

func pump(from, to net.Conn, counter *atomic.Uint64, c *call, limit uint64) error {
	buffer := make([]byte, 16*1024)
	for {
		n, err := from.Read(buffer)
		if n > 0 {
			size := uint64(n)
			if c.bytes.Add(size) > limit {
				return errBytesUsedUp
			}
			if _, werr := to.Write(buffer[:n]); werr != nil {
				return werr
			}
			counter.Add(size)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				closeWrite(to)
				return nil
			}
			return err
		}
	}
}
