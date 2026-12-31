package codevm

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// fakeHost is exe.dev and the VM at the op level: it keeps the VMs' states and answers each runner op.
type fakeHost struct {
	mu        sync.Mutex
	vms       map[string]string
	calls     []string
	sizes     map[string]Size
	polls     int
	finishAt  int
	result    string
	exit      int
	manifest  string
	prepared  map[string][]byte
	started   map[string][]byte
	createErr error
}

func newFakeHost() *fakeHost {
	return &fakeHost{vms: map[string]string{}, sizes: map[string]Size{}, finishAt: 2, manifest: "STAT 0 0 0\n",
		result: "Changed the greeting.\nTests: go test ./... passed"}
}

func (f *fakeHost) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeHost) called(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if strings.HasPrefix(call, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeHost) Create(_ context.Context, name string, size Size) error {
	f.record("new " + name)
	if f.createErr != nil {
		return f.createErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.vms[name], f.sizes[name] = StateRunning, size
	return nil
}

func (f *fakeHost) State(_ context.Context, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if state, ok := f.vms[name]; ok {
		return state, nil
	}
	return StateMissing, nil
}

func (f *fakeHost) set(name, state string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.vms[name]; !ok {
		return &ExeError{Status: 422, Message: "no such VM"}
	}
	if state == "" {
		delete(f.vms, name)
	} else {
		f.vms[name] = state
	}
	return nil
}

func (f *fakeHost) Pause(_ context.Context, name string) error {
	f.record("pause " + name)
	return f.set(name, StatePaused)
}

func (f *fakeHost) Resume(_ context.Context, name string) error {
	f.record("resume " + name)
	return f.set(name, StateRunning)
}

func (f *fakeHost) Remove(_ context.Context, name string) error {
	f.record("rm " + name)
	return f.set(name, "")
}

func (f *fakeHost) Check(context.Context) error { return nil }

func (f *fakeHost) Runner(_ context.Context, name, op string, args []string, files map[string][]byte) (string, error) {
	f.record("runner " + op + " " + strings.Join(args, " "))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.vms[name] != StateRunning {
		return "", &ExeError{Status: 422, Message: "the VM is not running"}
	}
	switch op {
	case "provision", "cancel":
		return "ok\n", nil
	case "prepare":
		f.prepared = files
		return strings.Repeat("a", 40) + "\n", nil
	case "start":
		f.started, f.polls = files, 0
		return "started\n", nil
	case "status":
		f.polls++
		if f.polls < f.finishAt {
			return "running\n-\n\n\n", nil
		}
		answer, _ := json.Marshal(map[string]any{"result": f.result, "is_error": false, "total_cost_usd": 0.3})
		return fmt.Sprintf("finished\n%d\n%s\n\n", f.exit, b64(string(answer))), nil
	case "manifest":
		return f.manifest, nil
	}
	return "", &RunnerError{Exit: 2, Stderr: "unknown op"}
}

// fakeGithub answers the GitHub API calls of a task and records them.
type fakeGithub struct {
	mu       sync.Mutex
	server   *httptest.Server
	tokens   []map[string]any
	requests []string
	bodies   map[string]any
	refs     map[string]bool
}

func newFakeGithub(t *testing.T) *fakeGithub {
	f := &fakeGithub{bodies: map[string]any{}, refs: map[string]bool{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeGithub) base() *url.URL {
	base, _ := url.Parse(f.server.URL + "/")
	return base
}

func (f *fakeGithub) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// acme/secret answers as acme/app.
	path := strings.Replace(strings.TrimPrefix(r.URL.Path, "/github/api/"), "repos/acme/secret", "repos/acme/app", 1)
	var body any
	if data, _ := io.ReadAll(r.Body); len(data) > 0 {
		_ = json.Unmarshal(data, &body)
	}
	key := r.Method + " " + path
	f.requests = append(f.requests, key)
	f.bodies[key] = body
	reply := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	auth := r.Header.Get("Authorization")
	switch {
	case strings.HasPrefix(path, "app/installations/") && strings.HasSuffix(path, "/access_tokens"):
		if !strings.HasPrefix(auth, "Bearer ey") {
			reply(401, map[string]any{"message": "no JWT"})
			return
		}
		object, _ := body.(map[string]any)
		f.tokens = append(f.tokens, object)
		permissions, _ := json.Marshal(object["permissions"])
		reply(201, map[string]any{"token": "ghs_" + b64(string(permissions))})
		return
	case !strings.HasPrefix(auth, "Bearer ghs_"):
		reply(401, map[string]any{"message": "Bad credentials"})
		return
	case r.Method == "GET" && path == "repos/acme/app":
		reply(200, map[string]any{"default_branch": "main"})
	case r.Method == "GET" && strings.HasPrefix(path, "repos/acme/app/git/commits/"):
		reply(200, map[string]any{"sha": strings.TrimPrefix(path, "repos/acme/app/git/commits/"), "tree": map[string]any{"sha": "basetree"}})
	case r.Method == "POST" && path == "repos/acme/app/git/blobs":
		reply(201, map[string]any{"sha": fmt.Sprintf("blob%d", len(f.requests))})
	case r.Method == "POST" && path == "repos/acme/app/git/trees":
		reply(201, map[string]any{"sha": "newtree"})
	case r.Method == "POST" && path == "repos/acme/app/git/commits":
		reply(201, map[string]any{"sha": "newcommit"})
	case r.Method == "POST" && path == "repos/acme/app/git/refs":
		ref, _ := body.(map[string]any)["ref"].(string)
		if f.refs[ref] {
			reply(422, map[string]any{"message": "Reference already exists"})
			return
		}
		f.refs[ref] = true
		reply(201, map[string]any{"ref": ref})
	case r.Method == "POST" && path == "repos/acme/app/pulls":
		reply(201, map[string]any{"number": 7, "html_url": "https://github.com/acme/app/pull/7"})
	case r.Method == "GET" && path == "repos/acme/app/contents/src/main.go":
		reply(200, map[string]any{"type": "file", "size": 12, "content": b64("package main")})
	case r.Method == "GET" && path == "search/code":
		reply(200, map[string]any{"items": []any{map[string]any{"path": "src/main.go"}}, "q": r.URL.Query().Get("q")})
	default:
		reply(404, map[string]any{"message": "Not Found"})
	}
}

func (f *fakeGithub) saw(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, request := range f.requests {
		if request == key {
			return true
		}
	}
	return false
}

func testAppPrivateKey(t *testing.T) string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}
