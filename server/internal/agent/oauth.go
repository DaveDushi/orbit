package agent

// OAuth client credentials for HTTP agent tools (Rust agent/oauth.rs): Orbit gets the access token with the sealed
// client ID and secret and renews it. The token stays in memory, per server: a new server just asks for a new one.

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"
)

// renewBefore: a token is renewed this long before it expires.
const renewBefore = 60 * time.Second

// OAuthClient is the client ID and secret, as they are sealed in oauth_sealed_client.
type OAuthClient struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// TokenCredential is the header of one API call with token: `Bearer` only in Authorization, else the bare token.
func TokenCredential(token, header string) *Credential {
	if strings.EqualFold(header, "authorization") {
		return &Credential{Name: header, Value: "Bearer " + token}
	}
	return &Credential{Name: header, Value: token}
}

type cachedToken struct {
	token   string
	renewAt time.Time
	valid   bool
}

type tokenSlot struct {
	mu     sync.Mutex
	cached cachedToken
	users  int
}

type tokenKey struct {
	integrationID string
	updatedAt     int64
}

// TokenCache is the tokens of this server, per integration and its updated_at: a config change on any server is a
// new key, so the old token is not used again.
type TokenCache struct {
	mu    sync.Mutex
	slots map[tokenKey]*tokenSlot
}

func (c *TokenCache) slot(key tokenKey) *tokenSlot {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.slots == nil {
		c.slots = map[tokenKey]*tokenSlot{}
	}
	now := time.Now()
	// Old versions, and integrations that another server deleted, leave when nobody uses them.
	for other, slot := range c.slots {
		current := other == key
		fresh := other.integrationID != key.integrationID && slot.mu.TryLock() &&
			func() bool { defer slot.mu.Unlock(); return slot.cached.valid && slot.cached.renewAt.After(now) }()
		if !current && slot.users == 0 && !fresh {
			delete(c.slots, other)
		}
	}
	slot := c.slots[key]
	if slot == nil {
		slot = &tokenSlot{}
		c.slots[key] = slot
	}
	slot.users++
	return slot
}

func (c *TokenCache) release(slot *tokenSlot) {
	c.mu.Lock()
	slot.users--
	c.mu.Unlock()
}

// Get is the cached token, or a new one. failed is a token the API refused: it is dropped only if it is still the
// cached one, so two concurrent 401s cause one renewal.
func (c *TokenCache) Get(ctx context.Context, outbound *Outbound, integrationID string, updatedAt int64,
	tokenURL *url.URL, client OAuthClient, failed *string) (string, error) {
	slot := c.slot(tokenKey{integrationID, updatedAt})
	defer c.release(slot)
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.cached.valid && slot.cached.renewAt.After(time.Now()) && (failed == nil || *failed != slot.cached.token) {
		return slot.cached.token, nil
	}
	slot.cached = cachedToken{}
	token, expiresIn, err := outbound.ClientCredentials(ctx, tokenURL, client)
	if err != nil {
		return "", err
	}
	if expiresIn != nil && *expiresIn > uint64(renewBefore/time.Second) {
		slot.cached = cachedToken{token: token, valid: true,
			renewAt: time.Now().Add(time.Duration(*expiresIn)*time.Second - renewBefore)}
	}
	return token, nil
}

// Forget drops the tokens of a deleted integration.
func (c *TokenCache) Forget(integrationID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.slots {
		if key.integrationID == integrationID {
			delete(c.slots, key)
		}
	}
}

// refreshLocks: one MCP sign-in refresh at a time per integration on this server.
type refreshLocks struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func (l *refreshLocks) of(integrationID string) *sync.Mutex {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.locks == nil {
		l.locks = map[string]*sync.Mutex{}
	}
	lock := l.locks[integrationID]
	if lock == nil {
		lock = &sync.Mutex{}
		l.locks[integrationID] = lock
	}
	return lock
}
