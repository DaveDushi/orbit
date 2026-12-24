package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The agent works in its own tab while the owner uses another (David, 2026-12-24): the agent's steps never move the
// owner's live view off their tab, read only the agent's tab, mark it in the state, and the thumbnail under the
// agent's message shows the agent's tab while the owner's live view shows theirs.
func TestAgentWorksInItsOwnTab(t *testing.T) {
	chrome, bwrap := chromeForTest(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/owner":
			_, _ = io.WriteString(w, "<title>Owner</title><p>The owner's own page.</p>")
		case "/agent":
			_, _ = io.WriteString(w, `<title>Agent</title><p>The agent's page.</p><a href="/moving" target="_blank">Pop</a>`)
		default:
			_, _ = io.WriteString(w, movingPage)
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
	defer manager.StopAll("test end")
	key := randomKey(t)
	request := StartRequest{Key: base64.StdEncoding.EncodeToString(key[:]), MaxConcurrent: 1, Limits: Limits{MemoryMB: 1024, IdleMinutes: 10}}
	ctx := context.Background()
	user := "55555555-2222-3333-4444-555555555555"
	allowed := []string{"127.0.0.1"}
	b, err := manager.Start(ctx, user, request)
	if err != nil {
		t.Fatal(err)
	}
	front := func() TabState {
		for _, tab := range b.Snapshot().Tabs {
			if tab.Active {
				return tab
			}
		}
		return TabState{}
	}
	// the owner watches and browses in their own tab
	_, stopOwner := b.Watch(false)
	defer stopOwner()
	if err := b.HandleInput(Input{T: "nav", URL: site.URL + "/owner"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	ownerTab := front()
	if !strings.HasSuffix(ownerTab.URL, "/owner") || ownerTab.Agent {
		t.Fatalf("the owner's tab: %+v", ownerTab)
	}
	// the agent opens its page: a new tab of its own, and the owner's tab stays in front
	if opened := b.Run(ctx, Step{Tool: "browser_open", Args: map[string]any{"url": site.URL + "/agent"}, Allowed: allowed}); opened.Status != "ok" || opened.Title != "Agent" {
		t.Fatalf("open: %+v", opened)
	}
	if got := front(); got.ID != ownerTab.ID {
		t.Fatalf("the agent's open moved the owner's view to %+v", got)
	}
	agentTabs := 0
	for _, tab := range b.Snapshot().Tabs {
		if tab.Agent {
			agentTabs++
		}
	}
	if agentTabs != 1 {
		t.Fatalf("%d agent tabs in the state, want 1: %+v", agentTabs, b.Snapshot().Tabs)
	}
	// the owner goes on in their tab; the agent's steps read the agent's tab
	if err := b.HandleInput(Input{T: "reload"}); err != nil {
		t.Fatal(err)
	}
	read := b.Run(ctx, Step{Tool: "browser_extract", Allowed: allowed})
	if read.Status != "ok" || !strings.Contains(read.Text, "The agent's page") {
		t.Fatalf("extract read %+v, want the agent's page", read)
	}
	// the agent's popup becomes its next tab; the owner's view stays
	snapshot := b.Run(ctx, Step{Tool: "browser_snapshot", Allowed: allowed})
	ref := ""
	for _, line := range strings.Split(snapshot.Text, "\n") {
		if _, after, ok := strings.Cut(line, "[ref="); ok && strings.Contains(line, `"Pop"`) {
			ref = strings.TrimSuffix(strings.Fields(after)[0], "]")
		}
	}
	if ref == "" {
		t.Fatalf("no popup link in %s", snapshot.Text)
	}
	if clicked := b.Run(ctx, Step{Tool: "browser_click", Args: map[string]any{"ref": ref}, Allowed: allowed}); clicked.Status != "ok" {
		t.Fatalf("click on the popup link: %+v", clicked)
	}
	time.Sleep(500 * time.Millisecond)
	if got := front(); got.ID != ownerTab.ID {
		t.Fatalf("the agent's popup moved the owner's view to %+v", got)
	}
	var listed []map[string]any
	tabs := b.Run(ctx, Step{Tool: "browser_tabs", Args: map[string]any{"action": "list"}, Allowed: allowed})
	if err := json.Unmarshal([]byte(tabs.Text), &listed); err != nil {
		t.Fatalf("tabs: %+v", tabs)
	}
	ownerIndex := -1
	for i, entry := range listed {
		if entry["yours"] != true {
			ownerIndex = i
		}
		if entry["current"] == true && !strings.HasSuffix(entry["url"].(string), "/moving") {
			t.Fatalf("the agent's current tab is %v, want its popup", entry)
		}
	}
	// the tab the owner looks at is not the agent's to take
	if switched := b.Run(ctx, Step{Tool: "browser_tabs", Args: map[string]any{"action": "switch", "tab": float64(ownerIndex)}, Allowed: allowed}); switched.Status != "refused" {
		t.Fatalf("switch to the owner's tab: %+v", switched)
	}
	// the thumbnail shows the agent's (moving) tab while the owner's live view casts their still tab
	thumb, stopThumb := b.Watch(true)
	defer stopThumb()
	got := 0
	deadline := time.After(5 * time.Second)
	for got < 2 {
		select {
		case <-thumb.Frames:
			got++
		case <-thumb.Texts:
		case <-deadline:
			t.Fatalf("%d thumbnail pictures of the agent's tab in 5 s, want 2", got)
		}
	}
	// the owner switches to the agent's tab to watch it; the agent's next tab then comes to the front too
	agentID := ""
	for _, tab := range b.Snapshot().Tabs {
		if tab.Agent {
			agentID = tab.ID
		}
	}
	_ = b.HandleInput(Input{T: "tab", Action: "switch", ID: agentID})
	if opened := b.Run(ctx, Step{Tool: "browser_open", Args: map[string]any{"url": site.URL + "/agent?again"}, Allowed: allowed}); opened.Status != "ok" {
		t.Fatalf("open again: %+v", opened)
	}
	if got := front(); !got.Agent || !strings.HasSuffix(got.URL, "/agent?again") {
		t.Fatalf("watching the agent: the live view shows %+v, want the agent's new tab", got)
	}
}
