// Package apps is the fork's custom web apps of a workspace (Rust apps/mod.rs): one place to open them, with one
// login. Orbit does not host them. Owners and admins set them up (/workspace-apps); members with an allowed role
// list them and open a same-origin wrapper document (/apps/{slug}/frame) with its own CSP. Every other member gets
// a 404. oidc.go is "Sign in with Orbit". Like the agent's routes, these are not in the OpenAPI contract.
package apps

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
	"github.com/coollabsio/orbit/server/internal/session"
)

var roles = []string{"owner", "admin", "member"}

// icons an app can have, in picker order: equal to APP_ICONS in apps/web/src/features/apps/appIcons.ts.
var icons = []string{"shop", "shopping-cart", "shopping-bag", "box", "truck", "tag", "discount", "receipt", "card",
	"wallet", "barcode", "gift", "people", "message", "instagram", "global", "category", "code", "chart", "cloud",
	"book", "driver", "cpu", "link"}

const (
	defaultIcon     = "category"
	maxApps         = 100
	maxRedirectURIs = 10
	// ClientPrefix starts the client id of every app.
	ClientPrefix = "orbit-app-"
	sandbox      = "allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox allow-downloads"
	allow        = "fullscreen; clipboard-write"
)

// State is AppsState.
type State struct {
	db        *db.Database
	auth      *session.Authenticator
	origin    string
	appKey    *[32]byte
	allowHTTP bool
	// appHost is ORBIT_PUBLIC_APP_URL: its origin and host[:port] in lower case.
	appOrigin, appAuthority string
	// frameCheck tells whether Orbit may frame an address (bookmarks.go); tests replace it.
	frameCheck func(ctx context.Context, address string) *bool
}

// New is AppsState::new. allowHTTP is for a development server only.
func New(database *db.Database, auth *session.Authenticator, origin string, appKey *[32]byte, allowHTTP bool) *State {
	s := &State{db: database, auth: auth, origin: strings.TrimRight(origin, "/"), appKey: appKey, allowHTTP: allowHTTP}
	s.frameCheck = s.checkFraming
	return s
}

// WithFrameCheck replaces the server's framing check (tests).
func (s *State) WithFrameCheck(check func(ctx context.Context, address string) *bool) *State {
	s.frameCheck = check
	return s
}

// WithAppOrigin lets browsers sign in to apps on the phone app's public host (ORBIT_PUBLIC_APP_URL).
func (s *State) WithAppOrigin(origin string) *State {
	origin = strings.ToLower(strings.TrimRight(origin, "/"))
	if _, authority, ok := strings.Cut(origin, "://"); ok && origin != "" {
		s.appOrigin, s.appAuthority = origin, authority
	}
	return s
}

// authorizationURL is the Auth URL an app enters: on the phone app's public host when there is one, because
// ORBIT_PUBLIC_ORIGIN can be behind a login that a phone cannot pass. iss stays ORBIT_PUBLIC_ORIGIN.
func (s *State) authorizationURL() string {
	if s.appOrigin != "" {
		return s.appOrigin + "/oauth/authorize"
	}
	return s.origin + "/oauth/authorize"
}

// onAppHost is the phone app's public origin, when r came in on its host.
func (s *State) onAppHost(r *http.Request) string {
	if s.appAuthority != "" && strings.EqualFold(r.Host, s.appAuthority) {
		return s.appOrigin
	}
	return ""
}

// Register mounts the app routes and the OpenID Connect endpoints.
func Register(r *httpx.Router, s *State) {
	const admin = "/api/v1/workspaces/{workspace_id}/workspace-apps"
	const list = "/api/v1/workspaces/{workspace_id}/apps"
	r.HandleUndocumented("GET "+list, s.visible)
	r.HandleUndocumented("GET "+list+"/{slug}/frame", s.frame)
	r.HandleUndocumented("GET "+admin, s.list)
	r.HandleUndocumented("POST "+admin, s.create)
	r.HandleUndocumented("PATCH "+admin+"/{app_id}", s.update)
	r.HandleUndocumented("DELETE "+admin+"/{app_id}", s.remove)
	r.HandleUndocumented("POST "+admin+"/{app_id}/rotate-secret", s.rotateSecret)
	r.HandleUndocumented("GET /api/v1/workspaces/{workspace_id}/bookmarks", s.bookmarks)
	r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/bookmarks", s.addBookmark)
	r.HandleUndocumented("DELETE /api/v1/workspaces/{workspace_id}/bookmarks/{bookmark_id}", s.removeBookmark)
	r.HandleUndocumented("GET /api/v1/workspaces/{workspace_id}/bookmarks/{bookmark_id}/frame", s.bookmarkFrame)
	r.HandleUndocumented("POST /api/v1/apps/sign-in", s.signInHandOff)
	r.HandleUndocumented("GET /.well-known/openid-configuration", publicCORS(s.discovery))
	r.HandleUndocumented("GET /oauth/jwks", publicCORS(s.jwks))
	r.HandleUndocumented("GET /oauth/userinfo", publicCORS(s.userinfo))
	r.HandleUndocumented("POST /oauth/userinfo", publicCORS(s.userinfo))
}

// ---- errors

func problem(status int, code, detail string) *httpx.Error {
	return httpx.NewError(status, code, http.StatusText(status), detail)
}

func notFound() *httpx.Error { return problem(http.StatusNotFound, "not_found", "Not found.") }

func unavailable(err error) *httpx.Error {
	slog.Warn("workspace apps", "error", err.Error())
	return problem(http.StatusServiceUnavailable, "unavailable", "Try again in a moment.")
}

func invalid(detail string) *httpx.Error {
	return problem(http.StatusUnprocessableEntity, "validation_failed", detail)
}

// ---- the wrapper document

func escapeHTML(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;").Replace(text)
}

// frameCSP is the CSP of the wrapper document; "" when an address is not safe to write.
func frameCSP(app *webURL, redirectURIs []string, signIn bool, appHost string) string {
	if !app.plainHost() {
		return ""
	}
	sources := []string{app.origin()}
	if signIn {
		sources = append(sources, "'self'")
		if appHost != "" {
			sources = append(sources, appHost)
		}
		for _, redirect := range redirectURIs {
			parsed, err := parseWebURL(redirect)
			if err != nil || !parsed.plainHost() {
				return ""
			}
			origin := parsed.origin()
			if !containsString(sources, origin) {
				sources = append(sources, origin)
			}
		}
	}
	return "default-src 'none'; style-src 'unsafe-inline'; frame-src " + strings.Join(sources, " ") +
		"; frame-ancestors 'self'; base-uri 'none'; form-action 'none'"
}

// frameHTML is the script-free document with one full-size frame of the app (data-src: the Orbit page sets src).
func frameHTML(name string, app *webURL) string {
	name = escapeHTML(name)
	src := escapeHTML(app.String())
	return "<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>" + name + "</title>" +
		"<style>html,body{margin:0;height:100%}iframe{display:block;border:0;width:100%;height:100%}</style></head>" +
		"<body><iframe data-src=\"" + src + "\" title=\"" + name + "\" sandbox=\"" + sandbox + "\" allow=\"" + allow +
		"\" referrerpolicy=\"strict-origin\"></iframe></body></html>"
}

// ---- storage

type workspaceApp struct {
	id, workspaceID, slug, name, icon, url, openMode string
	allowedRoles, redirectURIs                       []string
	clientID                                         *string
	secretHash                                       []byte
	createdAt, updatedAt                             int64
}

const columns = "id, workspace_id, slug, name, icon, url, allowed_roles, open_mode, oidc_client_id, oidc_secret_hash, " +
	"oidc_redirect_uris, created_at, updated_at"

func strings2(value string) []string {
	var list []string
	if json.Unmarshal([]byte(value), &list) != nil || list == nil {
		return []string{}
	}
	return list
}

func scanApp(scan func(dest ...any) error) (workspaceApp, error) {
	var a workspaceApp
	var allowed, redirects string
	err := scan(&a.id, &a.workspaceID, &a.slug, &a.name, &a.icon, &a.url, &allowed, &a.openMode, &a.clientID,
		&a.secretHash, &redirects, &a.createdAt, &a.updatedAt)
	a.allowedRoles, a.redirectURIs = strings2(allowed), strings2(redirects)
	return a, err
}

func (a *workspaceApp) allows(role policy.WorkspaceRole) bool {
	return containsString(a.allowedRoles, role.String())
}

func (s *State) loadAll(ctx context.Context, workspaceID id.ID) ([]workspaceApp, error) {
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT "+columns+" FROM workspace_apps WHERE workspace_id = $1 "+
		"ORDER BY lower(name), id", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	apps := []workspaceApp{}
	for rows.Next() {
		app, err := scanApp(rows.Scan)
		if err != nil {
			return nil, err
		}
		apps = append(apps, app)
	}
	return apps, rows.Err()
}

// RevokeMember ends a removed member's sign-ins to the workspace's apps, in the transaction of the removal (S4
// calls it where a member leaves).
func RevokeMember(ctx context.Context, tx *sql.Tx, workspaceID, userID id.ID) error {
	// and their own bookmarks there
	if _, err := tx.ExecContext(ctx, "DELETE FROM personal_bookmarks WHERE workspace_id = $1 AND user_id = $2",
		workspaceID, userID); err != nil {
		return err
	}
	for _, table := range []string{"app_oidc_tokens", "app_oidc_codes"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE user_id = $1 AND app_id IN "+
			"(SELECT id FROM workspace_apps WHERE workspace_id = $2)", userID, workspaceID); err != nil {
			return err
		}
	}
	return nil
}

func revokeApp(ctx context.Context, tx *sql.Tx, appID string) error {
	for _, table := range []string{"app_oidc_tokens", "app_oidc_codes"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE app_id = $1", appID); err != nil {
			return err
		}
	}
	return nil
}

// ---- who asks

// member is a person (never an agent session) who is a member of the live workspace; otherwise a 404.
func (s *State) member(c *httpx.Ctx) (*policy.Actor, id.ID, error) {
	sess, err := s.auth.Require(c)
	if err != nil {
		return nil, id.ID{}, err
	}
	var agent db.Flag
	if err := s.db.Pool().QueryRowContext(c.Context(), "SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE session_id = $1)",
		sess.ID).Scan(&agent); err != nil {
		return nil, id.ID{}, unavailable(err)
	}
	if agent {
		return nil, id.ID{}, problem(http.StatusForbidden, "agent_scope", "The agent cannot use this route.")
	}
	workspaceID, err := id.Parse(c.Path("workspace_id"))
	if err != nil {
		return nil, id.ID{}, notFound()
	}
	actor, err := access.ChatActor(c.Context(), s.db.Pool(), workspaceID, sess.User.ID)
	if err != nil {
		return nil, id.ID{}, unavailable(err)
	}
	if actor == nil {
		return nil, id.ID{}, notFound()
	}
	return actor, workspaceID, nil
}

func (s *State) manager(c *httpx.Ctx) (id.ID, id.ID, error) {
	actor, workspaceID, err := s.member(c)
	if err != nil {
		return id.ID{}, id.ID{}, err
	}
	if !actor.Can(policy.AppsManage) {
		return id.ID{}, id.ID{}, problem(http.StatusForbidden, "forbidden", "Only workspace owners and admins can set up apps.")
	}
	return actor.UserID, workspaceID, nil
}

// ---- for members

type appView struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Icon     string `json:"icon"`
	URL      string `json:"url"`
	OpenMode string `json:"open_mode"`
	// Frame: "allowed", "blocked" or "unknown" (bookmarks.go).
	Frame string `json:"frame"`
}

func (s *State) visible(c *httpx.Ctx) error {
	actor, workspaceID, err := s.member(c)
	if err != nil {
		return err
	}
	apps, err := s.loadAll(c.Context(), workspaceID)
	if err != nil {
		return unavailable(err)
	}
	frames, err := s.frames(c.Context(), workspaceID)
	if err != nil {
		return unavailable(err)
	}
	items := []appView{}
	for _, app := range apps {
		if app.allows(actor.Role) {
			frame := frames[app.slug]
			if frame == "" {
				frame = frameUnknown
			}
			items = append(items, appView{Slug: app.slug, Name: app.name, Icon: app.icon, URL: app.url, OpenMode: app.openMode,
				Frame: frame})
		}
	}
	return c.OK(map[string]any{"items": items})
}

func (s *State) frame(c *httpx.Ctx) error {
	actor, workspaceID, err := s.member(c)
	if err != nil {
		return err
	}
	app, err := scanApp(s.db.Pool().QueryRowContext(c.Context(), "SELECT "+columns+" FROM workspace_apps "+
		"WHERE workspace_id = $1 AND slug = $2", workspaceID, c.Path("slug")).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return unavailable(err)
	}
	if !app.allows(actor.Role) || app.openMode != "embed" {
		return notFound()
	}
	return s.writeFrame(c, app.name, app.url, app.redirectURIs, app.clientID != nil)
}

// writeFrame answers the wrapper document of address, with its CSP; a 404 when the address is not safe to write.
func (s *State) writeFrame(c *httpx.Ctx, name, address string, redirectURIs []string, signIn bool) error {
	// Checked again: the public origin of the server may have changed since the app was saved.
	url, detail := checkAppURL(address, s.origin, s.allowHTTP)
	if detail != "" {
		return notFound()
	}
	policy := frameCSP(url, redirectURIs, signIn, s.appOrigin)
	if policy == "" || strings.ContainsAny(policy, "\r\n\x00") {
		return notFound()
	}
	headers := c.W.Header()
	headers.Set("Content-Type", "text/html; charset=utf-8")
	headers.Set("Content-Security-Policy", policy)
	headers.Set("Cache-Control", "no-store")
	c.W.WriteHeader(http.StatusOK)
	_, _ = c.W.Write([]byte(frameHTML(name, url)))
	return nil
}

// ---- for owners and admins

type signIn struct {
	ClientID     string   `json:"client_id"`
	RedirectURIs []string `json:"redirect_uris"`
	Issuer       string   `json:"issuer"`
	DiscoveryURL string   `json:"discovery_url"`
	// AuthorizationURL is the Auth URL to enter in the app (authorization_endpoint).
	AuthorizationURL string `json:"authorization_url"`
}

type managedApp struct {
	ID           string   `json:"id"`
	Slug         string   `json:"slug"`
	Name         string   `json:"name"`
	Icon         string   `json:"icon"`
	URL          string   `json:"url"`
	AllowedRoles []string `json:"allowed_roles"`
	OpenMode     string   `json:"open_mode"`
	SignIn       *signIn  `json:"sign_in"`
	CreatedAt    int64    `json:"created_at"`
	UpdatedAt    int64    `json:"updated_at"`
	// ClientSecret is only in the answer that made it: Orbit keeps a hash.
	ClientSecret *string `json:"client_secret,omitempty"`
}

func (s *State) managed(app workspaceApp, secret *string) managedApp {
	m := managedApp{ID: app.id, Slug: app.slug, Name: app.name, Icon: app.icon, URL: app.url,
		AllowedRoles: app.allowedRoles, OpenMode: app.openMode, CreatedAt: app.createdAt, UpdatedAt: app.updatedAt,
		ClientSecret: secret}
	if app.clientID != nil {
		m.SignIn = &signIn{ClientID: *app.clientID, RedirectURIs: app.redirectURIs, Issuer: s.origin,
			DiscoveryURL: s.origin + "/.well-known/openid-configuration", AuthorizationURL: s.authorizationURL()}
	}
	return m
}

type input struct {
	Name         *string   `json:"name"`
	Slug         *string   `json:"slug"`
	Icon         *string   `json:"icon"`
	URL          *string   `json:"url"`
	AllowedRoles *[]string `json:"allowed_roles"`
	OpenMode     *string   `json:"open_mode"`
	// RedirectURIs non-empty turns sign-in on (and makes the client), empty turns it off.
	RedirectURIs *[]string `json:"redirect_uris"`
}

func slugFrom(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r < utf8.RuneSelf {
			r = rune(strings.ToLower(string(r))[0])
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	slug := strings.TrimRight(b.String(), "-")
	if len(slug) > 40 {
		slug = slug[:40]
	}
	return strings.TrimRight(slug, "-")
}

func validSlug(slug string) bool {
	if len(slug) < 1 || len(slug) > 40 || strings.HasPrefix(slug, "-") || strings.HasSuffix(slug, "-") {
		return false
	}
	for i := 0; i < len(slug); i++ {
		c := slug[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func opaqueToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func newSecret() (string, []byte) {
	secret := "orbit-app-s-" + opaqueToken()
	sum := sha256.Sum256([]byte(secret))
	return secret, sum[:]
}

// apply applies the input and returns the new client secret if this change made one.
func (s *State) apply(app *workspaceApp, in *input) (*string, error) {
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || utf8.RuneCountInString(name) > 80 {
			return nil, invalid("Give the app a name of up to 80 characters.")
		}
		app.name = name
	}
	if in.Slug != nil {
		if !validSlug(*in.Slug) {
			return nil, invalid("The address may have lowercase letters, digits and hyphens.")
		}
		app.slug = *in.Slug
	}
	if app.slug == "" {
		if app.slug = slugFrom(app.name); app.slug == "" {
			return nil, invalid("Give the app an address.")
		}
	}
	if in.Icon != nil {
		if !containsString(icons, *in.Icon) {
			return nil, invalid("Choose one of the icons.")
		}
		app.icon = *in.Icon
	}
	if in.URL != nil {
		url, detail := checkAppURL(*in.URL, s.origin, s.allowHTTP)
		if detail != "" {
			return nil, invalid(detail)
		}
		app.url = url.String()
	}
	if app.url == "" {
		return nil, invalid("Enter the address of the app.")
	}
	if in.AllowedRoles != nil {
		chosen := []string{}
		for _, role := range roles {
			if containsString(*in.AllowedRoles, role) {
				chosen = append(chosen, role)
			}
		}
		unknown := false
		for _, name := range *in.AllowedRoles {
			unknown = unknown || !containsString(roles, name)
		}
		if len(chosen) == 0 || unknown {
			return nil, invalid("Choose at least one known role.")
		}
		app.allowedRoles = chosen
	}
	if in.OpenMode != nil {
		if *in.OpenMode != "embed" && *in.OpenMode != "new_tab" {
			return nil, invalid("Choose embed or new_tab.")
		}
		app.openMode = *in.OpenMode
	}
	var secret *string
	if in.RedirectURIs != nil {
		uris := *in.RedirectURIs
		if len(uris) > maxRedirectURIs {
			return nil, invalid("An app has at most 10 redirect URIs.")
		}
		for _, redirect := range uris {
			if detail := checkRedirectURI(redirect, s.origin, s.allowHTTP); detail != "" {
				return nil, invalid(detail)
			}
		}
		switch {
		case len(uris) == 0:
			app.clientID, app.secretHash = nil, nil
		case app.clientID == nil:
			if s.appKey == nil {
				return nil, problem(http.StatusConflict, "app_key_missing",
					"Sign-in needs ORBIT_APP_KEY on the server, to keep its signing key.")
			}
			plain, hash := newSecret()
			clientID := ClientPrefix + id.New().String()
			app.clientID, app.secretHash, secret = &clientID, hash, &plain
		}
		app.redirectURIs = append([]string{}, uris...)
	}
	return secret, nil
}

// save writes the app and its audit record; false: the address is taken or the limit is reached.
func (s *State) save(ctx context.Context, actor, workspaceID id.ID, app *workspaceApp, create bool, action, requestID string) (bool, error) {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if create {
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM workspace_apps WHERE workspace_id = $1", workspaceID).Scan(&count); err != nil {
			return false, err
		}
		if count >= maxApps {
			return false, nil
		}
	}
	var taken string
	err = tx.QueryRowContext(ctx, "SELECT id FROM workspace_apps WHERE workspace_id = $1 AND slug = $2 AND id <> $3",
		workspaceID, app.slug, app.id).Scan(&taken)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	allowed, _ := json.Marshal(app.allowedRoles)
	redirects, _ := json.Marshal(app.redirectURIs)
	if _, err := tx.ExecContext(ctx, "INSERT INTO workspace_apps (id, workspace_id, slug, name, icon, url, allowed_roles, "+
		"open_mode, oidc_client_id, oidc_secret_hash, oidc_redirect_uris, created_by, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) "+
		"ON CONFLICT (id) DO UPDATE SET slug = excluded.slug, name = excluded.name, icon = excluded.icon, "+
		"url = excluded.url, allowed_roles = excluded.allowed_roles, open_mode = excluded.open_mode, "+
		"oidc_client_id = excluded.oidc_client_id, oidc_secret_hash = excluded.oidc_secret_hash, "+
		"oidc_redirect_uris = excluded.oidc_redirect_uris, updated_at = excluded.updated_at",
		app.id, workspaceID, app.slug, app.name, app.icon, app.url, string(allowed), app.openMode, app.clientID,
		app.secretHash, string(redirects), actor, app.createdAt, app.updatedAt); err != nil {
		return false, err
	}
	if app.clientID == nil {
		if err := revokeApp(ctx, tx, app.id); err != nil {
			return false, err
		}
	}
	if err := auditApp(ctx, tx, workspaceID, actor, action, app, requestID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func auditApp(ctx context.Context, tx *sql.Tx, workspaceID, actor id.ID, action string, app *workspaceApp, requestID string) error {
	var resource *id.ID
	if parsed, err := id.Parse(app.id); err == nil {
		resource = &parsed
	}
	return audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actor, Action: action, Outcome: audit.Success,
		ResourceType: "workspace_app", ResourceID: resource, RequestID: requestID,
		Metadata: map[string]any{"slug": app.slug, "sign_in": app.clientID != nil}, Now: timestamp.Now()})
}

func (s *State) loadOne(ctx context.Context, workspaceID id.ID, appID string) (workspaceApp, error) {
	app, err := scanApp(s.db.Pool().QueryRowContext(ctx, "SELECT "+columns+" FROM workspace_apps WHERE workspace_id = $1 "+
		"AND id = $2", workspaceID, appID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return workspaceApp{}, notFound()
	}
	if err != nil {
		return workspaceApp{}, unavailable(err)
	}
	return app, nil
}

func conflict() *httpx.Error {
	return problem(http.StatusConflict, "workspace_app_conflict", "Another app uses this address, or the workspace has 100 apps.")
}

func (s *State) list(c *httpx.Ctx) error {
	_, workspaceID, err := s.manager(c)
	if err != nil {
		return err
	}
	apps, err := s.loadAll(c.Context(), workspaceID)
	if err != nil {
		return unavailable(err)
	}
	items := []managedApp{}
	for _, app := range apps {
		items = append(items, s.managed(app, nil))
	}
	return c.OK(map[string]any{"items": items, "can_sign_in": s.appKey != nil})
}

func decodeInput(c *httpx.Ctx) (*input, error) {
	var in input
	if err := c.DecodeJSON(&in); err != nil {
		return nil, err
	}
	return &in, nil
}

func (s *State) create(c *httpx.Ctx) error {
	actor, workspaceID, err := s.manager(c)
	if err != nil {
		return err
	}
	in, err := decodeInput(c)
	if err != nil {
		return err
	}
	now := int64(timestamp.Now())
	app := workspaceApp{id: id.New().String(), workspaceID: workspaceID.String(), icon: defaultIcon,
		allowedRoles: append([]string{}, roles...), openMode: "embed", redirectURIs: []string{}, createdAt: now,
		updatedAt: now}
	if in.Name == nil {
		return invalid("Give the app a name.")
	}
	secret, err := s.apply(&app, in)
	if err != nil {
		return err
	}
	if secret != nil {
		if err := s.ensureSigningKey(c.Context()); err != nil {
			return unavailable(err)
		}
	}
	saved, err := s.save(c.Context(), actor, workspaceID, &app, true, "app.created", c.RequestID())
	if err != nil {
		return unavailable(err)
	}
	if !saved {
		return conflict()
	}
	s.frameLater("workspace_apps", app.id, app.url)
	return c.Created(s.managed(app, secret))
}

func (s *State) update(c *httpx.Ctx) error {
	actor, workspaceID, err := s.manager(c)
	if err != nil {
		return err
	}
	app, err := s.loadOne(c.Context(), workspaceID, c.Path("app_id"))
	if err != nil {
		return err
	}
	in, err := decodeInput(c)
	if err != nil {
		return err
	}
	before := app.url
	secret, err := s.apply(&app, in)
	if err != nil {
		return err
	}
	app.updatedAt = int64(timestamp.Now())
	if secret != nil {
		if err := s.ensureSigningKey(c.Context()); err != nil {
			return unavailable(err)
		}
	}
	saved, err := s.save(c.Context(), actor, workspaceID, &app, false, "app.updated", c.RequestID())
	if err != nil {
		return unavailable(err)
	}
	if !saved {
		return conflict()
	}
	if app.url != before {
		// A new address is checked again (one statement on the app's own row).
		if _, err := s.db.Pool().ExecContext(c.Context(), "UPDATE workspace_apps SET frame_allowed = NULL, "+
			"frame_checked_at = NULL WHERE id = $1", app.id); err != nil {
			return unavailable(err)
		}
		s.frameLater("workspace_apps", app.id, app.url)
	}
	return c.OK(s.managed(app, secret))
}

func (s *State) remove(c *httpx.Ctx) error {
	actor, workspaceID, err := s.manager(c)
	if err != nil {
		return err
	}
	app, err := s.loadOne(c.Context(), workspaceID, c.Path("app_id"))
	if err != nil {
		return err
	}
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Its codes and tokens go with it (ON DELETE CASCADE).
		if _, err := tx.ExecContext(ctx, "DELETE FROM workspace_apps WHERE id = $1", app.id); err != nil {
			return err
		}
		if err := auditApp(ctx, tx, workspaceID, actor, "app.deleted", &app, c.RequestID()); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}

func (s *State) rotateSecret(c *httpx.Ctx) error {
	actor, workspaceID, err := s.manager(c)
	if err != nil {
		return err
	}
	app, err := s.loadOne(c.Context(), workspaceID, c.Path("app_id"))
	if err != nil {
		return err
	}
	if app.clientID == nil {
		return invalid("This app has no sign-in client. Add a redirect URI first.")
	}
	secret, hash := newSecret()
	app.secretHash = hash
	app.updatedAt = int64(timestamp.Now())
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "UPDATE workspace_apps SET oidc_secret_hash = $1, updated_at = $2 WHERE id = $3",
			app.secretHash, app.updatedAt, app.id); err != nil {
			return err
		}
		// A rotation usually means a leak: what the old secret obtained ends too.
		if err := revokeApp(ctx, tx, app.id); err != nil {
			return err
		}
		if err := auditApp(ctx, tx, workspaceID, actor, "app.secret_rotated", &app, c.RequestID()); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	return c.OK(s.managed(app, &secret))
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
