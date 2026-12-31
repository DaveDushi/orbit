package codevm

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// localHost runs the runner scripts on this machine (runnerScript as exeHost builds them), with the test
// overrides of runner.sh: no sudo, no coder user, a local "GitHub".
type localHost struct {
	t   *testing.T
	env []string
	bin string
}

func (h *localHost) Create(context.Context, string, Size) error    { return nil }
func (h *localHost) State(context.Context, string) (string, error) { return StateRunning, nil }
func (h *localHost) Pause(context.Context, string) error           { return nil }
func (h *localHost) Resume(context.Context, string) error          { return nil }
func (h *localHost) Remove(context.Context, string) error          { return nil }
func (h *localHost) Check(context.Context) error                   { return nil }
func (h *localHost) Runner(ctx context.Context, _ string, op string, args []string, files map[string][]byte) (string, error) {
	script, err := runnerScript(op, args, files)
	if err != nil {
		return "", err
	}
	// The VM has the runner at /opt/orbit-code/runner; here it is a temporary copy.
	script = strings.ReplaceAll(script, "sudo install -d -m 755 /opt/orbit-code\nsudo install -m 755 \"$IN/runner\" /opt/orbit-code/runner\n", "")
	script = strings.ReplaceAll(script, "/opt/orbit-code/runner", h.bin)
	cmd := exec.CommandContext(ctx, "bash", "-c", script)
	cmd.Env = append(os.Environ(), h.env...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		code := -1
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		}
		return stdout.String(), &RunnerError{Exit: code, Stderr: stderr.String()}
	}
	return stdout.String(), nil
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestTheRunnerPreparesRunsTheAgentAndListsTheChange(t *testing.T) {
	for _, tool := range []string{"git", "setsid", "base64"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	tmp := t.TempDir()
	// The "GitHub" repository acme/app with a main branch.
	source := filepath.Join(tmp, "source")
	run(t, tmp, "git", "init", "-q", "-b", "main", source)
	os.WriteFile(filepath.Join(source, "README.md"), []byte("hello\n"), 0o644)
	os.WriteFile(filepath.Join(source, "old.txt"), []byte("old\n"), 0o644)
	run(t, source, "git", "add", "-A")
	run(t, source, "git", "commit", "-q", "-m", "first")
	head := run(t, source, "git", "rev-parse", "HEAD")
	remotes := filepath.Join(tmp, "github")
	os.MkdirAll(filepath.Join(remotes, "acme"), 0o755)
	run(t, tmp, "git", "clone", "-q", "--bare", source, filepath.Join(remotes, "acme", "app.git"))

	// A stand-in for Claude Code: it checks what the runner gives it, then edits files.
	fake := filepath.Join(tmp, "claude")
	os.WriteFile(fake, []byte(`#!/bin/bash
[ "$ANTHROPIC_AUTH_TOKEN" = "orbit-code.secret" ] || { echo "no token" >&2; exit 9; }
[ "$ANTHROPIC_BASE_URL" = "https://orbit.example/api/v1/code-vm/anthropic" ] || exit 9
[ "$3" = "Fix the greeting" ] || { echo "brief: $3" >&2; exit 9; }
echo "hello world" > README.md
echo "new" > added.txt
rm -f old.txt
ln -s README.md link.md
echo '{"result":"Changed the greeting.\nTests: none","is_error":false,"total_cost_usd":0.12}'
`), 0o755)
	runner := filepath.Join(tmp, "runner")
	os.WriteFile(runner, []byte(RunnerSource), 0o755)
	host := &localHost{t: t, bin: runner, env: []string{
		"ORBIT_CODE_ROOT=" + filepath.Join(tmp, "root"), "ORBIT_CODE_WORK=" + filepath.Join(tmp, "work"),
		"ORBIT_CODE_GITHUB=file://" + remotes, "ORBIT_CODE_SUDO=", "ORBIT_CODE_AS_SELF=1", "ORBIT_CODE_CLAUDE=" + fake,
		"ORBIT_CODE_HOME=" + tmp,
	}}
	ctx := context.Background()
	if err := Provision(ctx, host, "vm"); err != nil {
		t.Fatal(err)
	}
	base, err := Prepare(ctx, host, "vm", "task1", "acme/app", "main", "read-token", "")
	if err != nil {
		t.Fatal(err)
	}
	if base != head {
		t.Fatalf("base %s, want %s", base, head)
	}
	// The read token is gone after the fetch.
	if _, err := os.Stat(filepath.Join(tmp, "root", "secret", "gh-token")); !os.IsNotExist(err) {
		t.Fatal("the read token stayed on the VM")
	}
	if err := Start(ctx, host, "vm", "task1", StartInput{Brief: "Fix the greeting", Prompt: AgentPrompt("acme/app"),
		BaseURL: "https://orbit.example/api/v1/code-vm/anthropic", ModelToken: "orbit-code.secret",
		Model: "claude-sonnet-5-5", Minutes: 5, BudgetUSD: 2}); err != nil {
		t.Fatal(err)
	}
	var state *RunState
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if state, err = Status(ctx, host, "vm", "task1"); err != nil {
			t.Fatal(err)
		}
		if state.State == "finished" {
			break
		}
	}
	if state.State != "finished" || state.Exit != 0 || state.CostUSD != 0.12 ||
		!strings.HasPrefix(state.Result, "Changed the greeting.") {
		t.Fatalf("state %+v", state)
	}
	if _, err := os.Stat(filepath.Join(tmp, "root", "tasks", "task1", "model_token")); !os.IsNotExist(err) {
		t.Fatal("the model token stayed on the VM after the run")
	}
	manifest, err := ReadManifest(ctx, host, "vm", "task1", base)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ChangedFile{}
	for _, file := range manifest.Files {
		got[file.Path] = file
	}
	if len(got) != 4 || got["README.md"].Status != "M" || string(got["README.md"].Content) != "hello world\n" ||
		got["added.txt"].Status != "A" || got["old.txt"].Status != "D" || got["link.md"].Mode != "120000" ||
		string(got["link.md"].Content) != "README.md" {
		t.Fatalf("manifest %+v", manifest)
	}
	// A second task starts from a clean tree at the new head of main.
	os.WriteFile(filepath.Join(source, "README.md"), []byte("second\n"), 0o644)
	run(t, source, "git", "commit", "-q", "-am", "second")
	run(t, source, "git", "push", "-q", filepath.Join(remotes, "acme", "app.git"), "main")
	second, err := Prepare(ctx, host, "vm", "task2", "acme/app", "main", "read-token", "")
	if err != nil || second == base {
		t.Fatalf("second base %s %v", second, err)
	}
	if data, _ := os.ReadFile(filepath.Join(tmp, "work", "README.md")); string(data) != "second\n" {
		t.Fatalf("work tree not clean: %q", data)
	}
	if _, err := os.Stat(filepath.Join(tmp, "work", "added.txt")); !os.IsNotExist(err) {
		t.Fatal("the last task's new file stayed")
	}
}

func TestRunnerScriptsRefuseUnsafeWords(t *testing.T) {
	if _, err := runnerScript("prepare", []string{"task", "acme/app; rm -rf /"}, nil); err == nil {
		t.Fatal("an argument with a space passed")
	}
	if _, err := runnerScript("start", nil, map[string][]byte{"../x": nil}); err == nil {
		t.Fatal("a file name with a slash passed")
	}
	if _, err := runnerScript("prepare", []string{"$(id)"}, nil); err == nil {
		t.Fatal("a shell expansion passed")
	}
}

func TestManifestRefusesPathsOutsideTheRepository(t *testing.T) {
	for _, path := range []string{"../etc/passwd", "/abs", ".git/config", "a/./b", "a//b"} {
		line := "STAT 1 1 0\nA 100644 " + b64(path) + " " + b64("x") + "\n"
		if _, err := ParseManifest(line); err == nil {
			t.Fatalf("%s passed", path)
		}
	}
}

func b64(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }
