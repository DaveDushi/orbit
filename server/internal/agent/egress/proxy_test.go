package egress

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// hello is a ClientHello record with the given SNI extension (or none).
func hello(sni string) []byte {
	var extensions []byte
	// An unrelated extension first (supported_versions).
	extensions = append(extensions, 0x00, 0x2b, 0x00, 0x03, 0x02, 0x03, 0x04)
	if sni != "" {
		entry := 3 + len(sni)
		extensions = append(extensions, 0x00, 0x00)
		extensions = binary.BigEndian.AppendUint16(extensions, uint16(entry+2))
		extensions = binary.BigEndian.AppendUint16(extensions, uint16(entry))
		extensions = append(extensions, 0)
		extensions = binary.BigEndian.AppendUint16(extensions, uint16(len(sni)))
		extensions = append(extensions, sni...)
	}
	body := []byte{0x03, 0x03}
	body = append(body, make([]byte, 32)...)
	body = append(body, 4, 1, 2, 3, 4)    // session id
	body = append(body, 0, 2, 0x13, 0x01) // one cipher suite
	body = append(body, 1, 0)             // null compression
	body = binary.BigEndian.AppendUint16(body, uint16(len(extensions)))
	body = append(body, extensions...)
	handshake := []byte{1, 0}
	handshake = binary.BigEndian.AppendUint16(handshake, uint16(len(body)))
	handshake = append(handshake, body...)
	record := []byte{22, 3, 1}
	record = binary.BigEndian.AppendUint16(record, uint16(len(handshake)))
	return append(record, handshake...)
}

func TestTheServerNameComesFromAWholeClientHelloOnly(t *testing.T) {
	if got, ok := ClientHelloSNI(hello("API.Example.com.")); !ok || got != "api.example.com" {
		t.Fatalf("sni = %q %v", got, ok)
	}
	if _, ok := ClientHelloSNI(hello("")); ok {
		t.Fatal("no SNI extension")
	}
	whole := hello("api.example.com")
	for _, cut := range []int{0, 5, 20, len(whole) - 1} {
		if _, ok := ClientHelloSNI(whole[:cut]); ok {
			t.Fatalf("cut at %d", cut)
		}
	}
	notHandshake := append([]byte(nil), whole...)
	notHandshake[0] = 23
	if _, ok := ClientHelloSNI(notHandshake); ok {
		t.Fatal("not a handshake")
	}
	if _, ok := ClientHelloSNI([]byte("GET / HTTP/1.1\r\n\r\n")); ok {
		t.Fatal("plain HTTP")
	}
}

func mustHead(t *testing.T, raw string) *head {
	t.Helper()
	h := parseHead([]byte(raw))
	if h == nil {
		t.Fatalf("parseHead(%q) = nil", raw)
	}
	return h
}

func TestOnlyConnectAndPlainRequestsToOrbitInternalPass(t *testing.T) {
	headOf := func(line string) *head { return mustHead(t, line+"\r\nHost: x") }
	if got, ok := targetOf(headOf("CONNECT api.example.com:443 HTTP/1.1")); !ok || got != (target{host: "api.example.com", port: 443}) {
		t.Fatalf("connect: %+v %v", got, ok)
	}
	// A raw tunnel to Orbit is an egress request (Orbit denies it); plain HTTP is one cleaned request.
	if got, ok := targetOf(headOf("CONNECT Orbit.Internal:80 HTTP/1.1")); !ok || got != (target{host: "Orbit.Internal", port: 80}) {
		t.Fatalf("connect orbit: %+v %v", got, ok)
	}
	if got, ok := targetOf(headOf("GET http://orbit.internal/api/v1/me HTTP/1.1")); !ok || !got.orbit {
		t.Fatalf("orbit: %+v %v", got, ok)
	}
	for _, refused := range []string{
		"GET http://example.com/ HTTP/1.1",
		"GET http://orbit.internal@example.com/ HTTP/1.1",
		"GET http://orbit.internal.example.com/ HTTP/1.1",
		"GET http://orbit.internal:8000/ HTTP/1.1",
		"GET / HTTP/1.1",
		"CONNECT api.example.com HTTP/1.1",
	} {
		if _, ok := targetOf(headOf(refused)); ok {
			t.Fatalf("%s passed", refused)
		}
	}
	if parseHead([]byte("GET / HTTP/2\r\nHost: x")) != nil {
		t.Fatal("HTTP/2 head parsed")
	}
}

func TestARequestToOrbitCarriesTheProxysForwardingHeadersOnly(t *testing.T) {
	h := mustHead(t, "POST http://orbit.internal?x=1 HTTP/1.1\r\nHost: orbit.internal\r\nProxy-Authorization: Basic abc\r\n"+
		"Proxy-Connection: keep-alive\r\nConnection: keep-alive, Upgrade\r\nUpgrade: websocket\r\n"+
		"X-Forwarded-For: 1.2.3.4\r\nx-forwarded-proto: http\r\nForwarded: for=1.2.3.4\r\nX-Real-IP: 1.2.3.4\r\n"+
		"Authorization: Bearer t\r\nContent-Length: 2")
	got := string(orbitRequest(h, netip.MustParseAddr("10.201.3.2")))
	want := "POST /?x=1 HTTP/1.1\r\nHost: orbit.internal\r\nAuthorization: Bearer t\r\nContent-Length: 2\r\n" +
		"X-Forwarded-For: 10.201.3.2\r\nX-Forwarded-Proto: https\r\nConnection: close\r\n\r\n"
	if got != want {
		t.Fatalf("request:\n%q\nwant\n%q", got, want)
	}
	if n, ok := bodyLength(h); !ok || n != 2 {
		t.Fatalf("length %d %v", n, ok)
	}
}

func TestARequestToOrbitNeedsOnePlainBodyLength(t *testing.T) {
	length := func(headers string) (uint64, bool) {
		return bodyLength(mustHead(t, "POST / HTTP/1.1\r\n"+headers))
	}
	for headers, want := range map[string]int64{
		"Host: x": 0, "Content-Length: 10": 10, "Transfer-Encoding: chunked": -1,
		"Content-Length: 10\r\nTransfer-Encoding: chunked": -1, "Content-Length: 10\r\nContent-Length: 10": -1,
		"Content-Length: -1": -1,
	} {
		n, ok := length(headers)
		if want < 0 && ok || want >= 0 && (!ok || int64(n) != want) {
			t.Fatalf("%q: %d %v, want %d", headers, n, ok, want)
		}
	}
}

func TestOnlyRequestsWithAnAgentBearerGoToOrbitAndWithoutCookies(t *testing.T) {
	headOf := func(headers string) *head {
		return mustHead(t, "POST http://orbit.internal/api/v1/auth/register HTTP/1.1\r\n"+headers)
	}
	for _, allowed := range []string{"Authorization: Bearer orbit-agent.abc", "authorization: bearer orbit-agent.abc"} {
		if !agentBearer(headOf(allowed)) {
			t.Fatalf("%s refused", allowed)
		}
	}
	for _, refused := range []string{"Host: x", "Authorization: Bearer abc", "Authorization: Basic b3JiaXQtYWdlbnQuYWJj",
		"Cookie: __Host-orbit_session=orbit-agent.abc", "Authorization: orbit-agent.abc"} {
		if agentBearer(headOf(refused)) {
			t.Fatalf("%s passed", refused)
		}
	}
	request := string(orbitRequest(headOf("Authorization: Bearer orbit-agent.abc\r\nCookie: a=b"), netip.MustParseAddr("10.201.3.2")))
	if strings.Contains(strings.ToLower(request), "cookie") {
		t.Fatal(request)
	}
}

func TestABareLineBreakCannotSmuggleAHeaderToOrbit(t *testing.T) {
	// Orbit's parser ends a line at a bare LF too: these would reach it as a second X-Forwarded-For or a
	// Transfer-Encoding that the proxy never saw.
	for _, raw := range []string{
		"GET http://orbit.internal/ HTTP/1.1\r\nHost: x\nX-Forwarded-For: 1.2.3.4",
		"GET http://orbit.internal/ HTTP/1.1\r\nX-A: 1\nTransfer-Encoding: chunked\r\nHost: x",
		"GET http://orbit.internal/ HTTP/1.1\r\nX-A: 1\rX-Forwarded-For: 1.2.3.4",
		"GET http://orbit.internal/ HTTP/1.1\nX-Forwarded-For: 1.2.3.4\r\nHost: x",
		"GET http://orbit.internal/ HTTP/1.1\r\nX-A: 1\x00\r\nHost: x",
	} {
		if parseHead([]byte(raw)) != nil {
			t.Fatalf("%q parsed", raw)
		}
	}
	if parseHead([]byte("GET http://orbit.internal/ HTTP/1.1\r\nUser-Agent: a\tb\r\nHost: x")) == nil {
		t.Fatal("a tab is allowed")
	}
}

// ---------------------------------------------------------------------------------------------
// The proxy end to end: a fake Orbit, a fake dialer (public names to a local "server"), a call file.

type fakeDialer struct {
	mu      sync.Mutex
	lookups int
	names   map[string][]netip.AddrPort
	server  string // where every public address connects
}

func (d *fakeDialer) Resolve(_ context.Context, host string, port uint16) ([]netip.AddrPort, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lookups++
	addresses, ok := d.names[host]
	if !ok {
		return nil, fmt.Errorf("no such host %s", host)
	}
	return addresses, nil
}

func (d *fakeDialer) Connect(ctx context.Context, _ netip.AddrPort) (net.Conn, error) {
	var dialer net.Dialer
	return dialer.DialContext(ctx, "tcp", d.server)
}

type fakeOrbit struct {
	mu      sync.Mutex
	checks  []map[string]any
	reports []map[string]any
	answers map[string]map[string]any // by host
	paths   []string
	headers []http.Header
}

func (o *fakeOrbit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if strings.HasPrefix(r.URL.Path, "/api/internal/agent/egress/") {
		if r.Header.Get("Authorization") != "Bearer service-token-0123456789abcdef0123456789" ||
			r.Header.Get("X-Forwarded-Proto") != "https" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path == "/api/internal/agent/egress/done" {
			o.reports = append(o.reports, body)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		o.checks = append(o.checks, body)
		if body["proxy_password"] != "pw" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		answer, ok := o.answers[body["host"].(string)]
		if !ok {
			answer = map[string]any{"decision": "deny", "host": body["host"], "reason": "not allowed"}
		}
		_ = json.NewEncoder(w).Encode(answer)
		return
	}
	// orbit.internal traffic.
	o.paths = append(o.paths, r.Method+" "+r.URL.RequestURI())
	o.headers = append(o.headers, r.Header.Clone())
	body, _ := io.ReadAll(r.Body)
	_, _ = w.Write([]byte("orbit:" + string(body)))
}

type rig struct {
	addr    string
	orbit   *fakeOrbit
	dialer  *fakeDialer
	callID  id.ID
	callDir string
	server  net.Listener
}

func newRig(t *testing.T, maxBytes uint64) *rig {
	t.Helper()
	orbit := &fakeOrbit{answers: map[string]map[string]any{
		"api.example.com": {"decision": "allow", "host": "api.example.com", "log_id": "log-1"},
		"ask.example.com": {"decision": "ask", "host": "ask.example.com"},
		"lan.example.com": {"decision": "allow", "host": "lan.example.com", "log_id": "log-2"},
	}}
	orbitServer := httptest.NewServer(orbit)
	t.Cleanup(orbitServer.Close)
	// The "remote" server: answers the ClientHello bytes with "pong:" and the bytes it got.
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() {
		for {
			conn, err := server.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				buffer := make([]byte, 64*1024)
				for {
					n, err := conn.Read(buffer)
					if n > 0 {
						_, _ = conn.Write(append([]byte("pong:"), buffer[:n]...))
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	dialer := &fakeDialer{server: server.Addr().String(), names: map[string][]netip.AddrPort{
		"api.example.com": {netip.MustParseAddrPort("93.184.216.34:443")},
		"lan.example.com": {netip.MustParseAddrPort("10.0.0.5:443")},
	}}
	callDir := t.TempDir()
	callID := id.New()
	sum := sha256.Sum256([]byte("pw"))
	file, _ := json.Marshal(map[string]string{"addr": "127.0.0.1", "password_sha256": hex.EncodeToString(sum[:])})
	if err := os.WriteFile(filepath.Join(callDir, callID.String()), file, 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	config := Config{OrbitURL: orbitServer.URL, ServiceToken: "service-token-0123456789abcdef0123456789",
		CallsDir: callDir, OrbitInternal: strings.TrimPrefix(orbitServer.URL, "http://"), CallMaxBytes: maxBytes,
		CallMaxConnections: 20}
	go func() { _ = Serve(ctx, config, dialer, listener) }()
	return &rig{addr: listener.Addr().String(), orbit: orbit, dialer: dialer, callID: callID, callDir: callDir, server: server}
}

func (r *rig) auth(password string) string {
	return "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(r.callID.String()+":"+password)) + "\r\n"
}

// send writes raw to the proxy and returns the connection and its first response line and body.
func (r *rig) send(t *testing.T, raw string) (net.Conn, *bufio.Reader, string) {
	t.Helper()
	conn, err := net.Dial("tcp", r.addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read status: %v", err)
	}
	return conn, reader, strings.TrimSpace(status)
}

func rest(reader *bufio.Reader) string {
	raw, _ := io.ReadAll(reader)
	_, body, _ := strings.Cut(string(raw), "\r\n\r\n")
	return body
}

func TestTheProxyAllowsDeniesAndReports(t *testing.T) {
	r := newRig(t, 1<<20)
	// No or wrong credentials: 407 with the challenge.
	_, reader, status := r.send(t, "CONNECT api.example.com:443 HTTP/1.1\r\n\r\n")
	if status != "HTTP/1.1 407 Proxy Authentication Required" {
		t.Fatal(status)
	}
	if body := rest(reader); body != `{"error":"proxy_auth_required"}` {
		t.Fatal(body)
	}
	if _, _, status = r.send(t, "CONNECT api.example.com:443 HTTP/1.1\r\n"+r.auth("wrong")+"\r\n"); !strings.Contains(status, "407") {
		t.Fatal(status)
	}
	// Plain HTTP elsewhere: 405.
	_, reader, status = r.send(t, "GET http://example.com/ HTTP/1.1\r\n"+r.auth("pw")+"\r\n")
	if status != "HTTP/1.1 405 Method Not Allowed" || rest(reader) != `{"detail":"Only HTTPS through CONNECT.","error":"connect_only"}` {
		t.Fatal(status)
	}
	// Denied and asked hosts: 403, no lookup.
	_, reader, status = r.send(t, "CONNECT evil.example.com:443 HTTP/1.1\r\n"+r.auth("pw")+"\r\n")
	if body := rest(reader); status != "HTTP/1.1 403 Forbidden" ||
		body != `{"error":"egress_denied","host":"evil.example.com","port":443,"reason":"not allowed"}` {
		t.Fatal(status, body)
	}
	_, reader, _ = r.send(t, "CONNECT ask.example.com:443 HTTP/1.1\r\n"+r.auth("pw")+"\r\n")
	if body := rest(reader); body != `{"error":"egress_approval_required","host":"ask.example.com","port":443}` {
		t.Fatal(body)
	}
	r.dialer.mu.Lock()
	lookups := r.dialer.lookups
	r.dialer.mu.Unlock()
	if lookups != 0 {
		t.Fatalf("%d lookups before a yes", lookups)
	}
	// An allowed host with a private address: blocked, reported.
	_, reader, status = r.send(t, "CONNECT lan.example.com:443 HTTP/1.1\r\n"+r.auth("pw")+"\r\n")
	if body := rest(reader); status != "HTTP/1.1 403 Forbidden" ||
		body != `{"error":"egress_blocked","host":"lan.example.com","reason":"the host has a non-public address"}` {
		t.Fatal(status, body)
	}
	// Allowed: 200, then a ClientHello with the host's name is relayed and counted.
	conn, reader, status := r.send(t, "CONNECT api.example.com:443 HTTP/1.1\r\n"+r.auth("pw")+"\r\n")
	if status != "HTTP/1.1 200 Connection established" {
		t.Fatal(status)
	}
	if line, _ := reader.ReadString('\n'); line != "\r\n" {
		t.Fatalf("%q", line)
	}
	record := hello("api.example.com")
	if _, err := conn.Write(record); err != nil {
		t.Fatal(err)
	}
	echo := make([]byte, len("pong:")+len(record))
	if _, err := io.ReadFull(reader, echo); err != nil || !strings.HasPrefix(string(echo), "pong:") {
		t.Fatalf("echo %q %v", echo, err)
	}
	_ = conn.(*net.TCPConn).CloseWrite()
	_, _ = io.ReadAll(reader)
	// A ClientHello for another name: blocked after the yes.
	conn, reader, _ = r.send(t, "CONNECT api.example.com:443 HTTP/1.1\r\n"+r.auth("pw")+"\r\n")
	_, _ = reader.ReadString('\n')
	_, _ = conn.Write(hello("other.example.com"))
	_, _ = io.ReadAll(reader)
	waitFor(t, func() bool { r.orbit.mu.Lock(); defer r.orbit.mu.Unlock(); return len(r.orbit.reports) == 3 })
	r.orbit.mu.Lock()
	defer r.orbit.mu.Unlock()
	blocked := []any{r.orbit.reports[0]["blocked"], r.orbit.reports[1]["blocked"], r.orbit.reports[2]["blocked"]}
	want := []any{"the host has a non-public address", nil, "the TLS server name (SNI) is missing or not the host"}
	for i := range want {
		if blocked[i] != want[i] {
			t.Fatalf("report %d blocked = %v, want %v (%v)", i, blocked[i], want[i], r.orbit.reports)
		}
	}
	if up := r.orbit.reports[1]["bytes_up"].(float64); up != float64(len(record)) {
		t.Fatalf("bytes_up %v", up)
	}
	if down := r.orbit.reports[1]["bytes_down"].(float64); down != float64(len(echo)) {
		t.Fatalf("bytes_down %v", down)
	}
	if r.orbit.reports[1]["log_id"] != "log-1" || r.orbit.reports[1]["call_id"] != r.callID.String() {
		t.Fatal(r.orbit.reports[1])
	}
	if check := r.orbit.checks[len(r.orbit.checks)-1]; check["port"] != float64(443) || check["call_id"] != r.callID.String() {
		t.Fatal(check)
	}
}

func TestOrbitInternalGetsOneCleanedRequestWithTheCallToken(t *testing.T) {
	r := newRig(t, 1<<20)
	_, reader, status := r.send(t, "POST http://orbit.internal/api/v1/x?y=1 HTTP/1.1\r\nHost: orbit.internal\r\n"+r.auth("pw")+
		"Content-Length: 5\r\n\r\n")
	if status != "HTTP/1.1 401 Unauthorized" || rest(reader) != `{"detail":"Send Authorization: Bearer $ORBIT_TOKEN.","error":"agent_token_required"}` {
		t.Fatal(status)
	}
	_, _, status = r.send(t, "POST http://orbit.internal/ HTTP/1.1\r\nHost: orbit.internal\r\n"+r.auth("pw")+
		"Authorization: Bearer orbit-agent.t\r\nTransfer-Encoding: chunked\r\n\r\n")
	if status != "HTTP/1.1 411 Length Required" {
		t.Fatal(status)
	}
	// The body, then a pipelined second request that never reaches Orbit.
	_, reader, status = r.send(t, "POST http://orbit.internal/api/v1/x?y=1 HTTP/1.1\r\nHost: orbit.internal\r\n"+r.auth("pw")+
		"Authorization: Bearer orbit-agent.t\r\nCookie: a=b\r\nX-Forwarded-For: 6.6.6.6\r\nContent-Length: 5\r\n\r\n"+
		"helloGET http://orbit.internal/second HTTP/1.1\r\n\r\n")
	if status != "HTTP/1.1 200 OK" {
		t.Fatal(status)
	}
	if body := rest(reader); body != "orbit:hello" {
		t.Fatalf("%q", body)
	}
	r.orbit.mu.Lock()
	defer r.orbit.mu.Unlock()
	if len(r.orbit.paths) != 1 || r.orbit.paths[0] != "POST /api/v1/x?y=1" {
		t.Fatal(r.orbit.paths)
	}
	got := r.orbit.headers[0]
	if got.Get("X-Forwarded-For") != "127.0.0.1" || got.Get("X-Forwarded-Proto") != "https" || got.Get("Cookie") != "" ||
		got.Get("Proxy-Authorization") != "" || got.Get("Authorization") != "Bearer orbit-agent.t" {
		t.Fatal(got)
	}
}

func TestTheCallsLimitsAndItsEnd(t *testing.T) {
	r := newRig(t, 600)
	conn, reader, status := r.send(t, "CONNECT api.example.com:443 HTTP/1.1\r\n"+r.auth("pw")+"\r\n")
	if status != "HTTP/1.1 200 Connection established" {
		t.Fatal(status)
	}
	_, _ = reader.ReadString('\n')
	_, _ = conn.Write(hello("api.example.com"))
	// The echo of the hello passes the cap of 600 bytes on the way down: the tunnel closes.
	_, _ = conn.Write(make([]byte, 400))
	_, _ = io.ReadAll(reader)
	// The call's bytes are used up: the next connection is refused.
	_, reader, status = r.send(t, "CONNECT api.example.com:443 HTTP/1.1\r\n"+r.auth("pw")+"\r\n")
	if body := rest(reader); status != "HTTP/1.1 403 Forbidden" ||
		body != `{"detail":"the call's egress bytes are used up","error":"egress_limit"}` {
		t.Fatal(status, body)
	}
	// The call ends (its file is gone): a password of an ended call gets 407.
	if err := os.Remove(filepath.Join(r.callDir, r.callID.String())); err != nil {
		t.Fatal(err)
	}
	if _, _, status = r.send(t, "CONNECT api.example.com:443 HTTP/1.1\r\n"+r.auth("pw")+"\r\n"); !strings.Contains(status, "407") {
		t.Fatal(status)
	}
}

func TestAnOpenTunnelClosesWhenTheCallEnds(t *testing.T) {
	r := newRig(t, 1<<20)
	conn, reader, _ := r.send(t, "CONNECT api.example.com:443 HTTP/1.1\r\n"+r.auth("pw")+"\r\n")
	_, _ = reader.ReadString('\n')
	_, _ = conn.Write(hello("api.example.com"))
	if err := os.Remove(filepath.Join(r.callDir, r.callID.String())); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_, _ = io.ReadAll(reader)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the tunnel stayed open after the call ended")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out")
}
