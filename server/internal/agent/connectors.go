package agent

// Connectors (.ai/connectors-ux.md): the people's side of agent integrations. An integration's sign-in is the team's
// (one shared account, set up by an owner or admin, on agent_integrations as before) or each person's own
// (agent_integration_user_connections), by its connect_mode:
//
//   - team: only the shared sign-in.
//   - personal: only the driver's own; Orbit never uses one person's sign-in in another person's run.
//   - either: the driver's own when they have one, else the team's.
//
// Routes under /api/v1/workspaces/{id}/connectors (people with a normal session, never an agent session: scope.go
// denies the segment): the list for the caller, the catalog, add from the catalog (owners and admins), connect and
// disconnect (a person their own; owners and admins the team's), and which agents may use one (owners and admins).
// /agent-tools/connect-card lets the agent post the Connect card when the driver asks it to connect a service.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/policy"
	"github.com/coollabsio/orbit/server/internal/session"
)

var connectModes = []string{"team", "personal", "either"}

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		base := "/api/v1/workspaces/{workspace_id}/connectors"
		r.HandleUndocumented("GET "+base, s.listConnectors)
		r.HandleUndocumented("GET "+base+"/catalog", s.connectorCatalog)
		r.HandleUndocumented("POST "+base+"/catalog/{catalog_id}", s.addFromCatalog)
		r.HandleUndocumented("POST "+base+"/{integration_id}/connect", s.connectConnector)
		r.HandleUndocumented("DELETE "+base+"/{integration_id}/connection", s.disconnectConnector)
		r.HandleUndocumented("PUT "+base+"/{integration_id}/agents", s.setConnectorAgents)
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/connect-card", s.connectCard)
	})
}

// connRef is one sign-in of an MCP integration: the team's (user nil, the oauth_* columns of agent_integrations) or
// one person's (a row of agent_integration_user_connections, with the same columns).
type connRef struct {
	integrationID string
	user          *id.ID
}

func (r connRef) table() string {
	if r.user == nil {
		return "agent_integrations"
	}
	return "agent_integration_user_connections"
}

// where is the ref's row, its placeholders numbered from n.
func (r connRef) where(n int) (string, []any) {
	if r.user == nil {
		return fmt.Sprintf("id = $%d", n), []any{r.integrationID}
	}
	return fmt.Sprintf("integration_id = $%d AND user_id = $%d", n, n+1), []any{r.integrationID, *r.user}
}

// key is the ref's refresh lock on this server.
func (r connRef) key() string {
	if r.user == nil {
		return r.integrationID
	}
	return r.integrationID + ":" + r.user.String()
}

func (r *connRef) personal() bool { return r != nil && r.user != nil }

// connectionFor is the sign-in a call of user uses, by the integration's connect mode: the person's own first (not
// for team), then the team's (not for personal). nil: none, the call goes with the fixed credential or none.
func (s *Service) connectionFor(ctx context.Context, i *Integration, user *id.ID) (*connRef, error) {
	if i.Kind != "mcp" {
		return nil, nil
	}
	if i.ConnectMode != "team" && user != nil {
		var found int64
		err := s.db.Pool().QueryRowContext(ctx, "SELECT 1 FROM agent_integration_user_connections "+
			"WHERE integration_id = $1 AND user_id = $2", i.ID, *user).Scan(&found)
		if err == nil {
			return &connRef{integrationID: i.ID, user: user}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if i.ConnectMode != "personal" && i.connection != nil {
		return &connRef{integrationID: i.ID}, nil
	}
	return nil, nil
}

// needsOwnSignIn: a person must sign in before any call (a personal or either integration with no sign-in and no
// fixed credential): Orbit does not call the server without one.
func needsOwnSignIn(i *Integration, ref *connRef) bool {
	return i.Kind == "mcp" && ref == nil && i.ConnectMode != "team" && i.sealedSecret == nil
}

// ---------------------------------------------------------------------------------------------
// The caller.

// connectorMember is the caller as a member of the workspace (not a guest) with a normal session, and their actor.
func (s *Service) connectorMember(c *httpx.Ctx) (*session.Session, id.ID, *policy.Actor, error) {
	current, err := s.auth.Require(c)
	if err != nil {
		return nil, id.ID{}, nil, err
	}
	ctx := c.Context()
	agentSession, err := isAgentSession(ctx, s.db.Pool(), current.ID, nil)
	if err != nil {
		return nil, id.ID{}, nil, unavailable(err)
	}
	if agentSession {
		return nil, id.ID{}, nil, integrationProblem(http.StatusForbidden, "agent_scope", "The agent cannot use this route.")
	}
	workspaceID, err := pathID(c, "workspace_id")
	if err != nil {
		return nil, id.ID{}, nil, err
	}
	actor, err := access.Actor(ctx, s.db.Pool(), workspaceID, current.User.ID)
	if err != nil {
		return nil, id.ID{}, nil, unavailable(err)
	}
	if actor == nil {
		return nil, id.ID{}, nil, notFound()
	}
	return current, workspaceID, actor, nil
}

// ---------------------------------------------------------------------------------------------
// The list.

type connectorView struct {
	ID          string  `json:"id"`
	Slug        string  `json:"slug"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	CatalogID   *string `json:"catalog_id"`
	ConnectMode string  `json:"connect_mode"`
	AuthType    string  `json:"auth_type"`
	// Team is the shared sign-in; Mine the caller's own.
	Team *connectionView `json:"team"`
	Mine *connectionView `json:"mine"`
	// Usable: the caller's role may use it (owners and admins also see the others).
	Usable    bool `json:"usable"`
	ToolCount int  `json:"tool_count"`
	// AgentIDs: the agents that may use it; "default" is the workspace's default agent. Owners and admins only.
	AgentIDs []string `json:"agent_ids,omitempty"`
}

// ownConnections is the caller's own sign-ins in the workspace, by integration.
func (s *Service) ownConnections(ctx context.Context, workspaceID, user id.ID) (map[string]*connectionView, error) {
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT c.integration_id, c.oauth_account, c.oauth_connected_at, "+
		"c.oauth_grant_expires_at, c.oauth_invalid_at, c.oauth_invalid_reason FROM agent_integration_user_connections c "+
		"JOIN agent_integrations i ON i.id = c.integration_id WHERE i.workspace_id = $1 AND c.user_id = $2",
		workspaceID, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	own := map[string]*connectionView{}
	for rows.Next() {
		var (
			integrationID    string
			account, reason  sql.NullString
			connectedAt      int64
			grantAt, invalid sql.NullInt64
		)
		if err := rows.Scan(&integrationID, &account, &connectedAt, &grantAt, &invalid, &reason); err != nil {
			return nil, err
		}
		view := &connectionView{Account: nullString(account), ConnectedAt: &connectedAt, GrantExpiresAt: nullInt(grantAt),
			NeedsReconnect: invalid.Valid}
		if invalid.Valid {
			view.InvalidReason = nullString(reason)
		}
		own[integrationID] = view
	}
	return own, rows.Err()
}

// connectorAgents is, per integration, the agents that may use it: "default" and each live custom agent's user id.
func (s *Service) connectorAgents(ctx context.Context, workspaceID id.ID, all []*Integration) (map[string][]string, error) {
	pool := s.db.Pool()
	off, err := scanStrings(ctx, pool, "SELECT o.integration_id FROM agent_default_integrations_off o "+
		"JOIN agent_integrations i ON i.id = o.integration_id WHERE i.workspace_id = $1", workspaceID)
	if err != nil {
		return nil, err
	}
	rows, err := pool.QueryContext(ctx, "SELECT a.integration_id, p.user_id FROM agent_profile_integrations a "+
		"JOIN agent_profiles p ON p.id = a.agent_id WHERE p.workspace_id = $1 AND p.deleted_at IS NULL "+
		"ORDER BY p.user_id", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	agents := map[string][]string{}
	for _, integration := range all {
		agents[integration.ID] = []string{}
		if !slices.Contains(off, integration.ID) {
			agents[integration.ID] = append(agents[integration.ID], "default")
		}
	}
	for rows.Next() {
		var integrationID, user string
		if err := rows.Scan(&integrationID, &user); err != nil {
			return nil, err
		}
		if list, ok := agents[integrationID]; ok {
			agents[integrationID] = append(list, user)
		}
	}
	return agents, rows.Err()
}

func (s *Service) listConnectors(c *httpx.Ctx) error {
	current, workspaceID, actor, err := s.connectorMember(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	all, err := loadIntegrations(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return unavailable(err)
	}
	own, err := s.ownConnections(ctx, workspaceID, current.User.ID)
	if err != nil {
		return unavailable(err)
	}
	manage := actor.Can(policy.AgentsManage)
	var agents map[string][]string
	if manage {
		if agents, err = s.connectorAgents(ctx, workspaceID, all); err != nil {
			return unavailable(err)
		}
	}
	items := []connectorView{}
	for _, i := range all {
		usable := i.Allows(string(actor.Role))
		if !usable && !manage {
			continue
		}
		view := viewOf(i)
		item := connectorView{ID: i.ID, Slug: i.Slug, Name: i.Name, Kind: i.Kind, CatalogID: i.CatalogID,
			ConnectMode: i.ConnectMode, AuthType: view.AuthType, Team: i.connection, Usable: usable,
			Mine: own[i.ID], ToolCount: len(agentToolsOf(i))}
		if manage {
			item.AgentIDs = agents[i.ID]
		}
		items = append(items, item)
	}
	return c.OK(map[string]any{"items": items, "can_manage": manage, "can_keep_secrets": s.appKey != nil})
}

// ---------------------------------------------------------------------------------------------
// The catalog.

func (s *Service) connectorCatalog(c *httpx.Ctx) error {
	if _, _, _, err := s.connectorMember(c); err != nil {
		return err
	}
	return c.OK(map[string]any{"items": Catalog})
}

// addFromCatalog adds the entry's servers as integrations (a bundle: one per server), with the entry's connect mode
// unless the body names another. Owners and admins. An entry already added answers its integrations.
func (s *Service) addFromCatalog(c *httpx.Ctx) error {
	var body struct {
		ConnectMode *string `json:"connect_mode"`
	}
	if c.R.ContentLength > 0 && !axumJSON(c, &body) {
		return nil
	}
	current, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	entry := CatalogEntryOf(c.Path("catalog_id"))
	if entry == nil || len(entry.Servers) == 0 {
		return notFound()
	}
	mode := entry.Mode
	if body.ConnectMode != nil {
		if !slices.Contains(connectModes, *body.ConnectMode) || (*body.ConnectMode != "team" && !entry.allows(*body.ConnectMode)) {
			return invalid("This connector cannot be connected that way.")
		}
		mode = *body.ConnectMode
	}
	ctx := c.Context()
	existing, err := loadIntegrations(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return unavailable(err)
	}
	added := []integrationView{}
	for _, server := range entry.Servers {
		if found := slices.IndexFunc(existing, func(i *Integration) bool { return i.URL == server.URL }); found >= 0 {
			added = append(added, viewOf(existing[found]))
			continue
		}
		name := entry.Name
		if server.Name != "" {
			name = entry.Name + " " + server.Name
		}
		catalogID := entry.ID
		input := &integrationInput{Name: &name, Kind: ptr("mcp"), URL: ptr(server.URL), ConnectMode: &mode}
		integration, err := s.applyInput(nil, input)
		if err != nil {
			return err
		}
		integration.CatalogID = &catalogID
		// A second Shopify-like name gets a free prefix: slug, slug_2, …
		base := integration.Slug
		for n := 2; slices.ContainsFunc(existing, func(i *Integration) bool { return i.Slug == integration.Slug }); n++ {
			integration.Slug = truncateRunes(base, 29) + "_" + itoa(n)
		}
		saved, err := s.saveIntegration(ctx, workspaceID, current.User.ID, integration, true)
		if err != nil {
			return unavailable(err)
		}
		if !saved {
			return integrationConflict()
		}
		existing = append(existing, integration)
		s.recordIntegration(ctx, workspaceID, current.User.ID, "agent_integration.create", audit.Success, integration.ID,
			c.RequestID(), map[string]any{"slug": integration.Slug, "kind": "mcp", "catalog_id": entry.ID})
		added = append(added, viewOf(integration))
	}
	return c.OK(map[string]any{"items": added})
}

func ptr[T any](value T) *T { return &value }

// ---------------------------------------------------------------------------------------------
// Connect and disconnect.

// connectConnector starts a sign-in: scope "personal" (the caller's own; any member whose role may use it, when the
// connect mode allows it) or "team" (owners and admins). With message_id it starts from the agent's card in a
// thread, which must ask the caller to connect this integration; the driver's run there goes on after it.
func (s *Service) connectConnector(c *httpx.Ctx) error {
	var body struct {
		Scope     string  `json:"scope"`
		MessageID *string `json:"message_id"`
	}
	if !axumJSON(c, &body) {
		return nil
	}
	current, workspaceID, actor, err := s.connectorMember(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	integration, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", c.Path("integration_id"))
	if err != nil {
		return unavailable(err)
	}
	if integration == nil || (!integration.Allows(string(actor.Role)) && !actor.Can(policy.AgentsManage)) {
		return notFound()
	}
	return s.beginConnect(c, workspaceID, current, actor, integration, body.Scope == "personal", body.MessageID, "connectors")
}

// beginConnect checks who may start this sign-in and starts it.
func (s *Service) beginConnect(c *httpx.Ctx, workspaceID id.ID, current *session.Session, actor *policy.Actor,
	integration *Integration, personal bool, messageID *string, from string) error {
	ctx := c.Context()
	if integration.Kind != "mcp" {
		return invalid("Only MCP servers have a sign-in.")
	}
	if personal {
		if integration.ConnectMode == "team" {
			return invalid("This connector has one shared sign-in for the team.")
		}
		if !integration.Allows(string(actor.Role)) {
			return integrationProblem(http.StatusForbidden, "agent_integration_role", "Your role may not use this connector.")
		}
	} else {
		if integration.ConnectMode == "personal" {
			return invalid("Each person signs in to this connector with their own account.")
		}
		if !actor.Can(policy.AgentsManage) {
			return integrationProblem(http.StatusForbidden, "forbidden",
				"Only workspace owners and admins can connect the team's account.")
		}
	}
	var thread *signInThread
	if messageID != nil {
		var err error
		if thread, err = s.signInCard(ctx, workspaceID, current.User.ID, integration, *messageID); err != nil {
			return unavailable(err)
		}
		if thread == nil {
			return notFound()
		}
	}
	all, err := loadIntegrations(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return unavailable(err)
	}
	// Another connector of the same app (Google) has a grant with this one's scopes: no new consent page.
	grant, err := s.sharedGrant(ctx, integration, all, personal, current.User.ID, string(actor.Role))
	if err != nil {
		return unavailable(err)
	}
	if grant != nil {
		saved, err := s.storeConnection(ctx, integration.ID, integration.URL, personal, current.User.ID.String(),
			grant.shared(), grant.account, grant.grantExpiresAt)
		if err != nil {
			return unavailable(err)
		}
		if saved {
			s.connected(ctx, workspaceID, current.User.ID, integration, personal, c.RequestID(),
				map[string]any{"slug": integration.Slug, "issuer": grant.conn.Issuer, "personal": personal, "shared": true})
			if thread != nil {
				if err := s.queueSignedIn(ctx, workspaceID, current.User.ID, integration, thread); err != nil {
					slog.Warn("agent integration connect: the run could not go on", "error", err.Error())
				}
			}
			return c.OK(map[string]any{"ok": true, "authorize_url": connectedPage(thread, from, integration.ID) + "connected"})
		}
	}
	authorize, err := s.startConnect(ctx, workspaceID, integration.ID, integration.URL, requestScope(integration, all),
		catalogScope(integration), nativeIssuer(integration), current.ID, current.User.ID, thread, personal, from)
	if err != nil {
		s.recordIntegration(ctx, workspaceID, current.User.ID, "agent_integration.connect", audit.Failure, integration.ID,
			c.RequestID(), map[string]any{"slug": integration.Slug, "step": "start", "personal": personal})
		return c.OK(map[string]any{"ok": false, "detail": err.Error()})
	}
	return c.OK(map[string]any{"ok": true, "authorize_url": authorize})
}

// disconnectConnector removes a sign-in: ?scope=personal the caller's own, else the team's (owners and admins).
func (s *Service) disconnectConnector(c *httpx.Ctx) error {
	current, workspaceID, actor, err := s.connectorMember(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	integration, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", c.Path("integration_id"))
	if err != nil {
		return unavailable(err)
	}
	if integration == nil || (!integration.Allows(string(actor.Role)) && !actor.Can(policy.AgentsManage)) {
		return notFound()
	}
	personal := c.R.URL.Query().Get("scope") == "personal"
	if personal {
		if _, err := s.db.Pool().ExecContext(ctx, "DELETE FROM agent_integration_user_connections "+
			"WHERE integration_id = $1 AND user_id = $2", integration.ID, current.User.ID); err != nil {
			return unavailable(err)
		}
	} else {
		if !actor.Can(policy.AgentsManage) {
			return integrationProblem(http.StatusForbidden, "forbidden",
				"Only workspace owners and admins can disconnect the team's account.")
		}
		if _, err := s.db.Pool().ExecContext(ctx, dropConnectionSQL, integration.ID); err != nil {
			return unavailable(err)
		}
	}
	s.recordIntegration(ctx, workspaceID, current.User.ID, "agent_integration.disconnect", audit.Success, integration.ID,
		c.RequestID(), map[string]any{"slug": integration.Slug, "personal": personal})
	return c.NoContent()
}

// setConnectorAgents sets which agents may use the integration: "default" (the default agent) and custom agents'
// user ids. Owners and admins.
// IntegrationTool is the tool through which an agent calls its connectors (`use_integration`).
const IntegrationTool = "use_integration"

func (s *Service) setConnectorAgents(c *httpx.Ctx) error {
	var body struct {
		AgentIDs []string `json:"agent_ids"`
	}
	if !axumJSON(c, &body) {
		return nil
	}
	current, workspaceID, err := s.integrationManager(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	integration, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", c.Path("integration_id"))
	if err != nil {
		return unavailable(err)
	}
	if integration == nil {
		return notFound()
	}
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return unavailable(err)
	}
	defer tx.Rollback()
	if slices.Contains(body.AgentIDs, "default") {
		_, err = tx.ExecContext(ctx, "DELETE FROM agent_default_integrations_off WHERE integration_id = $1", integration.ID)
	} else {
		_, err = tx.ExecContext(ctx, "INSERT INTO agent_default_integrations_off (integration_id) VALUES ($1) "+
			"ON CONFLICT DO NOTHING", integration.ID)
	}
	if err != nil {
		return unavailable(err)
	}
	profiles, err := tx.QueryContext(ctx, "SELECT id, user_id, tools, COALESCE(kind, '') FROM agent_profiles "+
		"WHERE workspace_id = $1 AND deleted_at IS NULL", workspaceID)
	if err != nil {
		return unavailable(err)
	}
	type profile struct {
		id, user, kind string
		tools          sql.NullString
	}
	var list []profile
	for profiles.Next() {
		var p profile
		if err := profiles.Scan(&p.id, &p.user, &p.tools, &p.kind); err != nil {
			profiles.Close()
			return unavailable(err)
		}
		list = append(list, p)
	}
	profiles.Close()
	for _, wanted := range body.AgentIDs {
		if wanted != "default" && !slices.ContainsFunc(list, func(p profile) bool { return p.user == wanted }) {
			return invalid("One of the agents is not this workspace's.")
		}
	}
	for _, p := range list {
		if slices.Contains(body.AgentIDs, p.user) {
			_, err = tx.ExecContext(ctx, "INSERT INTO agent_profile_integrations (agent_id, integration_id) VALUES ($1, $2) "+
				"ON CONFLICT DO NOTHING", p.id, integration.ID)
			// A custom agent calls connectors through use_integration, which its edit dialog used to add with its
			// first ticked service; this switch is that tick now.
			if tools := decodeTools(p.tools); err == nil && p.kind != "external" && tools != nil &&
				!slices.Contains(tools, IntegrationTool) {
				_, err = tx.ExecContext(ctx, "UPDATE agent_profiles SET tools = $1 WHERE id = $2",
					toolsJSON(append(tools, IntegrationTool)), p.id)
			}
		} else {
			_, err = tx.ExecContext(ctx, "DELETE FROM agent_profile_integrations WHERE agent_id = $1 AND integration_id = $2",
				p.id, integration.ID)
		}
		if err != nil {
			return unavailable(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return unavailable(err)
	}
	s.recordIntegration(ctx, workspaceID, current.User.ID, "agent_integration.agents", audit.Success, integration.ID,
		c.RequestID(), map[string]any{"slug": integration.Slug, "agents": len(body.AgentIDs)})
	return c.NoContent()
}

// ---------------------------------------------------------------------------------------------
// Ask to connect: the agent's Connect card when the driver asks it to connect a service.

// connectCard tells the sidecar what to post when the driver asks to connect connector (an integration's name or
// slug, or a catalog entry's id or name): a sign-in card for an integration the driver may use (sign_in_required),
// "connected" when it is connected already, "catalog" for a catalog entry the workspace has not added (only owners
// and admins can add it), or "not_found". The agent never connects anything itself.
func (s *Service) connectCard(c *httpx.Ctx) error {
	var body struct {
		Connector      string  `json:"connector"`
		ConversationID string  `json:"conversation_id"`
		RootMessageID  *string `json:"root_message_id"`
	}
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	if err := RequireRunning(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID, body.ConversationID,
		body.RootMessageID); err != nil {
		return err
	}
	if scope := agentctx.Of(ctx); scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": "post a Connect card for " + body.Connector})
	}
	wanted := strings.ToLower(strings.TrimSpace(body.Connector))
	all, err := loadIntegrations(ctx, s.db.Pool(), driver.WorkspaceID)
	if err != nil {
		return unavailable(err)
	}
	entry := CatalogEntryOf(wanted)
	for _, integration := range all {
		named := strings.ToLower(integration.Name) == wanted || integration.Slug == wanted ||
			(entry != nil && integration.CatalogID != nil && *integration.CatalogID == entry.ID)
		if !named || !integration.Allows(driver.Role) || !driver.Access.Allows(integration.ID) {
			continue
		}
		if integration.CatalogID != nil {
			if answer, err := s.appSetupAnswer(ctx, driver, CatalogEntryOf(*integration.CatalogID)); err != nil || answer != nil {
				if err != nil {
					return unavailable(err)
				}
				return c.OK(answer)
			}
		}
		if integration.Kind != "mcp" || integration.sealedSecret != nil {
			return c.OK(map[string]any{"status": "connected", "integration": integration.Name,
				"detail": integration.Name + " needs no sign-in: its tools are ready."})
		}
		ref, err := s.connectionFor(ctx, integration, &driver.UserID)
		if err != nil {
			return unavailable(err)
		}
		if ref != nil {
			if _, err := s.connectionAccess(ctx, *ref, nil); !needsSignIn(integration, ref, err) {
				account := integration.connection
				if ref.personal() {
					if own, err := s.ownConnections(ctx, driver.WorkspaceID, driver.UserID); err == nil {
						account = own[integration.ID]
					}
				}
				answer := map[string]any{"status": "connected", "integration": integration.Name,
					"scope": map[bool]string{true: "personal", false: "team"}[ref.personal()]}
				if account != nil && account.Account != nil {
					answer["account"] = *account.Account
				}
				return c.OK(answer)
			}
		}
		return s.signInRequired(c, driver, integration, ref)
	}
	if entry != nil {
		if answer, err := s.appSetupAnswer(ctx, driver, entry); err != nil || answer != nil {
			if err != nil {
				return unavailable(err)
			}
			return c.OK(answer)
		}
		actor, err := access.Actor(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID)
		if err != nil {
			return unavailable(err)
		}
		return c.OK(map[string]any{"status": "catalog", "catalog_id": entry.ID, "name": entry.Name,
			"can_add": actor != nil && actor.Can(policy.AgentsManage), "connect_mode": entry.Mode})
	}
	return c.OK(map[string]any{"status": "not_found", "detail": "No connector " + body.Connector + " in this workspace " +
		"or in Orbit's catalog. An owner or admin can add it as a custom connector (its MCP URL) in Settings → Connectors."})
}

// appSetupAnswer: the connector needs a registered OAuth app the workspace has not set up, and the driver is an owner
// or admin: the agent gets the app's setup guide (it makes the client in the driver's browser and saves it with
// browser_save_oauth_client, oauth_capture.go) instead of a Connect card that cannot work yet. nil otherwise.
func (s *Service) appSetupAnswer(ctx context.Context, driver *Driver, entry *CatalogEntry) (map[string]any, error) {
	if entry == nil || entry.OAuthApp == "" {
		return nil, nil
	}
	app := capturable(entry.OAuthApp)
	if app == nil {
		return nil, nil
	}
	client, err := s.appClient(ctx, driver.WorkspaceID.String(), app)
	if err != nil || client != nil {
		return nil, err
	}
	manage, err := s.mayManageApps(ctx, driver)
	if err != nil || !manage {
		return nil, err
	}
	return map[string]any{"status": "oauth_app_missing", "name": entry.Name, "app": app.ID,
		"detail": entry.Name + " signs in through Orbit's " + app.Name + " app, which this workspace has not set up " +
			"yet. The driver is an owner or admin, so you can set it up for them now; tell them in one line what you " +
			"are doing, then:\n" + s.oauthSetupGuide(app)}, nil
}
