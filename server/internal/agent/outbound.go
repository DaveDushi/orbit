package agent

// Orbit's calls to tools outside Orbit for the agent: a remote MCP server (Streamable HTTP)
// or an HTTP API. Only HTTPS to public addresses: every address a host name resolves to must be public, IP literals
// are checked, redirects are not followed and no proxy is used. Answers are cut at a size limit and every call has a
// timeout. Hosts in ORBIT_AGENT_INTEGRATION_TEST_HOSTS skip the address check and may use plain HTTP: for local
// tests only, never in production.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

const (
	outboundTimeout        = 30 * time.Second
	outboundConnectTimeout = 5 * time.Second
	// maxResponseBytes is the most Orbit reads of one answer, unless a limit below applies.
	maxResponseBytes = 1024 * 1024
	// maxMCPListBytes: an MCP server's tools/list (many tools with large schemas).
	maxMCPListBytes = 16 * 1024 * 1024
	// maxMCPCallBytes: an MCP tools/call (a generated image or video can come back as base64).
	maxMCPCallBytes = 32 * 1024 * 1024
	// maxMCPResourceBytes: an MCP resources/read of an app's HTML (mcp_apps.go): its limit, base64 and JSON around it.
	maxMCPResourceBytes = 4 * 1024 * 1024
	// mcpProtocolVersion is the legacy version Orbit offers in an initialize handshake.
	mcpProtocolVersion = "2025-06-18"
	// mcpUnsupportedVersion is the JSON-RPC code of UnsupportedProtocolVersionError (2026-07-28).
	mcpUnsupportedVersion = -32022
	// cargoVersion is the version in the user agent and the MCP client info; it is fixed, so remote servers see
	// one client across releases.
	cargoVersion = "0.1.0"
)

// mcpModernVersions are the modern (stateless) MCP versions Orbit speaks, newest first.
var mcpModernVersions = []string{"2026-07-28"}

// Outbound error kinds.
type outboundKind int

const (
	outRefused outboundKind = iota
	outNetwork
	outStatus
	outTooLarge
	outProtocol
	outRemote
	outToken
	outTokenWorkedAPIRefused
	outReconnect
)

// OutboundError is why a call outside Orbit failed. Its text never holds a secret or a body.
type OutboundError struct {
	kind   outboundKind
	text   string
	status int
	// rpcCode and supported are a JSON-RPC error's code and, for an unsupported version, the server's versions.
	rpcCode   int
	supported []string
}

func (e *OutboundError) Error() string {
	switch e.kind {
	case outNetwork:
		return "the service could not be reached: " + e.text
	case outStatus:
		return "the service answered HTTP " + strconv.Itoa(e.status)
	case outTooLarge:
		return fmt.Sprintf("the answer is larger than %d MiB", e.status/(1024*1024))
	case outProtocol:
		return "the MCP server answered in an unexpected way: " + e.text
	case outRemote:
		return "the MCP server returned an error: " + e.text
	case outToken:
		return "the token request failed: " + e.text
	case outTokenWorkedAPIRefused:
		return "the token request worked, but the API refused the test request with HTTP " + strconv.Itoa(e.status)
	case outReconnect:
		return "the sign-in to this service has ended: an owner or admin must click Reconnect in Settings → Connectors"
	}
	return e.text
}

func refusedOut(text string) *OutboundError { return &OutboundError{kind: outRefused, text: text} }
func statusOut(status int) *OutboundError   { return &OutboundError{kind: outStatus, status: status} }
func tokenOut(text string) *OutboundError   { return &OutboundError{kind: outToken, text: text} }
func protocolOut(text string) *OutboundError {
	return &OutboundError{kind: outProtocol, text: text}
}

// isStatus reports whether err is an answer with HTTP status.
func isStatus(err error, status int) bool {
	var out *OutboundError
	return errors.As(err, &out) && out.kind == outStatus && out.status == status
}

// TestHosts are the hosts that skip the address check (lower case, no port).
type TestHosts []string

// TestHostsFromEnv is ORBIT_AGENT_INTEGRATION_TEST_HOSTS: a comma-separated list of host names or IPs.
func TestHostsFromEnv() TestHosts {
	var hosts TestHosts
	for _, host := range strings.Split(os.Getenv("ORBIT_AGENT_INTEGRATION_TEST_HOSTS"), ",") {
		if host = strings.TrimSpace(host); host != "" {
			hosts = append(hosts, strings.ToLower(host))
		}
	}
	if len(hosts) > 0 {
		slog.Warn("ORBIT_AGENT_INTEGRATION_TEST_HOSTS is set: agent integrations may reach these hosts over plain "+
			"HTTP and on local addresses. Never set it in production.", "hosts", []string(hosts))
	}
	return hosts
}

func (t TestHosts) contains(host string) bool {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	for _, allowed := range t {
		if strings.EqualFold(allowed, host) {
			return true
		}
	}
	return false
}

// urlString writes u in the WHATWG URL serialization, which stored integration URLs use: lowercase
// scheme and host, the scheme's default port dropped, an empty path as "/".
func urlString(u *url.URL) string {
	copied := *u
	copied.Scheme = strings.ToLower(copied.Scheme)
	host := strings.ToLower(copied.Hostname())
	port := copied.Port()
	if (copied.Scheme == "https" && port == "443") || (copied.Scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	copied.Host = host
	if copied.Path == "" && copied.RawPath == "" {
		copied.Path = "/"
	}
	return copied.String()
}

// parseURL is an absolute URL with a scheme and a host.
func parseURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Opaque != "" {
		return nil, errors.New("not a URL")
	}
	return parsed, nil
}

// CheckURL checks a URL an admin entered: HTTPS (HTTP only for test hosts), no user name or password, no fragment,
// and an IP literal must be public. Host names are checked when they resolve.
func CheckURL(raw string, testHosts TestHosts) (*url.URL, error) {
	parsed, err := parseURL(raw)
	if err != nil {
		return nil, refusedOut("The URL is not valid.")
	}
	host := parsed.Hostname()
	if host == "" {
		return nil, refusedOut("The URL has no host.")
	}
	test := testHosts.contains(host)
	switch strings.ToLower(parsed.Scheme) {
	case "https":
	case "http":
		if !test {
			return nil, refusedOut("The URL must start with https://.")
		}
	default:
		return nil, refusedOut("The URL must start with https://.")
	}
	if parsed.User != nil {
		return nil, refusedOut("Put credentials in the secret, not in the URL.")
	}
	if parsed.Fragment != "" || strings.HasSuffix(raw, "#") {
		return nil, refusedOut("The URL must not have a #fragment.")
	}
	if ip, err := netip.ParseAddr(host); err == nil && !test && !files.IsPublicIP(ip.Unmap()) {
		return nil, refusedOut("The URL points to a local or private address.")
	}
	return parsed, nil
}

// formEncode is the application/x-www-form-urlencoded byte serializer of the URL standard (space as '+', the
// unreserved set of that algorithm, not url.QueryEscape's).
func formEncode(value string) string {
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '*', c == '-', c == '.', c == '_':
			out.WriteByte(c)
		case c == ' ':
			out.WriteByte('+')
		default:
			fmt.Fprintf(&out, "%%%02X", c)
		}
	}
	return out.String()
}

// formBody is the pairs as a form body, in their order.
func formBody(pairs [][2]string) string {
	parts := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		parts = append(parts, formEncode(pair[0])+"="+formEncode(pair[1]))
	}
	return strings.Join(parts, "&")
}

// JoinAPIURL is base joined with the agent's path and query, only when the result stays below base: same scheme,
// host and port, and a path that starts with the base path. Paths with `..` or `.` segments, encoded `.`, `/` or
// `\`, a scheme, `//`, `?` or `#` are refused before joining.
func JoinAPIURL(base *url.URL, path string, query [][2]string) (*url.URL, error) {
	refuse := refusedOut("The path must stay below the API's base URL.")
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || len(path) > 2_048 {
		return nil, refuse
	}
	lower := strings.ToLower(path)
	if strings.ContainsAny(path, "?#\\") || strings.ContainsFunc(path, unicode.IsControl) ||
		strings.Contains(lower, "://") {
		return nil, refuse
	}
	for _, encoded := range []string{"%2e", "%2f", "%5c", "%00"} {
		if strings.Contains(lower, encoded) {
			return nil, refuse
		}
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == ".." || segment == "." {
			return nil, refuse
		}
	}
	basePath := strings.TrimRight(base.Path, "/")
	joined := *base
	joined.RawQuery, joined.Fragment, joined.RawFragment = "", "", ""
	// The path as given: its %XX escapes stay, other characters are escaped as the url crate does.
	unescaped, err := url.PathUnescape(path)
	if err != nil {
		return nil, refuse
	}
	joined.Path = basePath + unescaped
	joined.RawPath = basePath + path
	if joined.EscapedPath() != joined.RawPath {
		joined.RawPath = ""
	}
	if len(query) > 0 {
		joined.RawQuery = formBody(query)
	}
	if joined.Scheme != base.Scheme || !strings.EqualFold(joined.Host, base.Host) {
		return nil, refuse
	}
	return &joined, nil
}

// guardedDial resolves the host and refuses it when any of its addresses is not public (test hosts excepted).
func guardedDial(testHosts TestHosts) func(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: outboundConnectTimeout}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(addresses) == 0 {
			return nil, errors.New("the host has no address")
		}
		if !testHosts.contains(host) {
			for _, ip := range addresses {
				if !files.IsPublicIP(ip.Unmap()) {
					return nil, errors.New("the host resolves to a local or private address")
				}
			}
		}
		var last error
		for _, ip := range addresses {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
}

// Credential is the credential header of one integration, opened just for the call.
type Credential struct {
	Name  string
	Value string
}

// APIAnswer is the answer of an HTTP API, as the agent gets it.
type APIAnswer struct {
	Status      int     `json:"status"`
	ContentType *string `json:"content_type"`
	// JSON when the answer is JSON, else text (cut at the size limit).
	Body      any  `json:"body"`
	Truncated bool `json:"truncated"`
}

// Outbound is the HTTP client of the agent's integrations.
type Outbound struct {
	client    *http.Client
	testHosts TestHosts
	// eras is what each MCP server URL speaks (mcpEra), learned at its first answer.
	eras sync.Map
}

// NewOutbound is the guarded client.
func NewOutbound(testHosts TestHosts) *Outbound {
	transport := &http.Transport{
		// A proxy would resolve the host itself, past the address check.
		Proxy:               nil,
		DialContext:         guardedDial(testHosts),
		TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	return &Outbound{
		client: &http.Client{Transport: transport, Timeout: outboundTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		testHosts: testHosts,
	}
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c <= ' ' || c >= 127 || strings.IndexByte("\"(),/:;<=>?@[\\]{}", c) >= 0 {
			return false
		}
	}
	return true
}

func validHeaderValue(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < ' ' && c != '\t') || c == 127 {
			return false
		}
	}
	return true
}

func (o *Outbound) request(ctx context.Context, method, target string, body io.Reader, credential *Credential) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, refusedOut("The URL is not valid.")
	}
	request.Header.Set("User-Agent", "Orbit-Agent/"+cargoVersion)
	if credential != nil {
		if !validHeaderName(credential.Name) {
			return nil, refusedOut("The credential header name is not valid.")
		}
		if !validHeaderValue(credential.Value) {
			return nil, refusedOut("The credential is not a valid header value.")
		}
		request.Header.Set(credential.Name, credential.Value)
	}
	return request, nil
}

func (o *Outbound) send(request *http.Request) (*http.Response, error) {
	response, err := o.client.Do(request)
	if err != nil {
		return nil, &OutboundError{kind: outNetwork, text: networkReason(err)}
	}
	return response, nil
}

// networkReason names the reason (timeout, refused address, DNS, TLS) without the URL.
func networkReason(err error) string {
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return "timeout"
	}
	for {
		next := errors.Unwrap(err)
		if next == nil {
			break
		}
		err = next
	}
	text := err.Error()
	if len([]rune(text)) > 200 {
		text = string([]rune(text)[:200])
	}
	return text
}

// readLimited is the body up to max bytes; strict fails beyond it, else the rest is dropped.
func readLimited(response *http.Response, max int, strict bool) ([]byte, bool, error) {
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(max)+1))
	if err != nil {
		return nil, false, &OutboundError{kind: outNetwork, text: networkReason(err)}
	}
	if len(data) > max {
		if strict {
			return nil, false, &OutboundError{kind: outTooLarge, status: max}
		}
		return data[:max], true, nil
	}
	return data, false, nil
}

func jsonBody(value any) (io.Reader, error) {
	data, err := jsonx.Marshal(value)
	if err != nil {
		return nil, refusedOut("The body is not valid JSON.")
	}
	return bytes.NewReader(data), nil
}

// decodeAny is JSON text as a value (numbers kept as serde_json writes them); nil when it does not parse.
func decodeAny(data []byte) (any, bool) {
	var value any
	if jsonx.Decode(data, &value) != nil {
		return nil, false
	}
	return value, true
}

// APIRequest is one request to an HTTP API, checked again before it leaves.
func (o *Outbound) APIRequest(ctx context.Context, target *url.URL, method string, body any, credential *Credential) (*APIAnswer, error) {
	checked, err := CheckURL(target.String(), o.testHosts)
	if err != nil {
		return nil, err
	}
	var reader io.Reader
	if body != nil {
		if reader, err = jsonBody(body); err != nil {
			return nil, err
		}
	}
	request, err := o.request(ctx, method, checked.String(), reader, credential)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json, text/plain;q=0.9, */*;q=0.1")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := o.send(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	answer := &APIAnswer{Status: response.StatusCode}
	if kind := response.Header.Get("Content-Type"); kind != "" {
		answer.ContentType = &kind
	}
	data, truncated, err := readLimited(response, maxResponseBytes, false)
	if err != nil {
		return nil, err
	}
	answer.Truncated = truncated
	answer.Body = strings.ToValidUTF8(string(data), "�")
	if answer.ContentType != nil && strings.Contains(*answer.ContentType, "json") && !truncated {
		if value, ok := decodeAny(data); ok {
			answer.Body = value
		}
	}
	return answer, nil
}

// ClientCredentials is the OAuth client credentials grant: a new token, and expires_in when the answer has it.
func (o *Outbound) ClientCredentials(ctx context.Context, tokenURL *url.URL, client OAuthClient) (string, *uint64, error) {
	status, answer, err := o.TokenRequest(ctx, tokenURL, [][2]string{{"grant_type", "client_credentials"},
		{"client_id", client.ClientID}, {"client_secret", client.ClientSecret}}, nil)
	if err != nil {
		return "", nil, err
	}
	if status < 200 || status > 299 {
		return "", nil, tokenOut(tokenFailure(status, answer))
	}
	object, _ := answer.(map[string]any)
	token, _ := object["access_token"].(string)
	if !usableToken(token) {
		return "", nil, tokenOut("the answer has no usable access_token")
	}
	var expiresIn *uint64
	if number, ok := object["expires_in"].(json.Number); ok {
		if value, err := strconv.ParseUint(number.String(), 10, 64); err == nil {
			expiresIn = &value
		}
	}
	return token, expiresIn, nil
}

// TokenRequest is a form POST to an OAuth token endpoint: the status and the JSON answer (nil when it is not JSON).
// basic is a client ID and secret for HTTP Basic. The body is never part of an error.
func (o *Outbound) TokenRequest(ctx context.Context, tokenURL *url.URL, form [][2]string, basic *[2]string) (int, any, error) {
	checked, err := CheckURL(tokenURL.String(), o.testHosts)
	if err != nil {
		return 0, nil, err
	}
	request, err := o.request(ctx, http.MethodPost, checked.String(), strings.NewReader(formBody(form)), nil)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	if basic != nil {
		request.SetBasicAuth(formEncode(basic[0]), formEncode(basic[1]))
	}
	response, err := o.send(request)
	if err != nil {
		var out *OutboundError
		if errors.As(err, &out) && out.kind == outNetwork {
			return 0, nil, tokenOut(out.text)
		}
		return 0, nil, err
	}
	defer response.Body.Close()
	data, _, err := readLimited(response, maxResponseBytes, true)
	if err != nil {
		return 0, nil, tokenOut(err.Error())
	}
	value, _ := decodeAny(data)
	return response.StatusCode, value, nil
}

// PostFile is a multipart/form-data POST of fields, then the file as `file` (a signed upload target): no
// credential, same checks as every call here. Only the status comes back.
func (o *Outbound) PostFile(ctx context.Context, target *url.URL, fields [][2]string, fileName, mimeType string,
	data []byte) (int, error) {
	checked, err := CheckURL(target.String(), o.testHosts)
	if err != nil {
		return 0, err
	}
	unsafe := func(text string) bool { return strings.ContainsAny(text, "\"\r\n") }
	for _, field := range fields {
		if unsafe(field[0]) || strings.ContainsAny(field[1], "\r\n") {
			return 0, refusedOut("The upload target is not valid.")
		}
	}
	if unsafe(fileName) || unsafe(mimeType) {
		return 0, refusedOut("The upload target is not valid.")
	}
	boundary := "orbit-" + strings.ReplaceAll(id.New().String(), "-", "")
	var body bytes.Buffer
	for _, field := range fields {
		fmt.Fprintf(&body, "--%s\r\nContent-Disposition: form-data; name=\"%s\"\r\n\r\n%s\r\n", boundary, field[0], field[1])
	}
	fmt.Fprintf(&body, "--%s\r\nContent-Disposition: form-data; name=\"file\"; filename=\"%s\"\r\nContent-Type: %s\r\n\r\n",
		boundary, fileName, mimeType)
	body.Write(data)
	fmt.Fprintf(&body, "\r\n--%s--\r\n", boundary)
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	request, err := o.request(ctx, http.MethodPost, checked.String(), &body, nil)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	client := *o.client
	client.Timeout = 120 * time.Second
	response, err := client.Do(request)
	if err != nil {
		return 0, &OutboundError{kind: outNetwork, text: networkReason(err)}
	}
	response.Body.Close()
	return response.StatusCode, nil
}

// GetJSON is a GET of a JSON document (OAuth metadata): the status and the JSON (nil when it is not JSON).
func (o *Outbound) GetJSON(ctx context.Context, target *url.URL) (int, any, error) {
	return o.jsonCall(ctx, http.MethodGet, target, nil)
}

// PostJSON is a POST of a JSON body (dynamic client registration): the status and the JSON answer.
func (o *Outbound) PostJSON(ctx context.Context, target *url.URL, body any) (int, any, error) {
	return o.jsonCall(ctx, http.MethodPost, target, body)
}

func (o *Outbound) jsonCall(ctx context.Context, method string, target *url.URL, body any) (int, any, error) {
	checked, err := CheckURL(target.String(), o.testHosts)
	if err != nil {
		return 0, nil, err
	}
	var reader io.Reader
	if body != nil {
		if reader, err = jsonBody(body); err != nil {
			return 0, nil, err
		}
	}
	request, err := o.request(ctx, method, checked.String(), reader, nil)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := o.send(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	data, _, err := readLimited(response, maxResponseBytes, true)
	if err != nil {
		return 0, nil, err
	}
	value, _ := decodeAny(data)
	return response.StatusCode, value, nil
}

// GetBytes is a GET of at most max bytes (an agent skill's files): the status and the body. A longer answer fails.
func (o *Outbound) GetBytes(ctx context.Context, target *url.URL, max int) (int, []byte, error) {
	checked, err := CheckURL(target.String(), o.testHosts)
	if err != nil {
		return 0, nil, err
	}
	request, err := o.request(ctx, http.MethodGet, checked.String(), nil, nil)
	if err != nil {
		return 0, nil, err
	}
	response, err := o.send(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(max)+1))
	if err != nil {
		return 0, nil, &OutboundError{kind: outNetwork, text: networkReason(err)}
	}
	if len(data) > max {
		return 0, nil, refusedOut("The answer is larger than the limit.")
	}
	return response.StatusCode, data, nil
}

func mcpInitialize() map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		// MCP Apps: a server may link its tools to ui:// apps, which chat shows (mcp_apps.go).
		"protocolVersion": mcpProtocolVersion, "capabilities": mcpClientCapabilities(),
		"clientInfo": mcpClientInfo()}}
}

func mcpClientInfo() map[string]any {
	return map[string]any{"name": "orbit-agent", "version": cargoVersion}
}

// MCPChallenge is the WWW-Authenticate header of an MCP server that answers an initialize without a credential with
// 401; "" for any other answer.
func (o *Outbound) MCPChallenge(ctx context.Context, target *url.URL) (string, error) {
	checked, err := CheckURL(target.String(), o.testHosts)
	if err != nil {
		return "", err
	}
	body, _ := jsonBody(mcpInitialize())
	request, err := o.request(ctx, http.MethodPost, checked.String(), body, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Content-Type", "application/json")
	response, err := o.send(request)
	if err != nil {
		return "", err
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		return "", nil
	}
	for _, value := range response.Header.Values("WWW-Authenticate") {
		trimmed := strings.TrimLeft(value, " \t")
		if len(trimmed) >= 6 && strings.EqualFold(trimmed[:6], "bearer") {
			if runes := []rune(value); len(runes) > 4_096 {
				value = string(runes[:4_096])
			}
			return value, nil
		}
	}
	return "", nil
}

// MCPTools is the tools of an MCP server (tools/list, all pages up to 20).
func (o *Outbound) MCPTools(ctx context.Context, target *url.URL, credential *Credential) ([]any, error) {
	session, err := o.mcpOpen(ctx, target, credential)
	if err != nil {
		return nil, err
	}
	defer session.close(ctx)
	tools := []any{}
	var cursor *string
	for page := 0; page < 20; page++ {
		params := map[string]any{}
		if cursor != nil {
			params["cursor"] = *cursor
		}
		result, err := session.request(ctx, 2+page, "tools/list", params, maxMCPListBytes, nil)
		if err != nil {
			return nil, err
		}
		object, _ := result.(map[string]any)
		if list, ok := object["tools"].([]any); ok {
			tools = append(tools, list...)
		}
		next, ok := object["nextCursor"].(string)
		if !ok {
			break
		}
		cursor = &next
	}
	return tools, nil
}

// MCPCall is one tools/call on an MCP server; the result as the server sent it. schema is the tool's input schema,
// for the arguments it marks with x-mcp-header (nil: none).
func (o *Outbound) MCPCall(ctx context.Context, target *url.URL, credential *Credential, tool string, arguments any,
	schema any) (any, error) {
	session, err := o.mcpOpen(ctx, target, credential)
	if err != nil {
		return nil, err
	}
	defer session.close(ctx)
	return session.request(ctx, 2, "tools/call", map[string]any{"name": tool, "arguments": arguments}, maxMCPCallBytes,
		MCPParamHeaders(schema, arguments))
}

// MCPReadResource is one resources/read on an MCP server (an app's ui:// HTML); the result as the server sent it.
func (o *Outbound) MCPReadResource(ctx context.Context, target *url.URL, credential *Credential, uri string) (any, error) {
	session, err := o.mcpOpen(ctx, target, credential)
	if err != nil {
		return nil, err
	}
	defer session.close(ctx)
	return session.request(ctx, 2, "resources/read", map[string]any{"uri": uri}, maxMCPResourceBytes, nil)
}

// mcpEra is what an MCP server speaks, learned at its first answer: a modern (stateless, 2026-07-28 and later)
// version, or the legacy initialize handshake.
type mcpEra struct {
	modern  bool
	version string
}

type mcpSession struct {
	outbound   *Outbound
	url        string
	credential *Credential
	// modern: every request carries the version (header and _meta); no session. Else a legacy session.
	modern bool
	// known: the era is from an answer of the server (this operation's or an earlier one's).
	known bool
	// id is Mcp-Session-Id from a legacy server, when it keeps sessions.
	id      string
	version string
}

// mcpOpen is a session that lives for one operation. A server Orbit does not know yet gets a modern request first
// (the spec's dual-era client, Streamable HTTP "Backward Compatibility"); a known legacy server gets initialize and
// notifications/initialized.
func (o *Outbound) mcpOpen(ctx context.Context, target *url.URL, credential *Credential) (*mcpSession, error) {
	checked, err := CheckURL(target.String(), o.testHosts)
	if err != nil {
		return nil, err
	}
	session := &mcpSession{outbound: o, url: checked.String(), credential: credential, modern: true,
		version: mcpModernVersions[0]}
	if known, ok := o.eras.Load(session.url); ok {
		era := known.(mcpEra)
		session.modern, session.version, session.known = era.modern, era.version, true
	}
	if !session.modern {
		if err := session.initialize(ctx); err != nil {
			// The server may have changed: the next operation asks it again.
			o.eras.Delete(session.url)
			return nil, err
		}
	}
	return session, nil
}

// initialize is the legacy handshake.
func (s *mcpSession) initialize(ctx context.Context) error {
	s.modern, s.version, s.id = false, "", ""
	initialized, err := s.exchange(ctx, 1, "initialize", mcpInitialize()["params"], maxResponseBytes, nil)
	if err != nil {
		return err
	}
	if object, ok := initialized.(map[string]any); ok {
		s.version, _ = object["protocolVersion"].(string)
	}
	return s.notify(ctx, "notifications/initialized")
}

// request is one JSON-RPC request; an answer longer than max bytes fails. A modern request that an unsupported
// version refuses is sent again with a version from the server's list. On a server of unknown era, one that fails
// without a modern error falls back to the legacy handshake; a tools/call is sent only once, so the era is learned
// first with server/discover, which changes nothing on the server.
func (s *mcpSession) request(ctx context.Context, requestID int, method string, params any, max int,
	headers [][2]string) (any, error) {
	if s.modern && !s.known && method == "tools/call" {
		if _, err := s.request(ctx, requestID, "server/discover", map[string]any{}, maxResponseBytes, nil); err != nil &&
			!s.known {
			return nil, err
		}
	}
	if !s.modern {
		return s.exchange(ctx, requestID, method, params, max, headers)
	}
	for attempt := 0; ; attempt++ {
		result, err := s.exchange(ctx, requestID, method, params, max, headers)
		if err == nil {
			s.learned(true)
			return modernResult(result)
		}
		var out *OutboundError
		errors.As(err, &out)
		if out != nil && out.rpcCode == mcpUnsupportedVersion {
			if version := mutualModernVersion(out.supported); version != "" && version != s.version && attempt == 0 {
				s.version = version
				continue
			}
			if !slices.ContainsFunc(out.supported, func(version string) bool { return version < mcpModernVersions[len(mcpModernVersions)-1] }) {
				return nil, refusedOut("The MCP server speaks only protocol versions " + strings.Join(out.supported, ", ") +
					", which Orbit does not support.")
			}
		} else if !legacyHint(out) {
			return nil, err
		} else if s.known {
			// The server answered as a modern one before: ask it again at the next operation.
			s.outbound.eras.Delete(s.url)
			return nil, err
		}
		if initErr := s.initialize(ctx); initErr != nil {
			s.modern, s.version = true, mcpModernVersions[0]
			var initOut *OutboundError
			if errors.As(initErr, &initOut) && initOut.rpcCode <= -32020 && initOut.rpcCode >= -32099 {
				// It refused the handshake with a modern error: a modern server, and err is its answer.
				s.learned(true)
			}
			return nil, err
		}
		s.learned(false)
		if method == "server/discover" {
			// Only the probe of a tools/call asks this; a legacy server does not have it.
			return nil, nil
		}
		return s.exchange(ctx, requestID, method, params, max, headers)
	}
}

// learned keeps the era of the server for the next operations.
func (s *mcpSession) learned(modern bool) {
	s.known = true
	s.outbound.eras.Store(s.url, mcpEra{modern: modern, version: map[bool]string{true: s.version}[modern]})
}

// legacyHint: a failed modern request that may come from a legacy server (it wants initialize first): a 4xx other
// than a sign-in or a limit, or a JSON-RPC error that is not one of the spec's modern errors (-32020 to -32099).
func legacyHint(out *OutboundError) bool {
	switch {
	case out == nil:
		return false
	case out.kind == outStatus:
		return out.status >= 400 && out.status < 500 && out.status != 401 && out.status != 403 && out.status != 429
	case out.kind == outRemote:
		return out.rpcCode != 0 && (out.rpcCode < -32099 || out.rpcCode > -32020) &&
			(out.status == 0 || out.status < 500)
	}
	return false
}

// mutualModernVersion is the newest modern version that both Orbit and the server support; "" when none.
func mutualModernVersion(supported []string) string {
	for _, version := range mcpModernVersions {
		if slices.Contains(supported, version) {
			return version
		}
	}
	return ""
}

// modernResult is a result of a modern request: "complete" (or no resultType, from an older server) only.
func modernResult(result any) (any, error) {
	object, _ := result.(map[string]any)
	if kind, ok := object["resultType"].(string); ok && kind != "complete" {
		if kind == "input_required" {
			return nil, protocolOut("the server asks for more input (a multi round-trip request), which Orbit does not support yet")
		}
		return nil, protocolOut("the result type " + strconv.Quote(truncateRunes(kind, 40)) + " is not known")
	}
	return result, nil
}

// modernParams is params with the request metadata of a modern request in _meta (a _meta of the caller stays).
func modernParams(params any, version string) map[string]any {
	given, _ := params.(map[string]any)
	copied := make(map[string]any, len(given)+1)
	for key, value := range given {
		copied[key] = value
	}
	meta := map[string]any{}
	if old, ok := copied["_meta"].(map[string]any); ok {
		for key, value := range old {
			meta[key] = value
		}
	}
	meta["io.modelcontextprotocol/protocolVersion"] = version
	meta["io.modelcontextprotocol/clientCapabilities"] = mcpClientCapabilities()
	meta["io.modelcontextprotocol/clientInfo"] = mcpClientInfo()
	copied["_meta"] = meta
	return copied
}

func (s *mcpSession) post(ctx context.Context, message map[string]any, headers [][2]string) (*http.Response, error) {
	if s.modern {
		message["params"] = modernParams(message["params"], s.version)
	}
	body, err := jsonBody(message)
	if err != nil {
		return nil, err
	}
	request, err := s.outbound.request(ctx, http.MethodPost, s.url, body, s.credential)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Content-Type", "application/json")
	if s.id != "" {
		request.Header.Set("Mcp-Session-Id", s.id)
	}
	if s.version != "" {
		request.Header.Set("Mcp-Protocol-Version", s.version)
	}
	if s.modern {
		method, _ := message["method"].(string)
		request.Header.Set("Mcp-Method", method)
		params, _ := message["params"].(map[string]any)
		name, ok := params["name"].(string)
		if method == "resources/read" {
			name, ok = params["uri"].(string)
		}
		if ok && (method == "tools/call" || method == "resources/read" || method == "prompts/get") {
			request.Header.Set("Mcp-Name", MCPHeaderValue(name))
		}
		for _, header := range headers {
			request.Header.Set(header[0], header[1])
		}
	}
	return s.outbound.send(request)
}

// exchange is one JSON-RPC request and its answer. An HTTP error with a JSON-RPC error in the body is that error.
func (s *mcpSession) exchange(ctx context.Context, requestID int, method string, params any, max int,
	headers [][2]string) (any, error) {
	response, err := s.post(ctx, map[string]any{"jsonrpc": "2.0", "id": requestID, "method": method, "params": params},
		headers)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		if response.StatusCode != 401 && response.StatusCode != 403 &&
			strings.HasPrefix(response.Header.Get("Content-Type"), "application/json") {
			if data, _, err := readLimited(response, maxResponseBytes, true); err == nil {
				if value, ok := decodeAny(data); ok {
					if _, err := rpcResult(value, requestID); err != nil {
						var out *OutboundError
						if errors.As(err, &out) && out.kind == outRemote {
							out.status = response.StatusCode
							return nil, out
						}
					}
				}
			}
		}
		return nil, statusOut(response.StatusCode)
	}
	if session := response.Header.Get("Mcp-Session-Id"); session != "" && !s.modern {
		s.id = session
	}
	var reply any
	if strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		if reply, err = readSSEReply(response.Body, requestID, max); err != nil {
			return nil, err
		}
	} else {
		data, _, err := readLimited(response, max, true)
		if err != nil {
			return nil, err
		}
		value, ok := decodeAny(data)
		if !ok {
			return nil, protocolOut("the answer is not JSON")
		}
		reply = value
	}
	return rpcResult(reply, requestID)
}

func (s *mcpSession) notify(ctx context.Context, method string) error {
	response, err := s.post(ctx, map[string]any{"jsonrpc": "2.0", "method": method}, nil)
	if err != nil {
		return err
	}
	response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return statusOut(response.StatusCode)
	}
	return nil
}

// close ends a legacy server-side session; a failure changes nothing for the call.
func (s *mcpSession) close(ctx context.Context) {
	if s.id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request, err := s.outbound.request(ctx, http.MethodDelete, s.url, nil, s.credential)
	if err != nil {
		return
	}
	request.Header.Set("Mcp-Session-Id", s.id)
	if response, err := s.outbound.client.Do(request); err == nil {
		response.Body.Close()
	}
}

// MCPHeaderValue is a value for Mcp-Name or Mcp-Param-*: as it is when it is plain visible ASCII without spaces at
// the ends, else (and when it looks like the sentinel) =?base64?…?= of its UTF-8.
func MCPHeaderValue(value string) string {
	plain := !(strings.HasPrefix(value, "=?base64?") && strings.HasSuffix(value, "?=")) &&
		strings.TrimSpace(value) == value
	for i := 0; plain && i < len(value); i++ {
		plain = value[i] >= 0x20 && value[i] <= 0x7e
	}
	if plain {
		return value
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(value)) + "?="
}

// mcpHeaderParams is the x-mcp-header names of schema with the property path of each, through properties only.
func mcpHeaderParams(schema any) (map[string][]string, bool) {
	found := map[string][]string{}
	ok := true
	var walk func(schema any, path []string)
	walk = func(schema any, path []string) {
		object, _ := schema.(map[string]any)
		properties, _ := object["properties"].(map[string]any)
		for name, property := range properties {
			child := append(slices.Clone(path), name)
			propertyObject, _ := property.(map[string]any)
			if raw, has := propertyObject["x-mcp-header"]; has {
				header, isText := raw.(string)
				kind, _ := propertyObject["type"].(string)
				if !isText || !validHeaderName(header) || (kind != "string" && kind != "integer" && kind != "boolean") {
					ok = false
					continue
				}
				for other := range found {
					if strings.EqualFold(other, header) {
						ok = false
					}
				}
				found[header] = child
			}
			walk(property, child)
		}
	}
	walk(schema, nil)
	return found, ok
}

// countHeaderMarks is how many x-mcp-header keys are anywhere in value.
func countHeaderMarks(value any) int {
	count := 0
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if key == "x-mcp-header" {
				count++
			}
			count += countHeaderMarks(child)
		}
	case []any:
		for _, child := range typed {
			count += countHeaderMarks(child)
		}
	}
	return count
}

// ValidMCPHeaderSchema: every x-mcp-header of a tool's input schema is valid (Streamable HTTP: a tool with an
// invalid one is left out of the list).
func ValidMCPHeaderSchema(schema any) bool {
	found, ok := mcpHeaderParams(schema)
	return ok && len(found) == countHeaderMarks(schema)
}

// MCPParamHeaders is the Mcp-Param-* headers of a tools/call: each argument that the schema marks with
// x-mcp-header, when the call gives a string, integer or boolean value there.
func MCPParamHeaders(schema, arguments any) [][2]string {
	found, ok := mcpHeaderParams(schema)
	if !ok {
		return nil
	}
	var headers [][2]string
	for header, path := range found {
		value := arguments
		for _, step := range path {
			object, _ := value.(map[string]any)
			value = object[step]
		}
		var text string
		switch typed := value.(type) {
		case string:
			text = typed
		case bool:
			text = strconv.FormatBool(typed)
		case json.Number:
			text = typed.String()
		case float64:
			text = strconv.FormatFloat(typed, 'f', -1, 64)
		default:
			continue
		}
		headers = append(headers, [2]string{"Mcp-Param-" + header, MCPHeaderValue(text)})
	}
	slices.SortFunc(headers, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	return headers
}

func idOf(value any) (int, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	parsed, err := strconv.ParseUint(number.String(), 10, 63)
	return int(parsed), err == nil
}

// rpcResult is the result of a JSON-RPC answer to request id (a batch is searched for it).
func rpcResult(reply any, requestID int) (any, error) {
	if items, ok := reply.([]any); ok {
		reply = nil
		for _, item := range items {
			object, _ := item.(map[string]any)
			if found, ok := idOf(object["id"]); ok && found == requestID {
				reply = item
				break
			}
		}
		if reply == nil {
			return nil, protocolOut("no answer to the request")
		}
	}
	object, _ := reply.(map[string]any)
	if rpcError, ok := object["error"]; ok {
		message := "error"
		out := &OutboundError{kind: outRemote}
		if errorObject, ok := rpcError.(map[string]any); ok {
			if text, ok := errorObject["message"].(string); ok {
				message = text
			}
			if code, ok := errorObject["code"].(json.Number); ok {
				if parsed, err := code.Int64(); err == nil && parsed >= -1<<31 && parsed < 1<<31 {
					out.rpcCode = int(parsed)
				}
			}
			data, _ := errorObject["data"].(map[string]any)
			for _, version := range jsonStrings(data["supported"]) {
				if clean := shown(version); len(out.supported) < 20 && len(version) <= 32 && clean != nil && *clean == version {
					out.supported = append(out.supported, version)
				}
			}
		}
		if runes := []rune(message); len(runes) > 300 {
			message = string(runes[:300])
		}
		out.text = message
		return nil, out
	}
	result, ok := object["result"]
	if !ok {
		return nil, protocolOut("the answer has no result")
	}
	return result, nil
}

// readSSEReply reads an SSE answer until the JSON-RPC reply to id arrives (other events are skipped); more than max
// bytes fail.
func readSSEReply(body io.Reader, requestID int, max int) (any, error) {
	reader := bufio.NewReader(io.LimitReader(body, int64(max)+1))
	read := 0
	var data []string
	for {
		line, err := reader.ReadString('\n')
		read += len(line)
		if read > max {
			return nil, &OutboundError{kind: outTooLarge, status: max}
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" && strings.HasSuffix(line, "\n") {
			if len(data) > 0 {
				if message, ok := decodeAny([]byte(strings.Join(data, "\n"))); ok {
					object, _ := message.(map[string]any)
					if found, ok := idOf(object["id"]); ok && found == requestID {
						return message, nil
					}
				}
			}
			data = nil
		} else if rest, ok := strings.CutPrefix(trimmed, "data:"); ok {
			data = append(data, strings.TrimPrefix(rest, " "))
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, protocolOut("the event stream ended without an answer")
			}
			return nil, &OutboundError{kind: outNetwork, text: networkReason(err)}
		}
	}
}

// tokenFailure is why a token request failed: the status and a short OAuth error code, never the body.
func tokenFailure(status int, answer any) string {
	object, _ := answer.(map[string]any)
	code, _ := object["error"].(string)
	if oauthErrorCode(code) {
		return fmt.Sprintf("HTTP %d (%s)", status, code)
	}
	return fmt.Sprintf("HTTP %d", status)
}

// usableToken: a token Orbit can send in a header.
func usableToken(token string) bool {
	if token == "" || len(token) > 8_192 {
		return false
	}
	for i := 0; i < len(token); i++ {
		if c := token[i]; (c < ' ' && c != '\t') || c == 127 {
			return false
		}
	}
	return true
}

// oauthErrorCode is ^[a-z_]{1,64}$: safe to show, like shop_not_permitted.
func oauthErrorCode(code string) bool {
	if len(code) < 1 || len(code) > 64 {
		return false
	}
	for _, r := range code {
		if !(r >= 'a' && r <= 'z') && r != '_' {
			return false
		}
	}
	return true
}
