package host

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// uploadPage: a multi-file field that sends its files at once (as a listing's photo field does), a one-file field,
// and an upload button that opens the chooser of a hidden field.
const uploadPage = `<!doctype html><title>Listing</title>
<label>Photos <input type="file" id="photos" multiple accept="image/*"></label>
<label>Manual <input type="file" id="manual"></label>
<button id="add" type="button">Add photos</button><input type="file" id="hidden" multiple style="display:none">
<button type="button">Nothing</button><p id="state">waiting</p>
<script>
async function send(input) {
  const form = new FormData()
  for (const file of input.files) form.append('file', file)
  const answer = await fetch('/receive', { method: 'POST', body: form })
  document.title = document.getElementById('state').textContent = 'Got ' + (await answer.text())
}
document.getElementById('photos').addEventListener('change', (e) => send(e.target))
document.getElementById('hidden').addEventListener('change', (e) => send(e.target))
document.getElementById('add').addEventListener('click', () => document.getElementById('hidden').click())
</script>`

// A real browser in its sandbox gets an agent's batch: 45 files into a multi-file field, which the page sends to its
// server whole; the page's upload button (a hidden field's chooser); a one-file field takes two files one by one; the host's
// limits on names, batches and sizes; uploads never go into the sealed profile.
func TestAgentUploadsIntoFileFields(t *testing.T) {
	chrome, bwrap := chromeForTest(t)
	var mu sync.Mutex
	received := [][]string{}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = io.WriteString(w, uploadPage)
		case "/receive":
			if err := r.ParseMultipartForm(64 << 20); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			got := []string{}
			for _, header := range r.MultipartForm.File["file"] {
				file, _ := header.Open()
				data, _ := io.ReadAll(file)
				file.Close()
				got = append(got, header.Filename+"="+string(data))
			}
			mu.Lock()
			received = append(received, got)
			mu.Unlock()
			_, _ = fmt.Fprint(w, len(got))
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
	user := "11111111-2222-3333-4444-555555555555"
	b, err := manager.Start(ctx, user, StartRequest{Key: base64.StdEncoding.EncodeToString(key[:]), MaxConcurrent: 1,
		Limits: Limits{MemoryMB: 1024, IdleMinutes: 10}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll("test end")
	api := httptest.NewServer(manager.Handler())
	defer api.Close()
	// Orbit's PUT of one file of a batch
	send := func(batch string, index int, name, content string) int {
		t.Helper()
		request, _ := http.NewRequest("PUT", fmt.Sprintf("%s/v1/browsers/%s/uploads/%s/%d?name=%s", api.URL, user, batch,
			index, name), strings.NewReader(content))
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	allowed := []string{"127.0.0.1"}
	step := func(tool string, args map[string]any) StepResult {
		t.Helper()
		return b.Run(ctx, Step{Tool: tool, Args: args, Allowed: allowed})
	}
	if opened := step("browser_open", map[string]any{"url": site.URL + "/"}); opened.Status != "ok" {
		t.Fatalf("open: %+v", opened)
	}
	outline := step("browser_snapshot", map[string]any{}).Text
	ref := func(pattern string) string {
		for _, line := range strings.Split(outline, "\n") {
			if strings.Contains(line, pattern) {
				if _, after, ok := strings.Cut(line, "[ref="); ok {
					return strings.TrimSuffix(strings.Fields(after)[0], "]")
				}
			}
		}
		t.Fatalf("no %q in %s", pattern, outline)
		return ""
	}
	waitTitle := func(want string) {
		t.Helper()
		result := step("browser_wait_for", map[string]any{"text": want, "timeout_ms": 10_000.0})
		info := step("browser_screenshot", map[string]any{})
		if result.Status != "ok" || info.Title != want {
			t.Fatalf("waiting for %q: %+v, title %q", want, result.Detail, info.Title)
		}
	}

	// 45 files into the multi-file field: the page sends all of them
	batch := strings.Repeat("a", 32)
	for i := range 45 {
		if status := send(batch, i, fmt.Sprintf("product-%02d.jpg", i+1), fmt.Sprintf("image %d", i+1)); status != 200 {
			t.Fatalf("file %d: %d", i, status)
		}
	}
	uploaded := step("browser_upload", map[string]any{"ref": ref(`Photos`), "batch": batch})
	if uploaded.Status != "ok" || !strings.Contains(uploaded.Text, "45 file(s): product-01.jpg") {
		t.Fatalf("upload: %+v", uploaded)
	}
	waitTitle("Got 45")
	mu.Lock()
	first := received[0]
	mu.Unlock()
	if len(first) != 45 || first[0] != "product-01.jpg=image 1" || first[44] != "product-45.jpg=image 45" {
		t.Fatalf("the page got %v", first)
	}
	// a one-file field gets two files one after the other; the page's upload button opens a chooser that gets them
	two := strings.Repeat("b", 32)
	send(two, 0, "front.jpg", "front")
	send(two, 1, "back.jpg", "back")
	if single := step("browser_upload", map[string]any{"ref": ref(`Manual`), "batch": two}); single.Status != "ok" ||
		!strings.Contains(single.Text, "one after the other") {
		t.Fatalf("one-file field: %+v", single)
	}
	if chosen := step("browser_upload", map[string]any{"ref": ref(`Add photos`), "batch": two}); chosen.Status != "ok" {
		t.Fatalf("upload button: %+v", chosen)
	}
	waitTitle("Got 2")
	mu.Lock()
	last := strings.Join(received[len(received)-1], ",")
	mu.Unlock()
	if last != "front.jpg=front,back.jpg=back" {
		t.Fatalf("the page got %s", last)
	}
	// a button that opens no chooser
	if none := step("browser_upload", map[string]any{"ref": ref(`"Nothing`), "batch": two}); none.Status != "refused" ||
		!strings.Contains(none.Detail, "opened no file chooser") {
		t.Fatalf("a plain button: %+v", none)
	}

	// the host's limits: batch and index names, a name that leaves the folder, a file over 50 MB
	if status := send("../../x", 0, "a.jpg", "x"); status == 200 {
		t.Fatal("a bad batch name was taken")
	}
	if status := send(two, MaxBatchFiles, "a.jpg", "x"); status == 200 {
		t.Fatal("an index over the limit was taken")
	}
	evil := strings.Repeat("c", 32)
	if status := send(evil, 0, "..%2F..%2F..%2Fescape.jpg", "x"); status != 200 {
		t.Fatalf("a strange name: %d", status)
	}
	paths, names := b.batchFiles(evil)
	if len(paths) != 1 || names[0] != "escape.jpg" || !strings.HasPrefix(paths[0], "/uploads/"+evil+"/000/") {
		t.Fatalf("a name that leaves the folder: %v %v", paths, names)
	}
	if _, err := os.Stat(filepath.Join(b.dir, "escape.jpg")); err == nil {
		t.Fatal("a file left the uploads folder")
	}
	big := strings.Repeat("d", 32)
	if err := b.SaveUpload(big, 0, "big.bin", io.LimitReader(zeros{}, MaxUploadBytes+1)); err == nil {
		t.Fatal("a file over 50 MB was taken")
	}
	if found, _ := b.batchFiles(big); len(found) != 0 {
		t.Fatalf("the refused file stayed: %v", found)
	}
	// uploads are never sealed into the profile; they go with the run folder
	if !skipped("uploads") || skipped("profile/uploads") {
		t.Fatal("the uploads folder is sealed")
	}
	b.shutdown("test", true)
	select {
	case <-b.Ended():
	case <-time.After(20 * time.Second):
		t.Fatal("the browser did not stop")
	}
	if _, err := os.Stat(filepath.Join(state, "run", user, "uploads")); !os.IsNotExist(err) {
		t.Fatalf("the uploads stayed after the stop: %v", err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
