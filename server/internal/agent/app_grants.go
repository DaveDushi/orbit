package agent

// One sign-in for all connectors of a registered OAuth app (Google). A sign-in to one of them asks for the scopes of
// every connector of the app at once (Google adds them to the person's grant: include_granted_scopes,
// https://developers.google.com/identity/protocols/oauth2/web-server#incrementalAuth), and Orbit saves the new grant
// for each of the workspace's connectors of the app whose scopes it covers, in the same mode (the person's own, or the
// team's). A connector added later takes such a saved grant at Connect, without a new consent page.

import (
	"context"
	"database/sql"
	"log/slog"
	"net/url"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// appOf is the registered app of an integration's catalog entry; nil for none.
func appOf(i *Integration) *OAuthApp {
	if i.CatalogID == nil {
		return nil
	}
	entry := CatalogEntryOf(*i.CatalogID)
	if entry == nil || entry.OAuthApp == "" {
		return nil
	}
	return oauthAppByID(entry.OAuthApp)
}

// requestScope is the scope a sign-in to i asks for: for a connector of an app, the catalog scopes of every entry of
// the app and the scopes of the turned-on tools of the workspace's connectors of the app (all); else catalogScope.
func requestScope(i *Integration, all []*Integration) string {
	app := appOf(i)
	if app == nil {
		return catalogScope(i)
	}
	scopes := []string{}
	add := func(list []string) {
		for _, scope := range list {
			if !slices.Contains(scopes, scope) {
				scopes = append(scopes, scope)
			}
		}
	}
	for _, entry := range Catalog {
		if entry.OAuthApp == app.ID {
			add(entry.Scopes)
		}
	}
	add(strings.Fields(catalogScope(i)))
	for _, other := range all {
		if appOf(other) == app {
			add(strings.Fields(catalogScope(other)))
		}
	}
	return strings.Join(scopes, " ")
}

// grants: every scope of required is in granted (both separated by spaces).
func grants(granted, required string) bool {
	have := strings.Fields(granted)
	for _, scope := range strings.Fields(required) {
		if !slices.Contains(have, scope) {
			return false
		}
	}
	return true
}

// appSiblings are the workspace's other MCP connectors of i's app that take a sign-in in this mode (personal: the
// person's role may use them).
func appSiblings(i *Integration, all []*Integration, personal bool, role string) []*Integration {
	app := appOf(i)
	if app == nil {
		return nil
	}
	var list []*Integration
	for _, other := range all {
		if other.ID == i.ID || other.Kind != "mcp" || appOf(other) != app {
			continue
		}
		if personal && (other.ConnectMode == "team" || !other.Allows(role)) || !personal && other.ConnectMode == "personal" {
			continue
		}
		list = append(list, other)
	}
	return list
}

// savedGrant is a sign-in to copy to another connector of its app.
type savedGrant struct {
	conn           *connection
	account        *string
	grantExpiresAt *int64
}

// shared is the grant as another connector keeps it: its access token is renewed at the first use, so the copy never
// sends the first connector's resource (Google's tokens are not bound to it, and its refresh tokens do not rotate, so
// both copies keep working).
func (g savedGrant) shared() *connection {
	conn := *g.conn
	conn.Resource = ""
	if conn.RefreshToken != nil {
		stale := int64(0)
		conn.AccessExpiresAt = &stale
	}
	return &conn
}

// sharedGrant is a working sign-in of another connector of i's app, in the same mode (personal: user's own), that
// grants i's scopes; nil when there is none, or when i has a sign-in of its own in this mode (a Reconnect always goes
// to the service: another account, a new scope).
func (s *Service) sharedGrant(ctx context.Context, i *Integration, all []*Integration, personal bool, user id.ID,
	role string) (*savedGrant, error) {
	app := appOf(i)
	if app == nil {
		return nil, nil
	}
	own := connRef{integrationID: i.ID}
	if personal {
		own.user = &user
	}
	if _, _, found, err := loadConnection(ctx, s.db.Pool(), own); err != nil || found {
		return nil, err
	}
	for _, other := range appSiblings(i, all, personal, role) {
		ref := connRef{integrationID: other.ID}
		if personal {
			ref.user = &user
		}
		var (
			sealed         []byte
			invalidAt      sql.NullInt64
			account        sql.NullString
			grantExpiresAt sql.NullInt64
		)
		where, args := ref.where(1)
		err := s.db.Pool().QueryRowContext(ctx, "SELECT oauth_sealed_connection, oauth_invalid_at, oauth_account, "+
			"oauth_grant_expires_at FROM "+ref.table()+" WHERE "+where, args...).
			Scan(&sealed, &invalidAt, &account, &grantExpiresAt)
		if err == sql.ErrNoRows || err == nil && (sealed == nil || invalidAt.Valid) {
			continue
		}
		if err != nil {
			return nil, err
		}
		conn, err := s.openedConnection(sealed)
		if err != nil || conn.Client.App != app.ID || conn.Scope == "" || !grants(conn.Scope, catalogScope(i)) {
			continue
		}
		return &savedGrant{conn: conn, account: nullString(account), grantExpiresAt: nullInt(grantExpiresAt)}, nil
	}
	return nil, nil
}

// shareGrant saves a new sign-in of one connector of an app for the workspace's other connectors of the app whose
// scopes it grants too, and reads the tools of those that have none yet. A failure costs only that connector's copy.
func (s *Service) shareGrant(ctx context.Context, workspaceID, user id.ID, role string, integration *Integration,
	personal bool, grant savedGrant, requestID string) {
	if grant.conn.Scope == "" {
		return
	}
	all, err := loadIntegrations(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		slog.Warn("agent integration connect: the grant was not shared", "error", err.Error())
		return
	}
	for _, other := range appSiblings(integration, all, personal, role) {
		if !grants(grant.conn.Scope, catalogScope(other)) {
			continue
		}
		saved, err := s.storeConnection(ctx, other.ID, other.URL, personal, user.String(), grant.shared(), grant.account,
			grant.grantExpiresAt)
		if err != nil || !saved {
			if err != nil {
				slog.Warn("agent integration connect: the grant was not shared", "error", err.Error())
			}
			continue
		}
		s.connected(ctx, workspaceID, user, other, personal, requestID,
			map[string]any{"slug": other.Slug, "issuer": grant.conn.Issuer, "personal": personal, "shared_from": integration.Slug})
	}
}

// connected follows a saved sign-in: its audit row and the tools, read with the new token. A person's own sign-in reads
// them only when nobody did yet (the tool list is the admins'). A failure to read leaves the connection; Test tries
// again.
func (s *Service) connected(ctx context.Context, workspaceID, user id.ID, integration *Integration, personal bool,
	requestID string, metadata map[string]any) {
	s.recordIntegration(ctx, workspaceID, user, "agent_integration.connect", audit.Success, integration.ID, requestID,
		metadata)
	reloaded, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", integration.ID)
	if err != nil || reloaded == nil || personal && reloaded.tools != nil {
		return
	}
	ref := &connRef{integrationID: reloaded.ID}
	if personal {
		ref.user = &user
	}
	if target, err := parseURL(reloaded.URL); err == nil {
		if _, err := s.readTools(ctx, workspaceID, user, reloaded, ref, target, nil); err != nil {
			slog.Info("agent integration connect: the tools could not be read", "error", err.Error())
		}
	}
}

// connectedPage is where a sign-in ends, before its one outcome word: the agent's card page that closes itself
// (signin.go), the connector on the Connectors page, or the Advanced list.
func connectedPage(thread *signInThread, from, integrationID string) string {
	switch {
	case thread != nil:
		return signInPage + "?outcome="
	case from == "connectors":
		return "/settings/connectors?integration=" + url.QueryEscape(integrationID) + "&connect="
	}
	return "/settings/connectors?agent_tool_connect="
}
