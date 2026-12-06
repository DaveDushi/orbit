package apps

// "Sign in with Orbit" (Rust apps/oidc.rs): OpenID Connect for the clients of workspace apps, on Orbit's OAuth
// server (same issuer; /oauth/authorize and /oauth/token hand these clients over here). Authorization code flow,
// confidential clients, RS256 ID tokens, no consent screen, no refresh tokens. Access tokens live in
// app_oidc_tokens and only /oauth/userinfo reads that table.

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"math/big"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const (
	codeMillis   = 60_000
	tokenSeconds = 10 * 60
)

var supportedScopes = []string{"openid", "profile", "email"}

// loginRequiredScript is constant, so the page's CSP allows it by hash.
const loginRequiredScript = "top.postMessage({ type: 'orbit:app-login-required' }, location.origin)\n" +
	"location.replace(document.querySelector('meta[name=orbit-redirect]').content)"

// publicCORS: no cookies are read here, so any origin may call these.
func publicCORS(h httpx.Handler) httpx.Handler {
	return func(c *httpx.Ctx) error {
		headers := c.W.Header()
		headers.Set("Access-Control-Allow-Origin", "*")
		headers.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		headers.Set("Access-Control-Allow-Headers", "Authorization")
		return h(c)
	}
}

func noContent(c *httpx.Ctx) error { return c.NoContent() }

func (s *State) discovery(c *httpx.Ctx) error {
	o := s.origin
	return c.OK(map[string]any{
		"issuer":                                o,
		"authorization_endpoint":                o + "/oauth/authorize",
		"token_endpoint":                        o + "/oauth/token",
		"userinfo_endpoint":                     o + "/oauth/userinfo",
		"jwks_uri":                              o + "/oauth/jwks",
		"scopes_supported":                      supportedScopes,
		"response_types_supported":              []string{"code"},
		"response_modes_supported":              []string{"query"},
		"grant_types_supported":                 []string{"authorization_code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
		"code_challenge_methods_supported":      []string{"S256"},
		"claims_supported": []string{"iss", "sub", "aud", "exp", "iat", "nonce", "at_hash", "name", "picture", "email",
			"email_verified", "workspace_id", "workspace_role"},
		"request_parameter_supported":                    false,
		"request_uri_parameter_supported":                false,
		"authorization_response_iss_parameter_supported": true,
	})
}

// ---- the signing key

// ensureSigningKey makes the instance's key if there is none. Safe on several servers: the first insert wins.
func (s *State) ensureSigningKey(ctx context.Context) error {
	if s.appKey == nil {
		return nil
	}
	var kid string
	err := s.db.Pool().QueryRowContext(ctx, "SELECT kid FROM oidc_signing_keys WHERE slot = 'primary'").Scan(&kid)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	kid, sealed, jwk, err := generateKey(s.appKey)
	if err != nil {
		slog.Error("the OpenID Connect signing key could not be made", "error", err.Error())
		return err
	}
	_, err = s.db.Pool().ExecContext(ctx, "INSERT INTO oidc_signing_keys (slot, kid, sealed_key, public_jwk, created_at) "+
		"VALUES ('primary', $1, $2, $3, $4) ON CONFLICT (slot) DO NOTHING", kid, sealed, jwk, timestamp.Now())
	return err
}

func generateKey(appKey *[32]byte) (string, []byte, string, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", nil, "", err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", nil, "", err
	}
	modulus := key.N.Bytes()
	digest := sha256.Sum256(modulus)
	kid := base64.RawURLEncoding.EncodeToString(digest[:16])
	jwk, err := json.Marshal(map[string]any{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid,
		"n": base64.RawURLEncoding.EncodeToString(modulus),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())})
	if err != nil {
		return "", nil, "", err
	}
	sealed, err := secretbox.EncryptSecret(appKey, base64.StdEncoding.EncodeToString(pkcs8))
	if err != nil {
		return "", nil, "", err
	}
	return kid, sealed, string(jwk), nil
}

func (s *State) signingKey(ctx context.Context) (string, *rsa.PrivateKey, bool) {
	if s.appKey == nil {
		return "", nil, false
	}
	if err := s.ensureSigningKey(ctx); err != nil {
		slog.Warn("OpenID Connect signing key", "error", err.Error())
		return "", nil, false
	}
	var kid string
	var sealed []byte
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT kid, sealed_key FROM oidc_signing_keys WHERE slot = 'primary'").
		Scan(&kid, &sealed); err != nil {
		return "", nil, false
	}
	encoded, err := secretbox.DecryptSecret(s.appKey, sealed)
	if err != nil {
		return "", nil, false
	}
	pkcs8, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", nil, false
	}
	parsed, err := x509.ParsePKCS8PrivateKey(pkcs8)
	key, ok := parsed.(*rsa.PrivateKey)
	if err != nil || !ok {
		return "", nil, false
	}
	return kid, key, true
}

func (s *State) jwks(c *httpx.Ctx) error {
	rows, err := s.db.Pool().QueryContext(c.Context(), "SELECT public_jwk FROM oidc_signing_keys")
	if err != nil {
		slog.Warn("OpenID Connect keys", "error", err.Error())
		return c.Status(http.StatusServiceUnavailable)
	}
	defer rows.Close()
	keys := []any{}
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return c.Status(http.StatusServiceUnavailable)
		}
		var key any
		if json.Unmarshal([]byte(text), &key) == nil {
			keys = append(keys, key)
		}
	}
	if rows.Err() != nil {
		return c.Status(http.StatusServiceUnavailable)
	}
	return c.OK(map[string]any{"keys": keys})
}

func signJWT(kid string, key *rsa.PrivateKey, claims map[string]any) (string, bool) {
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", false
	}
	message := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(message))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", false
	}
	return message + "." + base64.RawURLEncoding.EncodeToString(signature), true
}

// ---- who is signing in

type person struct {
	role          policy.WorkspaceRole
	email, name   string
	emailVerified bool
	avatarAt      *int64
}

// person is the user as an active member of the app's live workspace with an allowed role, else nil.
func (s *State) person(ctx context.Context, app *workspaceApp, userID string) (*person, error) {
	var p person
	var role string
	var verified *int64
	err := s.db.Pool().QueryRowContext(ctx, "SELECT m.role, u.email, u.display_name, u.email_verified_at, "+
		"(SELECT a.updated_at FROM user_avatars a WHERE a.user_id = u.id) AS avatar_at "+
		"FROM memberships m JOIN users u ON u.id = m.user_id JOIN workspaces w ON w.id = m.workspace_id "+
		"WHERE m.workspace_id = $1 AND m.user_id = $2 AND u.suspended_at IS NULL AND w.deleted_at IS NULL",
		app.workspaceID, userID).Scan(&role, &p.email, &p.name, &verified, &p.avatarAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	parsed, ok := policy.ParseWorkspaceRole(role)
	if !ok || !app.allows(parsed) {
		return nil, nil
	}
	p.role, p.emailVerified = parsed, verified != nil
	return &p, nil
}

// personClaims are the claims scope releases; the workspace claims come with every scope.
func (s *State) personClaims(app *workspaceApp, userID string, p *person, scope string) map[string]any {
	claims := map[string]any{"sub": userID, "workspace_id": app.workspaceID, "workspace_role": p.role.String()}
	has := func(name string) bool { return containsString(strings.Split(scope, " "), name) }
	if has("email") {
		claims["email"], claims["email_verified"] = p.email, p.emailVerified
	}
	if has("profile") {
		claims["name"] = p.name
		if parsed, err := id.Parse(userID); err == nil {
			if path := identity.AvatarURL(parsed, p.avatarAt); path != nil {
				claims["picture"] = s.origin + *path
			}
		}
	}
	return claims
}

func (s *State) appByClient(ctx context.Context, clientID string) (*workspaceApp, error) {
	app, err := scanApp(s.db.Pool().QueryRowContext(ctx, "SELECT "+columns+" FROM workspace_apps WHERE oidc_client_id = $1",
		clientID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &app, nil
}

// ---- the authorization endpoint

func oauthError(c *httpx.Ctx, status int, code string) error {
	c.W.Header().Set("Cache-Control", "no-store")
	return c.JSON(status, map[string]any{"error": code})
}

// formSerialize is url::form_urlencoded::byte_serialize.
func formSerialize(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '*', c == '-', c == '.', c == '_':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteString("%" + strings.ToUpper(hexByte(c)))
		}
	}
	return b.String()
}

func hexByte(c byte) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[c>>4], digits[c&15]})
}

// callbackURL is the registered redirect URI with the parameters of the answer, then state, then iss.
func (s *State) callbackURL(redirectURI string, clientState *string, pairs [][2]string) string {
	var query []string
	for _, pair := range pairs {
		query = append(query, formSerialize(pair[0])+"="+formSerialize(pair[1]))
	}
	if clientState != nil {
		query = append(query, "state="+formSerialize(*clientState))
	}
	query = append(query, "iss="+formSerialize(s.origin))
	joined := strings.Join(query, "&")
	switch {
	case !strings.Contains(redirectURI, "?"):
		return redirectURI + "?" + joined
	case strings.HasSuffix(redirectURI, "?"):
		return redirectURI + joined
	}
	return redirectURI + "&" + joined
}

func redirect(c *httpx.Ctx, location string) error {
	c.W.Header().Set("Location", location)
	return c.Status(http.StatusSeeOther)
}

// framedLoginRequired is login_required for an app in Orbit's frame: tells the Orbit page, then goes to the same
// callback as the redirect would.
func framedLoginRequired(c *httpx.Ctx, callback string) error {
	digest := sha256.Sum256([]byte(loginRequiredScript))
	headers := c.W.Header()
	headers.Set("Content-Type", "text/html; charset=utf-8")
	headers.Set("Content-Security-Policy", "default-src 'none'; script-src 'sha256-"+
		base64.StdEncoding.EncodeToString(digest[:])+"'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
	headers.Set("Cache-Control", "no-store")
	headers.Set("Referrer-Policy", "no-referrer")
	c.W.WriteHeader(http.StatusOK)
	_, _ = c.W.Write([]byte("<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>Sign in</title>" +
		"<meta name=\"orbit-redirect\" content=\"" + escapeHTML(callback) + "\"><script>" + loginRequiredScript +
		"</script></head></html>"))
	return nil
}

func formParam(raw, name string) *string {
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		key, value, _ := strings.Cut(part, "=")
		if formDecode(key) == name {
			decoded := formDecode(value)
			return &decoded
		}
	}
	return nil
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// Authorize serves /oauth/authorize for an app client (oauth.AppClients).
func (s *State) Authorize(c *httpx.Ctx, rawQuery string) error {
	ctx := c.Context()
	param := func(name string) *string { return formParam(rawQuery, name) }
	// Nothing goes back to a redirect URI until the client and the exact URI are known.
	app, err := s.appByClient(ctx, deref(param("client_id")))
	if err != nil {
		slog.Warn("OpenID Connect authorize", "error", err.Error())
		return oauthError(c, http.StatusServiceUnavailable, "temporarily_unavailable")
	}
	if app == nil {
		return oauthError(c, http.StatusBadRequest, "invalid_client")
	}
	redirectURI := deref(param("redirect_uri"))
	if !containsString(app.redirectURIs, redirectURI) {
		return oauthError(c, http.StatusBadRequest, "invalid_redirect_uri")
	}
	clientState := param("state")
	fail := func(code string) error {
		return redirect(c, s.callbackURL(redirectURI, clientState, [][2]string{{"error", code}}))
	}
	inFrame := c.R.Header.Get("Sec-Fetch-Dest") == "iframe"
	loginRequired := func() error {
		if inFrame {
			return framedLoginRequired(c, s.callbackURL(redirectURI, clientState, [][2]string{{"error", "login_required"}}))
		}
		return fail("login_required")
	}
	if clientState != nil && len(*clientState) > 2048 || len(deref(param("nonce"))) > 512 {
		return fail("invalid_request")
	}
	if deref(param("response_type")) != "code" {
		return fail("unsupported_response_type")
	}
	if param("request") != nil {
		return fail("request_not_supported")
	}
	if param("request_uri") != nil {
		return fail("request_uri_not_supported")
	}
	requested := strings.Split(deref(param("scope")), " ")
	if !containsString(requested, "openid") {
		return fail("invalid_scope")
	}
	// Unknown scopes are ignored, as the spec says.
	var granted []string
	for _, name := range supportedScopes {
		if containsString(requested, name) {
			granted = append(granted, name)
		}
	}
	scope := strings.Join(granted, " ")
	challenge, method := param("code_challenge"), param("code_challenge_method")
	switch {
	case challenge == nil && method == nil:
	case challenge != nil && method != nil && *method == "S256":
		decoded, err := base64.RawURLEncoding.DecodeString(*challenge)
		if err != nil || len(decoded) != 32 {
			return fail("invalid_request")
		}
	default:
		return fail("invalid_request")
	}
	prompts := strings.Split(deref(param("prompt")), " ")
	if containsString(prompts, "login") {
		// Orbit cannot make a signed-in person sign in again here: say so, do not pretend.
		return loginRequired()
	}
	appHost := s.onAppHost(c.R)
	sess := s.auth.Request(c.R)
	if sess == nil {
		if inFrame && appHost != "" {
			// The frame is in Orbit's page on the public origin, where the person is signed in.
			return redirect(c, s.origin+"/oauth/authorize?"+rawQuery)
		}
		if inFrame || containsString(prompts, "none") {
			return loginRequired()
		}
		target := formSerialize("/oauth/authorize?" + rawQuery)
		// On the phone app's public host, the login stays on that host.
		loginOrigin := s.origin
		if appHost != "" {
			loginOrigin = appHost
		}
		return redirect(c, loginOrigin+"/login?return_to="+target)
	}
	userID := sess.User.ID.String()
	member, err := s.person(ctx, app, userID)
	if err != nil {
		slog.Warn("OpenID Connect authorize", "error", err.Error())
		return fail("temporarily_unavailable")
	}
	if member == nil {
		return fail("access_denied")
	}
	code := opaqueToken()
	now := int64(timestamp.Now())
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "DELETE FROM app_oidc_codes WHERE expires_at <= $1", now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO app_oidc_codes (code_hash, app_id, user_id, redirect_uri, scope, "+
			"nonce, code_challenge, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)", hashOf(code), app.id, userID,
			redirectURI, scope, param("nonce"), challenge, now+codeMillis); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("OpenID Connect authorize", "error", err.Error())
		return fail("temporarily_unavailable")
	}
	return redirect(c, s.callbackURL(redirectURI, clientState, [][2]string{{"code", code}}))
}

// ---- the token endpoint

func hashOf(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// clientCredentials: client_secret_basic (form-encoded id and secret) or client_secret_post, not both.
func clientCredentials(r *http.Request, form [][2]string) (string, string, bool) {
	field := func(name string) (string, bool) {
		for _, pair := range form {
			if pair[0] == name {
				return pair[1], true
			}
		}
		return "", false
	}
	value := r.Header.Get("Authorization")
	if len(value) > 6 && strings.EqualFold(value[:6], "basic ") {
		if _, ok := field("client_secret"); ok {
			return "", "", false
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value[6:]))
		if err != nil {
			return "", "", false
		}
		clientID, secret, ok := strings.Cut(string(decoded), ":")
		if !ok {
			return "", "", false
		}
		return formDecode(clientID), formDecode(secret), true
	}
	clientID, ok := field("client_id")
	secret, ok2 := field("client_secret")
	return clientID, secret, ok && ok2
}

func invalidClient(c *httpx.Ctx) error {
	c.W.Header().Set("Cache-Control", "no-store")
	c.W.Header().Set("WWW-Authenticate", `Basic realm="orbit"`)
	return c.JSON(http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
}

func validVerifier(verifier string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for i := 0; i < len(verifier); i++ {
		c := verifier[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0) {
			return false
		}
	}
	return true
}

func parseForm(body string) [][2]string {
	var pairs [][2]string
	for _, part := range strings.Split(body, "&") {
		if part == "" {
			continue
		}
		name, value, _ := strings.Cut(part, "=")
		pairs = append(pairs, [2]string{formDecode(name), formDecode(value)})
	}
	return pairs
}

// Token serves /oauth/token for an app client (oauth.AppClients).
func (s *State) Token(c *httpx.Ctx, body []byte) error {
	err := s.issue(c, body)
	if err != nil {
		slog.Warn("OpenID Connect token", "error", err.Error())
		return oauthError(c, http.StatusServiceUnavailable, "temporarily_unavailable")
	}
	return nil
}

func (s *State) issue(c *httpx.Ctx, body []byte) error {
	ctx := c.Context()
	form := parseForm(string(body))
	field := func(name string) (string, bool) {
		for _, pair := range form {
			if pair[0] == name {
				return pair[1], true
			}
		}
		return "", false
	}
	clientID, secret, ok := clientCredentials(c.R, form)
	if !ok {
		return invalidClient(c)
	}
	app, err := s.appByClient(ctx, clientID)
	if err != nil {
		return err
	}
	if app == nil || app.secretHash == nil || subtle.ConstantTimeCompare(app.secretHash, hashOf(secret)) != 1 {
		return invalidClient(c)
	}
	badGrant := func() error { return oauthError(c, http.StatusBadRequest, "invalid_grant") }
	if grant, _ := field("grant_type"); grant != "authorization_code" {
		return oauthError(c, http.StatusBadRequest, "unsupported_grant_type")
	}
	code, hasCode := field("code")
	redirectURI, hasRedirect := field("redirect_uri")
	if !hasCode || !hasRedirect {
		return oauthError(c, http.StatusBadRequest, "invalid_request")
	}
	codeHash := hashOf(code)
	now := int64(timestamp.Now())
	// Getting the key may make it, which is slow: that happens before the writers' lock is taken.
	kid, key, ok := s.signingKey(ctx)
	if !ok {
		return oauthError(c, http.StatusServiceUnavailable, "temporarily_unavailable")
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var userID, storedRedirect, scope string
	var nonce, challenge *string
	var usedAt *int64
	var expiresAt int64
	err = tx.QueryRowContext(ctx, "SELECT user_id, redirect_uri, scope, nonce, code_challenge, used_at, expires_at "+
		"FROM app_oidc_codes WHERE code_hash = $1 AND app_id = $2", codeHash, app.id).Scan(&userID, &storedRedirect,
		&scope, &nonce, &challenge, &usedAt, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return badGrant()
	}
	if err != nil {
		return err
	}
	if usedAt != nil {
		// A second use means the code leaked: what the first use gave ends too.
		if _, err := tx.ExecContext(ctx, "DELETE FROM app_oidc_tokens WHERE code_hash = $1", codeHash); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return badGrant()
	}
	if expiresAt <= now || storedRedirect != redirectURI {
		return badGrant()
	}
	verifier, hasVerifier := field("code_verifier")
	switch {
	case challenge == nil && !hasVerifier:
	case challenge != nil && hasVerifier && validVerifier(verifier):
		digest := sha256.Sum256([]byte(verifier))
		if base64.RawURLEncoding.EncodeToString(digest[:]) != *challenge {
			return badGrant()
		}
	default:
		return badGrant()
	}
	if _, err := tx.ExecContext(ctx, "UPDATE app_oidc_codes SET used_at = $1 WHERE code_hash = $2", now, codeHash); err != nil {
		return err
	}
	member, err := s.person(ctx, app, userID)
	if err != nil {
		return err
	}
	if member == nil {
		if err := tx.Commit(); err != nil {
			return err
		}
		return badGrant()
	}
	access := "orbit-app-a-" + opaqueToken()
	digest := sha256.Sum256([]byte(access))
	claims := s.personClaims(app, userID, member, scope)
	claims["iss"], claims["aud"] = s.origin, clientID
	claims["iat"], claims["exp"] = now/1000, now/1000+tokenSeconds
	claims["at_hash"] = base64.RawURLEncoding.EncodeToString(digest[:16])
	if nonce != nil {
		claims["nonce"] = *nonce
	}
	idToken, ok := signJWT(kid, key, claims)
	if !ok {
		return oauthError(c, http.StatusInternalServerError, "server_error")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM app_oidc_tokens WHERE expires_at <= $1", now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO app_oidc_tokens (access_hash, app_id, user_id, code_hash, scope, "+
		"expires_at) VALUES ($1, $2, $3, $4, $5, $6)", digest[:], app.id, userID, codeHash, scope,
		now+tokenSeconds*1000); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	c.W.Header().Set("Pragma", "no-cache")
	return c.OK(map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": tokenSeconds,
		"id_token": idToken, "scope": scope})
}

// ---- userinfo: the only place an app's access token works

func (s *State) userinfo(c *httpx.Ctx) error {
	refuse := func() error {
		c.W.Header().Set("Cache-Control", "no-store")
		c.W.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		return c.Status(http.StatusUnauthorized)
	}
	token, ok := httpx.BearerToken(c.R.Header)
	if !ok {
		return refuse()
	}
	ctx := c.Context()
	claims, err := func() (map[string]any, error) {
		var appID, userID, scope string
		err := s.db.Pool().QueryRowContext(ctx, "SELECT app_id, user_id, scope FROM app_oidc_tokens "+
			"WHERE access_hash = $1 AND expires_at > $2", hashOf(token), timestamp.Now()).Scan(&appID, &userID, &scope)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		app, err := scanApp(s.db.Pool().QueryRowContext(ctx, "SELECT "+columns+" FROM workspace_apps WHERE id = $1", appID).Scan)
		if err != nil {
			return nil, err
		}
		member, err := s.person(ctx, &app, userID)
		if err != nil || member == nil {
			return nil, err
		}
		return s.personClaims(&app, userID, member, scope), nil
	}()
	if err != nil {
		slog.Warn("OpenID Connect userinfo", "error", err.Error())
		return c.Status(http.StatusServiceUnavailable)
	}
	if claims == nil {
		return refuse()
	}
	c.W.Header().Set("Cache-Control", "no-store")
	return c.OK(claims)
}
