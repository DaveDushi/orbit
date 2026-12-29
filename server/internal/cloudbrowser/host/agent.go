package host

// agent.go: an agent's browser step on the cloud browser, as the desktop app runs it (src/agent_run.rs, the trusted
// Windows path). assets/agent.js (copied here as agent.js, agentjs_test.go keeps them equal) reads the page, finds
// an element by ref and says whether it is a password, one-time-code or payment field; the host then clicks, types
// and presses with DevTools input. Orbit asked the driver before the step (the run, the site); here the step only
// runs, with the gate on: documents of sites the run may not use do not load in the main frame.

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

//go:embed agent.js
var agentJS string

const (
	settleMax    = 8 * time.Second
	stepDeadline = 30 * time.Second
	tableMax     = 80 * time.Second
	// the preview frame under the agent's message and the model's screenshot (width, JPEG quality)
	frameScale, frameQuality = 0.5, 55
	shotScale, shotQuality   = 1.0, 70
	maxReadText              = 50_000
	maxDocument              = 1_400_000
)

// Step is an agent's checked browser call (agent.CheckBrowserCommand), with the run's allowed sites.
type Step struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
	// Sites documents may load from during the step (the driver's allowed sites and this run's); Any: Never ask.
	Allowed []string `json:"allowed"`
	Any     bool     `json:"any"`
	Deny    []string `json:"deny"`
	// Orbit's own site: never.
	Orbit string `json:"orbit"`
	// A routine's unattended step: clicks only on links, tabs and page controls.
	Readonly bool `json:"readonly"`
}

// StepResult is the desktop's answer, as agent.BrowserResult reads it.
type StepResult struct {
	Status   string         `json:"status"`
	Detail   string         `json:"detail,omitempty"`
	URL      string         `json:"url,omitempty"`
	Title    string         `json:"title,omitempty"`
	Text     string         `json:"text,omitempty"`
	Image    string         `json:"image,omitempty"`
	Frame    string         `json:"frame,omitempty"`
	Pointer  map[string]any `json:"pointer,omitempty"`
	Notes    []string       `json:"notes,omitempty"`
	Document map[string]any `json:"document,omitempty"`
	// A routine's click that needs the driver's yes (the page said it may change something).
	Ask bool `json:"ask,omitempty"`
	// "captcha" or "code": the page shows a human check after the step.
	HumanCheck string `json:"human_check,omitempty"`
	// browser_save_oauth_client: the client the page shows (for Orbit only, never the agent).
	Capture *Capture `json:"capture,omitempty"`
}

// Capture is a new OAuth client read from the provider's console page.
type Capture struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

func refused(text string) StepResult { return StepResult{Status: "refused", Detail: text} }
func failed(text string) StepResult  { return StepResult{Status: "failed", Detail: text} }

// actions settle (the page loads) after the step.
var settling = []string{"browser_open", "browser_navigate", "browser_click", "browser_type", "browser_select",
	"browser_press", "browser_hover", "browser_double_click", "browser_drag", "browser_click_at", "browser_back",
	"browser_scroll", "browser_upload"}

// Run runs one agent step. One step at a time per browser.
func (b *Browser) Run(parent context.Context, step Step) StepResult {
	b.mu.Lock()
	if b.agent {
		b.mu.Unlock()
		return refused("Another browser step is still running.")
	}
	b.agent = true
	b.activity = time.Now()
	b.gate = &gate{allowed: step.Allowed, any: step.Any, deny: step.Deny, orbit: step.Orbit}
	sessions := []string{}
	for _, t := range b.tabs {
		if t.session != "" {
			sessions = append(sessions, t.session)
		}
	}
	b.mu.Unlock()
	b.broadcastState()
	ctx, cancel := context.WithTimeout(parent, tableMax+20*time.Second)
	defer cancel()
	for _, session := range sessions {
		_ = b.fetchGate(ctx, session, true)
	}
	result := b.run(ctx, step)
	b.mu.Lock()
	blocked := b.gate.blocked
	b.gate = nil
	b.agent = false
	b.activity = time.Now()
	sessions = sessions[:0]
	for _, t := range b.tabs {
		if t.session != "" {
			sessions = append(sessions, t.session)
		}
	}
	b.mu.Unlock()
	off, stop := context.WithTimeout(context.Background(), 5*time.Second)
	for _, session := range sessions {
		_ = b.fetchGate(off, session, false)
	}
	stop()
	if blocked != "" && result.Status == "ok" {
		result = refused(fmt.Sprintf("The step leads to %s, which the driver has not allowed for this task. Open it "+
			"with browser_navigate to ask them.", blocked))
	}
	if notes := b.takeNotes(); len(notes) > 0 {
		result.Notes = append(result.Notes, notes...)
	}
	b.broadcastState()
	return result
}

// op runs agent.js's op on the tab and reads its JSON answer.
func (b *Browser) op(ctx context.Context, t *tab, name string, args map[string]any) (map[string]any, error) {
	if args == nil {
		args = map[string]any{}
	}
	encodedArgs, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	encodedOp, _ := json.Marshal(name)
	var evaluated struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	expression := "(" + strings.TrimSpace(agentJS) + ")(" + string(encodedOp) + ", " + string(encodedArgs) + ")"
	if err := b.cdp.call(ctx, t.session, "Runtime.evaluate", map[string]any{"expression": expression,
		"returnByValue": true}, &evaluated); err != nil {
		return nil, err
	}
	if evaluated.ExceptionDetails != nil {
		return nil, errors.New("the page script failed: " + evaluated.ExceptionDetails.Text)
	}
	text, _ := evaluated.Result.Value.(string)
	answer := map[string]any{}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		return nil, errors.New("the page did not answer the step")
	}
	return answer, nil
}

func str(m map[string]any, key string) string {
	value, _ := m[key].(string)
	return value
}

func num(m map[string]any, key string) (float64, bool) {
	value, ok := m[key].(float64)
	return value, ok
}

func (b *Browser) run(ctx context.Context, step Step) StepResult {
	args := step.Args
	switch step.Tool {
	case "browser_open", "browser_navigate":
		var t *tab
		var err error
		if step.Tool == "browser_open" {
			t, err = b.openTab(ctx)
		} else {
			t, err = b.agentTabFor(ctx, true)
		}
		if err != nil {
			return failed(err.Error())
		}
		address, _ := args["url"].(string)
		var navigated struct {
			ErrorText string `json:"errorText"`
		}
		if err := b.cdp.call(ctx, t.session, "Page.navigate", map[string]any{"url": address}, &navigated); err != nil {
			return failed("The page could not open: " + err.Error())
		}
		result := b.after(ctx, t, step, nil)
		if navigated.ErrorText != "" && result.Status == "ok" {
			if b.gateBlocked() == "" {
				result.Title, result.Text = "Page could not load", "The page could not load: the site was not found, or it did not answer ("+navigated.ErrorText+")."
				result.URL = address
			}
		}
		return result
	case "browser_tabs":
		return b.tabsStep(ctx, step)
	case "browser_downloads":
		return b.downloadsStep(args)
	}
	t, err := b.agentTabFor(ctx, false)
	if err != nil {
		return refused(err.Error())
	}
	page := func(name string, opArgs map[string]any) (map[string]any, *StepResult) {
		answer, err := b.op(ctx, t, name, opArgs)
		if err != nil {
			result := failed(err.Error() + b.diagnosis(t))
			return nil, &result
		}
		if problem := str(answer, "error"); problem != "" {
			result := failed(problem)
			return nil, &result
		}
		return answer, nil
	}
	ref, _ := args["ref"].(string)
	switch step.Tool {
	case "browser_snapshot":
		answer, problem := page("snapshot", map[string]any{"all": args["all"] == true})
		if problem != nil {
			return *problem
		}
		return b.readResult(answer)
	case "browser_extract":
		opArgs := map[string]any{}
		if ref != "" {
			opArgs["ref"] = ref
		}
		answer, problem := page("extract", opArgs)
		if problem != nil {
			return *problem
		}
		return b.readResult(answer)
	case "browser_inspect", "browser_performance":
		answer, problem := page(strings.TrimPrefix(step.Tool, "browser_"), map[string]any{"ref": ref})
		if problem != nil {
			return *problem
		}
		return b.readResult(answer)
	case "browser_screenshot":
		answer, problem := page("info", nil)
		if problem != nil {
			return *problem
		}
		result := b.readResult(answer)
		var jpeg []byte
		var err error
		if ref != "" {
			jpeg, err = b.elementShot(ctx, t, ref)
		} else {
			jpeg, err = b.masked(ctx, t, shotQuality, shotScale)
		}
		if errors.Is(err, errNoElement) {
			return failed("No element " + ref + " on the page now: take a new browser_snapshot for its ref.")
		}
		if err != nil {
			return failed("The picture failed: " + err.Error())
		}
		result.Image = base64.StdEncoding.EncodeToString(jpeg)
		result.Frame = b.frame(ctx, t)
		return result
	case "browser_wait_for":
		return b.waitStep(ctx, t, args)
	case "browser_dialog":
		accept, _ := args["accept"].(bool)
		armed := &armedDialog{accept: accept}
		if text, ok := args["text"].(string); ok {
			armed.text = &text
		}
		b.mu.Lock()
		b.armed = armed
		b.mu.Unlock()
		verb := "dismissed"
		if accept {
			verb = "accepted"
		}
		answer, _ := page("info", nil)
		result := b.readResult(answer)
		result.Text = "The page's next confirm or prompt dialog will be " + verb + "."
		return result
	case "browser_extract_table":
		return b.tableStep(ctx, t, args)
	case "browser_close":
		b.closeTarget(t.id)
		return StepResult{Status: "ok"}
	case "browser_back":
		if err := b.history(ctx, t, -1); err != nil {
			return refused("There is no page to go back to in this tab.")
		}
		return b.after(ctx, t, step, nil)
	case "browser_scroll":
		if _, problem := page("scroll", map[string]any{"direction": args["direction"]}); problem != nil {
			return *problem
		}
		return b.after(ctx, t, step, nil)
	case "browser_select":
		answer, problem := page("select", map[string]any{"ref": ref, "value": args["value"]})
		if problem != nil {
			return *problem
		}
		return b.after(ctx, t, step, answer)
	case "browser_drag":
		answer, problem := page("drag", map[string]any{"ref": ref, "to": args["to"]})
		if problem != nil {
			return *problem
		}
		return b.after(ctx, t, step, answer)
	case "browser_click_at":
		x, _ := num(args, "x")
		y, _ := num(args, "y")
		if err := b.click(ctx, t, x, y, 1); err != nil {
			return failed(err.Error())
		}
		return b.after(ctx, t, step, map[string]any{"x": x, "y": y})
	case "browser_click", "browser_hover", "browser_double_click":
		answer, problem := page("locate", map[string]any{"ref": ref, "readonly": step.Readonly && step.Tool == "browser_click"})
		if problem != nil {
			return *problem
		}
		if str(answer, "blocked") != "" {
			return StepResult{Status: "refused", Ask: true, Detail: str(answer, "blocked")}
		}
		x, _ := num(answer, "x")
		y, _ := num(answer, "y")
		var err error
		switch step.Tool {
		case "browser_click":
			err = b.click(ctx, t, x, y, 1)
		case "browser_double_click":
			if err = b.click(ctx, t, x, y, 1); err == nil {
				err = b.click(ctx, t, x, y, 2)
			}
		default:
			err = b.mouse(ctx, t, "mouseMoved", x, y, "none", 0)
		}
		if err != nil {
			return failed(err.Error())
		}
		return b.after(ctx, t, step, answer)
	case "browser_type":
		answer, problem := page("focus", map[string]any{"ref": ref})
		if problem != nil {
			return *problem
		}
		if kind := str(answer, "secret"); kind != "" {
			return secretRefusal(kind)
		}
		text, _ := args["text"].(string)
		if err := b.cdp.call(ctx, t.session, "Input.insertText", map[string]any{"text": text}, nil); err != nil {
			return failed(err.Error())
		}
		if args["submit"] == true {
			if err := b.pressKey(ctx, t, "Enter", 0); err != nil {
				return failed(err.Error())
			}
		}
		return b.after(ctx, t, step, answer)
	case "browser_press":
		key, _ := args["key"].(string)
		answer, problem := page("focused", map[string]any{"key": key})
		if problem != nil {
			return *problem
		}
		if kind := str(answer, "secret"); kind != "" {
			return secretRefusal(kind)
		}
		modifiers := 0
		for bit, name := range []string{"alt", "ctrl", "meta", "shift"} {
			if args[name] == true {
				modifiers |= 1 << bit
			}
		}
		if err := b.pressKey(ctx, t, key, modifiers); err != nil {
			return failed(err.Error())
		}
		return b.after(ctx, t, step, nil)
	case "browser_upload":
		return b.uploadStep(ctx, t, step)
	case "browser_save_oauth_client":
		// the page script reads the new client from the console's page; the client goes to Orbit only (Capture), never
		// into the result's text
		answer, problem := page("oauth_client", map[string]any{"client_id_pattern": args["client_id_pattern"],
			"secret_pattern": args["secret_pattern"], "hosts": args["hosts"]})
		if problem != nil {
			return *problem
		}
		result := b.readResult(answer)
		result.Text = ""
		result.Capture = &Capture{ClientID: str(answer, "client_id"), ClientSecret: str(answer, "client_secret")}
		return result
	case "browser_eval", "browser_network_requests", "browser_network_response", "browser_console":
		return refused(strings.TrimPrefix(step.Tool, "browser_") + " is not available on the cloud browser yet; it " +
			"works in the driver's Orbit desktop app.")
	}
	return refused("Unknown browser tool.")
}

// secretRefusal is the desktop's answer to typing into a password, one-time-code or payment field.
func secretRefusal(kind string) StepResult {
	return refused(fmt.Sprintf("That is a %s field: agents never type there. Ask the driver to type it in the cloud "+
		"browser (Orbit → Cloud browser, Take over), then continue.", kind))
}

func (b *Browser) gateBlocked() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.gate == nil {
		return ""
	}
	return b.gate.blocked
}

// openTab is browser_open's tab: the agent's tab when it is empty, else a new tab of the agent. An empty tab of the
// owner becomes the agent's only while nobody watches (a browser that just started has one empty tab).
func (b *Browser) openTab(ctx context.Context) (*tab, error) {
	empty := func(t *tab) bool { return t != nil && t.session != "" && (t.url == "" || t.url == "about:blank") }
	b.mu.Lock()
	t := b.agentTab
	adopt := t == nil && b.active != nil && !b.ownerWatchingLocked()
	b.mu.Unlock()
	if adopt {
		// the tab may still be attaching
		owner, _ := b.activeTab(ctx, false)
		b.mu.Lock()
		if b.agentTab == nil && empty(owner) && owner == b.active {
			owner.agent = true
			b.agentTab = owner
			t = owner
		}
		b.mu.Unlock()
	}
	b.mu.Lock()
	ok := empty(t)
	b.mu.Unlock()
	if ok {
		b.broadcastState()
		return t, nil
	}
	return b.newTab(ctx, true)
}

// ownerWatchingLocked: the owner's live view is open (not only a thumbnail).
func (b *Browser) ownerWatchingLocked() bool {
	for viewer := range b.viewers {
		if !viewer.agentView {
			return true
		}
	}
	return false
}

func (b *Browser) mouse(ctx context.Context, t *tab, kind string, x, y float64, button string, clicks int) error {
	buttons := 0
	if kind == "mousePressed" {
		buttons = 1
	}
	return b.cdp.call(ctx, t.session, "Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": y,
		"button": button, "buttons": buttons, "clickCount": clicks}, nil)
}

func (b *Browser) click(ctx context.Context, t *tab, x, y float64, clicks int) error {
	if err := b.mouse(ctx, t, "mouseMoved", x, y, "none", 0); err != nil {
		return err
	}
	if err := b.mouse(ctx, t, "mousePressed", x, y, "left", clicks); err != nil {
		return err
	}
	return b.mouse(ctx, t, "mouseReleased", x, y, "left", clicks)
}

// keyCodes are the Windows key codes of the named keys (browser_press, and Enter after typing).
var keyCodes = map[string]int{"Enter": 13, "Tab": 9, "Escape": 27, "Backspace": 8, "Delete": 46, "ArrowUp": 38,
	"ArrowDown": 40, "ArrowLeft": 37, "ArrowRight": 39, "Home": 36, "End": 35, "PageUp": 33, "PageDown": 34,
	"Space": 32, "F5": 116}

func (b *Browser) pressKey(ctx context.Context, t *tab, key string, modifiers int) error {
	code, named := keyCodes[key]
	text := ""
	switch {
	case key == "Enter":
		text = "\r"
	case key == "Space":
		key, text = " ", " "
	case !named:
		text = key
		upper := strings.ToUpper(key)
		if len(upper) == 1 {
			code = int(upper[0])
		}
	}
	if modifiers&(1|2|4) != 0 {
		// with Ctrl, Alt or Meta a key types nothing
		text = ""
	}
	down := map[string]any{"type": "rawKeyDown", "key": key, "windowsVirtualKeyCode": code, "modifiers": modifiers}
	if text != "" {
		down["type"], down["text"] = "keyDown", text
	}
	if err := b.cdp.call(ctx, t.session, "Input.dispatchKeyEvent", down, nil); err != nil {
		return err
	}
	return b.cdp.call(ctx, t.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key,
		"windowsVirtualKeyCode": code, "modifiers": modifiers}, nil)
}

// after is the end of an action: the page settles, then its address and title, the masked preview frame, where the
// agent pointed, and whether the page now shows a human check.
func (b *Browser) after(ctx context.Context, t *tab, step Step, answer map[string]any) StepResult {
	if slices.Contains(settling, step.Tool) {
		b.settle(ctx, t)
	}
	b.mu.Lock()
	current := b.agentTab
	b.mu.Unlock()
	if current != nil && current.session != "" {
		// a popup became the agent's tab
		t = current
	}
	info, err := b.op(ctx, t, "info", nil)
	if err != nil {
		info = map[string]any{"url": t.url, "title": t.title}
	}
	result := b.readResult(info)
	result.Text = ""
	result.Frame = b.frame(ctx, t)
	if answer != nil {
		x, okX := num(answer, "x")
		y, okY := num(answer, "y")
		if okX && okY {
			result.Pointer = map[string]any{"x": min(max(x/viewWidth, 0), 1), "y": min(max(y/viewHeight, 0), 1)}
		}
	}
	result.HumanCheck = b.humanCheck(ctx, t)
	return result
}

func (b *Browser) readResult(answer map[string]any) StepResult {
	result := StepResult{Status: "ok", URL: str(answer, "url"), Title: str(answer, "title"), Text: str(answer, "text")}
	// Chromium's error page: never its internal address
	if strings.HasPrefix(result.URL, "chrome-error:") {
		result.URL, result.Title = "", "Page could not load"
		if result.Text != "" {
			result.Text = "The page could not load: the site was not found, or it did not answer."
		}
	}
	for _, raw := range asList(answer["dialogs"]) {
		if dialog, ok := raw.(map[string]any); ok {
			result.Notes = append(result.Notes, fmt.Sprintf("The page showed a %s dialog: %q → %s.", str(dialog, "type"),
				str(dialog, "message"), str(dialog, "answer")))
		}
	}
	return result
}

func asList(value any) []any {
	list, _ := value.([]any)
	return list
}

// settle waits 500 ms, then until the tab stops loading (8 s at most), as the desktop does.
func (b *Browser) settle(ctx context.Context, t *tab) {
	wait := func(d time.Duration) bool {
		select {
		case <-time.After(d):
			return true
		case <-ctx.Done():
			return false
		}
	}
	if !wait(500 * time.Millisecond) {
		return
	}
	end := time.Now().Add(settleMax)
	for time.Now().Before(end) {
		b.mu.Lock()
		loading := t.loading
		// a popup of the step became the agent's tab
		if b.agentTab != nil {
			loading = b.agentTab.loading
		}
		b.mu.Unlock()
		if !loading {
			return
		}
		if !wait(200 * time.Millisecond) {
			return
		}
	}
}

// masked is a picture with password and payment fields shown as discs (agent.js mask / unmask).
func (b *Browser) masked(ctx context.Context, t *tab, quality int, scale float64) ([]byte, error) {
	_, _ = b.op(ctx, t, "mask", nil)
	defer func() { _, _ = b.op(ctx, t, "unmask", nil) }()
	return b.capture(ctx, t, quality, scale)
}

var errNoElement = errors.New("no element")

// elementBoxJS scrolls the element of a ref into view (also inside inner scroll boxes and same-origin frames) and
// says where it is in the viewport.
const elementBoxJS = `((ref) => {
  const el = (window[Symbol.for('orbit.agent.refs')] || new Map()).get(ref)
  if (!el || !el.isConnected) return ''
  el.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: 'instant' })
  const r = el.getBoundingClientRect()
  let x = r.left, y = r.top
  for (let view = el.ownerDocument.defaultView; view && view.frameElement; view = view.parent) {
    const frame = view.frameElement, f = frame.getBoundingClientRect()
    x += f.left + frame.clientLeft
    y += f.top + frame.clientTop
  }
  return JSON.stringify({ x, y, w: r.width, h: r.height })
})`

// elementShot is a masked picture of one element (and a small margin), cut to the part in the viewport.
func (b *Browser) elementShot(ctx context.Context, t *tab, ref string) ([]byte, error) {
	encoded, _ := json.Marshal(ref)
	var evaluated struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := b.cdp.call(ctx, t.session, "Runtime.evaluate", map[string]any{
		"expression": elementBoxJS + "(" + string(encoded) + ")", "returnByValue": true}, &evaluated); err != nil {
		return nil, err
	}
	var box struct{ X, Y, W, H float64 }
	if evaluated.Result.Value == "" || json.Unmarshal([]byte(evaluated.Result.Value), &box) != nil {
		return nil, errNoElement
	}
	const margin = 8
	left, top := max(box.X-margin, 0), max(box.Y-margin, 0)
	right, bottom := min(box.X+box.W+margin, viewWidth), min(box.Y+box.H+margin, viewHeight)
	if right-left < 1 || bottom-top < 1 {
		return nil, errors.New("the element has no visible part (hidden or 0×0)")
	}
	_, _ = b.op(ctx, t, "mask", nil)
	defer func() { _, _ = b.op(ctx, t, "unmask", nil) }()
	x, y, err := b.scrolled(ctx, t)
	if err != nil {
		return nil, err
	}
	return b.captureClip(ctx, t, shotQuality, x+left, y+top, right-left, bottom-top, shotScale)
}

// frame is the small masked preview under the agent's message, base64.
func (b *Browser) frame(ctx context.Context, t *tab) string {
	jpeg, err := b.masked(ctx, t, frameQuality, frameScale)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(jpeg)
}

// humanCheckJS finds a captcha (its frame, widget or words) or a one-time-code field in view.
const humanCheckJS = `(() => {
  const words = /verify (that )?you('| a)re (a )?human|are you a robot|i'?m not a robot|unusual traffic|press (and|&) hold|complete the security check|checking your browser|verify you are human/i
  const frames = Array.from(document.querySelectorAll('iframe')).map((f) => f.src || '')
  const captcha = frames.some((s) => /recaptcha|hcaptcha|challenges\.cloudflare\.com|turnstile|arkoselabs|funcaptcha|captcha-delivery|geo\.captcha/i.test(s)) ||
    !!document.querySelector('.g-recaptcha, .h-captcha, .cf-turnstile, #challenge-form, #cf-challenge-running') ||
    words.test(((document.body && document.body.innerText) || '').slice(0, 5000))
  const code = Array.from(document.querySelectorAll('input')).some((i) => {
    if (!i.offsetParent || i.type === 'hidden') return false
    const auto = (i.getAttribute('autocomplete') || '').toLowerCase()
    const named = [i.name, i.id, i.placeholder, i.getAttribute('aria-label')].join(' ').toLowerCase()
    return auto.includes('one-time-code') || /\b(otp|2fa|mfa|totp)\b|verification code|one.?time (pass)?code|authenticat(or|ion) code/.test(named)
  })
  return captcha ? 'captcha' : code ? 'code' : ''
})()`

func (b *Browser) humanCheck(ctx context.Context, t *tab) string {
	var evaluated struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if b.cdp.call(ctx, t.session, "Runtime.evaluate", map[string]any{"expression": humanCheckJS, "returnByValue": true},
		&evaluated) != nil {
		return ""
	}
	return evaluated.Result.Value
}

// HumanCheck is the agent's tab's human check now ("" when none): Orbit asks while the driver solves it.
func (b *Browser) HumanCheck() string {
	ctx, cancel := b.ctx()
	defer cancel()
	t, err := b.agentTabFor(ctx, false)
	if err != nil {
		return ""
	}
	return b.humanCheck(ctx, t)
}

// diagnosis says what the tab shows when a step did not finish.
func (b *Browser) diagnosis(t *tab) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t.loading {
		return " The tab is still loading " + clip(t.url, 200) + "."
	}
	return " The tab shows " + clip(t.url, 200) + "."
}

func (b *Browser) waitStep(ctx context.Context, t *tab, args map[string]any) StepResult {
	timeout := 10 * time.Second
	if ms, ok := args["timeout_ms"].(float64); ok {
		timeout = time.Duration(ms) * time.Millisecond
	}
	started := time.Now()
	waiting := ""
	for time.Since(started) < timeout {
		answer, err := b.op(ctx, t, "wait", args)
		if err == nil {
			if answer["met"] == true {
				result := b.readResult(answer)
				result.Text = fmt.Sprintf("Done after %.1f s.", time.Since(started).Seconds())
				return result
			}
			waiting = str(answer, "waiting")
		}
		select {
		case <-time.After(300 * time.Millisecond):
		case <-ctx.Done():
			return failed("The wait was stopped.")
		}
	}
	return failed(fmt.Sprintf("Waited %.0f s; still missing: %s.", timeout.Seconds(), nonEmpty(waiting, "the condition")))
}

func nonEmpty(text, fallback string) string {
	if strings.TrimSpace(text) == "" {
		return fallback
	}
	return text
}

// tableStep reads a table as the desktop does: collect (scrolling a virtual list), turn pages with Next, finish.
func (b *Browser) tableStep(ctx context.Context, t *tab, args map[string]any) StepResult {
	scroll := args["scroll"] == true
	pages := 1
	if value, ok := num(args, "pages"); ok && value >= 1 {
		pages = int(value)
	}
	maxRows := 500.0
	if value, ok := num(args, "max_rows"); ok && value >= 1 {
		maxRows = value
	}
	started := time.Now()
	late := func() bool { return time.Since(started) >= tableMax }
	sleep := func(d time.Duration) {
		select {
		case <-time.After(d):
		case <-ctx.Done():
		}
	}
	first := map[string]any{"reset": true, "ref": args["ref"], "index": args["index"], "expand": args["expand"],
		"scroll": scroll}
	answer, err := b.op(ctx, t, "table", first)
	turns, rounds, idle := 0, 0, 0
	var carry any
	for {
		if err != nil {
			return failed(err.Error() + b.diagnosis(t))
		}
		if problem := str(answer, "error"); problem != "" {
			return failed(problem)
		}
		if answer["wait"] == true {
			sleep(700 * time.Millisecond)
			answer, err = b.op(ctx, t, "table", map[string]any{"scroll": scroll})
			continue
		}
		added, _ := num(answer, "added")
		total, _ := num(answer, "total")
		if added == 0 {
			idle++
		} else {
			idle = 0
		}
		full := total >= maxRows
		if scroll && answer["more"] == true && rounds < 60 && idle < 3 && !full && !late() {
			rounds++
			sleep(400 * time.Millisecond)
			answer, err = b.op(ctx, t, "table", map[string]any{"scroll": true})
			continue
		}
		if turns+1 < pages && answer["next"] == true && !full && !late() {
			turned, turnErr := b.op(ctx, t, "table", map[string]any{"turn": true})
			if turnErr == nil && turned["next"] == true {
				turns++
				carry = turned["carry"]
				sleep(800 * time.Millisecond)
				b.settle(ctx, t)
				answer, err = b.op(ctx, t, "table", map[string]any{"scroll": scroll, "carry": carry})
				continue
			}
		}
		break
	}
	final, err := b.op(ctx, t, "table", map[string]any{"finish": true, "csv": args["format"] == "csv",
		"max_rows": maxRows})
	if err != nil {
		return failed(err.Error())
	}
	if problem := str(final, "error"); problem != "" {
		return failed(problem)
	}
	return b.readResult(final)
}

// tabsStep lists, switches or closes tabs (all tabs of the cloud browser: it is the driver's own). "current" is the
// agent's tab; a switch makes that tab the agent's, but never the tab the driver looks at in the live view now.
func (b *Browser) tabsStep(ctx context.Context, step Step) StepResult {
	action, _ := step.Args["action"].(string)
	index := -1
	if value, ok := num(step.Args, "tab"); ok {
		index = int(value)
	}
	b.mu.Lock()
	var target *tab
	if index >= 0 && index < len(b.tabs) {
		target = b.tabs[index]
	}
	b.mu.Unlock()
	switch action {
	case "switch":
		if target == nil {
			return refused("No such tab: browser_tabs with action \"list\" lists them.")
		}
		b.mu.Lock()
		inUse := target == b.active && !target.agent && b.ownerWatchingLocked()
		if !inUse {
			target.agent = true
			b.agentTab = target
			b.followAgentLocked()
		}
		b.mu.Unlock()
		if inUse {
			return refused("The driver is using that tab now: open the page in your own tab with browser_open.")
		}
		go b.syncCast()
		b.broadcastState()
	case "close":
		if target == nil {
			return refused("No such tab: browser_tabs with action \"list\" lists them.")
		}
		b.closeTarget(target.id)
		time.Sleep(200 * time.Millisecond)
	}
	b.mu.Lock()
	list := []map[string]any{}
	result := StepResult{Status: "ok"}
	for i, t := range b.tabs {
		list = append(list, map[string]any{"tab": i, "url": t.url, "title": t.title, "current": t == b.agentTab,
			"yours": t.agent})
		if t == b.agentTab {
			result.URL, result.Title = t.url, t.title
		}
	}
	b.mu.Unlock()
	data, _ := json.MarshalIndent(list, "", " ")
	result.Text = string(data)
	return result
}

// readable says how a download is read: as text here, or as a document by Orbit's file reader.
func readable(name string) (text bool, mime string) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".csv", ".json", ".md", ".tsv", ".xml", ".html", ".htm", ".log":
		return true, ""
	case ".pdf":
		return false, "application/pdf"
	case ".docx":
		return false, "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xlsx":
		return false, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	return false, ""
}

// downloadsStep lists the cloud browser's downloads or reads one (Orbit asked the driver first).
func (b *Browser) downloadsStep(args map[string]any) StepResult {
	b.mu.Lock()
	done := []*download{}
	for _, d := range b.downloads {
		if d.state == "completed" {
			done = append(done, d)
		}
	}
	b.mu.Unlock()
	slices.SortFunc(done, func(x, y *download) int { return strings.Compare(x.name, y.name) })
	name, _ := args["read"].(string)
	if name == "" {
		if len(done) == 0 {
			return StepResult{Status: "ok", Text: "No downloads in the cloud browser yet."}
		}
		list := []map[string]any{}
		for _, d := range done {
			text, mime := readable(d.name)
			list = append(list, map[string]any{"name": d.name, "size_bytes": d.received, "readable": text || mime != ""})
		}
		data, _ := json.MarshalIndent(list, "", " ")
		return StepResult{Status: "ok", Text: string(data)}
	}
	index := slices.IndexFunc(done, func(d *download) bool { return d.name == name })
	if index < 0 {
		return refused("No download has that name: browser_downloads without \"read\" lists them.")
	}
	d := done[index]
	text, mime := readable(name)
	switch {
	case text:
		data, err := readHead(d.path, 256<<10)
		if err != nil {
			return failed("The download could not be read.")
		}
		return StepResult{Status: "ok", Text: clip(strings.ToValidUTF8(string(data), "�"), maxReadText)}
	case mime != "" && d.received <= maxDocument:
		data, err := readHead(d.path, maxDocument+1)
		if err != nil || len(data) > maxDocument {
			return failed("The download could not be read.")
		}
		return StepResult{Status: "ok", Document: map[string]any{"name": name, "mime": mime,
			"data": base64.StdEncoding.EncodeToString(data)}}
	case mime != "":
		return refused("The file is larger than 1.4 MB: ask the driver to put it in Orbit Drive, then read it there.")
	}
	return refused("Orbit reads only text, CSV, JSON, PDF, Word (.docx) and Excel (.xlsx) downloads.")
}

func readHead(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, limit))
}
