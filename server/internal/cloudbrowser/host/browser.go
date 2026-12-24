package host

// browser.go: one person's running browser. It keeps the tabs (page targets, each with a flat DevTools session),
// sends the active tab's screencast to the people watching (viewers: Orbit's live sockets of the owner), takes their
// input, shows the page's dialogs to them (or answers them during an agent step, as the desktop's agent tab does),
// saves downloads under a size cap, and, during an agent step, lets only documents of allowed sites load in the main
// frame (Fetch), as the desktop's navigation guard does.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxTabs           = 10
	maxDownloadBytes  = 50 << 20
	maxDownloadsBytes = 200 << 20
	// at most about 12 frames a second go to the viewers: the screencast's next frame waits for the ack, and the
	// acks are at least this far apart (Chrome keeps more than one frame in flight)
	frameEvery = 80 * time.Millisecond
	// screencast JPEG quality: text stays readable at ~40–120 KB per full frame
	castQuality = 55
	// the viewers get a fresh picture this long after the last frame of a change (trailFrame)
	trailAfter = 300 * time.Millisecond
)

type tab struct {
	id, session string
	url, title  string
	loading     bool
	created     time.Time
	// agent: a tab the agent opened (or a popup of one): its steps run only in these, never in the owner's tabs
	agent bool
}

type dialogInfo struct {
	session       string
	Type          string `json:"type"`
	Message       string `json:"message"`
	DefaultPrompt string `json:"default"`
}

type armedDialog struct {
	accept bool
	text   *string
}

type download struct {
	guid, name, path string
	total, received  int64
	state            string
}

// gate is an agent step's allowed sites: documents of other sites do not load in the main frame.
type gate struct {
	allowed []string
	any     bool
	deny    []string
	orbit   string
	blocked string
}

func (g *gate) allows(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil {
		return false
	}
	if parsed.Scheme == "about" || parsed.Scheme == "data" || parsed.Scheme == "blob" {
		return true
	}
	host := SiteOf(address)
	if host == "" {
		return false
	}
	if g.orbit != "" && (host == g.orbit || strings.HasSuffix(host, "."+g.orbit)) {
		return false
	}
	if listed(g.deny, host) {
		return false
	}
	return g.any || listed(g.allowed, host)
}

// SiteOf is an address's site: its lowercase host without "www." (agent.BrowserSite).
func SiteOf(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
}

// listed: a rule covers the site and its subdomains (the desktop's agent::listed).
func listed(rules []string, host string) bool {
	return slices.ContainsFunc(rules, func(rule string) bool { return host == rule || strings.HasSuffix(host, "."+rule) })
}

// Viewer is one live socket of the owner: the newest frame and the state messages, written by its own goroutine.
type Viewer struct {
	Frames chan []byte
	Texts  chan []byte
	Closed chan struct{}
	once   sync.Once
	// agentView: the thumbnail under the agent's message, which shows the agent's tab (not the owner's)
	agentView bool
}

func newViewer(agentView bool) *Viewer {
	return &Viewer{Frames: make(chan []byte, 1), Texts: make(chan []byte, 64), Closed: make(chan struct{}),
		agentView: agentView}
}

func (v *Viewer) close() { v.once.Do(func() { close(v.Closed) }) }

func (v *Viewer) frame(jpeg []byte) {
	select {
	case <-v.Frames:
	default:
	}
	select {
	case v.Frames <- jpeg:
	default:
	}
}

func (v *Viewer) text(message []byte) {
	select {
	case v.Texts <- message:
	default:
		// a viewer that does not read gets no more state; its socket ends at the write deadline
	}
}

// Browser is one running browser.
type Browser struct {
	User       string
	Started    time.Time
	limits     Limits
	profileKey [32]byte
	dir        string
	sealed     string
	cgroup     string
	// cgroupRemove removes the cgroup after the browser ended (nil without limits)
	cgroupRemove func(string) error
	proc         *process
	cdp          *cdpConn
	proxy        *Proxy
	proxyLn      net.Listener

	mu   sync.Mutex
	tabs []*tab
	// active: the tab the owner sees in the live view; agentTab: the tab the agent works in (2026-12-24: the owner
	// uses other tabs meanwhile, and the agent never moves the owner's view)
	active   *tab
	agentTab *tab
	activity time.Time
	viewers  map[*Viewer]struct{}
	casting  string
	castMu   sync.Mutex
	// nextAck: when the newest frame's ack goes out; the next one goes at least frameEvery later
	nextAck time.Time
	// frames counts the screencast's frames, so a trailing picture knows that no frame came after its own
	frames uint64
	// a capture makes Chrome paint a frame: the next echoes frames before trailQuiet get no trail of their own
	echoes     int
	trailQuiet time.Time
	dialog     *dialogInfo
	// focus: the kind of the page's focused field (focusJS), so a phone opens the right keyboard; never its value
	focus     string
	armed     *armedDialog
	notes     []string
	gate      *gate
	agent     bool
	downloads map[string]*download
	closing   bool
	ended     chan struct{}
	reason    string
	// a new page target waits for its session here
	attached map[string]chan struct{}
	// an upload step waits for the file chooser its click opens (upload.go)
	chooser  chan chooserEvent
	uploadMu sync.Mutex
}

// Limits are Orbit's settings for one browser.
type Limits struct {
	MemoryMB    int64 `json:"memory_mb"`
	IdleMinutes int64 `json:"idle_minutes"`
}

func (b *Browser) touch() {
	b.mu.Lock()
	b.activity = time.Now()
	b.mu.Unlock()
}

// Activity is when the owner or an agent last used the browser.
func (b *Browser) Activity() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.activity
}

// Busy: an agent step runs.
func (b *Browser) Busy() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.agent
}

// Ended closes when the browser has stopped (and its profile is sealed).
func (b *Browser) Ended() <-chan struct{} { return b.ended }

func (b *Browser) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

// init turns on what the browser needs: page targets, downloads.
func (b *Browser) init(ctx context.Context) error {
	if err := b.cdp.call(ctx, "", "Browser.setDownloadBehavior", map[string]any{"behavior": "allowAndName",
		"downloadPath": "/downloads", "eventsEnabled": true}, nil); err != nil {
		return fmt.Errorf("downloads: %w", err)
	}
	go b.events()
	return b.cdp.call(ctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil)
}

func (b *Browser) events() {
	for event := range b.cdp.events {
		b.event(event)
	}
}

func (b *Browser) tabBySession(session string) *tab {
	for _, t := range b.tabs {
		if t.session == session && session != "" {
			return t
		}
	}
	return nil
}

func (b *Browser) tabByID(id string) *tab {
	for _, t := range b.tabs {
		if t.id == id {
			return t
		}
	}
	return nil
}

type targetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	URL      string `json:"url"`
	Title    string `json:"title"`
	OpenerID string `json:"openerId"`
}

// event handles one DevTools event. It never waits for the browser (a call waits in its own goroutine), so the
// reader always gets the answers.
func (b *Browser) event(event cdpEvent) {
	switch event.Method {
	case "Target.targetCreated":
		var params struct {
			TargetInfo targetInfo `json:"targetInfo"`
		}
		if json.Unmarshal(event.Params, &params) != nil || params.TargetInfo.Type != "page" {
			return
		}
		info := params.TargetInfo
		b.mu.Lock()
		if b.tabByID(info.TargetID) != nil {
			b.mu.Unlock()
			return
		}
		if len(b.tabs) >= maxTabs {
			b.mu.Unlock()
			go b.closeTarget(info.TargetID)
			return
		}
		t := &tab{id: info.TargetID, url: info.URL, title: info.Title, created: time.Now()}
		b.tabs = append(b.tabs, t)
		opener := b.tabByID(info.OpenerID)
		switch {
		case opener != nil && opener.agent:
			// a popup of the agent's page: the agent's next tab; the owner's view stays where it is
			t.agent = true
			b.agentTab = t
			b.followAgentLocked()
			if b.agent {
				b.notes = append(b.notes, "A new tab opened and is now the active tab: "+clip(info.URL, 300))
			}
		case info.OpenerID != "":
			b.active = t
		}
		if b.active == nil {
			b.active = t
		}
		b.mu.Unlock()
		go b.attach(t)
	case "Target.targetInfoChanged":
		var params struct {
			TargetInfo targetInfo `json:"targetInfo"`
		}
		if json.Unmarshal(event.Params, &params) != nil {
			return
		}
		b.mu.Lock()
		if t := b.tabByID(params.TargetInfo.TargetID); t != nil {
			t.url, t.title = params.TargetInfo.URL, params.TargetInfo.Title
		}
		b.mu.Unlock()
		b.broadcastState()
	case "Target.targetDestroyed", "Target.detachedFromTarget":
		var params struct {
			TargetID string `json:"targetId"`
		}
		if json.Unmarshal(event.Params, &params) != nil {
			return
		}
		b.mu.Lock()
		if t := b.tabByID(params.TargetID); t != nil {
			b.tabs = slices.DeleteFunc(b.tabs, func(other *tab) bool { return other == t })
			if b.active == t {
				b.active = nil
				if len(b.tabs) > 0 {
					b.active = b.tabs[len(b.tabs)-1]
				}
			}
			if b.agentTab == t {
				// the agent goes on in its newest other tab
				b.agentTab = nil
				for _, other := range b.tabs {
					if other.agent {
						b.agentTab = other
					}
				}
			}
			if b.casting == t.session {
				b.casting = ""
			}
		}
		b.mu.Unlock()
		go b.syncCast()
		b.broadcastState()
	case "Page.frameStartedLoading", "Page.frameStoppedLoading", "Page.loadEventFired":
		var params struct {
			FrameID string `json:"frameId"`
		}
		_ = json.Unmarshal(event.Params, &params)
		b.mu.Lock()
		t := b.tabBySession(event.SessionID)
		if t != nil && (params.FrameID == "" || params.FrameID == t.id) {
			t.loading = event.Method == "Page.frameStartedLoading"
			if t.loading && t == b.active {
				b.focus = ""
			}
		}
		b.mu.Unlock()
		if t != nil {
			b.broadcastState()
			if event.Method != "Page.frameStartedLoading" {
				go b.refreshInfo(t)
				// a cast refused on a tab whose first page had not committed yet ("Not attached to an active
				// page") starts now; with the cast running this does nothing
				go b.syncCast()
			}
		}
	case "Page.screencastFrame":
		var params struct {
			Data      string `json:"data"`
			SessionID int64  `json:"sessionId"`
			Metadata  struct {
				DeviceWidth  float64 `json:"deviceWidth"`
				DeviceHeight float64 `json:"deviceHeight"`
			} `json:"metadata"`
		}
		if json.Unmarshal(event.Params, &params) != nil {
			return
		}
		jpeg, err := base64.StdEncoding.DecodeString(params.Data)
		// a capture (the agent's half-size preview, an element's picture) paints its clip once, and the screencast
		// sends that too: the viewers showed it as the page. Only frames of the whole view go out (the trail follows).
		whole := math.Round(params.Metadata.DeviceWidth) == viewWidth && math.Round(params.Metadata.DeviceHeight) == viewHeight
		b.mu.Lock()
		if err == nil && whole && event.SessionID == b.casting {
			b.sendFrameLocked(event.SessionID, jpeg)
		}
		// a slot per ack: with two frames in flight, a wait from the last sent ack let ~30 frames a second through
		b.nextAck = b.nextAck.Add(frameEvery)
		if now := time.Now(); b.nextAck.Before(now) {
			b.nextAck = now
		}
		wait := time.Until(b.nextAck)
		b.frames++
		count := b.frames
		trail := b.echoes == 0 || time.Now().After(b.trailQuiet)
		if !trail {
			b.echoes--
		}
		b.mu.Unlock()
		session, frame := event.SessionID, params.SessionID
		time.AfterFunc(wait, func() {
			ctx, cancel := b.ctx()
			defer cancel()
			_ = b.cdp.call(ctx, session, "Page.screencastFrameAck", map[string]any{"sessionId": frame}, nil)
		})
		if trail {
			time.AfterFunc(wait+trailAfter, func() { b.trailFrame(session, count) })
		}
	case "Page.javascriptDialogOpening":
		var dialog dialogInfo
		if json.Unmarshal(event.Params, &dialog) != nil {
			return
		}
		dialog.session = event.SessionID
		b.mu.Lock()
		// the agent answers the dialogs of its own tabs only; the owner's tabs show theirs in the live view
		if t := b.tabBySession(event.SessionID); b.agent && t != nil && t.agent {
			accept, text, outcome := answerForAgent(dialog, b.armed)
			b.armed = nil
			b.notes = append(b.notes, fmt.Sprintf("The page showed a %s dialog: %q → %s.", dialog.Type,
				clip(dialog.Message, 300), outcome))
			b.mu.Unlock()
			go b.answerDialog(event.SessionID, accept, text)
			return
		}
		b.dialog = &dialog
		b.mu.Unlock()
		b.broadcastState()
	case "Page.javascriptDialogClosed":
		b.mu.Lock()
		if b.dialog != nil && b.dialog.session == event.SessionID {
			b.dialog = nil
		}
		b.mu.Unlock()
		b.broadcastState()
	case "Browser.downloadWillBegin":
		var params struct {
			GUID              string `json:"guid"`
			SuggestedFilename string `json:"suggestedFilename"`
		}
		if json.Unmarshal(event.Params, &params) != nil {
			return
		}
		b.mu.Lock()
		b.downloads[params.GUID] = &download{guid: params.GUID, name: safeFileName(params.SuggestedFilename),
			state: "inProgress"}
		b.mu.Unlock()
	case "Browser.downloadProgress":
		b.downloadProgress(event.Params)
	case "Page.fileChooserOpened":
		var opened chooserEvent
		if json.Unmarshal(event.Params, &opened) != nil {
			return
		}
		b.mu.Lock()
		if b.chooser != nil {
			select {
			case b.chooser <- opened:
			default:
			}
		}
		b.mu.Unlock()
	case "Fetch.requestPaused":
		var params struct {
			RequestID    string `json:"requestId"`
			FrameID      string `json:"frameId"`
			ResourceType string `json:"resourceType"`
			Request      struct {
				URL string `json:"url"`
			} `json:"request"`
		}
		if json.Unmarshal(event.Params, &params) != nil {
			return
		}
		b.mu.Lock()
		t := b.tabBySession(event.SessionID)
		g := b.gate
		// only the agent's tabs: the owner browses freely in their own tabs while the agent works
		blocked := g != nil && t != nil && t.agent && params.ResourceType == "Document" && params.FrameID == t.id &&
			!g.allows(params.Request.URL)
		if blocked {
			g.blocked = SiteOf(params.Request.URL)
		}
		b.mu.Unlock()
		go func() {
			ctx, cancel := b.ctx()
			defer cancel()
			if blocked {
				_ = b.cdp.call(ctx, event.SessionID, "Fetch.failRequest", map[string]any{"requestId": params.RequestID,
					"errorReason": "BlockedByClient"}, nil)
				return
			}
			_ = b.cdp.call(ctx, event.SessionID, "Fetch.continueRequest", map[string]any{"requestId": params.RequestID}, nil)
		}()
	}
}

// refreshInfo reads a tab's address and title again after a load (Chromium does not always send a title change).
func (b *Browser) refreshInfo(t *tab) {
	ctx, cancel := b.ctx()
	defer cancel()
	var got struct {
		TargetInfo targetInfo `json:"targetInfo"`
	}
	if b.cdp.call(ctx, "", "Target.getTargetInfo", map[string]any{"targetId": t.id}, &got) != nil {
		return
	}
	b.mu.Lock()
	changed := t.title != got.TargetInfo.Title || t.url != got.TargetInfo.URL
	t.url, t.title = got.TargetInfo.URL, got.TargetInfo.Title
	b.mu.Unlock()
	if changed {
		b.broadcastState()
	}
}

// answerForAgent answers a dialog during an agent step as the desktop's agent_init.js does: alerts accepted,
// confirm and prompt dismissed unless browser_dialog armed an answer, and never a prompt that asks for a secret.
func answerForAgent(dialog dialogInfo, armed *armedDialog) (bool, string, string) {
	switch dialog.Type {
	case "alert", "beforeunload":
		return true, "", "accepted"
	case "confirm":
		if armed != nil && armed.accept {
			return true, "", "accepted"
		}
		return false, "", "dismissed"
	case "prompt":
		if armed == nil || !armed.accept {
			return false, "", "dismissed"
		}
		if sensitivePrompt.MatchString(dialog.Message) {
			return false, "", "refused: it asks for a password, a code or card details, which the driver types"
		}
		text := dialog.DefaultPrompt
		if armed.text != nil {
			text = *armed.text
		}
		return true, text, "answered"
	}
	return false, "", "dismissed"
}

var sensitivePrompt = regexp.MustCompile(`(?i)pass(word|code|phrase)?|\bpin\b|one-?time|\botp\b|verification code|security code|card|cvv|cvc|iban|ssn|social security|secret`)

func (b *Browser) answerDialog(session string, accept bool, text string) {
	ctx, cancel := b.ctx()
	defer cancel()
	params := map[string]any{"accept": accept}
	if accept && text != "" {
		params["promptText"] = text
	}
	_ = b.cdp.call(ctx, session, "Page.handleJavaScriptDialog", params, nil)
}

func (b *Browser) downloadProgress(raw json.RawMessage) {
	var params struct {
		GUID          string  `json:"guid"`
		TotalBytes    float64 `json:"totalBytes"`
		ReceivedBytes float64 `json:"receivedBytes"`
		State         string  `json:"state"`
	}
	if json.Unmarshal(raw, &params) != nil {
		return
	}
	b.mu.Lock()
	d := b.downloads[params.GUID]
	if d == nil {
		b.mu.Unlock()
		return
	}
	d.total, d.received, d.state = int64(params.TotalBytes), int64(params.ReceivedBytes), params.State
	others := int64(0)
	for _, other := range b.downloads {
		if other != d && other.state == "completed" {
			others += other.received
		}
	}
	tooBig := d.state == "inProgress" && (max(d.total, d.received) > maxDownloadBytes ||
		others+max(d.total, d.received) > maxDownloadsBytes)
	var note string
	switch {
	case tooBig:
		d.state = "canceled"
		note = fmt.Sprintf("The download %s was stopped: a file may have 50 MB, all downloads together 200 MB.", d.name)
	case d.state == "completed":
		d.path = uniquePath(filepath.Join(b.dir, "downloads"), d.name)
		d.name = filepath.Base(d.path)
		if err := os.Rename(filepath.Join(b.dir, "downloads", d.guid), d.path); err != nil {
			d.path = filepath.Join(b.dir, "downloads", d.guid)
		}
		note = fmt.Sprintf("Downloaded %s (%d KB).", d.name, (d.received+1023)/1024)
	case d.state == "canceled":
		note = "The download " + d.name + " was canceled."
	}
	if note != "" {
		b.notes = append(b.notes, note)
	}
	b.mu.Unlock()
	if tooBig {
		go func() {
			ctx, cancel := b.ctx()
			defer cancel()
			_ = b.cdp.call(ctx, "", "Browser.cancelDownload", map[string]any{"guid": d.guid}, nil)
			_ = os.Remove(filepath.Join(b.dir, "downloads", d.guid))
		}()
	}
}

var unsafeName = regexp.MustCompile(`[^\p{L}\p{N} ._()\-]+`)

// safeFileName is a download's name without paths or odd characters.
func safeFileName(name string) string {
	name = strings.TrimSpace(unsafeName.ReplaceAllString(filepath.Base(strings.ReplaceAll(name, "\\", "/")), "_"))
	name = strings.TrimLeft(name, ".")
	if name == "" || name == "_" {
		name = "download"
	}
	if len(name) > 120 {
		name = name[len(name)-120:]
	}
	return name
}

func uniquePath(dir, name string) string {
	candidate := filepath.Join(dir, name)
	ext := filepath.Ext(name)
	for i := 2; i < 1000; i++ {
		if _, err := os.Lstat(candidate); err != nil {
			return candidate
		}
		candidate = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext))
	}
	return candidate
}

// attach opens a flat session to a new page target and turns on what each tab needs.
func (b *Browser) attach(t *tab) {
	ctx, cancel := b.ctx()
	defer cancel()
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := b.cdp.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": t.id, "flatten": true},
		&attached); err != nil {
		return
	}
	session := attached.SessionID
	_ = b.cdp.call(ctx, session, "Page.enable", nil, nil)
	_ = b.cdp.call(ctx, session, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	b.mu.Lock()
	t.session = session
	fetch := b.gate != nil
	wait := b.attached[t.id]
	delete(b.attached, t.id)
	b.mu.Unlock()
	if fetch {
		_ = b.fetchGate(ctx, session, true)
	}
	if wait != nil {
		close(wait)
	}
	b.syncCast()
	b.broadcastState()
}

func (b *Browser) fetchGate(ctx context.Context, session string, on bool) error {
	if !on {
		return b.cdp.call(ctx, session, "Fetch.disable", nil, nil)
	}
	return b.cdp.call(ctx, session, "Fetch.enable", map[string]any{"patterns": []map[string]any{
		{"urlPattern": "*", "resourceType": "Document", "requestStage": "Request"}}}, nil)
}

// newTab opens a tab and waits until it has its session. The owner's new tab comes to the front of the live view;
// the agent's (forAgent) becomes the agent's tab and comes to the front only when the owner has no tab.
func (b *Browser) newTab(ctx context.Context, forAgent bool) (*tab, error) {
	b.mu.Lock()
	if len(b.tabs) >= maxTabs {
		b.mu.Unlock()
		return nil, errors.New("The cloud browser has 10 tabs open, the most it keeps: close one first.")
	}
	b.mu.Unlock()
	var created struct {
		TargetID string `json:"targetId"`
	}
	ready := make(chan struct{})
	if err := b.cdp.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &created); err != nil {
		return nil, err
	}
	// attach sets the session and takes the waiter under the same lock: either it ran already, or it closes ready
	b.mu.Lock()
	t := b.tabByID(created.TargetID)
	if t != nil && t.session != "" {
		close(ready)
	} else {
		b.attached[created.TargetID] = ready
	}
	b.mu.Unlock()
	select {
	case <-ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	b.mu.Lock()
	t = b.tabByID(created.TargetID)
	if t != nil && forAgent {
		t.agent = true
		b.agentTab = t
		b.followAgentLocked()
	} else if t != nil {
		b.active = t
	}
	b.mu.Unlock()
	if t == nil {
		return nil, errors.New("the new tab closed")
	}
	b.broadcastState()
	// the live view follows the new tab (attach cast the one that was active then)
	b.syncCast()
	return t, nil
}

func (b *Browser) closeTarget(id string) {
	ctx, cancel := b.ctx()
	defer cancel()
	_ = b.cdp.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": id}, nil)
}

// activeTab is the active tab with its session, or a new one.
func (b *Browser) activeTab(ctx context.Context, create bool) (*tab, error) {
	b.mu.Lock()
	t := b.active
	b.mu.Unlock()
	if t != nil && t.session != "" {
		return t, nil
	}
	if t != nil {
		// a tab that is still attaching
		for range 50 {
			time.Sleep(100 * time.Millisecond)
			b.mu.Lock()
			session := t.session
			b.mu.Unlock()
			if session != "" {
				return t, nil
			}
		}
	}
	if !create {
		return nil, errors.New("Open a page first with browser_open.")
	}
	return b.newTab(ctx, false)
}

// agentTabFor is the agent's tab with its session; create: a new one when the agent has none.
func (b *Browser) agentTabFor(ctx context.Context, create bool) (*tab, error) {
	b.mu.Lock()
	t := b.agentTab
	b.mu.Unlock()
	if t != nil {
		for range 50 {
			b.mu.Lock()
			session := t.session
			b.mu.Unlock()
			if session != "" {
				return t, nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !create {
		return nil, errors.New("Open a page first with browser_open.")
	}
	return b.newTab(ctx, true)
}

// followAgentLocked brings the agent's tab to the front of the live view when the owner has no page of their own in
// front (no tab, an empty tab, or an agent's tab): watching the agent goes on, and the owner's page is never taken
// away.
func (b *Browser) followAgentLocked() {
	front := b.active
	if b.agentTab != nil && (front == nil || front.agent || front.url == "" || front.url == "about:blank") {
		b.active = b.agentTab
	}
}

// agentOrActiveLocked is the agent's tab, else the owner's (what the thumbnail under the agent's message shows).
func (b *Browser) agentOrActiveLocked() *tab {
	if b.agentTab != nil {
		return b.agentTab
	}
	return b.active
}

// syncCast runs the screencast on the active tab while someone watches, and nowhere else.
func (b *Browser) syncCast() {
	b.castMu.Lock()
	defer b.castMu.Unlock()
	b.mu.Lock()
	// the owner's live view casts their tab; with only thumbnails watching, the agent's tab
	want := ""
	owner, thumbs := false, false
	for viewer := range b.viewers {
		owner = owner || !viewer.agentView
		thumbs = thumbs || viewer.agentView
	}
	if t := b.active; owner && t != nil {
		want = t.session
	} else if t := b.agentOrActiveLocked(); thumbs && t != nil {
		want = t.session
	}
	current := b.casting
	b.mu.Unlock()
	if want == current {
		return
	}
	ctx, cancel := b.ctx()
	defer cancel()
	if current != "" {
		_ = b.cdp.call(ctx, current, "Page.stopScreencast", nil, nil)
	}
	if want != "" {
		if err := b.cdp.call(ctx, want, "Page.startScreencast", map[string]any{"format": "jpeg",
			"quality": castQuality, "maxWidth": viewWidth, "maxHeight": viewHeight, "everyNthFrame": 1}, nil); err != nil {
			want = ""
		}
	}
	b.mu.Lock()
	b.casting = want
	b.mu.Unlock()
}

// focusJS says what kind of field has the focus (also inside open shadow roots and same-origin frames), never
// its value. It runs in the page: a page could lie, which only changes the phone's keyboard.
const focusJS = `(() => {
  let el = document.activeElement
  for (let i = 0; i < 10 && el; i++) {
    if (el.shadowRoot && el.shadowRoot.activeElement) { el = el.shadowRoot.activeElement; continue }
    if (el.tagName === 'IFRAME' || el.tagName === 'FRAME') {
      let inner = null
      try { inner = el.contentDocument && el.contentDocument.activeElement } catch (e) {}
      if (inner && inner !== el.contentDocument.body) { el = inner; continue }
      return 'text'
    }
    break
  }
  if (!el || el === document.body) return ''
  if (el.isContentEditable || el.tagName === 'TEXTAREA') return 'text'
  if (el.tagName !== 'INPUT' || el.disabled || el.readOnly) return ''
  const type = (el.getAttribute('type') || 'text').toLowerCase()
  const auto = (el.getAttribute('autocomplete') || '').toLowerCase()
  if (type === 'password') return auto.includes('new-password') ? 'new-password' : 'password'
  if (auto.includes('one-time-code')) return 'code'
  if (auto.includes('username') || ((type === 'email' || type === 'text') && el.form && el.form.querySelector('input[type=password]'))) return 'username'
  if (['email', 'tel', 'url', 'number', 'search'].includes(type)) return type
  return type === 'text' ? 'text' : ''
})()`

// probeFocus reads the focused field's kind a moment after a tap or a key (the page moves the focus first) and
// tells the viewers when it changed.
func (b *Browser) probeFocus() {
	time.Sleep(focusSettle)
	ctx, cancel := b.ctx()
	defer cancel()
	t, err := b.activeTab(ctx, false)
	if err != nil {
		return
	}
	var evaluated struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if b.cdp.call(ctx, t.session, "Runtime.evaluate", map[string]any{"expression": focusJS, "returnByValue": true},
		&evaluated) != nil {
		return
	}
	b.mu.Lock()
	changed := b.focus != evaluated.Result.Value && t == b.active
	if changed {
		b.focus = evaluated.Result.Value
	}
	b.mu.Unlock()
	if changed {
		b.broadcastState()
	}
}

// focusSettle: how long after a tap the focus is read.
var focusSettle = 150 * time.Millisecond

// State is what the viewers show around the picture.
type State struct {
	Type    string      `json:"type"`
	URL     string      `json:"url"`
	Title   string      `json:"title"`
	Loading bool        `json:"loading"`
	Tabs    []TabState  `json:"tabs"`
	Dialog  *dialogInfo `json:"dialog"`
	Agent   bool        `json:"agent"`
	// Focus is the kind of the focused field: text, password, new-password, username, email, tel, url, number,
	// search, code (one-time code), or "" (none). Never its value.
	Focus    string `json:"focus"`
	Viewport struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"viewport"`
}

type TabState struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Title  string `json:"title"`
	Active bool   `json:"active"`
	// Agent: the agent's tab (it works there; the owner's other tabs stay theirs while it works)
	Agent bool `json:"agent"`
}

// Snapshot is the browser's state now.
func (b *Browser) Snapshot() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stateLocked()
}

func (b *Browser) stateLocked() State {
	state := State{Type: "state", Tabs: []TabState{}, Dialog: b.dialog, Agent: b.agent, Focus: b.focus}
	state.Viewport.Width, state.Viewport.Height = viewWidth, viewHeight
	for _, t := range b.tabs {
		state.Tabs = append(state.Tabs, TabState{ID: t.id, URL: t.url, Title: t.title, Active: t == b.active,
			Agent: t == b.agentTab})
		if t == b.active {
			state.URL, state.Title, state.Loading = t.url, t.title, t.loading
		}
	}
	return state
}

func (b *Browser) broadcastState() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.viewers) == 0 {
		return
	}
	data, _ := json.Marshal(b.stateLocked())
	for viewer := range b.viewers {
		viewer.text(data)
	}
}

// Watch adds a viewer; it gets the state and a picture at once. The returned function removes it.
// agentView: the thumbnail under the agent's message (the agent's tab).
func (b *Browser) Watch(agentView bool) (*Viewer, func()) {
	viewer := newViewer(agentView)
	b.mu.Lock()
	b.viewers[viewer] = struct{}{}
	data, _ := json.Marshal(b.stateLocked())
	b.activity = time.Now()
	b.mu.Unlock()
	viewer.text(data)
	go func() {
		b.syncCast()
		ctx, cancel := b.ctx()
		defer cancel()
		t, err := b.activeTab(ctx, false)
		if agentView {
			b.mu.Lock()
			t = b.agentOrActiveLocked()
			b.mu.Unlock()
			if t == nil || t.session == "" {
				err = errors.New("no tab")
			}
			go b.watchAgentTab(viewer)
		}
		if err == nil {
			if jpeg, err := b.capture(ctx, t, castQuality, 1); err == nil {
				viewer.frame(jpeg)
			}
		}
	}()
	return viewer, func() {
		b.mu.Lock()
		delete(b.viewers, viewer)
		b.mu.Unlock()
		viewer.close()
		go b.syncCast()
	}
}

// trailFrame sends the viewers a fresh picture when no frame came after frame `count`. Chrome drops the frames it
// paints while two are not acked yet, and the acks are paced: the last frames of a scroll or an animation were lost,
// and the live view kept a picture from the middle of it until the page changed again.
func (b *Browser) trailFrame(session string, count uint64) {
	b.mu.Lock()
	t := b.tabBySession(session)
	current := b.casting == session && b.frames == count && t != nil
	if current {
		b.echoes, b.trailQuiet = 2, time.Now().Add(time.Minute)
	}
	b.mu.Unlock()
	if !current {
		return
	}
	ctx, cancel := b.ctx()
	defer cancel()
	jpeg, err := b.capture(ctx, t, castQuality, 1)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.trailQuiet = time.Now().Add(trailAfter)
	if err != nil {
		return
	}
	if b.casting != session || b.frames != count {
		return
	}
	b.sendFrameLocked(session, jpeg)
}

// sendFrameLocked gives a frame of the cast tab to the owner's live views, and to the thumbnails when it is the
// agent's tab.
func (b *Browser) sendFrameLocked(session string, jpeg []byte) {
	agentSession := ""
	if t := b.agentOrActiveLocked(); t != nil {
		agentSession = t.session
	}
	for viewer := range b.viewers {
		if !viewer.agentView || session == agentSession {
			viewer.frame(jpeg)
		}
	}
}

// agentViewEvery: how often a thumbnail gets a picture of the agent's tab while the owner's live view casts another
// tab (the thumbnail shows one picture per 2 s at most anyway).
const agentViewEvery = 2 * time.Second

// watchAgentTab sends a thumbnail pictures of the agent's tab while the cast shows another tab (the owner's).
func (b *Browser) watchAgentTab(viewer *Viewer) {
	ticker := time.NewTicker(agentViewEvery)
	defer ticker.Stop()
	for {
		select {
		case <-viewer.Closed:
			return
		case <-ticker.C:
		}
		b.mu.Lock()
		t := b.agentOrActiveLocked()
		cast := t != nil && (t.session == "" || t.session == b.casting)
		b.mu.Unlock()
		if t == nil || cast {
			continue
		}
		ctx, cancel := b.ctx()
		jpeg, err := b.capture(ctx, t, castQuality, 1)
		cancel()
		if err == nil {
			viewer.frame(jpeg)
		}
	}
}

// capture is a JPEG of the tab's viewport (what the live view shows), scaled.
func (b *Browser) capture(ctx context.Context, t *tab, quality int, scale float64) ([]byte, error) {
	x, y, err := b.scrolled(ctx, t)
	if err != nil {
		return nil, err
	}
	return b.captureClip(ctx, t, quality, x, y, viewWidth, viewHeight, scale)
}

// scrolled is where the visible part of the page starts, in CSS pixels of the document. A clip is in document
// coordinates: a clip at 0,0 of a scrolled page is the top of the document, outside the painted view, so all white.
func (b *Browser) scrolled(ctx context.Context, t *tab) (float64, float64, error) {
	var metrics struct {
		Viewport struct {
			PageX float64 `json:"pageX"`
			PageY float64 `json:"pageY"`
		} `json:"cssVisualViewport"`
	}
	if err := b.cdp.call(ctx, t.session, "Page.getLayoutMetrics", nil, &metrics); err != nil {
		return 0, 0, err
	}
	return metrics.Viewport.PageX, metrics.Viewport.PageY, nil
}

// captureClip is a JPEG of a part of the page (document coordinates, CSS pixels).
func (b *Browser) captureClip(ctx context.Context, t *tab, quality int, x, y, width, height, scale float64) ([]byte, error) {
	var shot struct {
		Data string `json:"data"`
	}
	if err := b.cdp.call(ctx, t.session, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": quality,
		"clip": map[string]any{"x": x, "y": y, "width": width, "height": height, "scale": scale}},
		&shot); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(shot.Data)
}

// Input is one message of a viewer: mouse, keys, text, navigation, tabs, a dialog's answer.
type Input struct {
	T          string  `json:"t"`
	Type       string  `json:"type"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Button     string  `json:"button"`
	Buttons    int     `json:"buttons"`
	ClickCount int     `json:"clickCount"`
	DeltaX     float64 `json:"deltaX"`
	DeltaY     float64 `json:"deltaY"`
	Modifiers  int     `json:"modifiers"`
	Key        string  `json:"key"`
	Code       string  `json:"code"`
	Text       string  `json:"text"`
	KeyCode    int     `json:"keyCode"`
	URL        string  `json:"url"`
	Action     string  `json:"action"`
	ID         string  `json:"id"`
	Accept     bool    `json:"accept"`
}

// HandleInput runs a viewer's input on the active tab.
func (b *Browser) HandleInput(in Input) error {
	b.touch()
	ctx, cancel := b.ctx()
	defer cancel()
	switch in.T {
	case "mouse":
		t, err := b.activeTab(ctx, false)
		if err != nil {
			return nil
		}
		kind := map[string]string{"down": "mousePressed", "up": "mouseReleased", "move": "mouseMoved",
			"wheel": "mouseWheel"}[in.Type]
		if kind == "" {
			return errors.New("bad mouse event")
		}
		button := in.Button
		if !slices.Contains([]string{"left", "right", "middle", "none"}, button) {
			button = "none"
		}
		params := map[string]any{"type": kind, "x": clamp(in.X, viewWidth), "y": clamp(in.Y, viewHeight),
			"button": button, "buttons": in.Buttons, "clickCount": max(in.ClickCount, 0), "modifiers": in.Modifiers}
		if kind == "mouseWheel" {
			params["deltaX"], params["deltaY"] = in.DeltaX, in.DeltaY
		}
		err = b.cdp.call(ctx, t.session, "Input.dispatchMouseEvent", params, nil)
		if kind == "mouseReleased" {
			go b.probeFocus()
		}
		return err
	case "key":
		t, err := b.activeTab(ctx, false)
		if err != nil {
			return nil
		}
		kind := "keyUp"
		if in.Type == "down" {
			kind = "rawKeyDown"
			if in.Text != "" {
				kind = "keyDown"
			}
		}
		params := map[string]any{"type": kind, "key": clip(in.Key, 32), "code": clip(in.Code, 32),
			"windowsVirtualKeyCode": in.KeyCode, "nativeVirtualKeyCode": in.KeyCode, "modifiers": in.Modifiers}
		if in.Text != "" && kind == "keyDown" {
			params["text"], params["unmodifiedText"] = clip(in.Text, 8), clip(in.Text, 8)
		}
		err = b.cdp.call(ctx, t.session, "Input.dispatchKeyEvent", params, nil)
		if kind != "keyUp" && (in.Key == "Tab" || in.Key == "Enter") {
			go b.probeFocus()
		}
		return err
	case "text":
		t, err := b.activeTab(ctx, false)
		if err != nil || in.Text == "" {
			return nil
		}
		return b.cdp.call(ctx, t.session, "Input.insertText", map[string]any{"text": clip(in.Text, 10_000)}, nil)
	case "nav":
		address, ok := NormalizeAddress(in.URL)
		if !ok {
			return errors.New("The cloud browser opens web addresses (http or https) only.")
		}
		t, err := b.activeTab(ctx, true)
		if err != nil {
			return err
		}
		var navigated struct {
			ErrorText string `json:"errorText"`
		}
		if err := b.cdp.call(ctx, t.session, "Page.navigate", map[string]any{"url": address}, &navigated); err != nil {
			return err
		}
		if navigated.ErrorText != "" {
			return fmt.Errorf("%s could not load (%s).", address, navigated.ErrorText)
		}
		return nil
	case "back", "forward":
		t, err := b.activeTab(ctx, false)
		if err != nil {
			return nil
		}
		return b.history(ctx, t, map[string]int{"back": -1, "forward": 1}[in.T])
	case "reload":
		t, err := b.activeTab(ctx, false)
		if err != nil {
			return nil
		}
		return b.cdp.call(ctx, t.session, "Page.reload", nil, nil)
	case "tab":
		switch in.Action {
		case "new":
			_, err := b.newTab(ctx, false)
			b.syncCast()
			b.broadcastState()
			return err
		case "switch":
			b.mu.Lock()
			if t := b.tabByID(in.ID); t != nil {
				b.active = t
				b.focus = ""
			}
			b.mu.Unlock()
			b.syncCast()
			b.broadcastState()
			return nil
		case "close":
			b.mu.Lock()
			t := b.tabByID(in.ID)
			b.mu.Unlock()
			if t != nil {
				b.closeTarget(t.id)
			}
			return nil
		}
		return errors.New("bad tab action")
	case "dialog":
		b.mu.Lock()
		dialog := b.dialog
		b.dialog = nil
		b.mu.Unlock()
		if dialog != nil {
			b.answerDialog(dialog.session, in.Accept, in.Text)
		}
		b.broadcastState()
		return nil
	}
	return errors.New("unknown input")
}

func clamp(value float64, limit int) float64 { return min(max(value, 0), float64(limit)) }

// history goes back (-1) or forward (1) in the tab's history.
func (b *Browser) history(ctx context.Context, t *tab, step int) error {
	var history struct {
		CurrentIndex int `json:"currentIndex"`
		Entries      []struct {
			ID int `json:"id"`
		} `json:"entries"`
	}
	if err := b.cdp.call(ctx, t.session, "Page.getNavigationHistory", nil, &history); err != nil {
		return err
	}
	at := history.CurrentIndex + step
	if at < 0 || at >= len(history.Entries) {
		return errNoHistory
	}
	return b.cdp.call(ctx, t.session, "Page.navigateToHistoryEntry", map[string]any{"entryId": history.Entries[at].ID}, nil)
}

var errNoHistory = errors.New("no page to go back to")

// NormalizeAddress is what the address bar opens: an http(s) address (https:// added when none is given), or a
// search for words.
func NormalizeAddress(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 {
		return "", false
	}
	if raw == "about:blank" {
		return raw, true
	}
	if !strings.Contains(raw, "://") {
		if strings.ContainsAny(raw, " \t") || !strings.Contains(raw, ".") {
			return "https://duckduckgo.com/?q=" + url.QueryEscape(raw), true
		}
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return "", false
	}
	return parsed.String(), true
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && text[cut]&0xC0 == 0x80 {
		cut--
	}
	return text[:cut]
}

// takeNotes returns and clears what happened beside the steps (dialogs, new tabs, downloads).
func (b *Browser) takeNotes() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	notes := b.notes
	b.notes = nil
	return notes
}

func (b *Browser) logf(message string, args ...any) {
	slog.Info("cloud browser: "+message, append([]any{"user", b.User}, args...)...)
}

// sessionFile keeps what Chromium itself does not keep across a restart: session cookies (logins without "remember
// me") and the open tabs. It is part of the sealed profile.
const sessionFile = "orbit-session.json"

type savedSession struct {
	Cookies []map[string]any `json:"cookies"`
	Tabs    []string         `json:"tabs"`
	Active  int              `json:"active"`
	// Agent: which saved tabs were the agent's, and the one it worked in (index + 1; 0: none)
	Agent    []bool `json:"agent,omitempty"`
	AgentTab int    `json:"agent_tab,omitempty"`
}

// cookieFields are the fields of a Cookie that Storage.setCookies takes back.
var cookieFields = []string{"name", "value", "domain", "path", "secure", "httpOnly", "sameSite", "priority",
	"sourceScheme", "sourcePort", "partitionKey"}

// saveSession writes the session cookies and the tabs before the browser closes.
func (b *Browser) saveSession(ctx context.Context) {
	var got struct {
		Cookies []map[string]any `json:"cookies"`
	}
	saved := savedSession{Cookies: []map[string]any{}, Tabs: []string{}}
	if err := b.cdp.call(ctx, "", "Storage.getCookies", nil, &got); err == nil {
		for _, cookie := range got.Cookies {
			if cookie["session"] != true {
				continue
			}
			param := map[string]any{}
			for _, field := range cookieFields {
				if value, ok := cookie[field]; ok {
					param[field] = value
				}
			}
			saved.Cookies = append(saved.Cookies, param)
		}
	}
	b.mu.Lock()
	for _, t := range b.tabs {
		if strings.HasPrefix(t.url, "http://") || strings.HasPrefix(t.url, "https://") {
			if t == b.active {
				saved.Active = len(saved.Tabs)
			}
			if t == b.agentTab {
				saved.AgentTab = len(saved.Tabs) + 1
			}
			saved.Tabs = append(saved.Tabs, t.url)
			saved.Agent = append(saved.Agent, t.agent)
		}
	}
	b.mu.Unlock()
	data, err := json.Marshal(saved)
	if err == nil {
		_ = os.WriteFile(filepath.Join(b.dir, sessionFile), data, 0o600)
	}
}

// restoreSession puts the saved session cookies back and opens the saved tabs again.
func (b *Browser) restoreSession(ctx context.Context) {
	path := filepath.Join(b.dir, sessionFile)
	data, err := os.ReadFile(path)
	_ = os.Remove(path)
	if err != nil {
		return
	}
	var saved savedSession
	if json.Unmarshal(data, &saved) != nil {
		return
	}
	if len(saved.Cookies) > 0 {
		if err := b.cdp.call(ctx, "", "Storage.setCookies", map[string]any{"cookies": saved.Cookies}, nil); err != nil {
			b.logf("session cookies not restored", "error", err.Error())
		}
	}
	var active *tab
	for i, address := range saved.Tabs {
		if i >= maxTabs {
			break
		}
		t, err := b.activeTab(ctx, i == 0)
		if i > 0 || err != nil {
			t, err = b.newTab(ctx, false)
		}
		if err != nil {
			return
		}
		_ = b.cdp.call(ctx, t.session, "Page.navigate", map[string]any{"url": address}, nil)
		if i == saved.Active {
			active = t
		}
		b.mu.Lock()
		t.agent = i < len(saved.Agent) && saved.Agent[i]
		if i+1 == saved.AgentTab {
			b.agentTab = t
		}
		b.mu.Unlock()
	}
	if active != nil {
		b.mu.Lock()
		b.active = active
		b.mu.Unlock()
		b.syncCast()
	}
}
