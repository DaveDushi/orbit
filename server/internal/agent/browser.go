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
// always since desktop 0.1.23, before only with "Let Orbit agents use this browser" on); without one the tool refuses at once. After each step the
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
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/fileparse"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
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
	"browser_select", "browser_scroll", "browser_screenshot", "browser_extract", "browser_back", "browser_close",
	// desktop 0.1.18
	"browser_wait_for", "browser_tabs", "browser_dialog", "browser_hover", "browser_double_click", "browser_press",
	"browser_drag", "browser_click_at", "browser_upload", "browser_downloads", "browser_console", "browser_inspect",
	"browser_performance",
	// desktop 0.1.19
	"browser_extract_table",
	// desktop 0.1.20: only on sites the driver lets agents read; browser_eval asks each time
	"browser_network_requests", "browser_network_response", "browser_eval",
	// a batch of steps (the sidecar sends each step as its own browser call)
	"browser_steps",
	// desktop 0.1.32: the browser reads a new OAuth client from the console page and Orbit saves it (the agent never
	// sees the secret; oauth_capture.go)
	"browser_save_oauth_client"}

// browserStepTools are the steps browser_steps runs (apps/agent/src/browser.ts STEP_TOOLS).
var browserStepTools = []string{"browser_navigate", "browser_click", "browser_double_click", "browser_type",
	"browser_select", "browser_press", "browser_hover", "browser_scroll", "browser_wait_for", "browser_back"}

// browserToolAllowed: a custom agent's tool list covers a browser call. An agent with any browser tool may also read
// the page (browser_snapshot) and wait for it (browser_wait_for): the sidecar adds both after each action, read-only.
// browser_steps covers the steps it runs.
func browserToolAllowed(tools []string, tool string) bool {
	if containsString(tools, tool) {
		return true
	}
	if containsString(tools, "browser_steps") && slices.Contains(browserStepTools, tool) {
		return true
	}
	if tool == "browser_snapshot" || tool == "browser_wait_for" {
		return slices.ContainsFunc(tools, func(name string) bool { return slices.Contains(BrowserTools, name) })
	}
	return false
}

// maxBrowserCode is the longest JavaScript browser_eval takes (the desktop checks the same).
const maxBrowserCode = 10_000

// browserKeys are the named keys browser_press takes (or one character); the desktop checks the same list.
var browserKeys = []string{"Enter", "Tab", "Escape", "Backspace", "Delete", "ArrowUp", "ArrowDown", "ArrowLeft",
	"ArrowRight", "Home", "End", "PageUp", "PageDown", "Space", "F5"}

// browserWait is how long a tool call waits for the desktop: the driver may answer a question first.
var browserWait = 110 * time.Second

var browserRef = regexp.MustCompile(`^e[0-9]{1,5}$`)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/browser", s.browserCall)
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/browser/files", s.stageBrowserFile)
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
	// versions: each open desktop's app version ("" before 0.1.32)
	versions map[id.ID]string
	// saveGrants: the driver's yes to saving an OAuth client, for its conversation and provider (oauth_capture.go)
	saveGrants map[string]time.Time
	// silent: desktops that did not answer a step (asleep, the page not connected): until this time their presence
	// does not count, so a person's "Desktop first" goes to the cloud browser; an answer ends it (2026-12-24)
	silent  map[id.ID]time.Time
	pending map[string]*browserPending
	frames  map[browserFrameKey]map[string]any
	// /work files staged for cloud uploads (browser_upload.go)
	stage uploadStage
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
	return &browserRelay{desktops: map[id.ID]time.Time{}, versions: map[id.ID]string{}, saveGrants: map[string]time.Time{}, silent: map[id.ID]time.Time{}, pending: map[string]*browserPending{},
		frames: map[browserFrameKey]map[string]any{}, stage: uploadStage{files: map[string]*stagedFile{}}}
}

func (r *browserRelay) open(user id.ID, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	seen, ok := r.desktops[user]
	return ok && now.Sub(seen) <= browserPresence && now.After(r.silent[user])
}

// browserSilence: how long a desktop that did not answer a step is passed over (its presence beats go on while the
// PC sleeps with the page's timers frozen, or while the page lost its live socket).
const browserSilence = 10 * time.Minute

// unanswered: the desktop did not answer a step; the next steps go to the cloud browser (only called when the
// person's setting allows the cloud browser: "Desktop only" keeps waiting for the desktop).
func (r *browserRelay) unanswered(user id.ID, now time.Time) {
	r.mu.Lock()
	r.silent[user] = now.Add(browserSilence)
	r.mu.Unlock()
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
	// "Always allow" on the run's question (desktop 0.1.24): this agent uses the browser for the driver without it.
	AllowRuns bool `json:"always_allow_runs" default:""`
	// "Always allow (risky)" on a JavaScript question (desktop 0.1.24): the site where this agent's code runs unasked.
	AllowEval string `json:"always_allow_eval" default:""`
	// What happened beside the step: dialogs, new tabs, downloads (0.1.18; untrusted, the page wrote some of it).
	Notes []string `json:"notes" default:""`
	// browser_downloads read of a PDF, Word or Excel file: the server reads its text (fileparse), never stores it.
	Document *BrowserDocument `json:"document"`
	// For the audit row: the routine of the run, and whether its grant let the step go without a question.
	routine    string
	unattended bool
	// cloud: the step ran on the driver's cloud browser (the preview links there)
	cloud bool
	// uploads: the files of a cloud upload, for the audit row (UploadSummary and every name)
	uploads     string
	uploadNames []string
	// redacted: how many secrets the server took out of a data tool's text (audit row)
	redacted int
	// Capture: browser_save_oauth_client's client, read from the page by the browser (never for the agent: Orbit
	// saves it and drops it, oauth_capture.go).
	Capture *OAuthCapture `json:"capture"`
	// Ask: the step needs the driver's yes first (it did not run). The desktop (0.1.31) sends it as "ask" with
	// status "ask" (checked in browserResult).
	Ask   *CloudAsk `json:"-"`
	Asked *CloudAsk `json:"ask"`
}

// BrowserDocument is a downloaded file the desktop sends for reading (base64, at most 1.4 MB).
type BrowserDocument struct {
	Name string `json:"name"`
	Mime string `json:"mime" default:""`
	Data string `json:"data"`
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
	// numbers come as json.Number from the tool route (jsonx), as float64 from elsewhere
	number := func(name string) (float64, bool) {
		switch value := arguments[name].(type) {
		case float64:
			return value, true
		case json.Number:
			parsed, err := value.Float64()
			return parsed, err == nil
		}
		return 0, false
	}
	ref := func(name string) string {
		value, problem := text(name, 8, true)
		if problem != "" || !browserRef.MatchString(value) {
			return name + " must be a ref of the last snapshot, like e12"
		}
		command.Args[name] = value
		return ""
	}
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
	case "browser_snapshot":
		if all, ok := arguments["all"].(bool); ok && all {
			command.Args["all"] = true
		}
	case "browser_extract", "browser_screenshot":
		if _, ok := arguments["ref"]; ok {
			if problem := ref("ref"); problem != "" {
				return command, problem
			}
		}
	case "browser_back", "browser_close", "browser_console", "browser_performance":
	case "browser_hover", "browser_double_click", "browser_inspect":
		if problem := ref("ref"); problem != "" {
			return command, problem
		}
	case "browser_drag":
		if problem := ref("ref"); problem != "" {
			return command, problem
		}
		if problem := ref("to"); problem != "" {
			return command, problem
		}
	case "browser_wait_for":
		if _, ok := arguments["ref"]; ok {
			if problem := ref("ref"); problem != "" {
				return command, problem
			}
		}
		value, problem := text("text", maxBrowserValue, false)
		if problem != "" {
			return command, problem
		}
		if value != "" {
			command.Args["text"] = value
		}
		if state, ok := arguments["state"]; ok {
			if state != "load" && state != "idle" {
				return command, "state must be load or idle"
			}
			command.Args["state"] = state
		}
		if command.Args["ref"] == nil && command.Args["text"] == nil && command.Args["state"] == nil {
			return command, "Give ref, text or state: what to wait for."
		}
		if timeout, ok := number("timeout_ms"); ok {
			command.Args["timeout_ms"] = int64(min(max(timeout, 500), 30_000))
		}
	case "browser_tabs":
		action, _ := arguments["action"].(string)
		switch action {
		case "list":
		case "switch", "close":
			tab, ok := number("tab")
			if !ok || tab < 0 || tab != float64(int64(tab)) || tab > 1<<31 {
				return command, "tab must be a tab number of browser_tabs list"
			}
			command.Args["tab"] = int64(tab)
		default:
			return command, "action must be list, switch or close"
		}
		command.Args["action"] = action
	case "browser_dialog":
		accept, ok := arguments["accept"].(bool)
		if !ok {
			return command, "accept must be true or false"
		}
		command.Args["accept"] = accept
		value, problem := text("text", maxBrowserValue, false)
		if problem != "" {
			return command, problem
		}
		if _, given := arguments["text"]; given {
			command.Args["text"] = value
		}
	case "browser_press":
		key, problem := text("key", 12, true)
		if problem != "" || (!slices.Contains(browserKeys, key) && utf8.RuneCountInString(key) != 1) {
			return command, "key must be one character or one of " + strings.Join(browserKeys, ", ")
		}
		command.Args["key"] = key
		for _, name := range []string{"ctrl", "shift", "alt", "meta"} {
			if on, ok := arguments[name].(bool); ok && on {
				command.Args[name] = true
			}
		}
	case "browser_click_at":
		for _, name := range []string{"x", "y"} {
			value, ok := number(name)
			if !ok || value < 0 || value > 20_000 {
				return command, "x and y must be page points (CSS pixels from the top left of the visible page)"
			}
			command.Args[name] = value
		}
	case "browser_upload":
		if problem := ref("ref"); problem != "" {
			return command, problem
		}
		// texts, at most maxUploadFiles
		list := func(names ...string) ([]string, bool) {
			values := []string{}
			for _, name := range names {
				switch value := arguments[name].(type) {
				case nil:
				case string:
					values = append(values, value)
				case []any:
					for _, item := range value {
						text, ok := item.(string)
						if !ok {
							return nil, false
						}
						values = append(values, text)
					}
				default:
					return nil, false
				}
			}
			return values, len(values) > 0 && len(values) <= maxUploadFiles &&
				!slices.ContainsFunc(values, func(v string) bool { return v == "" || len(v) > 64 })
		}
		source, _ := arguments["source"].(string)
		switch source {
		case "pc":
		case "drive":
			ids, ok := list("file_id", "file_ids")
			if !ok {
				return command, fmt.Sprintf("Give file_id or file_ids: the ids of Drive files you may read (at most %d).",
					maxUploadFiles)
			}
			command.Args["file_ids"] = ids
		case "work":
			// tokens of the sidecar's staged /work files (stageBrowserFile)
			tokens, ok := list("staged")
			if !ok {
				return command, fmt.Sprintf("Give work_paths: files in /work (at most %d).", maxUploadFiles)
			}
			command.Args["staged"] = tokens
		default:
			return command, "source must be pc (the driver chooses a file on their PC), drive (with file_ids) or " +
				"work (with work_paths)"
		}
		command.Args["source"] = source
	case "browser_extract_table":
		if _, ok := arguments["ref"]; ok {
			if problem := ref("ref"); problem != "" {
				return command, problem
			}
		}
		for name, limit := range map[string]float64{"index": 999, "pages": 10, "max_rows": 5_000} {
			if _, given := arguments[name]; !given {
				continue
			}
			value, ok := number(name)
			if !ok || value < 0 || value != float64(int64(value)) {
				return command, name + " must be a whole number"
			}
			command.Args[name] = int64(min(value, limit))
		}
		for _, name := range []string{"scroll", "expand"} {
			if on, ok := arguments[name].(bool); ok && on {
				command.Args[name] = true
			}
		}
		if format, ok := arguments["format"]; ok {
			if format != "json" && format != "csv" {
				return command, "format must be json or csv"
			}
			command.Args["format"] = format
		}
	case "browser_network_requests":
		value, problem := text("filter", 200, false)
		if problem != "" {
			return command, problem
		}
		if value != "" {
			command.Args["filter"] = value
		}
		if limit, ok := number("limit"); ok {
			command.Args["limit"] = int64(min(max(limit, 1), 200))
		}
	case "browser_network_response":
		request, ok := number("id")
		if !ok || request < 1 || request != float64(int64(request)) || request > 1<<31 {
			return command, "id must be a request id of browser_network_requests"
		}
		command.Args["id"] = int64(request)
	case "browser_eval":
		code, problem := text("code", maxBrowserCode, true)
		if problem != "" {
			return command, problem
		}
		command.Args["code"] = code
	case "browser_save_oauth_client":
		provider, _ := arguments["provider"].(string)
		app := capturable(provider)
		if app == nil {
			return command, "provider must be google"
		}
		// the page script's recipe: the client's shapes and the consoles where a new client shows
		command.Args["provider"] = app.ID
		command.Args["client_id_pattern"] = app.clientIDPattern
		command.Args["secret_pattern"] = app.secretPattern
		command.Args["hosts"] = app.captureHosts
	case "browser_downloads":
		name, problem := text("read", 255, false)
		if problem != "" {
			return command, problem
		}
		if name != "" {
			command.Args["read"] = name
		}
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
	if scope != nil && scope.Tools != nil && !browserToolAllowed(scope.Tools, body.Tool) {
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
	// an upload's file address comes from Orbit (file_ids), never from the agent
	delete(arguments, "file_url")
	delete(arguments, "file_name")
	command, problem := CheckBrowserCommand(body.Tool, arguments, s.publicOrigin)
	if problem != "" {
		return refusedJSON(c, problem)
	}
	if scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": "Browser: " + body.Tool + " " + Canonical(command.Args)})
	}
	if command.Tool == "browser_save_oauth_client" {
		if refusal, err := s.captureRefusal(ctx, driver, command); err != nil || refusal != "" {
			if err != nil {
				return unavailable(err)
			}
			return refusedJSON(c, refusal)
		}
	}
	// a routine's run: its browser access, if its creator (the driver) gave it one
	routine, granted, err := s.runRoutine(ctx, driver, body.ConversationID, body.RunID)
	if err != nil {
		return unavailable(err)
	}
	desktopOpen := s.browser.open(driver.UserID, time.Now())
	cloud := false
	if s.cloud != nil {
		use, refusal, err := s.cloud.Choose(ctx, driver.UserID, desktopOpen)
		if err != nil {
			return unavailable(err)
		}
		if refusal != "" {
			if routine != nil {
				s.afterBrowserStep(ctx, driver, body.ConversationID, rootOf(body.RootMessageID), command, body.Label,
					&BrowserResult{Status: "refused", Detail: refusal, routine: routine.RoutineID})
			}
			return refusedJSON(c, refusal)
		}
		cloud = use
	}
	if !cloud && desktopOpen && command.Tool == "browser_save_oauth_client" {
		if problem := s.browser.desktopCaptures(driver.UserID); problem != "" {
			return refusedJSON(c, problem)
		}
	}
	if !cloud && !desktopOpen {
		if routine != nil {
			// audited like any step of a routine's run
			s.afterBrowserStep(ctx, driver, body.ConversationID, rootOf(body.RootMessageID), command, body.Label,
				&BrowserResult{Status: "refused", Detail: browserDesktopOffline, routine: routine.RoutineID})
			return refusedJSON(c, browserDesktopOffline)
		}
		return refusedJSON(c, "The driver's Orbit browser is not available: the Orbit desktop app must be open "+
			"(an app older than 0.1.23 also needs \"Let Orbit agents use this browser\" on in its menu). Tell the driver, "+
			"or do the task without the browser.")
	}
	// saving an OAuth client: an owner or admin drives, and says yes on its own card first (oauth_capture.go)
	if command.Tool == "browser_save_oauth_client" {
		if answer, err := s.captureGate(ctx, driver, body.ConversationID, body.RootMessageID, command); err != nil || answer != nil {
			if err != nil {
				return unavailable(err)
			}
			return c.OK(answer)
		}
	}
	// an upload's files: the desktop's one Drive file (a short-lived download address), or the cloud's batch
	var uploads []CloudUpload
	if command.Tool == "browser_upload" {
		if tokens, ok := command.Args["staged"].([]string); ok {
			defer s.browser.dropStaged(tokens)
		}
		var problem string
		if cloud {
			uploads, problem, err = s.cloudUploads(ctx, driver, command.Args)
		} else if command.Args["source"] != "pc" {
			problem, err = s.browserUploadFile(ctx, driver, command.Args)
		}
		if err != nil {
			return unavailable(err)
		}
		if problem != "" {
			return refusedJSON(c, problem)
		}
	}
	allow, deny, data, err := s.browserRules(ctx, driver.UserID)
	if err != nil {
		return unavailable(err)
	}
	approvals, err := s.browserApprovals(ctx, driver)
	if err != nil {
		return unavailable(err)
	}
	root := ""
	if body.RootMessageID != nil {
		root = *body.RootMessageID
	}
	agentName := s.browserAgentName(ctx, driver)
	run := body.ConversationID + "/" + root + "/" + clipText(body.RunID, 64)
	// read-only steps of a routine with browser access: no question on its sites (the desktop checks again)
	unattended := granted && slices.Contains(routineBrowserTools, command.Tool)
	var step CloudStep
	if cloud {
		step = CloudStep{User: driver.UserID, WorkspaceID: driver.WorkspaceID, ConversationID: body.ConversationID,
			RootMessageID: root, Run: run, Agent: agentName, AgentID: browserAgentID(driver),
			Label: clipText(body.Label, 200), Command: command,
			Allow: allow, Deny: deny, NeverAsk: approvals.neverAsk, RunsAllowed: approvals.runs,
			Unattended: unattended, Orbit: BrowserSite(s.publicOrigin), Uploads: uploads}
		if granted {
			step.Routine = &CloudRoutine{Name: routine.Name, Sites: routine.Sites}
		}
	}
	// A question of either browser is a normal approval card in the chat (Approve): the same call after the driver's
	// yes passes it (approved). One step asks at most twice (the run or a site, then a download or an upload).
	var result BrowserResult
	approved := ""
	for range 3 {
		if cloud {
			step.Approved = approved
			result = s.cloud.Step(ctx, step)
			if ctx.Err() != nil {
				return nil
			}
		} else {
			var done bool
			if result, done = s.desktopStep(c, driver, body.ConversationID, root, run, agentName, body.Label, command,
				allow, deny, data, approvals, unattended, routine, approved); done {
				return nil
			}
			retry, handled, err := s.browserDataGate(ctx, driver, command, &result, deny, data)
			if err != nil {
				return unavailable(err)
			}
			if retry != "" {
				data = append(slices.Clone(data), retry)
				continue
			}
			if handled && result.Ask == nil {
				break
			}
		}
		if result.Ask == nil {
			break
		}
		policy := cloudAskPolicy(driver, agentName, result.Ask)
		approval, err := Approve(ctx, s.db, ApprovesDrive(driver.WorkspaceID.String()), driver.UserID,
			body.ConversationID, body.RootMessageID, cloudAskTool, Hash("cloud-browser:"+result.Ask.Key), policy)
		if err != nil {
			return unavailable(err)
		}
		if !approval.Granted {
			answer := map[string]any{"status": "approval_required", "approval_id": approval.ID,
				"action": cloudAskAction(result.Ask, step.Routine), "expires_at": approval.ExpiresAt}
			if policy == nil {
				answer["always_allow"], answer["risky"] = nil, nil
				return c.OK(answer)
			}
			return c.OK(policy.Question(answer))
		}
		if result.Ask.Kind == "data" {
			// the yes (or an Always allow rule) for the site's data: the step again with the site in data
			data = append(slices.Clone(data), result.Ask.Host)
			result.Ask = nil
			continue
		}
		approved = result.Ask.Key
	}
	if result.Ask != nil {
		return refusedJSON(c, "The browser kept asking; ask the driver before you try again.")
	}
	if cloud {
		result.cloud = true
		if len(uploads) > 0 {
			result.uploads = UploadSummary(uploads)
			for _, upload := range uploads {
				result.uploadNames = append(result.uploadNames, clipText(upload.Name, 120))
			}
		}
	}
	if command.Tool == "browser_save_oauth_client" {
		if err := s.saveCapture(ctx, c.RequestID(), driver, command, &result); err != nil {
			return unavailable(err)
		}
	}
	result.Capture = nil
	return s.browserAnswer(c, driver, body.ConversationID, root, command, body.Label, routine, unattended, result)
}

// desktopStep sends the step to the driver's desktop app and waits for its answer; done: the call ended first.
// approved: the key of the question the driver allowed for this call ("" for none).
func (s *Service) desktopStep(c *httpx.Ctx, driver *Driver, conversation, root, run, agentName, label string,
	command BrowserCommand, allow, deny, data []string, approvals browserApprovalState, unattended bool,
	routine *routineGrant, approved string) (BrowserResult, bool) {
	ctx := c.Context()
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
	signal := map[string]any{
		"type": "command", "id": commandID, "tool": command.Tool, "args": command.Args,
		"workspace_id": driver.WorkspaceID, "conversation_id": conversation, "root_message_id": root,
		// Consent is per run of this thread.
		"run":   run,
		"agent": agentName, "label": clipText(label, 200), "allow": allow, "deny": deny, "data": data,
		// desktop 0.1.30: the agent's avatar marks its tab on the Orbit page
		"agent_id": browserAgentID(driver),
		// The driver's Never ask and Always allow rules for this agent (desktop 0.1.24; older apps ignore them).
		"never_ask": approvals.neverAsk, "runs_allowed": approvals.runs, "eval_sites": approvals.evalSites,
		// desktop 0.1.31: a question comes back as an approval card in the chat (status "ask"), not in the panel's
		// bar; approved: the question's key the driver allowed for this call (2026-12-24)
		"chat": true, "approved": approved,
	}
	if unattended {
		signal["routine"] = map[string]any{"name": routine.Name, "sites": routine.Sites}
	}
	live.Of(s.db).SignalUser(driver.UserID, false, BrowserTopic, signal)
	select {
	case result := <-pending.done:
		return result, false
	case <-time.After(browserWait):
		detail := "The Orbit desktop app did not answer: it was closed or asleep, or a question in the Orbit browser " +
			"was not answered."
		if s.cloud != nil {
			if cloud, _, err := s.cloud.Choose(ctx, driver.UserID, false); err == nil && cloud {
				s.browser.unanswered(driver.UserID, time.Now())
				return BrowserResult{Status: "failed", Detail: detail + " The next browser step uses the driver's " +
					"cloud browser instead (the driver's setting allows it): try again, and tell the driver."}, false
			}
		}
		return BrowserResult{Status: "failed", Detail: detail + " Ask the driver before you try again."}, false
	case <-ctx.Done():
		return BrowserResult{}, true
	}
}

// browserAnswer is the tool call's answer from either browser: the audit row, the rules and the preview first.
func (s *Service) browserAnswer(c *httpx.Ctx, driver *Driver, conversation, root string, command BrowserCommand,
	label string, routine *routineGrant, unattended bool, result BrowserResult) error {
	ctx := c.Context()
	if routine != nil {
		result.routine = routine.RoutineID
		result.unattended = unattended
	}
	if result.Status == "ok" && slices.Contains(browserDataTools, command.Tool) {
		// hard rules on top of the desktop's: secrets out, a size cap; the audit row counts them
		result.Text, result.redacted = redactBrowserData(result.Text)
		result.Text = clipBrowserData(result.Text)
	}
	s.afterBrowserStep(ctx, driver, conversation, root, command, label, &result)
	switch result.Status {
	case "ok":
		if result.Document != nil {
			result.Text = readBrowserDocument(ctx, result.Document)
		}
		// an OAuth client's secret never reaches the agent: a page, a download (client_secret_….json), a script
		result.Text, _ = hideAppSecrets(result.Text)
		result.Title, _ = hideAppSecrets(result.Title)
		result.URL, _ = hideAppSecrets(result.URL)
		for i, note := range result.Notes {
			result.Notes[i], _ = hideAppSecrets(note)
		}
		out := map[string]any{"url": result.URL, "title": result.Title, "text": result.Text,
			"browser": browserName(result.cloud)}
		if len(result.Notes) > 0 {
			out["notes"] = result.Notes
		}
		answer := map[string]any{"status": "ok", "label": "browser:" + command.Tool, "result": out}
		if result.Image != "" {
			answer["image"] = result.Image
		}
		return c.OK(answer)
	case "refused":
		detail, _ := hideAppSecrets(nonEmpty(result.Detail, "The driver refused it."))
		return refusedJSON(c, detail)
	default:
		detail, _ := hideAppSecrets(nonEmpty(result.Detail, "The browser step failed."))
		return c.OK(map[string]any{"status": "failed", "detail": detail})
	}
}

// browserAgentID is the agent's user id ("" for the default agent, which has no user).
func browserAgentID(driver *Driver) string {
	if driver.Agent == nil {
		return ""
	}
	return driver.Agent.String()
}

// browserName is the browser a step ran in, for the agent (it tells the driver) and the audit row.
func browserName(cloud bool) string {
	if cloud {
		return "cloud"
	}
	return "desktop"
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

// browserAgentKey is the driver's agent as approval rules name it: DefaultAgentKey or the bot user id.
func browserAgentKey(driver *Driver) string {
	if driver.Agent != nil {
		return driver.Agent.String()
	}
	return DefaultAgentKey
}

// The browser's approval rules (agent_approval_rules, per driver, workspace and agent): the run's question, and
// JavaScript on one site (risky).
func browserRunsRuleKey(agent string) string       { return "browser:run:" + agent }
func browserEvalRuleKey(agent, site string) string { return "browser:eval:" + agent + ":" + site }

const browserEvalRisk = "Running the agent's JavaScript on a site, where it can do anything you can do there"

type browserApprovalState struct {
	neverAsk, runs bool
	evalSites      []string
}

// browserApprovals is what the desktop may skip for this driver and agent: everything (Never ask), the run's
// question, and the JavaScript question on some sites.
func (s *Service) browserApprovals(ctx context.Context, driver *Driver) (browserApprovalState, error) {
	agent := browserAgentKey(driver)
	never, err := NeverAsks(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID, agent)
	if err != nil {
		return browserApprovalState{}, err
	}
	keys, err := scanStrings(ctx, s.db.Pool(), "SELECT rule_key FROM agent_approval_rules WHERE workspace_id = $1 "+
		"AND user_id = $2 AND (rule_key = $3 OR rule_key LIKE $4) ORDER BY rule_key LIMIT 500", driver.WorkspaceID,
		driver.UserID, browserRunsRuleKey(agent), browserEvalRuleKey(agent, "")+"%")
	if err != nil {
		return browserApprovalState{}, err
	}
	state := browserApprovalState{neverAsk: never, evalSites: []string{}}
	for _, key := range keys {
		if key == browserRunsRuleKey(agent) {
			state.runs = true
		} else if site, ok := strings.CutPrefix(key, browserEvalRuleKey(agent, "")); ok {
			// a card's "Always allow (risky)" saves the risky rule's key (Policy.ruleKey)
			state.evalSites = append(state.evalSites, strings.TrimSuffix(site, ":risky"))
		}
	}
	return state, nil
}

// saveBrowserRule is an "Always allow" from the desktop's question, as an approval rule with its audit row.
func (s *Service) saveBrowserRule(ctx context.Context, driver *Driver, key, label, risky string) error {
	tx, err := s.db.WorkspaceTransaction(ctx, driver.WorkspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var riskyValue *string
	if risky != "" {
		riskyValue = &risky
	}
	row := &approvalRow{id: "browser", ruleKey: sql.NullString{String: key, Valid: true},
		ruleLabel: sql.NullString{String: label, Valid: true}}
	if riskyValue != nil {
		row.ruleRisky = sql.NullString{String: risky, Valid: true}
	}
	if err := saveApprovalRule(ctx, tx, driver.WorkspaceID, driver.UserID, row, nil, "agent-browser",
		timestamp.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// afterBrowserStep saves an "Always allow", sends the preview frame and writes the audit row.
func (s *Service) afterBrowserStep(ctx context.Context, driver *Driver, conversation, root string,
	command BrowserCommand, label string, result *BrowserResult) {
	if result.Allow != "" {
		if site := BrowserSite("https://" + result.Allow); site != "" {
			if err := writeBrowserSite(ctx, s.db.Pool(), driver.UserID, site, "allow", nil); err != nil {
				slog.Warn("agent browser site", "error", err.Error())
			}
		}
	}
	agent := browserAgentKey(driver)
	name := s.browserAgentName(ctx, driver)
	if result.AllowRuns {
		if err := s.saveBrowserRule(ctx, driver, browserRunsRuleKey(agent), "Browser: "+name+" uses your Orbit browser",
			""); err != nil {
			slog.Warn("agent browser rule", "error", err.Error())
		}
	}
	if result.AllowEval != "" {
		if site := BrowserSite("https://" + result.AllowEval); site != "" {
			if err := s.saveBrowserRule(ctx, driver, browserEvalRuleKey(agent, site), "Browser: "+name+
				" runs JavaScript on "+site, browserEvalRisk); err != nil {
				slog.Warn("agent browser rule", "error", err.Error())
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
		if result.cloud {
			frame["cloud"] = true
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
	metadata := map[string]any{"tool": command.Tool, "status": result.Status, "browser": browserName(result.cloud)}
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
	if result.AllowRuns {
		metadata["always_allowed_runs"] = true
	}
	if result.AllowEval != "" {
		metadata["always_allowed_eval"] = BrowserSite("https://" + result.AllowEval)
	}
	if result.uploads != "" {
		metadata["files"] = clipText(result.uploads, 1000)
		metadata["file_names"] = result.uploadNames
	}
	if result.redacted > 0 {
		metadata["redacted"] = result.redacted
	}
	if result.routine != "" {
		metadata["routine_id"] = result.routine
		metadata["unattended"] = result.unattended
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

// readBrowserDocument is the text of a downloaded PDF, Word or Excel file (fileparse, as for Drive files).
func readBrowserDocument(ctx context.Context, document *BrowserDocument) string {
	data, err := base64.StdEncoding.DecodeString(document.Data)
	if err != nil {
		return "The file could not be read."
	}
	kind := fileparse.Classify(document.Name, document.Mime)
	parsed, err := fileparse.Shared().Read(ctx, kind, document.Name, uint64(len(data)), fileparse.TextQuery(0, 50_000, nil),
		func(context.Context) ([]byte, error) { return data, nil })
	switch {
	case err != nil || parsed == nil:
		return "The file could not be read."
	case parsed.NoText:
		return "The file has no text (a scan?)."
	case parsed.Text != nil:
		return *parsed.Text
	case parsed.Rows != nil:
		lines := make([]string, 0, len(*parsed.Rows))
		for _, row := range *parsed.Rows {
			lines = append(lines, strings.Join(row, "\t"))
		}
		return clipText(strings.Join(lines, "\n"), 60_000)
	}
	return ""
}

func rootOf(root *string) string {
	if root == nil {
		return ""
	}
	return *root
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
	// desktop 0.1.32+ names its version (older ones send no body)
	var body struct {
		App string `json:"app" default:""`
	}
	if raw, err := io.ReadAll(io.LimitReader(c.R.Body, 1_024)); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	s.browser.mu.Lock()
	s.browser.desktops[user] = time.Now()
	s.browser.versions[user] = clipText(body.App, 32)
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
	delete(s.browser.silent, user)
	s.browser.mu.Unlock()
	if !ok {
		return notFound()
	}
	result.Ask, result.Asked = desktopAsk(result.Status, result.Asked), nil
	if result.Ask == nil && result.Status != "ok" && result.Status != "refused" {
		result.Status = "failed"
	}
	if result.Capture != nil && (len(result.Capture.ClientID) > 1_024 || len(result.Capture.ClientSecret) > 4_096) {
		result.Capture = nil
	}
	result.Detail = clipText(result.Detail, 1_000)
	result.Text = clipText(result.Text, 60_000)
	result.URL = clipText(result.URL, maxBrowserURL)
	if len(result.Image) > 1_400_000 {
		result.Image = ""
	}
	if len(result.Notes) > 20 {
		result.Notes = result.Notes[len(result.Notes)-20:]
	}
	for i, note := range result.Notes {
		result.Notes[i] = clipText(note, 600)
	}
	if result.Document != nil && (len(result.Document.Data) > 1_900_000 || result.Document.Name == "") {
		result.Document = nil
		result.Status, result.Detail = "failed", "The file is too large to read."
	}
	pending.done <- result
	return c.NoContent()
}

// desktopAsks are the questions the desktop app asks as approval cards (Question in its agent.rs).
var desktopAsks = []string{"run", "site", "upload", "read", "eval"}

// desktopAsk is the desktop's question, checked: a known kind, its site as Orbit names it, short texts; nil for
// anything else (the step then failed).
func desktopAsk(status string, asked *CloudAsk) *CloudAsk {
	if status != "ask" || asked == nil || !slices.Contains(desktopAsks, asked.Kind) || asked.Key == "" ||
		len(asked.Key) > 600 {
		return nil
	}
	host := ""
	if asked.Host != "" {
		if host = BrowserSite("https://" + asked.Host); host == "" {
			return nil
		}
	}
	if host == "" && asked.Kind != "run" && asked.Kind != "read" {
		return nil
	}
	return &CloudAsk{Kind: asked.Kind, Host: host, Name: clipText(asked.Name, 2_000), Key: asked.Key}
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

// browserRules are the driver's sites: allowed, denied, and the allowed ones whose data agents may read (none while
// the global switch is off). Any other site's data: browserDataGate.
func (s *Service) browserRules(ctx context.Context, user id.ID) (allow, deny, data []string, err error) {
	allow, deny, data = []string{}, []string{}, []string{}
	readsData, err := s.browserReadsData(ctx, user)
	if err != nil {
		return nil, nil, nil, err
	}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT host, rule, read_data FROM agent_browser_sites WHERE user_id = $1 ORDER BY host", user)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var host, rule string
		var readData int64
		if err := rows.Scan(&host, &rule, &readData); err != nil {
			return nil, nil, nil, err
		}
		if rule == "allow" {
			allow = append(allow, host)
			if readData == 1 && readsData {
				data = append(data, host)
			}
		} else {
			deny = append(deny, host)
		}
	}
	return allow, deny, data, rows.Err()
}

func (s *Service) browserSites(c *httpx.Ctx) error {
	user, err := s.person(c)
	if err != nil {
		return err
	}
	rows, err := s.db.Pool().QueryContext(c.Context(), "SELECT host, rule, created_at, read_data FROM agent_browser_sites "+
		"WHERE user_id = $1 ORDER BY host", user)
	if err != nil {
		return unavailable(err)
	}
	defer rows.Close()
	sites := []map[string]any{}
	for rows.Next() {
		var host, rule string
		var created, readData int64
		if err := rows.Scan(&host, &rule, &created, &readData); err != nil {
			return unavailable(err)
		}
		sites = append(sites, map[string]any{"host": host, "rule": rule, "created_at": created, "read_data": readData == 1})
	}
	if err := rows.Err(); err != nil {
		return unavailable(err)
	}
	readsData, err := s.browserReadsData(c.Context(), user)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"sites": sites, "read_data": readsData})
}

func (s *Service) saveBrowserSite(c *httpx.Ctx) error {
	user, err := s.person(c)
	if err != nil {
		return err
	}
	var body struct {
		Host string `json:"host"`
		Rule string `json:"rule"`
		// "Let agents read this site's data responses" (on by default): left out: unchanged.
		ReadData *bool `json:"read_data"`
	}
	if !axumJSON(c, &body) {
		return nil
	}
	site := BrowserSite("https://" + strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(body.Host, "https://"), "http://")))
	if site == "" || len(site) > 253 || strings.ContainsAny(site, " /") || (body.Rule != "allow" && body.Rule != "deny") {
		return apiError(http.StatusUnprocessableEntity, "invalid_site", "Give a host such as example.com and allow or deny.")
	}
	var readData *int64
	if body.ReadData != nil {
		flag := int64(0)
		if *body.ReadData {
			flag = 1
		}
		readData = &flag
	}
	if err := writeBrowserSite(c.Context(), s.db.Pool(), user, site, body.Rule, readData); err != nil {
		return unavailable(err)
	}
	if body.ReadData != nil && !*body.ReadData {
		// off: agents ask again on this site, also those whose data card had Always allow
		if err := dropBrowserDataRules(c.Context(), s, user, site); err != nil {
			return unavailable(err)
		}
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

// writeBrowserSite: one atomic upsert of the person's own row; readData nil keeps the row's "read data" switch (a new
// row: on).
func writeBrowserSite(ctx context.Context, q db.Querier, user id.ID, host, rule string, readData *int64) error {
	_, err := q.ExecContext(ctx, "INSERT INTO agent_browser_sites (user_id, host, rule, created_at, read_data) "+
		"VALUES ($1, $2, $3, $4, COALESCE(CAST($5 AS BIGINT), 1)) ON CONFLICT (user_id, host) DO UPDATE SET rule = excluded.rule, "+
		"created_at = excluded.created_at, read_data = COALESCE(CAST($5 AS BIGINT), agent_browser_sites.read_data)",
		user, host, rule, timestamp.Now(), readData)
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

// SetBrowserWait shortens how long a browser tool call waits for the desktop (tests of this and other packages); the
// result puts it back.
func SetBrowserWait(wait time.Duration) func() {
	before := browserWait
	browserWait = wait
	return func() { browserWait = before }
}
