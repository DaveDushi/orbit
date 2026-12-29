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
	"strings"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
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
		identityScope: "openid email"},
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
	sealed, err := secretbox.EncryptSecret(s.appKey, secret)
	if err != nil {
		return unavailable(err)
	}
	ctx := c.Context()
	if _, err := s.db.Pool().ExecContext(ctx, "INSERT INTO agent_oauth_apps (workspace_id, app, client_id, "+
		"sealed_client_secret, updated_by, updated_at) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (workspace_id, app) "+
		"DO UPDATE SET client_id = excluded.client_id, sealed_client_secret = excluded.sealed_client_secret, "+
		"updated_by = excluded.updated_by, updated_at = excluded.updated_at", workspaceID, app.ID, clientID, sealed,
		current.User.ID, timestamp.Now()); err != nil {
		return unavailable(err)
	}
	s.recordIntegration(ctx, workspaceID, current.User.ID, "agent_oauth_app.set", audit.Success, "", c.RequestID(),
		map[string]any{"app": app.ID})
	return c.NoContent()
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
