package host

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// patternsPage: the ways sites hide their file fields. Each field sends what it gets to /receive?from=<name>.
const patternsPage = `<!doctype html><title>Patterns</title><style>.link { cursor: pointer; color: blue }</style>
<script>
async function send(from, files) {
  const form = new FormData()
  for (const file of files) form.append('file', file)
  await fetch('/receive?from=' + from, { method: 'POST', body: form })
}
</script>
<h2>Fall</h2>
<div><span class="link" id="trigger">Upload New Images</span><input type="file" id="hidden" multiple accept="image/*" style="display:none"></div>
<label class="link">Choose photos<input type="file" id="wrapped" multiple style="opacity:0;position:absolute;width:0;height:0"></label>
<span class="link" id="maker">Add files</span>
<div class="dropzone" id="zone" style="width:300px;height:80px;border:1px dashed">Drop files here</div>
<p><input type="file" id="one" name="one"></p>
<input type="file" id="offscreen" style="position:absolute;left:-9999px">
<orbit-uploader></orbit-uploader>
<iframe src="/frame" style="width:300px;height:60px"></iframe>
<script>
const hidden = document.getElementById('hidden')
hidden.addEventListener('change', () => send('hidden', hidden.files))
document.getElementById('trigger').addEventListener('click', () => hidden.click())
document.getElementById('wrapped').addEventListener('change', (e) => send('wrapped', e.target.files))
document.getElementById('one').addEventListener('change', (e) => { send('one', e.target.files); e.target.value = '' })
// a field made only on the click, never in the page
document.getElementById('maker').addEventListener('click', () => {
  const input = document.createElement('input')
  input.type = 'file'
  input.multiple = true
  input.addEventListener('change', () => send('made', input.files))
  input.click()
})
const zone = document.getElementById('zone')
zone.addEventListener('dragover', (e) => e.preventDefault())
zone.addEventListener('drop', (e) => { e.preventDefault(); send('zone', e.dataTransfer.files) })
customElements.define('orbit-uploader', class extends HTMLElement {
  connectedCallback() {
    const root = this.attachShadow({ mode: 'open' })
    root.innerHTML = '<input type="file" id="shadow" hidden multiple>'
    root.querySelector('input').addEventListener('change', (e) => send('shadow', e.target.files))
  }
})
</script>`

const framePage = `<!doctype html><input type="file" id="framed" multiple style="visibility:hidden">
<script>document.getElementById('framed').addEventListener('change', async (e) => {
  const form = new FormData()
  for (const file of e.target.files) form.append('file', file)
  await fetch('/receive?from=frame', { method: 'POST', body: form })
})</script>`

// A real browser: hidden file fields are in the outline (with why and their button), and browser_upload works with
// each common pattern: a hidden field and its clickable text, the field itself, a label around a hidden field, a field
// the click only makes, a field in a frame, one in a shadow root, a drop zone without a field, and a one-file field
// that gets 5 files one after the other.
func TestAgentUploadsIntoHiddenFields(t *testing.T) {
	chrome, bwrap := chromeForTest(t)
	var mu sync.Mutex
	received := map[string][]string{}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = io.WriteString(w, patternsPage)
		case "/frame":
			_, _ = io.WriteString(w, framePage)
		case "/receive":
			if err := r.ParseMultipartForm(64 << 20); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			got := []string{}
			for _, header := range r.MultipartForm.File["file"] {
				got = append(got, header.Filename)
			}
			mu.Lock()
			from := r.URL.Query().Get("from")
			received[from] = append(received[from], strings.Join(got, ","))
			mu.Unlock()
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
	user := "11111111-2222-3333-4444-555555555556"
	b, err := manager.Start(ctx, user, StartRequest{Key: base64.StdEncoding.EncodeToString(key[:]), MaxConcurrent: 1,
		Limits: Limits{MemoryMB: 1024, IdleMinutes: 10}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll("test end")
	step := func(tool string, args map[string]any) StepResult {
		t.Helper()
		return b.Run(ctx, Step{Tool: tool, Args: args, Allowed: []string{"127.0.0.1"}})
	}
	if opened := step("browser_open", map[string]any{"url": site.URL + "/"}); opened.Status != "ok" {
		t.Fatalf("open: %+v", opened)
	}
	time.Sleep(300 * time.Millisecond) // the frame
	outline := step("browser_snapshot", map[string]any{}).Text
	line := func(pattern string) string {
		t.Helper()
		for _, line := range strings.Split(outline, "\n") {
			if strings.Contains(line, pattern) {
				return line
			}
		}
		t.Fatalf("no %q in\n%s", pattern, outline)
		return ""
	}
	ref := func(pattern string) string {
		t.Helper()
		_, after, _ := strings.Cut(line(pattern), "[ref=")
		return strings.TrimSuffix(strings.Fields(after)[0], "]")
	}
	// the outline: clickable texts, the drop zone, and every file field with why it is hidden
	for _, want := range []string{`clickable "Upload New Images"`, `clickable "Choose photos"`, `clickable "Add files"`,
		`drop-zone "Drop files here"`, `hidden (display:none) accepts "image/*" multiple near "Upload New Images" (ref=`,
		`hidden (opacity:0) multiple near "Choose photos"`, `hidden (off-screen) one file`, `hidden (hidden attribute) in a shadow root multiple`,
		`hidden (visibility:hidden) in a frame multiple`, `file-field "one" [ref=`} {
		line(want)
	}
	batches := 0
	batch := func(count int) string {
		t.Helper()
		batches++
		id := strings.Repeat(fmt.Sprintf("%x", batches%16), 32)
		for i := range count {
			if err := b.SaveUpload(id, i, fmt.Sprintf("photo-%d.jpg", i+1), strings.NewReader("x")); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	expect := func(from string, want ...string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			mu.Lock()
			got := strings.Join(received[from], " | ")
			mu.Unlock()
			if got == strings.Join(want, " | ") {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s got %q, want %q", from, got, want)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	upload := func(ref string, files int) StepResult {
		t.Helper()
		result := step("browser_upload", map[string]any{"ref": ref, "batch": batch(files)})
		if result.Status != "ok" {
			t.Fatalf("upload to %s: %+v", ref, result)
		}
		return result
	}
	upload(ref(`clickable "Upload New Images"`), 2)
	expect("hidden", "photo-1.jpg,photo-2.jpg")
	upload(ref(`hidden (display:none)`), 1)
	expect("hidden", "photo-1.jpg,photo-2.jpg", "photo-1.jpg")
	upload(ref(`clickable "Choose photos"`), 3)
	expect("wrapped", "photo-1.jpg,photo-2.jpg,photo-3.jpg")
	upload(ref(`clickable "Add files"`), 2)
	expect("made", "photo-1.jpg,photo-2.jpg")
	upload(ref(`in a frame`), 2)
	expect("frame", "photo-1.jpg,photo-2.jpg")
	upload(ref(`in a shadow root`), 2)
	expect("shadow", "photo-1.jpg,photo-2.jpg")
	upload(ref(`drop-zone`), 3)
	expect("zone", "photo-1.jpg,photo-2.jpg,photo-3.jpg")
	// a one-file field: 5 files one after the other, one call
	if result := upload(ref(`file-field "one"`), 5); !strings.Contains(result.Text, "5 file(s)") ||
		!strings.Contains(result.Text, "one after the other") {
		t.Fatalf("one-file field: %+v", result)
	}
	expect("one", "photo-1.jpg", "photo-2.jpg", "photo-3.jpg", "photo-4.jpg", "photo-5.jpg")
}
