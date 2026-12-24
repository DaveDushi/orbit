package cloudbrowser

// routes.go: the owner's routes (a person's own session; agent sessions are refused), Admin → Cloud browser
// (installation admins), and the live socket. Every route acts on the caller's own browser only: the user id comes
// from the session, never from the request, so no one can view or drive another person's browser.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/coollabsio/orbit/server/internal/cloudbrowser/host"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
)

// liveLife: a live socket ends after this and the client connects again (its session is checked again then).
const liveLife = time.Hour

// Register adds the routes.
func Register(r *httpx.Router, s *Service) {
	r.HandleUndocumented("GET /api/v1/cloud-browser", s.view)
	r.HandleUndocumented("PUT /api/v1/cloud-browser/preference", s.savePreference)
	r.HandleUndocumented("POST /api/v1/cloud-browser/start", s.start)
	r.HandleUndocumented("POST /api/v1/cloud-browser/stop", s.stop)
	r.HandleUndocumented("DELETE /api/v1/cloud-browser/data", s.clearData)
	r.HandleUndocumented("POST /api/v1/cloud-browser/control", s.control)
	r.HandleHTTP("GET /api/v1/cloud-browser/live", http.HandlerFunc(s.live), true)
	r.HandleUndocumented("GET /api/v1/admin/settings/cloud-browser", s.adminView)
	r.HandleUndocumented("PUT /api/v1/admin/settings/cloud-browser", s.adminSave)
}

var errAgentSession = httpx.NewError(http.StatusForbidden, "forbidden", "Action forbidden",
	"Agents cannot use the cloud browser routes.")

// owner is the caller: a person's own session, never an agent's.
func (s *Service) owner(c *httpx.Ctx) (*session.Session, error) {
	current, err := s.auth.Require(c)
	if err != nil {
		return nil, err
	}
	agentSession, err := s.isAgentSession(c.Context(), current.ID)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if agentSession {
		return nil, errAgentSession
	}
	return current, nil
}

func (s *Service) isAgentSession(ctx context.Context, sessionID id.ID) (bool, error) {
	var found string
	err := s.db.Pool().QueryRowContext(ctx, "SELECT session_id FROM agent_sessions WHERE session_id = $1", sessionID).
		Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func unavailable(text string) error {
	return httpx.NewError(http.StatusConflict, "cloud_browser_unavailable", "Cloud browser unavailable", text)
}

// view is the owner's cloud browser: whether they may use it, their choice for agents, and the browser now.
func (s *Service) view(c *httpx.Ctx) error {
	current, err := s.owner(c)
	if err != nil {
		return err
	}
	ctx, user := c.Context(), current.User.ID
	allowed, why, err := s.Access(ctx, user)
	if err != nil {
		return httpx.Internal(err)
	}
	preference, err := s.Preference(ctx, user)
	if err != nil {
		return httpx.Internal(err)
	}
	view := map[string]any{"available": allowed, "reason": why, "preference": preference, "running": false,
		"profile_bytes": 0, "control": s.status(user), "installed": s.client != nil && s.appKey != nil}
	if s.client != nil {
		if info, err := s.client.Info(ctx, user.String()); err == nil {
			view["running"], view["profile_bytes"], view["state"] = info.Running, info.ProfileBytes, info.State
			view["memory_bytes"] = info.MemoryBytes
		} else {
			view["host_error"] = "The cloud browser host does not answer."
		}
	}
	return c.OK(view)
}

func (s *Service) savePreference(c *httpx.Ctx) error {
	var body struct {
		Preference string `json:"preference"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	current, err := s.owner(c)
	if err != nil {
		return err
	}
	if err := s.SetPreference(c.Context(), current.User.ID, body.Preference); err != nil {
		var invalid *InvalidError
		if errors.As(err, &invalid) {
			return httpx.Validation(invalid.Field)
		}
		return httpx.Internal(err)
	}
	return c.OK(map[string]any{"preference": body.Preference})
}

// allowedOwner is the owner when they may use a cloud browser now.
func (s *Service) allowedOwner(c *httpx.Ctx) (id.ID, error) {
	current, err := s.owner(c)
	if err != nil {
		return id.ID{}, err
	}
	allowed, why, err := s.Access(c.Context(), current.User.ID)
	if err != nil {
		return id.ID{}, httpx.Internal(err)
	}
	if !allowed {
		return id.ID{}, unavailable(why)
	}
	return current.User.ID, nil
}

func (s *Service) start(c *httpx.Ctx) error {
	user, err := s.allowedOwner(c)
	if err != nil {
		return err
	}
	info, err := s.Start(c.Context(), user)
	if err != nil {
		return unavailable(err.Error())
	}
	return c.OK(info)
}

func (s *Service) stop(c *httpx.Ctx) error {
	current, err := s.owner(c)
	if err != nil {
		return err
	}
	if s.client != nil {
		if err := s.client.Stop(c.Context(), current.User.ID.String()); err != nil {
			return unavailable(err.Error())
		}
	}
	return c.NoContent()
}

// clearData stops the browser without saving and deletes its sealed profile ("Clear cloud browser data").
func (s *Service) clearData(c *httpx.Ctx) error {
	current, err := s.owner(c)
	if err != nil {
		return err
	}
	if s.client == nil {
		return c.NoContent()
	}
	if err := s.client.Clear(c.Context(), current.User.ID.String()); err != nil {
		return unavailable(err.Error())
	}
	return c.NoContent()
}

// control is a button of the live view or the agent preview: take, give, stop, done.
func (s *Service) control(c *httpx.Ctx) error {
	var body struct {
		Action string `json:"action"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	current, err := s.owner(c)
	if err != nil {
		return err
	}
	if err := s.Control(current.User.ID, body.Action); err != nil {
		return httpx.Validation("action")
	}
	return c.NoContent()
}

// requireAdmin: an installation admin with their own session.
func (s *Service) requireAdmin(c *httpx.Ctx) (id.ID, error) {
	current, err := s.owner(c)
	if err != nil {
		return id.ID{}, err
	}
	admin, err := s.identity.IsInstallationAdmin(c.Context(), current.User.ID)
	if err != nil {
		return id.ID{}, httpx.Internal(err)
	}
	if !admin {
		return id.ID{}, httpx.NewError(http.StatusForbidden, "installation_admin_required",
			"Installation administrator required", "Only an installation administrator may do this.")
	}
	return current.User.ID, nil
}

func (s *Service) adminView(c *httpx.Ctx) error {
	if _, err := s.requireAdmin(c); err != nil {
		return err
	}
	ctx := c.Context()
	settings, err := s.LoadSettings(ctx)
	if err != nil {
		return httpx.Internal(err)
	}
	people := []map[string]any{}
	for _, user := range settings.AllowedUserIDs {
		var name, email string
		if err := s.db.Pool().QueryRowContext(ctx, "SELECT display_name, email FROM users WHERE id = $1", user).
			Scan(&name, &email); err == nil {
			people = append(people, map[string]any{"id": user, "name": name, "email": email})
		}
	}
	view := map[string]any{"settings": settings, "installed": s.client != nil && s.appKey != nil, "browsers": []any{},
		"allowed_users": people}
	if s.client != nil {
		list, err := s.client.List(ctx)
		if err != nil {
			view["host_error"] = "The cloud browser host does not answer."
		} else {
			browsers := []map[string]any{}
			for _, info := range list {
				var name, email string
				_ = s.db.Pool().QueryRowContext(ctx, "SELECT display_name, email FROM users WHERE id = $1", info.User).
					Scan(&name, &email)
				browsers = append(browsers, map[string]any{"user_id": info.User, "name": name, "email": email,
					"started_at": info.StartedAt, "active_at": info.ActiveAt, "memory_bytes": info.MemoryBytes,
					"cpu_usec": info.CPUMicros, "agent": info.Agent})
			}
			view["browsers"] = browsers
		}
	}
	return c.OK(view)
}

func (s *Service) adminSave(c *httpx.Ctx) error {
	settings := DefaultSettings()
	if err := c.DecodeJSON(&settings); err != nil {
		return err
	}
	actor, err := s.requireAdmin(c)
	if err != nil {
		return err
	}
	if settings.AllowedUserIDs == nil {
		settings.AllowedUserIDs = []string{}
	}
	if err := s.SaveSettings(c.Context(), actor, settings, c.RequestID()); err != nil {
		var invalid *InvalidError
		if errors.As(err, &invalid) {
			return httpx.Validation(invalid.Field)
		}
		return httpx.Internal(err)
	}
	return s.adminView(c)
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(*http.Request) bool { return true }, // the platform layer checked it
}

// clientViewer is one live socket of the owner (writes from several goroutines go one at a time).
type clientViewer struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func (v *clientViewer) write(kind int, data []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	_ = v.conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
	return v.conn.WriteMessage(kind, data)
}

func (v *clientViewer) send(data []byte) { go func() { _ = v.write(websocket.TextMessage, data) }() }

// live is the live view: the host's frames and state to the owner, the owner's input to the host (not while an
// agent works, unless they took over), and the control state (agent, needs you) from Orbit. With ?thumb=1 it is the
// thumbnail under the agent's message: frames only, at most one per thumbEvery, no input, no control.
func (s *Service) live(w http.ResponseWriter, r *http.Request) {
	if rejection := httpx.WebSocketUpgradeRejection(r); rejection != "" {
		httpx.PlainText(w, httpx.WebSocketUpgradeStatus(rejection), rejection)
		return
	}
	current := s.auth.Request(r)
	if current == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), liveLife)
	defer cancel()
	if agentSession, err := s.isAgentSession(ctx, current.ID); err != nil || agentSession {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	user := current.User.ID
	socket, err := upgrader.Upgrade(w, r, httpx.UpgradeHeader(w))
	if err != nil {
		return
	}
	defer socket.Close()
	viewer := &clientViewer{conn: socket}
	fail := func(text string) {
		data, _ := json.Marshal(map[string]any{"type": "error", "text": text})
		_ = viewer.write(websocket.TextMessage, data)
		_ = viewer.write(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	}
	allowed, why, err := s.Access(ctx, user)
	if err != nil || !allowed {
		fail(nonEmpty(why, "The cloud browser is not available."))
		return
	}
	if _, err := s.Start(ctx, user); err != nil {
		fail(err.Error())
		return
	}
	thumb := r.URL.Query().Get("thumb") == "1"
	upstream, err := s.client.Live(ctx, user.String(), thumb)
	if err != nil {
		fail("The cloud browser host does not answer.")
		return
	}
	defer upstream.Close()
	if thumb {
		thumbnail(ctx, viewer, upstream)
		return
	}
	p := s.person(user)
	s.mu.Lock()
	p.viewers[viewer] = struct{}{}
	status, _ := json.Marshal(s.statusLocked(p))
	s.mu.Unlock()
	defer func() {
		// the owner left: with no live view open, nobody can hold control, so the agent may go on
		s.mu.Lock()
		delete(p.viewers, viewer)
		released := len(p.viewers) == 0 && p.taken
		if released {
			p.taken = false
		}
		s.mu.Unlock()
		if released {
			s.broadcast(user)
		}
	}()
	_ = viewer.write(websocket.TextMessage, status)
	var frames *pacer
	if _, cookie, _ := s.auth.Mode().Credential(r.Header); !cookie {
		frames = pace(ctx, viewer, appFrameEvery)
	}
	var upstreamMu sync.Mutex
	// the owner's tab in front is the agent's (until the first state says otherwise: as before, blocked)
	var onAgentTab atomic.Bool
	onAgentTab.Store(true)
	go func() {
		defer socket.Close()
		for {
			kind, data, err := upstream.ReadMessage()
			if err != nil {
				return
			}
			if kind == websocket.BinaryMessage && frames != nil {
				frames.frame(data)
				continue
			}
			if kind == websocket.TextMessage {
				if front, ok := frontIsAgentTab(data); ok {
					onAgentTab.Store(front)
				}
			}
			if viewer.write(kind, data) != nil {
				return
			}
		}
	}()
	go func() {
		<-ctx.Done()
		socket.Close()
	}()
	socket.SetReadLimit(64 << 10)
	for {
		kind, data, err := socket.ReadMessage()
		if err != nil || kind != websocket.TextMessage {
			if err != nil {
				return
			}
			continue
		}
		var message struct {
			T      string `json:"t"`
			Action string `json:"action"`
		}
		if json.Unmarshal(data, &message) != nil {
			continue
		}
		if message.T == "control" {
			_ = s.Control(user, message.Action)
			continue
		}
		if status := s.status(user); !OwnerInputPasses(message.T, status.Agent != nil, status.Taken, onAgentTab.Load()) {
			// an agent works in the tab in front: the owner takes over first (the live view says so)
			continue
		}
		upstreamMu.Lock()
		_ = upstream.SetWriteDeadline(time.Now().Add(10 * time.Second))
		err = upstream.WriteMessage(websocket.TextMessage, data)
		upstreamMu.Unlock()
		if err != nil {
			return
		}
	}
}

// OwnerInputPasses says whether the owner's live input goes to the browser: always while no agent works or after
// Take over; while an agent works, tab actions (switch, new, close) and anything in the owner's own tabs, never input
// to the agent's tab (2026-12-24: the owner uses another tab while the agent works in its own).
func OwnerInputPasses(kind string, agentWorks, taken, onAgentTab bool) bool {
	return !agentWorks || taken || kind == "tab" || !onAgentTab
}

// frontIsAgentTab reads a host state message: whether the tab in front of the owner's live view is the agent's.
func frontIsAgentTab(data []byte) (bool, bool) {
	var state struct {
		Type string          `json:"type"`
		Tabs []host.TabState `json:"tabs"`
	}
	if json.Unmarshal(data, &state) != nil || state.Type != "state" {
		return false, false
	}
	for _, t := range state.Tabs {
		if t.Active {
			return t.Agent, true
		}
	}
	return false, true
}

// thumbEvery: the thumbnail's frame rate (the newest frame, at most this often; less data on a phone).
const thumbEvery = 2 * time.Second

// appFrameEvery: the full live view's frame rate in the iPhone app (a bearer session; the web has the cookie). The
// app turns each frame into an image on its one JS thread (~25 ms for a full frame): the host's ~12 a second take a
// third of that thread, and ~30 (before the host's ack fix) left the screen on "Starting…" (2026-12-22).
const appFrameEvery = 200 * time.Millisecond

// thumbnail passes the host's newest frame to the socket at most once per thumbEvery, until either side closes.
// The client's messages are read and dropped (a thumbnail never types or clicks).
func thumbnail(ctx context.Context, viewer *clientViewer, upstream *websocket.Conn) {
	go func() {
		for {
			if _, _, err := viewer.conn.ReadMessage(); err != nil {
				upstream.Close()
				return
			}
		}
	}()
	go func() {
		<-ctx.Done()
		upstream.Close()
	}()
	frames := pace(ctx, viewer, thumbEvery)
	for {
		kind, data, err := upstream.ReadMessage()
		if err != nil {
			return
		}
		if kind == websocket.BinaryMessage {
			frames.frame(data)
		}
	}
}

// pacer passes a viewer only the newest frame, at once and then at most one per its interval; the frames in between
// are dropped. The last frame always goes out (a page that stopped changing still shows its newest picture).
type pacer struct {
	mu     sync.Mutex
	newest []byte
	wake   chan struct{}
}

// pace starts a pacer that writes to viewer until ctx ends or a write fails.
func pace(ctx context.Context, viewer *clientViewer, every time.Duration) *pacer {
	p := &pacer{wake: make(chan struct{}, 1)}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-p.wake:
			}
			p.mu.Lock()
			frame := p.newest
			p.newest = nil
			p.mu.Unlock()
			if frame != nil && viewer.write(websocket.BinaryMessage, frame) != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
			}
		}
	}()
	return p
}

func (p *pacer) frame(jpeg []byte) {
	p.mu.Lock()
	p.newest = jpeg
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func nonEmpty(text, fallback string) string {
	if text == "" {
		return fallback
	}
	return text
}

// Infos is every running browser (tests and the admin view).
func (s *Service) Infos(ctx context.Context) ([]host.Info, error) {
	if s.client == nil {
		return nil, nil
	}
	return s.client.List(ctx)
}
