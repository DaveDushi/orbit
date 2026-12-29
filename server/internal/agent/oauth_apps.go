package agent

// OAuth apps registered by hand (agent_oauth_apps). Some authorization servers have neither a client ID metadata
// document nor dynamic client registration: Google's remote MCP servers need a client made in the Google Cloud
// console (https://docs.cloud.google.com/mcp/authenticate-mcp: "Google and Google Cloud remote MCP servers don't
// support Dynamic Client Registration or OAuth Client ID Metadata Documents"). An owner or admin pastes its client ID
// and secret once per workspace; every MCP sign-in whose authorization server is that app's issuer uses it (Google
// Analytics now; Search Console, Workspace later). The app is chosen by the discovered issuer, never by the catalog
// entry, so the secret only goes to that issuer's token endpoint. The secret is sealed and never shown again.

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

// OAuthApp is an authorization server whose clients are registered by hand.
type OAuthApp struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Issuer string `json:"issuer"`
	// Console is where the client is made; Docs the steps.
	Console string `json:"console"`
	Docs    string `json:"docs"`
	// clientIDSuffix catches a pasted value that is not a client ID.
	clientIDSuffix string
	// authorizeParams are added to the authorization URL.
	authorizeParams [][2]string
	// identityScope is added to every sign-in's scope, so the token answer names the account ("connected as …").
	identityScope string
	// The capture recipe (browser_save_oauth_client): the sites whose page may show a new client, and the client ID's
	// and secret's shapes (RE2 and JavaScript alike: the page script finds them, Orbit checks them again).
	captureHosts                   []string
	clientIDPattern, secretPattern string
	// apis are the APIs the connectors of the app need on (the setup guide).
	apis []string
	// setup is the guide for an agent that makes the client in the driver's browser: {redirect_uri}, {scopes} and
	// {apis} are filled in (oauthSetupGuide).
	setup string
}

// OAuthApps is the authorization servers Orbit knows that need a registered app.
var OAuthApps = []OAuthApp{
	{ID: "google", Name: "Google", Issuer: "https://accounts.google.com",
		Console: "https://console.cloud.google.com/apis/credentials",
		Docs:    "https://developers.google.com/identity/protocols/oauth2/web-server",
		// Google gives a refresh token only for offline access, and again after the first time only with consent.
		// include_granted_scopes: one grant for every Google connector of the person (incremental authorization,
		// https://developers.google.com/identity/protocols/oauth2/web-server#incrementalAuth), so the second connector
		// adds its scopes to the first one's grant instead of a separate one.
		clientIDSuffix: ".apps.googleusercontent.com",
		authorizeParams: [][2]string{{"access_type", "offline"}, {"prompt", "consent"},
			{"include_granted_scopes", "true"}},
		identityScope: "openid email",
		// Google shows a new client's secret once, in the "OAuth client created" dialog (since June 2025 the client's
		// page masks it: https://support.google.com/cloud/answer/15549257); secrets start with GOCSPX- since 2021.
		captureHosts:    []string{"console.cloud.google.com"},
		clientIDPattern: `[0-9]{6,20}-[a-z0-9]{16,40}\.apps\.googleusercontent\.com`,
		secretPattern:   `GOCSPX-[A-Za-z0-9_-]{20,48}`,
		apis: []string{"analyticsdata.googleapis.com", "analyticsadmin.googleapis.com", "searchconsole.googleapis.com",
			"youtube.googleapis.com", "youtubeanalytics.googleapis.com"},
		setup: `Set up Orbit's Google app in the driver's browser yourself (browser tools), step by step. Ask the driver
only for what Google needs a person for (their Google sign-in, a 2-step check, a consent or terms click): they do it
with Take control in the browser's live view, then you go on.
1. https://console.cloud.google.com: pick a project with the project picker in the top bar, or create one ("Orbit").
   Use ?project=<project id> on the addresses below.
2. Enable each API: https://console.cloud.google.com/apis/library/<api>?project=<project id> → Enable. APIs: {apis}.
3. Google Auth Platform (https://console.cloud.google.com/auth/overview): Get started / Branding: app name Orbit, the
   driver's Google email as user support and developer contact email; under Authorized domains add {domain}.
4. Audience: Internal when the project belongs to a Google Workspace organization (only its people sign in; no 7-day
   limit, no verification). Else External, then click "Publish app" (In production): in the Testing status Google ends
   every sign-in 7 days after it is made. An unverified app works for the team: Google shows "Google hasn't verified
   this app", and the person clicks Advanced → Go to Orbit (verification is only for an app that strangers use).
5. Data access → Add or remove scopes: add all of {scopes} (paste them in "Manually add scopes"), then Update and Save.
   One Google sign-in then serves every Google connector (Analytics, Search Console, YouTube).
6. Clients → Create client: Application type "Web application", name Orbit, Authorized redirect URIs: exactly
   {redirect_uri} (no other one is needed). Create.
7. The dialog "OAuth client created" shows the client ID and secret. Never read, copy, download or type them: while the
   dialog is open, call browser_save_oauth_client with provider google; Orbit reads them from the page itself and asks
   the driver to approve. Google shows a secret only once: if the dialog is closed, open the client (Clients → Orbit),
   use "Add secret", and call it while the new secret shows.
8. Then call connect_card again for the connector the driver wanted.`},
}

func oauthAppByID(appID string) *OAuthApp {
	for index := range OAuthApps {
		if OAuthApps[index].ID == appID {
			return &OAuthApps[index]
		}
	}
	return nil
}

// oauthAppFor is the app whose issuer is issuer; nil for an authorization server that registers clients itself.
func oauthAppFor(issuer string) *OAuthApp {
	for index := range OAuthApps {
		if sameIssuer(OAuthApps[index].Issuer, issuer) {
			return &OAuthApps[index]
		}
	}
	return nil
}

// sameIssuer: the same issuer, also when one names an issuer without a path with a trailing slash (Google's
// protected resource metadata says "https://accounts.google.com/", its own metadata "https://accounts.google.com").
func sameIssuer(a, b string) bool {
	if a == b {
		return true
	}
	trimmed := func(text string) string {
		if rest, ok := strings.CutSuffix(text, "/"); ok && strings.Count(rest, "/") == 2 {
			return rest
		}
		return text
	}
	return trimmed(a) == trimmed(b)
}

// appClient is the workspace's client of app, with its secret; nil when none is set.
func (s *Service) appClient(ctx context.Context, workspaceID string, app *OAuthApp) (*registeredClient, error) {
	var (
		clientID string
		sealed   []byte
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT client_id, sealed_client_secret FROM agent_oauth_apps "+
		"WHERE workspace_id = $1 AND app = $2", workspaceID, app.ID).Scan(&clientID, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if s.appKey == nil {
		return nil, errors.New("no app key")
	}
	secret, err := secretbox.DecryptSecret(s.appKey, sealed)
	if err != nil {
		return nil, err
	}
	return &registeredClient{ClientID: clientID, ClientSecret: &secret, AuthMethod: "client_secret_post", App: app.ID}, nil
}

// workspaceOf is the workspace of an integration.
func (s *Service) workspaceOf(ctx context.Context, integrationID string) (string, error) {
	var workspaceID string
	err := s.db.Pool().QueryRowContext(ctx, "SELECT workspace_id FROM agent_integrations WHERE id = $1", integrationID).
		Scan(&workspaceID)
	return workspaceID, err
}

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		base := "/api/v1/workspaces/{workspace_id}/connectors/oauth-apps"
		r.HandleUndocumented("GET "+base, s.listOAuthApps)
		r.HandleUndocumented("PUT "+base+"/{app_id}", s.setOAuthApp)
		r.HandleUndocumented("DELETE "+base+"/{app_id}", s.deleteOAuthApp)
	})
}

type oauthAppView struct {
	OAuthApp
	Configured bool `json:"configured"`
	// RedirectURI is what the console must list as an authorized redirect URI.
	RedirectURI string `json:"redirect_uri"`
	// ClientID: owners and admins only. The secret is never shown.
	ClientID  *string `json:"client_id,omitempty"`
	UpdatedAt *int64  `json:"updated_at,omitempty"`
}

// listOAuthApps is every known app and whether the workspace set it up; members see only that.
func (s *Service) listOAuthApps(c *httpx.Ctx) error {
	_, workspaceID, actor, err := s.connectorMember(c)
	if err != nil {
		return err
	}
	rows, err := s.db.Pool().QueryContext(c.Context(), "SELECT app, client_id, updated_at FROM agent_oauth_apps "+
		"WHERE workspace_id = $1", workspaceID)
	if err != nil {
		return unavailable(err)
	}
	defer rows.Close()
	type saved struct {
		clientID  string
		updatedAt int64
	}
	set := map[string]saved{}
	for rows.Next() {
		var app string
		var row saved
		if err := rows.Scan(&app, &row.clientID, &row.updatedAt); err != nil {
			return unavailable(err)
		}
		set[app] = row
	}
	if err := rows.Err(); err != nil {
		return unavailable(err)
	}
	manage := actor.Can(policy.AgentsManage)
	items := []oauthAppView{}
	for _, app := range OAuthApps {
		view := oauthAppView{OAuthApp: app, RedirectURI: s.publicOrigin + MCPCallbackPath}
		if row, ok := set[app.ID]; ok {
			view.Configured = true
			if manage {
				view.ClientID, view.UpdatedAt = &row.clientID, &row.updatedAt
			}
		}
		items = append(items, view)
	}
	return c.OK(map[string]any{"items": items})
}

// cleanCredential is a pasted client ID or secret: trimmed, one word, printable, at most max characters.
func cleanCredential(text string, maxLength int) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || len(trimmed) > maxLength || strings.IndexFunc(trimmed, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0 {
		return "", false
	}
	return trimmed, true
}

// setOAuthApp saves the workspace's client of an app (owners and admins). Sign-ins made with an older client keep
// working until the service refuses them; a refresh always uses the saved client.
func (s *Service) setOAuthApp(c *httpx.Ctx) error {
	var body struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if !axumJSON(c, &body) {
		return nil
	}
	current, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	app := oauthAppByID(c.Path("app_id"))
	if app == nil {
		return notFound()
	}
	if s.appKey == nil {
		return invalid("The server has no ORBIT_APP_KEY, so it cannot keep a secret.")
	}
	clientID, ok := cleanCredential(body.ClientID, 1_024)
	if !ok || !strings.HasSuffix(clientID, app.clientIDSuffix) {
		return invalid("That is not a " + app.Name + " client ID (it ends with " + app.clientIDSuffix + ").")
	}
	secret, ok := cleanCredential(body.ClientSecret, 4_096)
	if !ok {
		return invalid("Paste the client secret.")
	}
	if err := s.saveOAuthApp(c.Context(), workspaceID, current.User.ID, app, clientID, secret, c.RequestID(),
		map[string]any{"app": app.ID}); err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}

// saveOAuthApp seals and saves the workspace's client of app, with its audit row (metadata: never the secret).
func (s *Service) saveOAuthApp(ctx context.Context, workspaceID, user id.ID, app *OAuthApp, clientID, secret,
	requestID string, metadata map[string]any) error {
	sealed, err := secretbox.EncryptSecret(s.appKey, secret)
	if err != nil {
		return err
	}
	if _, err := s.db.Pool().ExecContext(ctx, "INSERT INTO agent_oauth_apps (workspace_id, app, client_id, "+
		"sealed_client_secret, updated_by, updated_at) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (workspace_id, app) "+
		"DO UPDATE SET client_id = excluded.client_id, sealed_client_secret = excluded.sealed_client_secret, "+
		"updated_by = excluded.updated_by, updated_at = excluded.updated_at", workspaceID, app.ID, clientID, sealed,
		user, timestamp.Now()); err != nil {
		return err
	}
	s.recordIntegration(ctx, workspaceID, user, "agent_oauth_app.set", audit.Success, "", requestID, metadata)
	return nil
}

// deleteOAuthApp removes the workspace's client of an app (owners and admins): its sign-ins end at their next refresh.
func (s *Service) deleteOAuthApp(c *httpx.Ctx) error {
	current, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	app := oauthAppByID(c.Path("app_id"))
	if app == nil {
		return notFound()
	}
	ctx := c.Context()
	if _, err := s.db.Pool().ExecContext(ctx, "DELETE FROM agent_oauth_apps WHERE workspace_id = $1 AND app = $2",
		workspaceID, app.ID); err != nil {
		return unavailable(err)
	}
	s.recordIntegration(ctx, workspaceID, current.User.ID, "agent_oauth_app.delete", audit.Success, "", c.RequestID(),
		map[string]any{"app": app.ID})
	return c.NoContent()
}

// refreshClient is the client a refresh of conn uses: the workspace's saved one for an app client (so a new secret
// applies at once), else the sealed one. nil: the app's client was removed, the sign-in ends.
func (s *Service) refreshClient(ctx context.Context, ref connRef, conn *connection) (*registeredClient, error) {
	if conn.Client.App == "" {
		return &conn.Client, nil
	}
	app := oauthAppByID(conn.Client.App)
	if app == nil {
		return nil, nil
	}
	workspaceID, err := s.workspaceOf(ctx, ref.integrationID)
	if err != nil {
		return nil, err
	}
	return s.appClient(ctx, workspaceID, app)
}

// capturable is the app of a provider name that has a capture recipe (browser_save_oauth_client); nil for none.
func capturable(provider string) *OAuthApp {
	app := oauthAppByID(strings.ToLower(strings.TrimSpace(provider)))
	if app == nil || app.secretPattern == "" {
		return nil
	}
	return app
}

// capturedProblem is why a client read from a page is not one of app's ("" when it is): the whole text must have the
// recipe's shape.
func capturedProblem(app *OAuthApp, clientID, secret string) string {
	whole := func(pattern, text string) bool { return regexp.MustCompile(`^(?:` + pattern + `)$`).MatchString(text) }
	if !whole(app.clientIDPattern, clientID) || !strings.HasSuffix(clientID, app.clientIDSuffix) {
		return "The page shows no " + app.Name + " client ID."
	}
	if !whole(app.secretPattern, secret) {
		return "The page shows no whole client secret."
	}
	return ""
}

// captureSite: the page where a client was read is one of the app's consoles (or a subdomain of one).
func captureSite(app *OAuthApp, address string) bool {
	site := BrowserSite(address)
	return site != "" && strings.HasPrefix(strings.ToLower(address), "https://") &&
		slices.ContainsFunc(app.captureHosts, func(host string) bool { return site == host || strings.HasSuffix(site, "."+host) })
}

// clientEnding is a client ID as the agent, the card and the audit row may name it: its last characters before the
// app's suffix (a client ID is no secret, but the agent needs no more to tell the driver which one).
func clientEnding(app *OAuthApp, clientID string) string {
	head := strings.TrimSuffix(clientID, app.clientIDSuffix)
	if len(head) > 6 {
		head = head[len(head)-6:]
	}
	return "…" + head
}

// appScopes are every scope the app's catalog connectors may ask for (also those of tools that are off until an admin
// turns them on), with its identity scope: the consent screen's Data access list.
func appScopes(app *OAuthApp) []string {
	scopes := strings.Fields(app.identityScope)
	add := func(scope string) {
		if scope != "" && !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	for _, entry := range Catalog {
		if entry.OAuthApp != app.ID {
			continue
		}
		for _, scope := range entry.Scopes {
			add(scope)
		}
		for _, tool := range googleToolSets[entry.ID] {
			add(tool.scope)
		}
	}
	return scopes
}

// oauthSetupGuide is the app's setup guide for an agent, with this server's redirect URI.
func (s *Service) oauthSetupGuide(app *OAuthApp) string {
	return strings.NewReplacer("{redirect_uri}", s.publicOrigin+MCPCallbackPath,
		"{scopes}", strings.Join(appScopes(app), " "), "{apis}", strings.Join(app.apis, ", "),
		"{domain}", BrowserSite(s.publicOrigin)).Replace(app.setup)
}

// appSecrets are the secret shapes of every app with a recipe: never in anything an agent reads from a browser.
var appSecrets = func() []*regexp.Regexp {
	list := []*regexp.Regexp{}
	for _, app := range OAuthApps {
		if app.secretPattern != "" {
			list = append(list, regexp.MustCompile(app.secretPattern))
		}
	}
	return list
}()

// hideAppSecrets takes OAuth client secrets out of browser text for the agent (a page, a download, a script's
// value); it returns how many it hid.
func hideAppSecrets(text string) (string, int) {
	n := 0
	for _, pattern := range appSecrets {
		text = pattern.ReplaceAllStringFunc(text, func(string) string { n++; return "[client secret hidden]" })
	}
	return text, n
}
