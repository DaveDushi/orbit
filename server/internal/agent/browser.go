package agent

// The agent uses its driver's Orbit browser (desktop 0.1.13+; docs/agent-browser.md). The browser runs on the
// driver's PC and the server cannot reach it, so a browser tool call goes over the driver's own live socket:
//
//	sidecar  POST …/agent-tools/browser  →  this server: checks, then a signal "agent_browser" {type: command} to the
//	driver's tabs (SignalUser)  →  the Orbit page in the desktop app hands it to the app (bridge.js)  →  the app asks
//	the driver where needed and runs it in the panel's agent tab  →  the page posts the result to
//	POST /api/v1/agent-browser/results/{id} with the driver's own session  →  the tool call returns.
//
// Only the driver's session can answer, and only for a command sent to that driver (no IDOR); agent sessions are
// refused on the desktop routes. A desktop announces itself every 30 s (POST /api/v1/agent-browser/presence, only
// with the app's "Let Orbit agents use this browser" on); without one the tool refuses at once. After each step the
// app sends a small frame (JPEG, URL, step), which goes to the driver's tabs as {type: frame} for the live preview
// under the agent's message; the newest one per conversation stays for GET …/preview. Frames go to the driver only:
// the browser shows the driver's own sites. Each command is an audit row (tool, host, outcome; never page text).
//
// Pending commands, desktops and frames live in this process: one Orbit server (a result that reaches another server
// of a cluster finds no command and the call times out).

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// BrowserTopic is the live topic of commands and frames.
	BrowserTopic = "agent_browser"
	// A desktop counts as open this long after its last presence (it sends one every 30 s).
	browserPresence = 75 * time.Second
	maxBrowserText  = 2_000
	maxBrowserURL   = 2_048
	maxBrowserValue = 500
)

// BrowserTools are the sidecar's browser tools (ToolCatalog group Browser, apps/agent/src/browser.ts).
var BrowserTools = []string{"browser_open", "browser_navigate", "browser_snapshot", "browser_click", "browser_type",
	"browser_select", "browser_scroll", "browser_screenshot", "browser_extract", "browser_back", "browser_close"}

// browserWait is how long a tool call waits for the desktop: the driver may answer a question first.
var browserWait = 110 * time.Second

var browserRef = regexp.MustCompile(`^e[0-9]{1,5}$`)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/browser", s.browserCall)
		r.HandleUndocumented("POST /api/v1/agent-browser/presence", s.browserPresence)
		r.HandleUndocumented("POST /api/v1/agent-browser/results/{command_id}", s.browserResult)
		r.HandleUndocumented("GET /api/v1/agent-browser/preview", s.browserPreview)
		r.HandleUndocumented("GET /api/v1/agent-browser/sites", s.browserSites)
		r.HandleUndocumented("PUT /api/v1/agent-browser/sites", s.saveBrowserSite)
		r.HandleUndocumented("DELETE /api/v1/agent-browser/sites/{host}", s.deleteBrowserSite)
	})
}

// browserRelay is this server's open desktops, waiting commands and newest frames.
type browserRelay struct {
	mu       sync.Mutex
	desktops map[id.ID]time.Time
	pending  map[string]*browserPending
	frames   map[browserFrameKey]map[string]any
}

type browserPending struct {
	user id.ID
	done chan BrowserResult
}

type browserFrameKey struct {
	user         id.ID
	conversation string
}

func newBrowserRelay() *browserRelay {
	return &browserRelay{desktops: map[id.ID]time.Time{}, pending: map[string]*browserPending{},
		frames: map[browserFrameKey]map[string]any{}}
}

func (r *browserRelay) open(user id.ID, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	seen, ok := r.desktops[user]
	return ok && now.Sub(seen) <= browserPresence
}

// BrowserResult is what the desktop answers.
type BrowserResult struct {
	Status string `json:"status"`
	Detail string `json:"detail" default:""`
	URL    string `json:"url" default:""`
	Title  string `json:"title" default:""`
	// The snapshot's outline or the page's text (untrusted data for the model).
	Text string `json:"text" default:""`
	// browser_screenshot: a JPEG for the model, base64.
	Image string `json:"image" default:""`
	// The preview after the step: a small JPEG, base64; where the agent clicked, 0..1 of the page's width and height.
	Frame   string        `json:"frame" default:""`
	Pointer *BrowserPoint `json:"pointer"`
	Allow   string        `json:"always_allow" default:""`
}

type BrowserPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// BrowserCommand is a checked tool call, as the desktop gets it.
type BrowserCommand struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
}

// CheckBrowserCommand checks a tool's arguments; the error text is for the model. The desktop checks again.
func CheckBrowserCommand(tool string, arguments map[string]any, orbitOrigin string) (BrowserCommand, string) {
	text := func(name string, max int, required bool) (string, string) {
		value, present := arguments[name]
		s, ok := value.(string)
		switch {
		case !present && !required:
			return "", ""
		case !ok || (required && strings.TrimSpace(s) == ""):
			return "", name + " must be a text"
		case len(s) > max:
			return "", name + " is too long"
		}
		return s, ""
	}
	command := BrowserCommand{Tool: tool, Args: map[string]any{}}
	switch tool {
	case "browser_open", "browser_navigate":
		raw, problem := text("url", maxBrowserURL, true)
		if problem != "" {
			return command, problem
		}
		address, problem := browserURL(raw, orbitOrigin)
		if problem != "" {
			return command, problem
		}
		command.Args["url"] = address
	case "browser_click", "browser_type", "browser_select":
		ref, problem := text("ref", 8, true)
		if problem != "" || !browserRef.MatchString(ref) {
			return command, "ref must be a ref of the last snapshot, like e12"
		}
		command.Args["ref"] = ref
		if tool == "browser_type" {
			value, problem := text("text", maxBrowserText, true)
			if problem != "" {
				return command, problem
			}
			command.Args["text"] = value
			if submit, ok := arguments["submit"].(bool); ok {
				command.Args["submit"] = submit
			}
		}
		if tool == "browser_select" {
			value, problem := text("value", maxBrowserValue, true)
			if problem != "" {
				return command, problem
			}
			command.Args["value"] = value
		}
	case "browser_scroll":
		direction, _ := arguments["direction"].(string)
		if direction != "up" && direction != "down" {
			return command, "direction must be up or down"
		}
		command.Args["direction"] = direction
	case "browser_snapshot", "browser_screenshot", "browser_extract", "browser_back", "browser_close":
	default:
		return command, "Unknown browser tool."
	}
	return command, ""
}

// browserURL: an http(s) address with a host, never Orbit's own server (its session is not the browser's, and an
// agent must not drive Orbit through it).
func browserURL(raw, orbitOrigin string) (string, string) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" ||
		parsed.User != nil {
		return "", "url must be an http(s) web address"
	}
	if orbit, err := url.Parse(orbitOrigin); err == nil && orbit.Host != "" && strings.EqualFold(orbit.Host, parsed.Host) {
		return "", "The browser does not open Orbit itself; use your Orbit tools."
	}
	return parsed.String(), ""
}

// BrowserSite is the site part of an address: its lowercase host without "www.".
func BrowserSite(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
}

func (s *Service) browserCall(c *httpx.Ctx) error {
	var body struct {
		Tool           string          `json:"tool"`
		Arguments      json.RawMessage `json:"arguments" default:""`
		ConversationID string          `json:"conversation_id"`
		RootMessageID  *string         `json:"root_message_id"`
		Label          string          `json:"label" default:""`
		// The run (the instruction it answers): the driver's consent is per run, and a DM's runs share a thread.
		RunID string `json:"run_id" default:""`
	}
	if !axumJSONLoose(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	scope := agentctx.Of(ctx)
	if scope != nil && scope.Tools != nil && !containsString(scope.Tools, body.Tool) {
		return refusedJSON(c, "This agent's tools do not include the browser.")
	}
	if err := RequireRunning(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID, body.ConversationID,
		body.RootMessageID); err != nil {
		return err
	}
	arguments, ok := (&toolCallBody{Arguments: body.Arguments}).argumentsObject()
	if !ok {
		return refusedJSON(c, "arguments must be an object")
	}
	if name, ok := arguments["app"].(string); ok && body.Tool == "browser_open" && arguments["url"] == nil {
		address, problem, err := s.browserApp(ctx, driver, name)
		if err != nil {
			return unavailable(err)
		}
		if problem != "" {
			return refusedJSON(c, problem)
		}
		arguments["url"] = address
	}
	delete(arguments, "app")
	command, problem := CheckBrowserCommand(body.Tool, arguments, s.publicOrigin)
	if problem != "" {
		return refusedJSON(c, problem)
	}
	if scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": "Browser: " + body.Tool + " " + Canonical(command.Args)})
	}
	if !s.browser.open(driver.UserID, time.Now()) {
		return refusedJSON(c, "The driver's Orbit browser is not available: the Orbit desktop app (0.1.13 or newer) "+
			"must be open, with \"Let Orbit agents use this browser\" on in its menu. Tell the driver, or do the task "+
			"without the browser.")
	}
	allow, deny, err := s.browserRules(ctx, driver.UserID)
	if err != nil {
		return unavailable(err)
	}
	commandID := randomBrowserID()
	pending := &browserPending{user: driver.UserID, done: make(chan BrowserResult, 1)}
	s.browser.mu.Lock()
	s.browser.pending[commandID] = pending
	s.browser.mu.Unlock()
	defer func() {
		s.browser.mu.Lock()
		delete(s.browser.pending, commandID)
		s.browser.mu.Unlock()
	}()
	root := ""
	if body.RootMessageID != nil {
		root = *body.RootMessageID
	}
	agentName := s.browserAgentName(ctx, driver)
	live.Of(s.db).SignalUser(driver.UserID, false, BrowserTopic, map[string]any{
		"type": "command", "id": commandID, "tool": command.Tool, "args": command.Args,
		"workspace_id": driver.WorkspaceID, "conversation_id": body.ConversationID, "root_message_id": root,
		// Consent is per run of this thread.
		"run":   body.ConversationID + "/" + root + "/" + clipText(body.RunID, 64),
		"agent": agentName, "label": clipText(body.Label, 200), "allow": allow, "deny": deny,
	})
	var result BrowserResult
	select {
	case result = <-pending.done:
	case <-time.After(browserWait):
		result = BrowserResult{Status: "failed", Detail: "The Orbit desktop app did not answer: it was closed, or a " +
			"question in the Orbit browser was not answered. Ask the driver before you try again."}
	case <-ctx.Done():
		return nil
	}
	s.afterBrowserStep(ctx, driver, body.ConversationID, root, command, body.Label, &result)
	switch result.Status {
	case "ok":
		answer := map[string]any{"status": "ok", "label": "browser:" + command.Tool,
			"result": map[string]any{"url": result.URL, "title": result.Title, "text": result.Text}}
		if result.Image != "" {
			answer["image"] = result.Image
		}
		return c.OK(answer)
	case "refused":
		return refusedJSON(c, nonEmpty(result.Detail, "The driver refused it."))
	default:
		return c.OK(map[string]any{"status": "failed", "detail": nonEmpty(result.Detail, "The browser step failed.")})
	}
}

// browserApp is the address of a workspace app the driver's role may open, or of one of the driver's own bookmarks,
// by its name or slug (apps/bookmarks.go). The site still goes through the driver's approvals like any site.
func (s *Service) browserApp(ctx context.Context, driver *Driver, name string) (string, string, error) {
	wanted := strings.ToLower(strings.TrimSpace(name))
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT name, slug, url, allowed_roles FROM workspace_apps WHERE workspace_id = $1 "+
		"UNION ALL SELECT name, '', url, '' FROM personal_bookmarks WHERE workspace_id = $1 AND user_id = $2 ORDER BY 1",
		driver.WorkspaceID, driver.UserID)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	var names []string
	found := ""
	for rows.Next() {
		var appName, slug, address, roles string
		if err := rows.Scan(&appName, &slug, &address, &roles); err != nil {
			return "", "", err
		}
		var allowed []string
		if roles != "" && (json.Unmarshal([]byte(roles), &allowed) != nil || !containsString(allowed, driver.Role)) {
			continue
		}
		names = append(names, appName)
		if found == "" && (strings.ToLower(appName) == wanted || slug != "" && slug == wanted) {
			found = address
		}
	}
	if err := rows.Err(); err != nil {
		return "", "", err
	}
	if found == "" {
		if len(names) == 0 {
			return "", "The driver has no apps or bookmarks in this workspace.", nil
		}
		return "", "No app or bookmark by that name. The driver's apps and bookmarks: " + strings.Join(names, ", ") + ".", nil
	}
	return found, "", nil
}

// afterBrowserStep saves an "Always allow", sends the preview frame and writes the audit row.
func (s *Service) afterBrowserStep(ctx context.Context, driver *Driver, conversation, root string,
	command BrowserCommand, label string, result *BrowserResult) {
	if result.Allow != "" {
		if site := BrowserSite("https://" + result.Allow); site != "" {
			if err := s.writeBrowserSite(ctx, driver.UserID, site, "allow"); err != nil {
				slog.Warn("agent browser site", "error", err.Error())
			}
		}
	}
	if result.Frame != "" || command.Tool == "browser_close" || result.Status != "ok" {
		frame := map[string]any{"type": "frame", "conversation_id": conversation, "root_message_id": root,
			"url": result.URL, "title": clipText(result.Title, 200), "step": clipText(label, 200), "tool": command.Tool,
			"status": result.Status, "at": timestamp.Now()}
		if len(result.Frame) <= 400_000 && result.Frame != "" {
			frame["image"] = "data:image/jpeg;base64," + result.Frame
		}
		if result.Pointer != nil {
			frame["pointer"] = result.Pointer
		}
		if command.Tool == "browser_close" || result.Detail == BrowserStopped {
			frame["type"] = "ended"
		}
		key := browserFrameKey{driver.UserID, conversation}
		s.browser.mu.Lock()
		// A refusal keeps the last picture; its step line says what happened.
		if previous, ok := s.browser.frames[key]; ok && frame["image"] == nil && frame["type"] == "frame" {
			frame["image"] = previous["image"]
		}
		if frame["type"] == "ended" {
			delete(s.browser.frames, key)
		} else {
			s.browser.frames[key] = frame
		}
		s.browser.mu.Unlock()
		live.Of(s.db).SignalUser(driver.UserID, false, BrowserTopic, frame)
	}
	outcome := audit.Success
	if result.Status != "ok" {
		outcome = audit.Failure
	}
	metadata := map[string]any{"tool": command.Tool, "status": result.Status}
	if site := BrowserSite(result.URL); site != "" {
		metadata["host"] = site
	} else if address, ok := command.Args["url"].(string); ok {
		metadata["host"] = BrowserSite(address)
	}
	if driver.Agent != nil {
		metadata["agent_user_id"] = driver.Agent.String()
	}
	if result.Allow != "" {
		metadata["always_allowed"] = BrowserSite("https://" + result.Allow)
	}
	err := func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, driver.WorkspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := audit.Record(ctx, tx, driver.WorkspaceID, audit.Entry{ActorID: &driver.UserID,
			Action: "agent_browser." + strings.TrimPrefix(command.Tool, "browser_"), Outcome: outcome, ResourceType: "agent_browser",
			Metadata: metadata, Now: timestamp.Now()}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("agent browser audit", "error", err.Error())
	}
}

// BrowserStopped is the desktop's answer after the driver pressed Stop.
const BrowserStopped = "The driver stopped the agent's use of the browser for this run."

func (s *Service) browserAgentName(ctx context.Context, driver *Driver) string {
	if driver.Agent != nil {
		var name sql.NullString
		if err := s.db.Pool().QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", *driver.Agent).
			Scan(&name); err == nil && strings.TrimSpace(name.String) != "" {
			return name.String
		}
	}
	if name, err := botName(ctx, s.db.Pool()); err == nil && strings.TrimSpace(name) != "" {
		return name
	}
	return BotName
}

// person is the caller of a desktop route: a person's own session, never an agent's.
func (s *Service) person(c *httpx.Ctx) (id.ID, error) {
	current, err := s.auth.Require(c)
	if err != nil {
		return id.ID{}, err
	}
	agentSession, err := isAgentSession(c.Context(), s.db.Pool(), current.ID, nil)
	if err != nil {
		return id.ID{}, unavailable(err)
	}
	if agentSession {
		return id.ID{}, apiError(http.StatusForbidden, "forbidden", "Agents cannot use the desktop browser routes.")
	}
	return current.User.ID, nil
}

func (s *Service) browserPresence(c *httpx.Ctx) error {
	user, err := s.person(c)
	if err != nil {
		return err
	}
	s.browser.mu.Lock()
	s.browser.desktops[user] = time.Now()
	s.browser.mu.Unlock()
	return c.NoContent()
}

func (s *Service) browserResult(c *httpx.Ctx) error {
	user, err := s.person(c)
	if err != nil {
		return err
	}
	var result BrowserResult
	if !axumJSONLoose(c, &result) {
		return nil
	}
	s.browser.mu.Lock()
	pending, ok := s.browser.pending[c.Path("command_id")]
	if ok && pending.user == user {
		delete(s.browser.pending, c.Path("command_id"))
	} else {
		ok = false
	}
	// An answer is also a sign of life.
	s.browser.desktops[user] = time.Now()
	s.browser.mu.Unlock()
	if !ok {
		return notFound()
	}
	if result.Status != "ok" && result.Status != "refused" {
		result.Status = "failed"
	}
	result.Detail = clipText(result.Detail, 1_000)
	result.Text = clipText(result.Text, 60_000)
	result.URL = clipText(result.URL, maxBrowserURL)
	if len(result.Image) > 1_400_000 {
		result.Image = ""
	}
	pending.done <- result
	return c.NoContent()
}

func (s *Service) browserPreview(c *httpx.Ctx) error {
	user, err := s.person(c)
	if err != nil {
		return err
	}
	s.browser.mu.Lock()
	frame, ok := s.browser.frames[browserFrameKey{user, c.R.URL.Query().Get("conversation_id")}]
	s.browser.mu.Unlock()
	if !ok {
		return c.OK(map[string]any{"frame": nil})
	}
	return c.OK(map[string]any{"frame": frame})
}

// browserRules is the driver's allowed and denied sites.
func (s *Service) browserRules(ctx context.Context, user id.ID) (allow, deny []string, err error) {
	allow, deny = []string{}, []string{}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT host, rule FROM agent_browser_sites WHERE user_id = $1 ORDER BY host", user)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var host, rule string
		if err := rows.Scan(&host, &rule); err != nil {
			return nil, nil, err
		}
		if rule == "allow" {
			allow = append(allow, host)
		} else {
			deny = append(deny, host)
		}
	}
	return allow, deny, rows.Err()
}

func (s *Service) browserSites(c *httpx.Ctx) error {
	user, err := s.person(c)
	if err != nil {
		return err
	}
	rows, err := s.db.Pool().QueryContext(c.Context(), "SELECT host, rule, created_at FROM agent_browser_sites "+
		"WHERE user_id = $1 ORDER BY host", user)
	if err != nil {
		return unavailable(err)
	}
	defer rows.Close()
	sites := []map[string]any{}
	for rows.Next() {
		var host, rule string
		var created int64
		if err := rows.Scan(&host, &rule, &created); err != nil {
			return unavailable(err)
		}
		sites = append(sites, map[string]any{"host": host, "rule": rule, "created_at": created})
	}
	if err := rows.Err(); err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"sites": sites})
}

func (s *Service) saveBrowserSite(c *httpx.Ctx) error {
	user, err := s.person(c)
	if err != nil {
		return err
	}
	var body struct {
		Host string `json:"host"`
		Rule string `json:"rule"`
	}
	if !axumJSON(c, &body) {
		return nil
	}
	site := BrowserSite("https://" + strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(body.Host, "https://"), "http://")))
	if site == "" || len(site) > 253 || strings.ContainsAny(site, " /") || (body.Rule != "allow" && body.Rule != "deny") {
		return apiError(http.StatusUnprocessableEntity, "invalid_site", "Give a host such as example.com and allow or deny.")
	}
	if err := s.writeBrowserSite(c.Context(), user, site, body.Rule); err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"host": site, "rule": body.Rule})
}

func (s *Service) deleteBrowserSite(c *httpx.Ctx) error {
	user, err := s.person(c)
	if err != nil {
		return err
	}
	// One statement on the pool: the row is the person's own, and no other row depends on it.
	if _, err := s.db.Pool().ExecContext(c.Context(), "DELETE FROM agent_browser_sites WHERE user_id = $1 AND host = $2",
		user, strings.ToLower(c.Path("host"))); err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}

// writeBrowserSite: one atomic upsert of the person's own row.
func (s *Service) writeBrowserSite(ctx context.Context, user id.ID, host, rule string) error {
	_, err := s.db.Pool().ExecContext(ctx, "INSERT INTO agent_browser_sites (user_id, host, rule, created_at) "+
		"VALUES ($1, $2, $3, $4) ON CONFLICT (user_id, host) DO UPDATE SET rule = excluded.rule, created_at = excluded.created_at",
		user, host, rule, timestamp.Now())
	return err
}

func randomBrowserID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(errors.New("no randomness"))
	}
	return hex.EncodeToString(b[:])
}

func clipText(text string, max int) string {
	if len(text) <= max {
		return text
	}
	cut := max
	for cut > 0 && !utf8RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

func nonEmpty(text, fallback string) string {
	if strings.TrimSpace(text) == "" {
		return fallback
	}
	return text
}
