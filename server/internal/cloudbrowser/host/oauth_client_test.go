package host

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const (
	fixtureClientID = "123456789012-" + "abcdefghijklmnopqrstuvwxyz012345" + ".apps.googleusercontent.com"
	fixtureSecret   = "GOCSPX" + "-AbCdEfGhIjKlMnOpQrStUvWxYz12"
	otherClientID   = "123456789012-" + "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz" + ".apps.googleusercontent.com"
)

// createdPage mimics Google Cloud's Clients list with the "OAuth client created" dialog over it: the list names
// another client, the dialog shows the new client's ID as text (copy button) and its secret in a read-only field.
const createdPage = `<!doctype html><title>Clients – Google Auth Platform</title>
<main><h1>OAuth 2.0 Client IDs</h1><table><tr><td>Old client</td><td>` + otherClientID + `</td></tr></table></main>
<div class="cdk-overlay-container"><div class="cdk-overlay-pane"><mat-dialog-container role="dialog">
<h2>OAuth client created</h2>
<p>The client ID and secret can always be accessed from Clients in Google Auth Platform.</p>
<div><label>Client ID</label><span class="value">` + fixtureClientID + `</span><button aria-label="Copy Client ID">⧉</button></div>
<div><label for="s">Client secret</label><input id="s" readonly value="` + fixtureSecret + `"><button aria-label="Copy client secret">⧉</button></div>
<button>Download JSON</button><button>OK</button>
</mat-dialog-container></div></div>`

// maskedPage is the client's own page later: the secret shows only its last characters.
const maskedPage = `<!doctype html><title>Client</title><h1>Orbit</h1><p>Client ID ` + fixtureClientID + `</p>
<p>Client secret ****Yz12</p>`

// secretPanel is the client's page after "Add client secret" (Google, 2026-12-29): the client ID in the page, the
// secrets in the "Additional information" side panel, the new one only in its copy button's label.
const secretPanel = `<!doctype html><title>Client</title><h1>Client ID for Web application</h1>
<p>Client ID</p><p>` + fixtureClientID + `</p>
<aside class="cdk-overlay-pane"><h2>Additional information</h2><h3>Client secrets</h3>
<div><span>****Yz12</span><button aria-label="Copy to clipboard: ` + fixtureSecret + `">⧉</button></div>
<div><span>****old1</span><button>Disable client secret</button></div></aside>`

// A real browser: browser_save_oauth_client reads the dialog's client (not the list's) for Orbit only, the outline
// and the page's text hide the secret, a screenshot masks it, and a masked secret or another site is refused.
func TestAgentReadsNewOAuthClient(t *testing.T) {
	chrome, bwrap := chromeForTest(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = io.WriteString(w, createdPage)
		case "/masked":
			_, _ = io.WriteString(w, maskedPage)
		case "/panel":
			_, _ = io.WriteString(w, secretPanel)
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
	ctx := context.Background()
	b, err := manager.Start(ctx, "11111111-2222-3333-4444-555555555557", StartRequest{
		Key: base64.StdEncoding.EncodeToString(key[:]), MaxConcurrent: 1, Limits: Limits{MemoryMB: 1024, IdleMinutes: 10}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll("test end")
	step := func(tool string, args map[string]any) StepResult {
		t.Helper()
		return b.Run(ctx, Step{Tool: tool, Args: args, Allowed: []string{"127.0.0.1"}})
	}
	recipe := func(hosts ...string) map[string]any {
		return map[string]any{"provider": "google", "hosts": hosts,
			"client_id_pattern": `[0-9]{6,20}-[a-z0-9]{16,40}\.apps\.googleusercontent\.com`,
			"secret_pattern":    `GOCSPX-[A-Za-z0-9_-]{20,48}`}
	}
	if opened := step("browser_open", map[string]any{"url": site.URL + "/"}); opened.Status != "ok" {
		t.Fatalf("open: %+v", opened)
	}
	for _, tool := range []string{"browser_snapshot", "browser_extract"} {
		read := step(tool, map[string]any{})
		if read.Status != "ok" || strings.Contains(read.Text, "GOCSPX") ||
			(tool == "browser_snapshot" && !strings.Contains(read.Text, "[client secret hidden]")) {
			t.Fatalf("%s shows the secret or no hint: %+v", tool, read)
		}
	}
	saved := step("browser_save_oauth_client", recipe("127.0.0.1"))
	if saved.Status != "ok" || saved.Capture == nil || saved.Capture.ClientID != fixtureClientID ||
		saved.Capture.ClientSecret != fixtureSecret || strings.Contains(saved.Text, "GOCSPX") {
		t.Fatalf("capture: %+v", saved)
	}
	// a screenshot: the secret's field and text show discs while the picture is taken
	tab, err := b.agentTabFor(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	masked, err := b.op(ctx, tab, "mask", nil)
	if err != nil || masked["masked"].(float64) < 1 {
		t.Fatalf("mask: %v %v", masked, err)
	}
	if _, err := b.op(ctx, tab, "unmask", nil); err != nil {
		t.Fatal(err)
	}
	if shot := step("browser_screenshot", map[string]any{}); shot.Status != "ok" || shot.Image == "" {
		t.Fatalf("screenshot: %+v", shot)
	}
	// only on the provider's console
	if other := step("browser_save_oauth_client", recipe("console.cloud.google.com")); other.Status == "ok" ||
		other.Capture != nil {
		t.Fatalf("another site: %+v", other)
	}
	// a new secret in the client's side panel, only in a copy button's label
	if opened := step("browser_navigate", map[string]any{"url": site.URL + "/panel"}); opened.Status != "ok" {
		t.Fatalf("navigate: %+v", opened)
	}
	if read := step("browser_snapshot", map[string]any{}); strings.Contains(read.Text, "GOCSPX") {
		t.Fatalf("panel outline shows the secret: %+v", read)
	}
	if panel := step("browser_save_oauth_client", recipe("127.0.0.1")); panel.Status != "ok" || panel.Capture == nil ||
		panel.Capture.ClientID != fixtureClientID || panel.Capture.ClientSecret != fixtureSecret {
		t.Fatalf("panel capture: %+v", panel)
	}
	if opened := step("browser_navigate", map[string]any{"url": site.URL + "/masked"}); opened.Status != "ok" {
		t.Fatalf("navigate: %+v", opened)
	}
	if later := step("browser_save_oauth_client", recipe("127.0.0.1")); later.Status == "ok" ||
		!strings.Contains(later.Detail, "no whole client secret") {
		t.Fatalf("masked secret: %+v", later)
	}
}
