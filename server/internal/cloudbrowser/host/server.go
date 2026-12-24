package host

// server.go: the host's manager and its API for Orbit (HTTP over a Unix socket; only the peer uids in
// Config.AllowUIDs may connect). The manager starts a person's browser with the profile key Orbit sends, keeps at
// most Orbit's maximum of browsers (a new start stops the one idle the longest, if it has been idle 2 minutes),
// stops a browser after its idle time, and seals the profile at every stop (also at a crash and at shutdown).

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

// Config is the host's setup (the command's options).
type Config struct {
	StateDir  string
	Chrome    string
	Bwrap     string
	Self      string
	UserAgent string
	// TestAllow: non-public host:port pairs the proxy lets through (e2e tests only).
	TestAllow []string
	// AllowUIDs may call the API (Orbit's uid, root); empty: anyone who can open the socket.
	AllowUIDs []uint32
	// NoChromeSandbox: Chromium without its own sandbox (tests that run as root only; bwrap still isolates it).
	NoChromeSandbox bool
}

// StartRequest is Orbit's start of a person's browser.
type StartRequest struct {
	// Key is the person's profile key (ProfileKey), base64.
	Key           string `json:"key"`
	MaxConcurrent int    `json:"max_concurrent"`
	Limits
}

var (
	ErrBusy       = errors.New("All cloud browsers are in use. Try again in a few minutes.")
	ErrNotRunning = errors.New("The cloud browser is not running.")
	userPattern   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// idleEvict: a browser idle this long gives its place to a new start. idleUnit is a minute of the idle limit
// (tests make it shorter); idleTick is how often the idle check runs.
var (
	idleEvict = 2 * time.Minute
	idleUnit  = time.Minute
	idleTick  = 15 * time.Second
)

// Manager runs the browsers of this host.
type Manager struct {
	cfg      Config
	cg       *cgroups
	mu       sync.Mutex
	browsers map[string]*Browser
	// starting: a start in progress per user; a second start waits for it
	starting map[string]chan struct{}
}

// NewManager prepares the state folders. Plain profiles left by a crash are removed: without the key they cannot
// be sealed, and plain data must not stay at rest.
func NewManager(cfg Config, useCgroups bool) (*Manager, error) {
	for _, dir := range []string{cfg.StateDir, filepath.Join(cfg.StateDir, "profiles"), filepath.Join(cfg.StateDir, "run")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	if entries, err := os.ReadDir(filepath.Join(cfg.StateDir, "run")); err == nil {
		for _, entry := range entries {
			slog.Warn("cloud browser: removing a plain profile left by a crash", "user", entry.Name())
			_ = os.RemoveAll(filepath.Join(cfg.StateDir, "run", entry.Name()))
		}
	}
	m := &Manager{cfg: cfg, browsers: map[string]*Browser{}, starting: map[string]chan struct{}{}}
	if useCgroups {
		cg, err := setupCgroups()
		if err != nil {
			slog.Warn("cloud browser: no per-browser limits", "error", err.Error())
		} else {
			m.cg = cg
		}
	}
	return m, nil
}

// Get is a running browser.
func (m *Manager) Get(user string) *Browser {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.browsers[user]
}

func (m *Manager) sealedPath(user string) string {
	return filepath.Join(m.cfg.StateDir, "profiles", user+".sealed")
}

// Start starts a person's browser, or returns the running one (with the new limits).
func (m *Manager) Start(ctx context.Context, user string, request StartRequest) (*Browser, error) {
	if !userPattern.MatchString(user) {
		return nil, errors.New("bad user id")
	}
	rawKey, err := base64.StdEncoding.DecodeString(request.Key)
	if err != nil || len(rawKey) != 32 {
		return nil, errors.New("bad profile key")
	}
	request.MemoryMB = min(max(request.MemoryMB, 256), 8192)
	request.IdleMinutes = min(max(request.IdleMinutes, 1), 240)
	if request.MaxConcurrent == 0 {
		request.MaxConcurrent = 3
	}
	request.MaxConcurrent = min(max(request.MaxConcurrent, 1), 20)
	m.mu.Lock()
	for {
		// an ended browser (its profile already sealed) would leave the map a moment later: start a new one
		if b := m.browsers[user]; b != nil && b.hasEnded() {
			delete(m.browsers, user)
		}
		if b := m.browsers[user]; b != nil {
			b.mu.Lock()
			b.limits = request.Limits
			b.activity = time.Now()
			b.mu.Unlock()
			m.mu.Unlock()
			return b, nil
		}
		wait := m.starting[user]
		if wait == nil {
			break
		}
		// the same person's browser is starting (the live view and an agent at once): wait for it
		m.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		m.mu.Lock()
	}
	var evict *Browser
	if len(m.browsers)+len(m.starting) >= request.MaxConcurrent {
		for _, b := range m.browsers {
			if b.Busy() || time.Since(b.Activity()) < idleEvict {
				continue
			}
			if evict == nil || b.Activity().Before(evict.Activity()) {
				evict = b
			}
		}
		if evict == nil {
			m.mu.Unlock()
			return nil, ErrBusy
		}
	}
	done := make(chan struct{})
	m.starting[user] = done
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.starting, user)
		m.mu.Unlock()
		close(done)
	}()
	if evict != nil {
		evict.shutdown("evicted", true)
	}
	var key [32]byte
	copy(key[:], rawKey)
	b, err := m.launch(ctx, user, key, request.Limits)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.browsers[user] = b
	m.mu.Unlock()
	go func() {
		<-b.ended
		m.mu.Lock()
		if m.browsers[user] == b {
			delete(m.browsers, user)
		}
		m.mu.Unlock()
	}()
	return b, nil
}

func (m *Manager) launch(ctx context.Context, user string, key [32]byte, limits Limits) (*Browser, error) {
	runDir := filepath.Join(m.cfg.StateDir, "run", user)
	_ = os.RemoveAll(runDir)
	for _, dir := range []string{runDir, filepath.Join(runDir, "profile"), filepath.Join(runDir, "downloads"),
		filepath.Join(runDir, "uploads")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return nil, err
		}
	}
	b := &Browser{User: user, Started: time.Now(), limits: limits, profileKey: key, dir: runDir, sealed: m.sealedPath(user),
		activity: time.Now(), viewers: map[*Viewer]struct{}{}, downloads: map[string]*download{},
		attached: map[string]chan struct{}{}, ended: make(chan struct{}), proxy: &Proxy{TestAllow: m.cfg.TestAllow}}
	fail := func(err error) (*Browser, error) {
		b.cleanup(false)
		return nil, err
	}
	if err := openProfile(b.sealed, runDir, user, &b.profileKey); err != nil {
		_ = os.RemoveAll(runDir)
		return nil, err
	}
	// downloads kept in the profile
	if entries, err := os.ReadDir(filepath.Join(runDir, "downloads")); err == nil {
		for _, entry := range entries {
			if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
				b.downloads["kept:"+entry.Name()] = &download{name: entry.Name(), state: "completed",
					received: info.Size(), path: filepath.Join(runDir, "downloads", entry.Name())}
			}
		}
	}
	listener, err := net.Listen("unix", filepath.Join(runDir, "proxy.sock"))
	if err != nil {
		return fail(err)
	}
	b.proxyLn = listener
	go b.proxy.Serve(context.Background(), listener)
	if m.cg != nil {
		dir, err := m.cg.child("b-"+user, limits.MemoryMB<<20)
		if err != nil {
			return fail(fmt.Errorf("cgroup: %w", err))
		}
		b.cgroup = dir
		b.cgroupRemove = m.cg.remove
	}
	l := launch{bwrap: m.cfg.Bwrap, chrome: m.cfg.Chrome, self: m.cfg.Self, runDir: runDir,
		userAgent: m.cfg.UserAgent, cgroup: b.cgroup, noSandbox: m.cfg.NoChromeSandbox}
	proc, err := l.start()
	if err != nil {
		return fail(fmt.Errorf("start: %w", err))
	}
	b.proc = proc
	b.cdp = newCDP(proc.writer, proc.reader)
	ready, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := b.cdp.call(ready, "", "Browser.getVersion", nil, nil); err != nil {
		tail := ""
		if log, ok := proc.cmd.Stderr.(*chromeLog); ok {
			log.mu.Lock()
			tail = string(log.tail)
			log.mu.Unlock()
		}
		slog.Warn("cloud browser: did not start", "user", user, "error", err.Error(), "log", tail)
		return fail(errors.New("the browser did not start"))
	}
	if err := b.init(ready); err != nil {
		return fail(err)
	}
	b.restoreSession(ready)
	// the idle time counts from when the browser is ready
	b.touch()
	go func() {
		<-proc.done
		b.shutdown("ended", true)
	}()
	b.logf("started")
	return b, nil
}

// shutdown stops the browser once: Chromium closes, the profile is sealed (save), the plain copy and the cgroup go,
// the viewers learn why.
func (b *Browser) shutdown(reason string, save bool) {
	b.mu.Lock()
	if b.closing {
		b.mu.Unlock()
		<-b.ended
		return
	}
	b.closing = true
	b.reason = reason
	b.mu.Unlock()
	if b.cdp != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if save {
			b.saveSession(ctx)
		}
		_ = b.cdp.call(ctx, "", "Browser.close", nil, nil)
		cancel()
	}
	if b.proc != nil {
		select {
		case <-b.proc.done:
		case <-time.After(10 * time.Second):
			b.proc.kill()
			<-b.proc.done
		}
		b.proc.writer.Close()
		b.proc.reader.Close()
	}
	b.cleanup(save)
	b.logf("stopped", "reason", reason)
}

func (b *Browser) cleanup(save bool) {
	if b.proxyLn != nil {
		b.proxyLn.Close()
	}
	if save {
		if size, err := sealProfile(b.dir, b.sealed, b.User, &b.profileKey); err != nil {
			slog.Warn("cloud browser: profile not saved", "user", b.User, "error", err.Error())
		} else {
			b.logf("profile sealed", "bytes", size)
		}
	}
	_ = os.RemoveAll(b.dir)
	if b.cgroup != "" && b.cgroupRemove != nil {
		_ = b.cgroupRemove(b.cgroup)
	}
	b.profileKey = [32]byte{}
	b.mu.Lock()
	message, _ := json.Marshal(map[string]any{"type": "stopped", "reason": b.reason})
	for viewer := range b.viewers {
		viewer.text(message)
		viewer.close()
	}
	b.viewers = map[*Viewer]struct{}{}
	b.mu.Unlock()
	select {
	case <-b.ended:
	default:
		close(b.ended)
	}
}

func (b *Browser) hasEnded() bool {
	select {
	case <-b.ended:
		return true
	default:
		return false
	}
}

// Stop stops a person's browser and seals its profile.
func (m *Manager) Stop(user, reason string) {
	if b := m.Get(user); b != nil {
		b.shutdown(reason, true)
	}
}

// Clear stops the browser without saving and deletes the sealed profile.
func (m *Manager) Clear(user string) error {
	if !userPattern.MatchString(user) {
		return errors.New("bad user id")
	}
	if b := m.Get(user); b != nil {
		b.shutdown("cleared", false)
	}
	err := os.Remove(m.sealedPath(user))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// StopAll stops every browser (the host's shutdown).
func (m *Manager) StopAll(reason string) {
	m.mu.Lock()
	list := make([]*Browser, 0, len(m.browsers))
	for _, b := range m.browsers {
		list = append(list, b)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, b := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.shutdown(reason, true)
		}()
	}
	wg.Wait()
}

// RunIdle stops browsers that were idle longer than their limit.
func (m *Manager) RunIdle(ctx context.Context) {
	ticker := time.NewTicker(idleTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		m.mu.Lock()
		idle := []*Browser{}
		for _, b := range m.browsers {
			b.mu.Lock()
			limit := time.Duration(b.limits.IdleMinutes) * idleUnit
			if !b.agent && time.Since(b.activity) >= limit {
				idle = append(idle, b)
			}
			b.mu.Unlock()
		}
		m.mu.Unlock()
		for _, b := range idle {
			go b.shutdown("idle", true)
		}
	}
}

// Info is a browser's status for Orbit (the person's page and Admin → Cloud browser).
type Info struct {
	User         string `json:"user"`
	Running      bool   `json:"running"`
	StartedAt    int64  `json:"started_at,omitempty"`
	ActiveAt     int64  `json:"active_at,omitempty"`
	MemoryBytes  int64  `json:"memory_bytes,omitempty"`
	CPUMicros    int64  `json:"cpu_usec,omitempty"`
	NetworkBytes int64  `json:"network_bytes,omitempty"`
	ProfileBytes int64  `json:"profile_bytes"`
	Agent        bool   `json:"agent"`
	State        *State `json:"state,omitempty"`
}

func (m *Manager) info(user string, b *Browser) Info {
	info := Info{User: user}
	if stat, err := os.Stat(m.sealedPath(user)); err == nil {
		info.ProfileBytes = stat.Size()
	}
	if b == nil {
		return info
	}
	state := b.Snapshot()
	info.Running, info.State, info.Agent = true, &state, state.Agent
	info.StartedAt, info.ActiveAt = b.Started.UnixMilli(), b.Activity().UnixMilli()
	info.MemoryBytes, info.CPUMicros = cgroupUsage(b.cgroup)
	info.NetworkBytes = b.proxy.Bytes.Load()
	return info
}

// Handler is the host's API.
func (m *Manager) Handler() http.Handler {
	mux := http.NewServeMux()
	user := func(r *http.Request) (string, bool) {
		value := r.PathValue("user")
		return value, userPattern.MatchString(value)
	}
	reply := func(w http.ResponseWriter, status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	problem := func(w http.ResponseWriter, status int, err error) {
		reply(w, status, map[string]any{"error": err.Error()})
	}
	mux.HandleFunc("GET /v1/browsers", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		users := make([]string, 0, len(m.browsers))
		for name := range m.browsers {
			users = append(users, name)
		}
		m.mu.Unlock()
		slices.Sort(users)
		list := []Info{}
		for _, name := range users {
			list = append(list, m.info(name, m.Get(name)))
		}
		reply(w, http.StatusOK, map[string]any{"browsers": list})
	})
	mux.HandleFunc("GET /v1/browsers/{user}", func(w http.ResponseWriter, r *http.Request) {
		name, ok := user(r)
		if !ok {
			problem(w, http.StatusBadRequest, errors.New("bad user id"))
			return
		}
		reply(w, http.StatusOK, m.info(name, m.Get(name)))
	})
	mux.HandleFunc("POST /v1/browsers/{user}/start", func(w http.ResponseWriter, r *http.Request) {
		name, _ := user(r)
		var request StartRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		b, err := m.Start(r.Context(), name, request)
		switch {
		case errors.Is(err, ErrBusy):
			problem(w, http.StatusConflict, err)
		case err != nil:
			problem(w, http.StatusInternalServerError, err)
		default:
			reply(w, http.StatusOK, m.info(name, b))
		}
	})
	mux.HandleFunc("POST /v1/browsers/{user}/stop", func(w http.ResponseWriter, r *http.Request) {
		name, ok := user(r)
		if ok {
			m.Stop(name, "stopped")
		}
		reply(w, http.StatusOK, map[string]any{})
	})
	mux.HandleFunc("DELETE /v1/browsers/{user}", func(w http.ResponseWriter, r *http.Request) {
		name, _ := user(r)
		if err := m.Clear(name); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		reply(w, http.StatusOK, map[string]any{})
	})
	mux.HandleFunc("POST /v1/browsers/{user}/step", func(w http.ResponseWriter, r *http.Request) {
		name, _ := user(r)
		b := m.Get(name)
		if b == nil {
			problem(w, http.StatusConflict, ErrNotRunning)
			return
		}
		var step Step
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		decoder.UseNumber()
		if err := decoder.Decode(&step); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		step.Args = floats(step.Args)
		reply(w, http.StatusOK, b.Run(r.Context(), step))
	})
	mux.HandleFunc("PUT /v1/browsers/{user}/uploads/{batch}/{index}", func(w http.ResponseWriter, r *http.Request) {
		name, _ := user(r)
		b := m.Get(name)
		if b == nil {
			problem(w, http.StatusConflict, ErrNotRunning)
			return
		}
		index, err := strconv.Atoi(r.PathValue("index"))
		if err != nil {
			problem(w, http.StatusBadRequest, errBadUpload)
			return
		}
		b.touch()
		if err := b.SaveUpload(r.PathValue("batch"), index, r.URL.Query().Get("name"), r.Body); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		reply(w, http.StatusOK, map[string]any{})
	})
	mux.HandleFunc("GET /v1/browsers/{user}/human-check", func(w http.ResponseWriter, r *http.Request) {
		name, _ := user(r)
		b := m.Get(name)
		if b == nil {
			problem(w, http.StatusConflict, ErrNotRunning)
			return
		}
		reply(w, http.StatusOK, map[string]any{"check": b.HumanCheck()})
	})
	mux.HandleFunc("GET /v1/browsers/{user}/live", func(w http.ResponseWriter, r *http.Request) {
		name, _ := user(r)
		b := m.Get(name)
		if b == nil {
			problem(w, http.StatusConflict, ErrNotRunning)
			return
		}
		socket, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		// ?view=agent: the thumbnail under the agent's message (the agent's tab, no input)
		serveViewer(b, socket, r.URL.Query().Get("view") == "agent")
	})
	return mux
}

// floats turns json.Number values into float64, as the steps read them.
func floats(args map[string]any) map[string]any {
	for key, value := range args {
		if number, ok := value.(json.Number); ok {
			parsed, _ := number.Float64()
			args[key] = parsed
		}
	}
	return args
}

// serveViewer is one live socket: frames (binary JPEG) and state (JSON text) out, input (JSON text) in.
func serveViewer(b *Browser, socket *websocket.Conn, agentView bool) {
	defer socket.Close()
	viewer, stop := b.Watch(agentView)
	defer stop()
	socket.SetReadLimit(64 << 10)
	go func() {
		defer viewer.close()
		for {
			kind, data, err := socket.ReadMessage()
			if err != nil {
				return
			}
			if kind != websocket.TextMessage || agentView {
				continue
			}
			var in Input
			if json.Unmarshal(data, &in) != nil {
				continue
			}
			if err := b.HandleInput(in); err != nil && !errors.Is(err, errNoHistory) {
				message, _ := json.Marshal(map[string]any{"type": "error", "text": err.Error()})
				viewer.text(message)
			}
		}
	}()
	write := func(kind int, data []byte) bool {
		_ = socket.SetWriteDeadline(time.Now().Add(20 * time.Second))
		return socket.WriteMessage(kind, data) == nil
	}
	for {
		select {
		case frame := <-viewer.Frames:
			if !write(websocket.BinaryMessage, frame) {
				return
			}
		case text := <-viewer.Texts:
			if !write(websocket.TextMessage, text) {
				return
			}
		case <-viewer.Closed:
			// the last state ("stopped") goes out first
			for {
				select {
				case text := <-viewer.Texts:
					write(websocket.TextMessage, text)
				default:
					_ = socket.WriteControl(websocket.CloseMessage, nil, time.Now().Add(time.Second))
					return
				}
			}
		}
	}
}

// peerListener lets only the allowed uids connect (SO_PEERCRED).
type peerListener struct {
	net.Listener
	allow []uint32
}

func (l peerListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if len(l.allow) == 0 {
			return conn, nil
		}
		unix, ok := conn.(*net.UnixConn)
		if !ok {
			conn.Close()
			continue
		}
		raw, err := unix.SyscallConn()
		if err != nil {
			conn.Close()
			continue
		}
		var cred *syscall.Ucred
		_ = raw.Control(func(fd uintptr) {
			cred, _ = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		})
		if cred == nil || !slices.Contains(l.allow, cred.Uid) {
			slog.Warn("cloud browser: refused a caller", "uid", uidOf(cred))
			conn.Close()
			continue
		}
		return conn, nil
	}
}

func uidOf(cred *syscall.Ucred) int64 {
	if cred == nil {
		return -1
	}
	return int64(cred.Uid)
}

// Serve runs the API on listener until ctx ends, then stops every browser (profiles sealed).
func (m *Manager) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{Handler: m.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go m.RunIdle(ctx)
	go func() {
		<-ctx.Done()
		m.StopAll("host stopped")
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	err := server.Serve(peerListener{Listener: listener, allow: m.cfg.AllowUIDs})
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// ChromeUserAgent is Chromium's user agent without "Headless" (sites refuse a headless browser), from its version.
func ChromeUserAgent(chrome string) string {
	out, err := exec.Command(chrome, "--version").Output()
	version := "153"
	if err == nil {
		for _, field := range strings.Fields(string(out)) {
			if major, _, ok := strings.Cut(field, "."); ok && major != "" && strings.Trim(major, "0123456789") == "" {
				version = major
				break
			}
		}
	}
	return "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + version +
		".0.0.0 Safari/537.36"
}
