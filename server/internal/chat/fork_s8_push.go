package chat

// Fork (S8): the sender of external agents' pushes (ClickSender::for_agent_push, post_signed with Signing::Slack
// or Signing::LogicPair): the click sender's rules (public addresses only outside allowLocal, no redirects, 3 s),
// and no kept connections, so each push resolves the host again.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/linkpreview"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

// AgentPushSender posts external agents' pushes.
type AgentPushSender struct {
	sender *clickSender
	client *http.Client
}

// NewAgentPushSender is ClickSender::for_agent_push; allowLocal lets URLs be http and local (development only).
func NewAgentPushSender(allowLocal bool) *AgentPushSender {
	sender := newClickSender(allowLocal)
	if transport, ok := sender.client.Transport.(*http.Transport); ok {
		// No idle connections (reqwest's pool_max_idle_per_host(0)), without a Connection: close header; and no
		// Accept-Encoding, as reqwest without its gzip feature.
		transport.MaxIdleConnsPerHost = -1
		transport.DisableCompression = true
	}
	return &AgentPushSender{sender: sender, client: sender.client}
}

// AllowsLocal is whether this sender also reaches http and local URLs.
func (p *AgentPushSender) AllowsLocal() bool { return p.sender.development }

// PostSigned posts body as JSON, signed with secret: Slack's v0 signature, or, with a logicPairKey, LogicPair's
// (X-LP-Timestamp in ms, X-LP-Signature, Idempotency-Key). The status of any answer, or the reason there was none.
func (p *AgentPushSender) PostSigned(ctx context.Context, requestURL, secret string, logicPairKey *string,
	body string) (int, string) {
	s := p.sender
	scheme, _, ip, ok := linkpreview.ParseWebURL(requestURL)
	if !ok {
		return 0, "invalid_url"
	}
	parsed, err := url.Parse(requestURL)
	if err != nil {
		return 0, "invalid_url"
	}
	if !s.sendable(scheme, ip) {
		return 0, "blocked_address"
	}
	select {
	case s.sends <- struct{}{}:
	case <-ctx.Done():
		return 0, "unavailable"
	}
	defer func() { <-s.sends }()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL, strings.NewReader(body))
	if err != nil {
		return 0, "invalid_url"
	}
	now := time.Now()
	if logicPairKey == nil {
		timestamp := strconv.FormatInt(now.Unix(), 10)
		signature := sign(secret, timestamp, body)
		request.Header.Set("X-Slack-Request-Timestamp", timestamp)
		request.Header.Set("X-Slack-Signature", signature)
		request.Header.Set("X-Orbit-Request-Timestamp", timestamp)
		request.Header.Set("X-Orbit-Signature", signature)
	} else {
		timestamp := strconv.FormatInt(now.UnixMilli(), 10)
		path := parsed.EscapedPath()
		if path == "" {
			path = "/"
		}
		request.Header.Set("X-LP-Timestamp", timestamp)
		request.Header.Set("X-LP-Signature", SignLogicPair(secret, timestamp, path, *logicPairKey, body))
		request.Header.Set("Idempotency-Key", *logicPairKey)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "*/*")
	request.Header.Set("User-Agent", clickUserAgent)
	response, err := p.client.Do(request)
	if err != nil {
		return 0, sendFailure(err)
	}
	response.Body.Close()
	return response.StatusCode, ""
}

// SignLogicPair is sign_logicpair: hex HMAC-SHA256 of the JSON array [timestamp, "POST", path, idempotency key]
// followed by the body.
func SignLogicPair(secret, timestamp, path, idempotencyKey, body string) string {
	head, _ := jsonx.Marshal([]string{timestamp, "POST", path, idempotencyKey})
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(head)
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}
