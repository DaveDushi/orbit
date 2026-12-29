package agent

// MCP Apps (io.modelcontextprotocol/ui, spec 2026-01-26): an MCP
// server links a tool to a ui:// HTML resource, and the host shows it with the tool's result. Here the host is chat:
// when the team agent calls such a tool, Orbit reads the resource, checks and stores it, and posts an `mcp_app` block
// in the run's thread as the agent. The web app frames it and speaks the spec's JSON-RPC with it over postMessage
// (packages/api/src/mcpAppBridge.ts).
//
//   - GET /api/v1/workspaces/{id}/mcp-apps/{view}: the view (tool, input, result, permissions).
//   - GET …/mcp-apps/{view}/frame: the app's HTML with its own CSP. The CSP ends in `sandbox allow-scripts`, so the
//     document has an opaque origin even when it is opened on its own: it never reads Orbit's cookies, storage or
//     pages.
//   - POST …/mcp-apps/{view}/call: the app's tools/call, through the same integration, with the rules of the agent's
//     calls (role, the agent's ticks, the tool turned on, visibility) and the same approvals: a write needs the
//     caller's yes (Approve), given in Orbit's own dialog outside the frame. Each call is audited.
//
// Only people who can read the message (and are not guests) see or use an app. Agent sessions never reach these
// routes (scope.go denied, and the handlers refuse them). Design and grilling: .ai/agent-design.md, "MCP Apps".

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	mcpAppsExtension = "io.modelcontextprotocol/ui"
	mcpAppMimeType   = "text/html;profile=mcp-app"
	// maxAppHTMLBytes is the most HTML of one app. Apps are often one bundled file (scripts and styles inline).
	maxAppHTMLBytes = 2 * 1024 * 1024
	// maxAppResultBytes is the most of a tool result that an app gets; a larger result shows no app.
	maxAppResultBytes = 256 * 1024
	maxAppURIChars    = 512
	maxAppDomains     = 20
	// At most maxAppsPerThread apps in one thread in appWindowMs: a run that loops on a tool cannot fill the thread.
	maxAppsPerThread = 5
	appWindowMs      = 10 * 60 * 1_000
	appTitleMaxChars = 150
	// appLinksMaxAgeMs: how long this server trusts the app links in a tool snapshot (refreshAppLinks).
	appLinksMaxAgeMs = 60 * 60 * 1_000
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		base := "/api/v1/workspaces/{workspace_id}/mcp-apps/{view_id}"
		r.HandleUndocumented("GET "+base, s.mcpAppView)
		r.HandleUndocumented("GET "+base+"/frame", s.mcpAppFrame)
		r.HandleUndocumented("POST "+base+"/call", s.mcpAppCall)
	})
}

// mcpClientCapabilities is Orbit's MCP client capabilities: the UI extension with its one content type.
func mcpClientCapabilities() map[string]any {
	return map[string]any{"extensions": map[string]any{mcpAppsExtension: map[string]any{"mimeTypes": []string{mcpAppMimeType}}}}
}

// ---------------------------------------------------------------------------------------------
// Tool metadata.

func validAppURI(uri string) bool {
	return strings.HasPrefix(uri, "ui://") && len(uri) > 5 && utf8.RuneCountInString(uri) <= maxAppURIChars &&
		!strings.ContainsFunc(uri, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// keptUI is the MCP Apps part of a tool from tools/list that Orbit keeps in its snapshot: resourceUri (also the
// deprecated flat _meta["ui/resourceUri"]) and visibility. nil: no app, and the model and apps may both call it
// (the spec's default).
func keptUI(tool map[string]any) map[string]any {
	meta, _ := tool["_meta"].(map[string]any)
	if meta == nil {
		return nil
	}
	ui, _ := meta["ui"].(map[string]any)
	uri, _ := ui["resourceUri"].(string)
	if uri == "" {
		uri, _ = meta["ui/resourceUri"].(string)
	}
	kept := map[string]any{}
	if validAppURI(uri) {
		kept["resourceUri"] = uri
	}
	if list, ok := ui["visibility"].([]any); ok {
		visibility := []string{}
		for _, item := range list {
			if who, ok := item.(string); ok && (who == "model" || who == "app") {
				visibility = append(visibility, who)
			}
		}
		kept["visibility"] = visibility
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

func keptUIOf(tool map[string]any) map[string]any {
	ui, _ := tool["ui"].(map[string]any)
	return ui
}

// appLinkChecks is when this server last read each MCP server's app links: at the first app-capable call after a
// start (so a deploy reads them again), then at most once in appLinksMaxAgeMs.
type appLinkChecks struct {
	mu sync.Mutex
	at map[string]int64
}

// due: the links of integrationID are read now (and the read is marked, so parallel calls do not repeat it).
func (c *appLinkChecks) due(integrationID string, now int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if last, ok := c.at[integrationID]; ok && now-last < appLinksMaxAgeMs {
		return false
	}
	if c.at == nil {
		c.at = map[string]int64{}
	}
	c.at[integrationID] = now
	return true
}

// refreshAppLinks reads the server's tools again when due and takes only their app links (keptUI: resourceUri and
// visibility) into the snapshot, for the tools it already has. A snapshot from before MCP Apps, or a server that
// added, moved or removed an app, then shows apps without a new Test. Names, descriptions, schemas, annotations
// (they decide approvals) and the list of tools change only at an admin's Test. A failure keeps the snapshot.
func (s *Service) refreshAppLinks(ctx context.Context, integration *Integration, user *id.ID) {
	if integration.Kind != "mcp" || integration.tools == nil || nativeOnly(integration) ||
		!s.appLinks.due(integration.ID, int64(timestamp.Now())) {
		return
	}
	warn := func(err error) {
		slog.Warn("the MCP app links were not read again", "error", err.Error(), "integration", integration.Slug)
	}
	target, err := parseURL(integration.URL)
	if err != nil {
		warn(err)
		return
	}
	credential, err := integration.credential(s.appKey)
	if err != nil {
		warn(err)
		return
	}
	ref, err := s.connectionFor(ctx, integration, user)
	if err != nil {
		warn(err)
		return
	}
	if needsOwnSignIn(integration, ref) {
		return
	}
	listed, err := s.mcp(ctx, ref, target, credential, func(credential *Credential) (any, error) {
		return s.outbound.MCPTools(ctx, target, credential)
	})
	if err != nil {
		warn(err)
		return
	}
	links := map[string]map[string]any{}
	all, _ := listed.([]any)
	for _, tool := range all {
		object, _ := tool.(map[string]any)
		if name, ok := toolName(object); ok {
			links[name] = keptUI(object)
		}
	}
	changed := false
	tools := make([]any, 0, len(integration.tools))
	for _, tool := range integration.tools {
		object, _ := tool.(map[string]any)
		name, _ := toolName(object)
		ui, listed := links[name]
		if !listed || Canonical(ui) == Canonical(keptUIOf(object)) {
			tools = append(tools, tool)
			continue
		}
		next := maps.Clone(object)
		if ui == nil {
			delete(next, "ui")
		} else {
			next["ui"] = ui
		}
		tools = append(tools, next)
		changed = true
	}
	if !changed {
		return
	}
	// One statement, no transaction; a Test since the load (a new tools_checked_at) has the newer snapshot.
	if _, err := s.db.Pool().ExecContext(ctx, "UPDATE agent_integrations SET tools = $1 WHERE id = $2 "+
		"AND tools_checked_at IS NOT DISTINCT FROM $3", Canonical(tools), integration.ID,
		integration.toolsChecked); err != nil {
		warn(err)
		return
	}
	integration.tools = tools
}

// resourceURI is the ui:// app a kept tool shows its results in; "" for none.
func resourceURI(tool map[string]any) string {
	uri, _ := keptUIOf(tool)["resourceUri"].(string)
	return uri
}

// visibleTo: who ("model" or "app") may call a kept tool. All may, unless visibility leaves it out.
func visibleTo(tool map[string]any, who string) bool {
	ui := keptUIOf(tool)
	switch list := ui["visibility"].(type) {
	case []any:
		for _, item := range list {
			if item == who {
				return true
			}
		}
		return false
	case []string:
		for _, item := range list {
			if item == who {
				return true
			}
		}
		return false
	}
	return true
}

// ---------------------------------------------------------------------------------------------
// The resource.

// appResource is a checked ui:// resource: its HTML and the metadata Orbit honours.
type appResource struct {
	html string
	// meta is { csp: { connectDomains, resourceDomains, frameDomains, baseUriDomains }, permissions,
	// prefersBorder }, each list only with domains cspDomain accepts.
	meta map[string]any
}

// checkAppResource checks a resources/read result for uri: the one content item of that URI, the MCP App type,
// HTML as text or base64, UTF-8, at most 2 MiB.
func checkAppResource(uri string, result any) (*appResource, error) {
	object, _ := result.(map[string]any)
	contents, ok := object["contents"].([]any)
	if !ok {
		return nil, errors.New("The app's resource has no contents.")
	}
	var item map[string]any
	for _, candidate := range contents {
		entry, _ := candidate.(map[string]any)
		if found, _ := entry["uri"].(string); found == uri && entry != nil {
			item = entry
			break
		}
	}
	if item == nil {
		return nil, errors.New("The app's resource is not in the answer.")
	}
	mime, _ := item["mimeType"].(string)
	mime = strings.ToLower(strings.Join(strings.Fields(mime), ""))
	if mime != mcpAppMimeType {
		return nil, errors.New("The app's resource is not text/html;profile=mcp-app.")
	}
	var html string
	if text, ok := item["text"].(string); ok {
		html = text
	} else if blob, ok := item["blob"].(string); ok {
		if len(blob) > maxAppHTMLBytes/3*4+4 {
			return nil, errors.New("The app is larger than 2 MiB.")
		}
		data, err := base64.StdEncoding.DecodeString(blob)
		if err != nil {
			return nil, errors.New("The app's resource is not valid base64.")
		}
		if !utf8.Valid(data) {
			return nil, errors.New("The app's HTML is not UTF-8.")
		}
		html = string(data)
	} else {
		return nil, errors.New("The app's resource has no text.")
	}
	if strings.TrimSpace(html) == "" {
		return nil, errors.New("The app's resource is empty.")
	}
	if len(html) > maxAppHTMLBytes {
		return nil, errors.New("The app is larger than 2 MiB.")
	}
	metaObject, _ := item["_meta"].(map[string]any)
	ui, _ := metaObject["ui"].(map[string]any)
	cspIn, _ := ui["csp"].(map[string]any)
	csp := map[string]any{}
	for _, list := range []struct {
		key     string
		schemes []string
	}{{"connectDomains", []string{"https", "wss"}}, {"resourceDomains", []string{"https"}},
		{"frameDomains", []string{"https"}}, {"baseUriDomains", []string{"https"}}} {
		if domains := cspDomains(cspIn[list.key], list.schemes); len(domains) > 0 {
			csp[list.key] = domains
		}
	}
	// Of the browser permissions, only writing to the clipboard: it reads nothing and shows no prompt.
	permissions := map[string]any{}
	if wanted, _ := ui["permissions"].(map[string]any); wanted != nil {
		if _, ok := wanted["clipboardWrite"].(map[string]any); ok {
			permissions["clipboardWrite"] = map[string]any{}
		}
	}
	meta := map[string]any{"csp": csp, "permissions": permissions}
	if border, ok := ui["prefersBorder"].(bool); ok {
		meta["prefersBorder"] = border
	}
	return &appResource{html: html, meta: meta}, nil
}

// cspDomains is the domains of one CSP list that cspDomain accepts, at most 20, without repeats.
func cspDomains(list any, schemes []string) []string {
	items, _ := list.([]any)
	kept := []string{}
	for _, item := range items {
		entry, ok := item.(string)
		if !ok {
			continue
		}
		if domain, ok := cspDomain(entry, schemes); ok && !slices.Contains(kept, domain) && len(kept) < maxAppDomains {
			kept = append(kept, domain)
		}
	}
	return kept
}

// cspDomain is one CSP source as scheme://host[:port], lower case: a scheme of schemes, a host of letters, digits,
// - and . with at least one dot (maybe *. first), no path. Anything else (*, keywords, data:, a path, a quote or ;)
// is dropped, so a server cannot add a directive.
func cspDomain(entry string, schemes []string) (string, bool) {
	entry = strings.ToLower(strings.TrimSpace(entry))
	if len(entry) > 200 {
		return "", false
	}
	scheme, rest, found := strings.Cut(entry, "://")
	if !found || !slices.Contains(schemes, scheme) {
		return "", false
	}
	rest = strings.TrimSuffix(rest, "/")
	host, port := rest, ""
	if index := strings.LastIndexByte(rest, ':'); index >= 0 {
		host, port = rest[:index], rest[index+1:]
		if port == "" || len(port) > 5 || strings.ContainsFunc(port, func(r rune) bool { return r < '0' || r > '9' }) {
			return "", false
		}
	}
	labels := strings.Split(strings.TrimPrefix(host, "*."), ".")
	if len(labels) < 2 {
		return "", false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.ContainsFunc(label, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
		}) {
			return "", false
		}
	}
	if port != "" {
		return scheme + "://" + host + ":" + port, true
	}
	return scheme + "://" + host, true
}

// namesOrbit: a CSP source would let the app reach Orbit's host or a host below it (Orbit's app and MCP hosts are
// often there): the exact host, a host below it, or a wildcard at, above or below it. Such sources are left out of
// the policy, whatever the server declared.
func namesOrbit(source, orbitHost string) bool {
	_, rest, found := strings.Cut(source, "://")
	if !found {
		rest = source
	}
	host, _, _ := strings.Cut(rest, ":")
	below := func(name, parent string) bool { return name == parent || strings.HasSuffix(name, "."+parent) }
	if parent, ok := strings.CutPrefix(host, "*."); ok {
		return below(orbitHost, parent) || below(parent, orbitHost)
	}
	return below(host, orbitHost)
}

// appContentSecurityPolicy is the app document's CSP: the spec's restrictive policy with the declared domains, never
// Orbit's own host and never 'self' (that is Orbit's origin here), no forms, framed only by Orbit, and
// `sandbox allow-scripts` so the document has an opaque origin even outside the frame.
func appContentSecurityPolicy(meta map[string]any, orbitOrigin string) string {
	orbitHost := ""
	if parsed, err := url.Parse(orbitOrigin); err == nil {
		orbitHost = strings.ToLower(parsed.Hostname())
	}
	csp, _ := meta["csp"].(map[string]any)
	list := func(key string) string {
		schemes := []string{"https"}
		if key == "connectDomains" {
			schemes = []string{"https", "wss"}
		}
		var sources strings.Builder
		var items []string
		switch list := csp[key].(type) {
		case []string:
			items = list
		case []any:
			for _, item := range list {
				if text, ok := item.(string); ok {
					items = append(items, text)
				}
			}
		}
		for _, text := range items {
			// Stored values passed cspDomain already; checked again, as the policy is built from them.
			if source, ok := cspDomain(text, schemes); ok && !namesOrbit(source, orbitHost) {
				sources.WriteString(" " + source)
			}
		}
		return sources.String()
	}
	orNone := func(sources string) string {
		if sources == "" {
			return " 'none'"
		}
		return sources
	}
	resources := list("resourceDomains")
	return "default-src 'none'; script-src 'unsafe-inline'" + resources + "; style-src 'unsafe-inline'" + resources +
		"; img-src data: blob:" + resources + "; font-src data:" + resources + "; media-src data: blob:" + resources +
		"; connect-src" + orNone(list("connectDomains")) + "; frame-src" + orNone(list("frameDomains")) +
		"; base-uri" + orNone(list("baseUriDomains")) + "; object-src 'none'; form-action 'none'; frame-ancestors " +
		orbitOrigin + "; sandbox allow-scripts"
}

// ---------------------------------------------------------------------------------------------
// Showing an app after the agent's call.

// shownCall is the agent's call of a tool that may have an app.
type shownCall struct {
	workspaceID    id.ID
	driver         id.ID
	agent          *id.ID
	conversationID string
	root           *string
	tool           string
	arguments      any
	result         any
}

// appPlainText is text from an MCP server or an admin in a message body: no mention tokens, Markdown or links.
func appPlainText(text string, max int) string {
	cleaned := strings.Map(func(r rune) rune {
		if strings.ContainsRune("<>*_`[]~|#\\", r) || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	return truncateRunes(strings.Join(strings.Fields(cleaned), " "), max)
}

// showApp: when the agent's tool links to an app, it reads, checks and keeps the app, and posts it in the run's
// thread as the agent. A failure is logged and only costs the app.
func (s *Service) showApp(ctx context.Context, integration *Integration, call shownCall) {
	s.refreshAppLinks(ctx, integration, &call.driver)
	definition := integration.mcpTool(call.tool)
	if definition == nil {
		return
	}
	uri := resourceURI(definition)
	if uri == "" {
		return
	}
	if err := s.showAppOf(ctx, integration, definition, uri, call); err != nil {
		slog.Warn("the MCP app was not shown", "error", err.Error(), "integration", integration.Slug, "tool", call.tool)
	}
}

func (s *Service) showAppOf(ctx context.Context, integration *Integration, definition map[string]any, uri string,
	call shownCall) error {
	result := Canonical(call.result)
	if len(result) > maxAppResultBytes {
		return errors.New("the tool result is larger than 256 KiB")
	}
	conversationID, err := id.Parse(call.conversationID)
	if err != nil {
		return errors.New("no conversation")
	}
	var root *id.ID
	if call.root != nil {
		parsed, err := id.Parse(*call.root)
		if err != nil {
			return errors.New("no thread")
		}
		root = &parsed
	}
	var recent int64
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_mcp_app_views WHERE conversation_id = $1 "+
		"AND root_message_id IS NOT DISTINCT FROM $2 AND created_at > $3", call.conversationID, call.root,
		int64(timestamp.Now())-appWindowMs).Scan(&recent); err != nil {
		return err
	}
	if recent >= maxAppsPerThread {
		return errors.New("five apps in this thread in ten minutes already")
	}
	target, err := parseURL(integration.URL)
	if err != nil {
		return err
	}
	credential, err := integration.credential(s.appKey)
	if err != nil {
		return err
	}
	ref, err := s.connectionFor(ctx, integration, &call.driver)
	if err != nil {
		return err
	}
	read, err := s.mcp(ctx, ref, target, credential, func(credential *Credential) (any, error) {
		return s.outbound.MCPReadResource(ctx, target, credential, uri)
	})
	if err != nil {
		return err
	}
	resource, err := checkAppResource(uri, read)
	if err != nil {
		return err
	}
	sha := Hash(resource.html)
	viewID := id.New()
	now := int64(timestamp.Now())
	// The app gets it as hostContext.toolInfo.tool, an MCP Tool: no null fields.
	toolDefinition := map[string]any{"name": definition["name"], "description": definition["description"],
		"inputSchema": definition["inputSchema"]}
	if title, ok := definition["title"].(string); ok {
		toolDefinition["title"] = title
	}
	var agent *string
	if call.agent != nil {
		text := call.agent.String()
		agent = &text
	}
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, call.workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_mcp_app_resources (workspace_id, sha256, html, created_at) "+
			"VALUES ($1, $2, $3, $4) ON CONFLICT (workspace_id, sha256) DO NOTHING", call.workspaceID, sha,
			resource.html, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_mcp_app_views (id, workspace_id, integration_id, "+
			"agent_user_id, driver_user_id, conversation_id, root_message_id, tool, resource_uri, resource_sha256, meta, "+
			"tool_definition, tool_input, tool_result, created_at) "+
			"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)", viewID, call.workspaceID,
			integration.ID, agent, call.driver, call.conversationID, call.root, call.tool, uri, sha,
			Canonical(resource.meta), Canonical(toolDefinition), Canonical(call.arguments), result, now); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return err
	}
	title, _ := definition["title"].(string)
	if title = appPlainText(title, appTitleMaxChars); title == "" {
		title = truncateRunes(call.tool, appTitleMaxChars)
	}
	blocks := []chat.MessageBlock{{Value: chat.McpAppBlock{ViewID: viewID.String(), Title: title}}}
	if err := chat.CheckMessageBlocks(blocks); err != nil {
		return err
	}
	bot, err := s.poster(ctx, call.workspaceID, call.agent)
	if err != nil {
		return err
	}
	message, err := s.chat.Send(ctx, call.workspaceID, bot, chat.SendInput{ConversationID: conversationID,
		ThreadRootID: root, Body: "**" + title + "** · " + appPlainText(integration.Name, 100),
		Nonce: "mcp-app:" + viewID.String(), Blocks: &blocks}, false)
	if err != nil {
		return err
	}
	_, err = s.db.Pool().ExecContext(ctx, "UPDATE agent_mcp_app_views SET message_id = $1 WHERE id = $2", message.ID,
		viewID)
	return err
}

// ---------------------------------------------------------------------------------------------
// The routes.

// appView is a view as its reader may use it.
type appView struct {
	id, integrationID, conversationID, resourceSHA256 string
	agent                                             *id.ID
	root                                              *string
	meta, toolDefinition, toolInput, toolResult       map[string]any
}

func decodedObject(text string) map[string]any {
	var value any
	if jsonx.Decode([]byte(text), &value) != nil {
		return map[string]any{}
	}
	object, _ := value.(map[string]any)
	if object == nil {
		return map[string]any{}
	}
	return object
}

// appReader is the caller (a person's session, not an agent's; no guest) and a view whose message they can read
// now. Anything else answers as a view that does not exist.
func (s *Service) appReader(c *httpx.Ctx) (id.ID, id.ID, string, *appView, error) {
	current, err := s.auth.Require(c)
	if err != nil {
		return id.ID{}, id.ID{}, "", nil, err
	}
	workspaceID, err := pathID(c, "workspace_id")
	if err != nil {
		return id.ID{}, id.ID{}, "", nil, err
	}
	viewID, err := pathID(c, "view_id")
	if err != nil {
		return id.ID{}, id.ID{}, "", nil, err
	}
	ctx := c.Context()
	agentSession, err := isAgentSession(ctx, s.db.Pool(), current.ID, nil)
	if err != nil {
		return id.ID{}, id.ID{}, "", nil, unavailable(err)
	}
	if agentSession {
		return id.ID{}, id.ID{}, "", nil, notFound()
	}
	user := current.User.ID
	actor, err := access.Actor(ctx, s.db.Pool(), workspaceID, user)
	if err != nil {
		return id.ID{}, id.ID{}, "", nil, unavailable(err)
	}
	if actor == nil {
		return id.ID{}, id.ID{}, "", nil, notFound()
	}
	var (
		view                                        appView
		agent, messageID                            sql.NullString
		meta, toolDefinition, toolInput, toolResult string
	)
	err = s.db.Pool().QueryRowContext(ctx, "SELECT id, integration_id, agent_user_id, conversation_id, root_message_id, "+
		"message_id, resource_sha256, meta, tool_definition, tool_input, tool_result FROM agent_mcp_app_views "+
		"WHERE id = $1 AND workspace_id = $2 AND message_id IS NOT NULL", viewID, workspaceID).Scan(&view.id,
		&view.integrationID, &agent, &view.conversationID, &view.root, &messageID, &view.resourceSHA256, &meta,
		&toolDefinition, &toolInput, &toolResult)
	if errors.Is(err, sql.ErrNoRows) {
		return id.ID{}, id.ID{}, "", nil, notFound()
	}
	if err != nil {
		return id.ID{}, id.ID{}, "", nil, unavailable(err)
	}
	message, err := id.Parse(messageID.String)
	if err != nil {
		return id.ID{}, id.ID{}, "", nil, notFound()
	}
	readable, err := s.chat.Store().CanReadMessage(ctx, workspaceID, user, message)
	if err != nil {
		return id.ID{}, id.ID{}, "", nil, unavailable(err)
	}
	if !readable {
		return id.ID{}, id.ID{}, "", nil, notFound()
	}
	if agent.Valid {
		if parsed, err := id.Parse(agent.String); err == nil {
			view.agent = &parsed
		}
	}
	view.meta, view.toolDefinition = decodedObject(meta), decodedObject(toolDefinition)
	view.toolInput, view.toolResult = decodedObject(toolInput), decodedObject(toolResult)
	return user, workspaceID, string(actor.Role), &view, nil
}

// mcpAppView is what the web app needs to frame the app and answer its ui/initialize.
func (s *Service) mcpAppView(c *httpx.Ctx) error {
	_, workspaceID, _, view, err := s.appReader(c)
	if err != nil {
		return err
	}
	integration, err := LoadIntegration(c.Context(), s.db.Pool(), workspaceID, "id", view.integrationID)
	if err != nil {
		return unavailable(err)
	}
	if integration == nil {
		return notFound()
	}
	csp, _ := view.meta["csp"].(map[string]any)
	permissions, _ := view.meta["permissions"].(map[string]any)
	if csp == nil {
		csp = map[string]any{}
	}
	if permissions == nil {
		permissions = map[string]any{}
	}
	return c.OK(map[string]any{
		"id":             view.id,
		"integration":    map[string]any{"name": integration.Name},
		"tool":           view.toolDefinition,
		"input":          view.toolInput,
		"result":         view.toolResult,
		"csp":            csp,
		"permissions":    permissions,
		"prefers_border": view.meta["prefersBorder"],
		"frame_url":      "/api/v1/workspaces/" + workspaceID.String() + "/mcp-apps/" + view.id + "/frame",
	})
}

// mcpAppFrame is the app's HTML, as its own document with its CSP (appContentSecurityPolicy).
func (s *Service) mcpAppFrame(c *httpx.Ctx) error {
	_, workspaceID, _, view, err := s.appReader(c)
	if err != nil {
		return err
	}
	// Without its own origin Orbit cannot name the one page that may frame the app.
	if s.publicOrigin == "" {
		return notFound()
	}
	var html string
	err = s.db.Pool().QueryRowContext(c.Context(), "SELECT html FROM agent_mcp_app_resources WHERE workspace_id = $1 "+
		"AND sha256 = $2", workspaceID, view.resourceSHA256).Scan(&html)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return unavailable(err)
	}
	policy := appContentSecurityPolicy(view.meta, s.publicOrigin)
	if strings.ContainsAny(policy, "\r\n\x00") {
		return notFound()
	}
	headers := c.W.Header()
	headers.Set("Content-Type", "text/html; charset=utf-8")
	headers.Set("Cache-Control", "private, no-store")
	headers.Set("Referrer-Policy", "no-referrer")
	headers.Set("Content-Security-Policy", policy)
	c.W.WriteHeader(http.StatusOK)
	_, _ = c.W.Write([]byte(html))
	return nil
}

type appCallBody struct {
	// Name is the tool's name on the MCP server (no <slug>__): apps call only their own server's tools.
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments" default:""`
	// ApprovalID is the approval the caller allowed in Orbit's dialog (never the app's own value: the web app sends
	// it only after its dialog).
	ApprovalID *string `json:"approval_id" default:""`
}

// useAppApproval: an approval_required approval of this caller, this view's thread, integration, tool and arguments,
// still open, is used up now. One statement, so two clicks cannot run it twice, under the lock that Approve takes,
// so a click and a "yes" in the thread cannot both use it.
func (s *Service) useAppApproval(ctx context.Context, approvalID, integrationID string, user id.ID, view *appView,
	tool, argumentsHash string) (bool, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	now := int64(timestamp.Now())
	result, err := tx.ExecContext(ctx, "UPDATE agent_integration_approvals SET used_at = $1 WHERE id = $2 "+
		"AND integration_id = $3 AND user_id = $4 AND conversation_id = $5 AND root_message_id IS NOT DISTINCT FROM $6 "+
		"AND tool = $7 AND arguments_hash = $8 AND used_at IS NULL AND expires_at > $1", now, approvalID,
		integrationID, user, view.conversationID, view.root, tool, argumentsHash)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	used, err := result.RowsAffected()
	return used == 1, err
}

// mcpAppCall is the app's tools/call: { status: ok, result }, { status: approval_required, approval_id, action,
// expires_at }, or { status: refused | failed, detail }.
func (s *Service) mcpAppCall(c *httpx.Ctx) error {
	var body appCallBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	user, workspaceID, role, view, err := s.appReader(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	refused := func(detail string) error { return c.OK(map[string]any{"status": "refused", "detail": detail}) }
	integration, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", view.integrationID)
	if err != nil {
		return unavailable(err)
	}
	if integration == nil {
		return notFound()
	}
	// The rules of the agent's own calls: the caller's role, and the ticks of the agent that ran it.
	if !integration.Allows(role) {
		return refused("Your role may not use this integration.")
	}
	ticks, err := IntegrationAccessOf(ctx, s.db.Pool(), workspaceID, view.agent)
	if err != nil {
		return unavailable(err)
	}
	if !ticks.Allows(integration.ID) {
		return refused("The agent that showed this app may no longer use this integration.")
	}
	var arguments any
	if len(body.Arguments) > 0 {
		if err := jsonx.Decode(body.Arguments, &arguments); err != nil {
			return invalidBodyErr()
		}
	}
	if len(Canonical(arguments)) > maxArgumentBytes {
		return refused("The arguments are larger than 64 KiB.")
	}
	action, err := actionOf(integration, body.Name, arguments, "app")
	if err != nil {
		return refused(err.Error())
	}
	if !action.mcp {
		return refused("Apps call MCP tools only.")
	}
	var approvedBy string
	if action.write {
		argumentsHash := Hash(Canonical(arguments))
		if body.ApprovalID != nil {
			used, err := s.useAppApproval(ctx, *body.ApprovalID, integration.ID, user, view, action.tool, argumentsHash)
			if err != nil {
				return unavailable(err)
			}
			if used {
				approvedBy = *body.ApprovalID
			}
		}
		if approvedBy == "" {
			// The agent's approval path, so its rules (a yes in the thread, the caller's approval mode and "Always
			// allow" rules, and what later changes there) hold for apps too.
			policy := action.policy(workspaceID, integration)
			approval, err := Approve(ctx, s.db, approvesIntegration(integration.ID), user, view.conversationID,
				view.root, action.tool, argumentsHash, policy)
			if err != nil {
				return unavailable(err)
			}
			if !approval.Granted {
				return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
					"action": action.describe(integration), "expires_at": approval.ExpiresAt}))
			}
			approvedBy = approval.ID
		}
	}
	credential, err := integration.credential(s.appKey)
	if err != nil {
		return refused(err.Error())
	}
	target, err := parseURL(integration.URL)
	if err != nil {
		return notFound()
	}
	// The caller's own sign-in or the team's: never the driver's own, which serves only the driver's runs.
	ref, err := s.connectionFor(ctx, integration, &user)
	if err != nil {
		return unavailable(err)
	}
	if needsOwnSignIn(integration, ref) {
		return refused("Connect your own " + integration.Name + " account first (its card in the chat).")
	}
	result, failure := s.mcp(ctx, ref, target, credential, func(credential *Credential) (any, error) {
		return s.outbound.MCPCall(ctx, target, credential, action.tool, action.arguments,
			integration.mcpTool(action.tool)["inputSchema"])
	})
	metadata := map[string]any{"tool": action.tool, "integration": integration.Slug, "approved": action.write,
		"source": "mcp_app", "view_id": view.id}
	if approvedBy != "" {
		metadata["approval_id"] = approvedBy
	}
	outcome := audit.Success
	if failure != nil {
		metadata["error"] = truncateRunes(failure.Error(), 200)
		outcome = audit.Failure
	}
	s.recordIntegration(ctx, workspaceID, user, "agent_integration.call", outcome, integration.ID, c.RequestID(),
		metadata)
	if failure != nil {
		return c.OK(map[string]any{"status": "failed", "detail": Capitalized(failure.Error())})
	}
	return c.OK(map[string]any{"status": "ok", "result": result})
}
