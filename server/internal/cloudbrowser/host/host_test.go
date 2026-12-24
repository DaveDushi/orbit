package host

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary be the sandbox's `orbit cloud-browser-sandbox` (the Chromium test starts it in bwrap).
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "cloud-browser-sandbox" {
		args := os.Args[2:]
		proxy := "/run/proxy.sock"
		if len(args) >= 2 && args[0] == "--proxy-socket" {
			proxy, args = args[1], args[2:]
		}
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		os.Exit(RunSandbox(proxy, args))
	}
	os.Exit(m.Run())
}

type fakeResolver map[string][]netip.Addr

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if found, ok := f[host]; ok {
		return found, nil
	}
	return nil, errors.New("no such host")
}

func TestProxyRefusesEveryInternalAddress(t *testing.T) {
	addr := netip.MustParseAddr
	proxy := &Proxy{Resolver: fakeResolver{
		"public.example":   {addr("93.184.216.34")},
		"rebind.example":   {addr("127.0.0.1")},
		"mixed.example":    {addr("93.184.216.34"), addr("10.0.0.5")},
		"metadata.example": {addr("169.254.169.254")},
		"v6local.example":  {addr("fd00::1")},
		"mapped.example":   {addr("::ffff:127.0.0.1")},
	}}
	ctx := context.Background()
	refused := []struct {
		host string
		port uint16
	}{
		{"127.0.0.1", 8080}, {"localhost", 8080}, {"10.42.0.42", 8000}, {"172.17.0.1", 15432}, {"192.168.1.1", 80},
		{"169.254.169.254", 80}, {"100.64.0.1", 80}, {"0.0.0.0", 80}, {"::1", 80}, {"fe80::1", 80}, {"fc00::1", 80},
		{"224.0.0.1", 80}, {"255.255.255.255", 80}, {"rebind.example", 443}, {"mixed.example", 443},
		{"metadata.example", 80}, {"v6local.example", 443}, {"mapped.example", 443}, {"public.example", 25},
		{"public.example", 587}, {"", 443}, {"public.example", 0},
	}
	for _, target := range refused {
		if got, err := proxy.CheckTarget(ctx, target.host, target.port); err == nil {
			t.Errorf("%s:%d allowed (%s)", target.host, target.port, got)
		}
	}
	got, err := proxy.CheckTarget(ctx, "public.example", 443)
	if err != nil || got != netip.MustParseAddrPort("93.184.216.34:443") {
		t.Fatalf("public site: %v %v", got, err)
	}
	if _, err := proxy.CheckTarget(ctx, "93.184.216.34", 8443); err != nil {
		t.Fatalf("public address: %v", err)
	}
	// only the exact pair of an e2e test
	proxy.TestAllow = []string{"127.0.0.1:4567"}
	if _, err := proxy.CheckTarget(ctx, "127.0.0.1", 4567); err != nil {
		t.Fatalf("test pair: %v", err)
	}
	if _, err := proxy.CheckTarget(ctx, "127.0.0.1", 4568); err == nil {
		t.Fatal("another port of the test host was allowed")
	}
}

// The proxy on its Unix socket: CONNECT and plain HTTP to a VM-internal server are refused with 403; the same
// server as an e2e test pair goes through.
func TestProxyEndToEnd(t *testing.T) {
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "secret internal page")
	}))
	defer internal.Close()
	socket := filepath.Join(t.TempDir(), "proxy.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	proxy := &Proxy{}
	go proxy.Serve(context.Background(), listener)
	target := strings.TrimPrefix(internal.URL, "http://")
	ask := func(request string) string {
		conn, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = io.WriteString(conn, request)
		data, _ := io.ReadAll(bufio.NewReader(conn))
		return string(data)
	}
	connect := ask("CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n")
	if !strings.HasPrefix(connect, "HTTP/1.1 403") {
		t.Fatalf("CONNECT to an internal server: %q", connect)
	}
	get := ask("GET " + internal.URL + "/ HTTP/1.1\r\nHost: " + target + "\r\n\r\n")
	if !strings.HasPrefix(get, "HTTP/1.1 403") || strings.Contains(get, "secret") {
		t.Fatalf("GET of an internal server: %q", get)
	}
	if origin := ask("GET / HTTP/1.1\r\nHost: " + target + "\r\n\r\n"); !strings.HasPrefix(origin, "HTTP/1.1 400") {
		t.Fatalf("origin-form request: %q", origin)
	}
	proxy.TestAllow = []string{target}
	allowed := ask("GET " + internal.URL + "/ HTTP/1.1\r\nHost: " + target + "\r\n\r\n")
	if !strings.Contains(allowed, "secret internal page") {
		t.Fatalf("allowed test pair: %q", allowed)
	}
}

func randomKey(t *testing.T) [32]byte {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	return key
}

// A sealed profile holds no plain text, opens only with its key and user, and skips caches, locks and links.
func TestProfileSealedAtRest(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, text string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("profile/Default/Cookies", "sessionid=VERY-SECRET-COOKIE-VALUE")
	write("profile/Default/Local Storage/leveldb/000003.log", "token=LOCAL-STORAGE-SECRET")
	write("profile/Default/Cache/Cache_Data/data_0", "cached bytes")
	write("downloads/report.csv", "a,b\n1,2\n")
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "profile", "SingletonLock")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/shadow", filepath.Join(dir, "profile", "link")); err != nil {
		t.Fatal(err)
	}
	key := randomKey(t)
	user := "11111111-2222-3333-4444-555555555555"
	sealed := filepath.Join(t.TempDir(), user+".sealed")
	if _, err := sealProfile(dir, sealed, user, &key); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(sealed)
	if err != nil {
		t.Fatal(err)
	}
	for _, plain := range []string{"VERY-SECRET", "LOCAL-STORAGE", "Cookies", "report.csv"} {
		if strings.Contains(string(raw), plain) {
			t.Fatalf("the sealed file shows %q", plain)
		}
	}
	other := randomKey(t)
	if err := openProfile(sealed, t.TempDir(), user, &other); err == nil {
		t.Fatal("another key opened the profile")
	}
	if err := openProfile(sealed, t.TempDir(), "99999999-2222-3333-4444-555555555555", &key); err == nil {
		t.Fatal("another user's name opened the profile")
	}
	restored := t.TempDir()
	if err := openProfile(sealed, restored, user, &key); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(restored, "profile/Default/Cookies")); string(data) != "sessionid=VERY-SECRET-COOKIE-VALUE" {
		t.Fatalf("cookies: %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(restored, "downloads/report.csv")); string(data) != "a,b\n1,2\n" {
		t.Fatalf("download: %q", data)
	}
	for _, gone := range []string{"profile/Default/Cache", "profile/SingletonLock", "profile/link"} {
		if _, err := os.Lstat(filepath.Join(restored, gone)); err == nil {
			t.Fatalf("%s was kept", gone)
		}
	}
	// a missing file is an empty profile
	if err := openProfile(filepath.Join(t.TempDir(), "none.sealed"), t.TempDir(), user, &key); err != nil {
		t.Fatal(err)
	}
}

func TestUnpackRefusesPathsOutside(t *testing.T) {
	for _, name := range []string{"../escape", "/etc/cron.d/x", "a/../../escape"} {
		packed := packedWith(t, name)
		if err := unpackProfile(packed, t.TempDir()); err == nil {
			t.Errorf("%q was unpacked", name)
		}
	}
}

func TestProfileKeyPerUser(t *testing.T) {
	app := randomKey(t)
	a, b := ProfileKey(&app, "user-a"), ProfileKey(&app, "user-b")
	if a == b || a != ProfileKey(&app, "user-a") {
		t.Fatal("profile keys must differ per user and stay the same for one user")
	}
}

func TestAgentDialogAnswers(t *testing.T) {
	text := "Bob"
	cases := []struct {
		dialog dialogInfo
		armed  *armedDialog
		accept bool
		answer string
	}{
		{dialogInfo{Type: "alert"}, nil, true, ""},
		{dialogInfo{Type: "confirm"}, nil, false, ""},
		{dialogInfo{Type: "confirm"}, &armedDialog{accept: true}, true, ""},
		{dialogInfo{Type: "prompt", Message: "Your name?", DefaultPrompt: "x"}, &armedDialog{accept: true, text: &text}, true, "Bob"},
		{dialogInfo{Type: "prompt", Message: "Enter your password"}, &armedDialog{accept: true, text: &text}, false, ""},
		{dialogInfo{Type: "prompt", Message: "Card number"}, &armedDialog{accept: true, text: &text}, false, ""},
	}
	for _, c := range cases {
		accept, answer, _ := answerForAgent(c.dialog, c.armed)
		if accept != c.accept || answer != c.answer {
			t.Errorf("%+v: %v %q", c.dialog, accept, answer)
		}
	}
}

func TestAddressBarAndFileNames(t *testing.T) {
	for raw, want := range map[string]string{
		"example.com":             "https://example.com",
		"https://example.com/a?b": "https://example.com/a?b",
		"cheap flights to rome":   "https://duckduckgo.com/?q=cheap+flights+to+rome",
		"about:blank":             "about:blank",
	} {
		if got, ok := NormalizeAddress(raw); !ok || got != want {
			t.Errorf("%q: %q", raw, got)
		}
	}
	for _, bad := range []string{"file:///etc/passwd", "chrome://settings", ""} {
		if got, ok := NormalizeAddress(bad); ok {
			t.Errorf("%q opened as %q", bad, got)
		}
	}
	for raw, want := range map[string]string{"../../etc/passwd": "passwd", "a/b/report.pdf": "report.pdf",
		"..": "download", "ok name (1).csv": "ok name (1).csv", `x\..\y.txt`: "y.txt"} {
		if got := safeFileName(raw); got != want {
			t.Errorf("%q: %q", raw, got)
		}
	}
}

// agent.js here is the desktop's assets/agent.js: one page script for both browsers.
func TestAgentScriptMatchesDesktop(t *testing.T) {
	desktop, err := os.ReadFile("../../../../apps/desktop/crates/orbit-desktop/assets/agent.js")
	if err != nil {
		t.Skip("no desktop checkout:", err)
	}
	if string(desktop) != agentJS {
		t.Fatal("server/internal/cloudbrowser/host/agent.js differs from the desktop's assets/agent.js: copy it")
	}
}

func packedWith(t *testing.T, name string) []byte {
	t.Helper()
	var out bytes.Buffer
	zip := gzip.NewWriter(&out)
	archive := tar.NewWriter(zip)
	if err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600, Size: 1}); err != nil {
		t.Fatal(err)
	}
	_, _ = archive.Write([]byte("x"))
	_ = archive.Close()
	_ = zip.Close()
	return out.Bytes()
}

func chromeForTest(t *testing.T) (string, string) {
	t.Helper()
	chrome := os.Getenv("ORBIT_TEST_CHROME")
	if chrome == "" {
		found, _ := filepath.Glob("/opt/orbit-browser/chrome-*/chrome-headless-shell")
		if len(found) > 0 {
			chrome = found[len(found)-1]
		}
	}
	bwrap, err := exec.LookPath("bwrap")
	if chrome == "" || err != nil {
		t.Skip("no Chromium (ORBIT_TEST_CHROME) or bwrap")
	}
	return chrome, bwrap
}

const testPage = `<!doctype html><title>Shop</title>
<form action="/sent"><label>Name <input name="name"></label><label>Password <input type="password" name="pw"></label>
<label>Card number <input name="cardnumber" autocomplete="cc-number"></label><button>Send</button></form>
<a href="https://blocked.example/">Elsewhere</a>`

// A real browser in its sandbox: start, agent steps on a local page, the password and card refusals, the gate,
// limits, idle stop and a restart that keeps the cookies.
func TestBrowserLifecycle(t *testing.T) {
	chrome, bwrap := chromeForTest(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "kept", Value: "yes", MaxAge: 3600, Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "yes", Path: "/"})
			_, _ = io.WriteString(w, testPage)
		case "/sent":
			_, _ = fmt.Fprintf(w, "<title>Sent</title><p>Thanks, %s!</p>", r.URL.Query().Get("name"))
		case "/cookies":
			_, _ = io.WriteString(w, "<title>Cookies</title><pre>"+r.Header.Get("Cookie")+"</pre>")
		}
	}))
	defer site.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	if err := os.Chmod(state, 0o755); err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(Config{StateDir: state, Chrome: chrome, Bwrap: bwrap, Self: self,
		TestAllow: []string{strings.TrimPrefix(site.URL, "http://")}, NoChromeSandbox: os.Geteuid() == 0}, false)
	if err != nil {
		t.Fatal(err)
	}
	key := randomKey(t)
	request := StartRequest{Key: base64.StdEncoding.EncodeToString(key[:]), MaxConcurrent: 1,
		Limits: Limits{MemoryMB: 1024, IdleMinutes: 10}}
	ctx := context.Background()
	user := "11111111-2222-3333-4444-555555555555"
	// the live view and an agent start the same browser at once: one browser, both get it
	other := make(chan *Browser, 1)
	go func() {
		second, _ := manager.Start(ctx, user, request)
		other <- second
	}()
	b, err := manager.Start(ctx, user, request)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll("test end")
	if second := <-other; second != b {
		t.Fatal("two starts made two browsers, or one failed")
	}
	allowed := []string{"127.0.0.1"}
	step := func(tool string, args map[string]any) StepResult {
		t.Helper()
		return b.Run(ctx, Step{Tool: tool, Args: args, Allowed: allowed})
	}
	opened := step("browser_open", map[string]any{"url": site.URL + "/"})
	if opened.Status != "ok" || opened.Title != "Shop" || opened.Frame == "" {
		t.Fatalf("open: %+v", opened.Detail)
	}
	outline := step("browser_snapshot", map[string]any{})
	ref := func(pattern string) string {
		for _, line := range strings.Split(outline.Text, "\n") {
			if strings.Contains(line, pattern) {
				if _, after, ok := strings.Cut(line, "[ref="); ok {
					return strings.TrimSuffix(strings.Fields(after)[0], "]")
				}
			}
		}
		t.Fatalf("no %q in %s", pattern, outline.Text)
		return ""
	}
	for _, field := range []string{`"Password`, `"Card number`} {
		typed := step("browser_type", map[string]any{"ref": ref(field), "text": "hunter2"})
		if typed.Status != "refused" || !strings.Contains(typed.Detail, "agents never type there") {
			t.Fatalf("typing into %s: %+v", field, typed)
		}
	}
	if pressed := step("browser_press", map[string]any{"key": "a"}); pressed.Status != "ok" {
		// the card field has focus after the refused type? agent.js focuses only after the check: nothing focused
		t.Logf("press: %+v", pressed)
	}
	typed := step("browser_type", map[string]any{"ref": ref(`"Name`), "text": "Ann", "submit": true})
	if typed.Status != "ok" || typed.Title != "Sent" {
		t.Fatalf("type + submit: %+v", typed)
	}
	// the gate: a click that leads to a site the run may not use is stopped
	step("browser_back", map[string]any{})
	outline = step("browser_snapshot", map[string]any{})
	clicked := step("browser_click", map[string]any{"ref": ref(`link "Elsewhere`)})
	if clicked.Status != "refused" || !strings.Contains(clicked.Detail, "blocked.example") {
		t.Fatalf("click to another site: %+v", clicked)
	}
	// limits: one browser at a time, and this one is not idle
	if _, err := manager.Start(ctx, "22222222-2222-3333-4444-555555555555", request); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second browser: %v", err)
	}
	// idle stop seals the profile and removes the plain copy
	idleUnit, idleTick = 50*time.Millisecond, 50*time.Millisecond
	defer func() { idleUnit, idleTick = time.Minute, 15*time.Second }()
	b.mu.Lock()
	b.limits.IdleMinutes = 1
	b.mu.Unlock()
	idle, stopIdle := context.WithCancel(ctx)
	idleDone := make(chan struct{})
	go func() {
		manager.RunIdle(idle)
		close(idleDone)
	}()
	select {
	case <-b.Ended():
	case <-time.After(20 * time.Second):
		t.Fatal("the idle browser did not stop")
	}
	stopIdle()
	<-idleDone
	idleUnit, idleTick = time.Minute, 15*time.Second
	if _, err := os.Stat(filepath.Join(state, "run", user)); !os.IsNotExist(err) {
		t.Fatalf("the plain profile stayed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "profiles", user+".sealed")); err != nil {
		t.Fatal(err)
	}
	// started again: the cookies, also the session cookie, are back
	b, err = manager.Start(ctx, user, request)
	if err != nil {
		t.Fatal(err)
	}
	read := b.Run(ctx, Step{Tool: "browser_open", Args: map[string]any{"url": site.URL + "/cookies"}, Allowed: allowed})
	text := b.Run(ctx, Step{Tool: "browser_extract", Args: map[string]any{}, Allowed: allowed})
	if read.Status != "ok" || !strings.Contains(text.Text, "kept=yes") || !strings.Contains(text.Text, "session=yes") {
		t.Fatalf("cookies after the restart: %+v %q", read, text.Text)
	}
	if err := manager.Clear(user); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, "profiles", user+".sealed")); !os.IsNotExist(err) {
		t.Fatal("Clear kept the sealed profile")
	}
}

const loginPage = `<!doctype html><title>Demo login</title>
<form action="/signed-in"><label>User <input name="user" autocomplete="username"></label>
<label>Password <input type="password" name="pw" autocomplete="current-password"></label><button>Sign in</button></form>`

// The owner types a password through the live view (the phone's secure field): the page's focused field says
// "password" (never its value), the text and Enter reach the page, and the secret is in no log and in nothing the
// agent reads (outline, page text).
func TestLiveViewPassword(t *testing.T) {
	chrome, bwrap := chromeForTest(t)
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(previous)
	got := make(chan string, 1)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/signed-in" {
			got <- r.URL.Query().Get("pw")
			_, _ = io.WriteString(w, "<title>Signed in</title><p>Welcome</p>")
			return
		}
		_, _ = io.WriteString(w, loginPage)
	}))
	defer site.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	if err := os.Chmod(state, 0o755); err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(Config{StateDir: state, Chrome: chrome, Bwrap: bwrap, Self: self,
		TestAllow: []string{strings.TrimPrefix(site.URL, "http://")}, NoChromeSandbox: os.Geteuid() == 0}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll("test end")
	key := randomKey(t)
	ctx := context.Background()
	b, err := manager.Start(ctx, "33333333-2222-3333-4444-555555555555", StartRequest{
		Key: base64.StdEncoding.EncodeToString(key[:]), MaxConcurrent: 1, Limits: Limits{MemoryMB: 1024, IdleMinutes: 10}})
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"127.0.0.1"}
	if opened := b.Run(ctx, Step{Tool: "browser_open", Args: map[string]any{"url": site.URL + "/"}, Allowed: allowed}); opened.Status != "ok" {
		t.Fatalf("open: %+v", opened.Detail)
	}
	viewer, stop := b.Watch(false)
	defer stop()
	center := func(selector string) (float64, float64) {
		t.Helper()
		tab, err := b.activeTab(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		var box struct {
			Result struct {
				Value []float64 `json:"value"`
			} `json:"result"`
		}
		expression := `(() => { const r = document.querySelector('` + selector + `').getBoundingClientRect(); return [r.x + r.width / 2, r.y + r.height / 2] })()`
		if err := b.cdp.call(ctx, tab.session, "Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true}, &box); err != nil || len(box.Result.Value) != 2 {
			t.Fatalf("box of %s: %v", selector, err)
		}
		return box.Result.Value[0], box.Result.Value[1]
	}
	tap := func(selector, want string) {
		t.Helper()
		x, y := center(selector)
		for _, kind := range []string{"down", "up"} {
			if err := b.HandleInput(Input{T: "mouse", Type: kind, X: x, Y: y, Button: "left", Buttons: 1, ClickCount: 1}); err != nil {
				t.Fatal(err)
			}
		}
		deadline := time.After(5 * time.Second)
		for {
			select {
			case data := <-viewer.Texts:
				var message State
				if json.Unmarshal(data, &message) == nil && message.Type == "state" && message.Focus == want {
					return
				}
			case <-deadline:
				t.Fatalf("no focus %q after a tap on %s", want, selector)
			}
		}
	}
	const secret = "Zq9-live-view-secret"
	tap(`input[name=user]`, "username")
	_ = b.HandleInput(Input{T: "text", Text: "demo"})
	tap(`input[name=pw]`, "password")
	// typed in two parts (keys, then a paste)
	_ = b.HandleInput(Input{T: "text", Text: secret[:5]})
	_ = b.HandleInput(Input{T: "text", Text: secret[5:]})
	for _, tool := range []string{"browser_snapshot", "browser_extract"} {
		read := b.Run(ctx, Step{Tool: tool, Args: map[string]any{}, Allowed: allowed})
		if strings.Contains(read.Text, secret) || strings.Contains(read.Text, secret[5:]) {
			t.Fatalf("the agent's %s shows the password: %s", tool, read.Text)
		}
	}
	_ = b.HandleInput(Input{T: "key", Type: "down", Key: "Enter", Code: "Enter", KeyCode: 13, Text: "\r"})
	_ = b.HandleInput(Input{T: "key", Type: "up", Key: "Enter", Code: "Enter", KeyCode: 13})
	select {
	case pw := <-got:
		if pw != secret {
			t.Fatalf("the page got %q", pw)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Enter did not submit the form")
	}
	if strings.Contains(logs.String(), secret[5:]) {
		t.Fatalf("the password is in the log:\n%s", logs.String())
	}
}

const movingPage = `<!doctype html><title>Moving</title><style>@keyframes s{to{transform:rotate(360deg)}}
div{width:200px;height:200px;background:linear-gradient(red,blue);animation:s 1s linear infinite}</style><div></div>`

// The live view shows the tab the browser is on: when the agent opens a page in a new tab while someone watches,
// and after a restart that opens the saved tabs again. The cast stayed on the old (still) tab, so the phone got the
// new tab's address but no picture (2026-12-22). Frames stay at about 12 a second (Chrome keeps two in flight).
func TestLiveViewFollowsTheActiveTab(t *testing.T) {
	chrome, bwrap := chromeForTest(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/still" {
			_, _ = io.WriteString(w, "<title>Still</title><p>Nothing moves here.</p>")
			return
		}
		_, _ = io.WriteString(w, movingPage)
	}))
	defer site.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	if err := os.Chmod(state, 0o755); err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(Config{StateDir: state, Chrome: chrome, Bwrap: bwrap, Self: self,
		TestAllow: []string{strings.TrimPrefix(site.URL, "http://")}, NoChromeSandbox: os.Geteuid() == 0}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll("test end")
	key := randomKey(t)
	request := StartRequest{Key: base64.StdEncoding.EncodeToString(key[:]), MaxConcurrent: 1, Limits: Limits{MemoryMB: 1024, IdleMinutes: 10}}
	ctx := context.Background()
	user := "44444444-2222-3333-4444-555555555555"
	allowed := []string{"127.0.0.1"}
	// frames counts the frames a viewer gets in two seconds
	frames := func(viewer *Viewer) int {
		count := 0
		deadline := time.After(2 * time.Second)
		for {
			select {
			case <-viewer.Frames:
				count++
			case <-viewer.Texts:
			case <-deadline:
				return count
			}
		}
	}
	b, err := manager.Start(ctx, user, request)
	if err != nil {
		t.Fatal(err)
	}
	if opened := b.Run(ctx, Step{Tool: "browser_open", Args: map[string]any{"url": site.URL + "/one"}, Allowed: allowed}); opened.Status != "ok" {
		t.Fatalf("open: %+v", opened.Detail)
	}
	// the owner watches the agent's tab (2026-12-24: the live view follows the agent only from an agent's tab)
	for _, tab := range b.Snapshot().Tabs {
		if tab.Agent {
			_ = b.HandleInput(Input{T: "tab", Action: "switch", ID: tab.ID})
		}
	}
	time.Sleep(500 * time.Millisecond)
	viewer, stop := b.Watch(false)
	// the agent opens a page while the owner watches it: a tab with a page stays, the new page gets a new tab
	if opened := b.Run(ctx, Step{Tool: "browser_open", Args: map[string]any{"url": site.URL + "/two"}, Allowed: allowed}); opened.Status != "ok" {
		t.Fatalf("open in a new tab: %+v", opened.Detail)
	}
	if got := frames(viewer); got < 6 || got > 30 {
		t.Fatalf("%d frames in 2 s of a moving page in the agent's new tab, want about 24", got)
	}
	stop()
	manager.Stop(user, "test")
	select {
	case <-b.Ended():
	case <-time.After(20 * time.Second):
		t.Fatal("the browser did not stop")
	}
	// started again and watched; the owner opens a page from the address bar (the browser has no tab yet)
	if b, err = manager.Start(ctx, user, request); err != nil {
		t.Fatal(err)
	}
	viewer, stop = b.Watch(false)
	defer stop()
	if err := b.HandleInput(Input{T: "nav", URL: site.URL + "/three"}); err != nil {
		t.Fatal(err)
	}
	if got := frames(viewer); got < 6 || got > 30 {
		t.Fatalf("%d frames in 2 s after the restart, want about 24", got)
	}
}
