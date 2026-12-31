package codevm

// exe.go: the exe.dev HTTPS API (https://exe.dev/docs/https-api.md): POST /exec with the command as the body and the
// key as a bearer token. Lobby commands answer JSON; `ssh <vm> <command>` with Accept: application/x-ndjson answers
// {"stdout": b64} / {"stderr": b64} lines and then {"exit_code": n} (https://exe.dev/docs/https-api-run-on-vm.md).
// Only documented commands: new, ls, pause, resume, rm, ssh.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/github"
)

// VM states as Orbit reads them from `ls`.
const (
	StateRunning = "running"
	StatePaused  = "paused"
	StateMissing = "missing"
)

// Size is a standalone VM's reserved capacity.
type Size struct {
	CPU      int64
	MemoryGB int64
}

// Units are exe.dev's billing units: one unit is 2 vCPU / 4 GiB (the larger of the two counts).
func (s Size) Units() float64 { return max(float64(s.CPU)/2, float64(s.MemoryGB)/4) }

// UnitPriceMicros is exe.dev's price of one unit-hour in micro-dollars ($0.105, docs/standalone-vms.md, 2026-12-31).
const UnitPriceMicros = 105_000

// HourlyMicros is the size's compute price per hour.
func (s Size) HourlyMicros() int64 { return int64(s.Units() * UnitPriceMicros) }

// Host is what Orbit needs from exe.dev. exeHost is the real one; tests use a fake.
type Host interface {
	Create(ctx context.Context, name string, size Size) error
	// State is StateRunning, StatePaused, StateMissing or exe.dev's own word for another state.
	State(ctx context.Context, name string) (string, error)
	Pause(ctx context.Context, name string) error
	Resume(ctx context.Context, name string) error
	Remove(ctx context.Context, name string) error
	// Runner writes files into a new private input directory on the VM and runs `runner <op> <args…> <dir>`
	// (runner.go). op "provision" installs the runner first. The answer is the runner's stdout.
	Runner(ctx context.Context, name, op string, args []string, files map[string][]byte) (string, error)
	// Check tries the key (ls).
	Check(ctx context.Context) error
}

// ExeError is a refusal or failure of exe.dev. Transient: try again on a later round.
type ExeError struct {
	Status    int
	Code      string
	Message   string
	Transient bool
}

func (e *ExeError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("exe.dev %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("exe.dev %d: %s", e.Status, e.Message)
}

// IsTransient: the error may pass on a later try: exe.dev's network errors, 429, 5xx and host_busy, GitHub's
// network errors, rate limits and 5xx, and database errors. A refusal or a failed VM command is not.
func IsTransient(err error) bool {
	var exe *ExeError
	var gh *github.Error
	var runner *RunnerError
	switch {
	case err == nil || errors.Is(err, context.Canceled):
		return false
	case errors.As(err, &exe):
		return exe.Transient
	case errors.As(err, &gh):
		return gh.Kind == github.Network || gh.Kind == github.RateLimited || (gh.Kind == github.Unexpected && gh.Status >= 500)
	case errors.As(err, &runner):
		return false
	}
	return true
}

// ExecURL is exe.dev's API endpoint.
const ExecURL = "https://exe.dev/exec"

type exeHost struct {
	url, token string
	http       *http.Client
}

// NewExeHost is the exe.dev API with key token; url empty is ExecURL.
func NewExeHost(url, token string) Host {
	if url == "" {
		url = ExecURL
	}
	return &exeHost{url: url, token: token, http: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// safeWord is a VM name, op or argument that needs no quoting in either shell layer.
var safeWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:=@+-]{0,199}$`)

// fileName is an input file's name.
var fileName = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,39}$`)

func (h *exeHost) post(ctx context.Context, command string, ndjson bool, timeout time.Duration) (*http.Response, error) {
	if len(command) > 60_000 {
		return nil, &ExeError{Status: 413, Message: "the command is larger than exe.dev's 64 KB limit"}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, strings.NewReader(command))
	if err != nil {
		cancel()
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+h.token)
	request.Header.Set("Content-Type", "text/plain")
	if ndjson {
		request.Header.Set("Accept", "application/x-ndjson")
	}
	response, err := h.http.Do(request)
	if err != nil {
		cancel()
		return nil, &ExeError{Message: "exe.dev could not be reached", Transient: true}
	}
	response.Body = &cancelBody{ReadCloser: response.Body, cancel: cancel}
	if response.StatusCode != http.StatusOK {
		defer response.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(response.Body, 8<<10))
		return nil, exeFailure(response.StatusCode, body)
	}
	return response, nil
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error { err := b.ReadCloser.Close(); b.cancel(); return err }

// exeFailure reads exe.dev's error body ({"error", "code", "trace_id"} or plain text). The message never holds the
// key: exe.dev does not echo it.
func exeFailure(status int, body []byte) error {
	var answer struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	message := strings.TrimSpace(string(body))
	if json.Unmarshal(body, &answer) == nil && answer.Error != "" {
		message = answer.Error
	}
	if len(message) > 500 {
		message = message[:500]
	}
	transient := status == http.StatusTooManyRequests || status >= 500 || answer.Code == "host_busy"
	return &ExeError{Status: status, Code: answer.Code, Message: message, Transient: transient}
}

// lobby runs an exe.dev command and returns its JSON answer.
func (h *exeHost) lobby(ctx context.Context, command string, timeout time.Duration) ([]byte, error) {
	response, err := h.post(ctx, command, false, timeout)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, &ExeError{Message: "exe.dev's answer was cut off", Transient: true}
	}
	return body, nil
}

func (h *exeHost) Create(ctx context.Context, name string, size Size) error {
	if !safeWord.MatchString(name) {
		return &ExeError{Status: 400, Message: "invalid VM name"}
	}
	// `new` may take up to 9 minutes (docs/https-api.md, Timeout).
	_, err := h.lobby(ctx, fmt.Sprintf("new --standalone --name=%s --tag=%s --cpu=%d --memory=%dGB", name, Tag,
		size.CPU, size.MemoryGB), 10*time.Minute)
	return err
}

func (h *exeHost) Check(ctx context.Context) error {
	_, err := h.lobby(ctx, "ls", 40*time.Second)
	return err
}

func (h *exeHost) State(ctx context.Context, name string) (string, error) {
	body, err := h.lobby(ctx, "ls", 40*time.Second)
	if err != nil {
		return "", err
	}
	var answer struct {
		VMs []struct {
			Name   string `json:"vm_name"`
			Status string `json:"status"`
		} `json:"vms"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return "", &ExeError{Status: 200, Message: "exe.dev's ls answer is not JSON", Transient: true}
	}
	for _, vm := range answer.VMs {
		if vm.Name == name {
			return strings.ToLower(vm.Status), nil
		}
	}
	return StateMissing, nil
}

func (h *exeHost) simple(ctx context.Context, command, name string) error {
	if !safeWord.MatchString(name) {
		return &ExeError{Status: 400, Message: "invalid VM name"}
	}
	_, err := h.lobby(ctx, command+" "+name, 2*time.Minute)
	return err
}

func (h *exeHost) Pause(ctx context.Context, name string) error { return h.simple(ctx, "pause", name) }
func (h *exeHost) Resume(ctx context.Context, name string) error {
	return h.simple(ctx, "resume", name)
}
func (h *exeHost) Remove(ctx context.Context, name string) error { return h.simple(ctx, "rm", name) }

// runnerScript is the bash script of one Runner call: the files go into a private temporary directory (umask 077),
// then the runner runs with it. Every value is base64 or a checked word, so nothing needs shell quoting.
func runnerScript(op string, args []string, files map[string][]byte) (string, error) {
	if !safeWord.MatchString(op) {
		return "", fmt.Errorf("invalid op")
	}
	var b strings.Builder
	b.WriteString("set -eu\numask 077\nIN=$(mktemp -d /tmp/orbit-in.XXXXXX)\ntrap 'rm -rf \"$IN\"' EXIT\n")
	for name, content := range files {
		if !fileName.MatchString(name) {
			return "", fmt.Errorf("invalid file name")
		}
		fmt.Fprintf(&b, "echo %s | base64 -d > \"$IN/%s\"\n", base64.StdEncoding.EncodeToString(content), name)
	}
	if op == "provision" {
		fmt.Fprintf(&b, "echo %s | base64 -d > \"$IN/runner\"\n", base64.StdEncoding.EncodeToString([]byte(RunnerSource)))
		b.WriteString("sudo install -d -m 755 /opt/orbit-code\nsudo install -m 755 \"$IN/runner\" /opt/orbit-code/runner\n")
	}
	b.WriteString("/opt/orbit-code/runner " + op)
	for _, arg := range args {
		if !safeWord.MatchString(arg) {
			return "", fmt.Errorf("invalid argument")
		}
		b.WriteString(" " + arg)
	}
	b.WriteString(" \"$IN\"\n")
	return b.String(), nil
}

func (h *exeHost) Runner(ctx context.Context, name, op string, args []string, files map[string][]byte) (string, error) {
	if !safeWord.MatchString(name) {
		return "", &ExeError{Status: 400, Message: "invalid VM name"}
	}
	script, err := runnerScript(op, args, files)
	if err != nil {
		return "", &ExeError{Status: 400, Message: err.Error()}
	}
	// Two shells read the command (docs/https-api-run-on-vm.md, Quoting): base64 needs no quotes in either.
	command := fmt.Sprintf("ssh %s \"echo %s | base64 -d | bash\"", name,
		base64.StdEncoding.EncodeToString([]byte(script)))
	// A clone or a setup script can take long; ssh has no time limit of its own.
	response, err := h.post(ctx, command, true, 30*time.Minute)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	return readNDJSON(response.Body)
}

// maxRunnerOutput: a manifest of changed files is at most 20 MB, base64 makes it larger.
const maxRunnerOutput = 40 << 20

// readNDJSON collects stdout and checks the exit code; a non-zero exit is an error with the end of stderr.
func readNDJSON(body io.Reader) (string, error) {
	var stdout, stderr bytes.Buffer
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64<<10), maxRunnerOutput)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue // keep-alive
		}
		var item struct {
			Stdout   *string `json:"stdout"`
			Stderr   *string `json:"stderr"`
			ExitCode *int    `json:"exit_code"`
			Error    *string `json:"error"`
		}
		if json.Unmarshal(line, &item) != nil {
			return "", &ExeError{Status: 200, Message: "exe.dev's answer is not NDJSON", Transient: true}
		}
		switch {
		case item.Stdout != nil:
			data, _ := base64.StdEncoding.DecodeString(*item.Stdout)
			if stdout.Len()+len(data) > maxRunnerOutput {
				return "", &ExeError{Status: 200, Message: "the VM's answer is too large"}
			}
			stdout.Write(data)
		case item.Stderr != nil:
			data, _ := base64.StdEncoding.DecodeString(*item.Stderr)
			stderr.Write(data)
			if stderr.Len() > 64<<10 {
				stderr.Next(stderr.Len() - 32<<10)
			}
		case item.Error != nil:
			return "", &ExeError{Status: 200, Message: "the VM gave no exit status: " + *item.Error, Transient: true}
		case item.ExitCode != nil:
			if *item.ExitCode != 0 {
				return stdout.String(), &RunnerError{Exit: *item.ExitCode, Stderr: tail(stderr.String(), 2000)}
			}
			return stdout.String(), nil
		}
	}
	return "", &ExeError{Status: 200, Message: "exe.dev's answer was cut off", Transient: true}
}

// RunnerError is a runner command that ended with a non-zero exit code.
type RunnerError struct {
	Exit   int
	Stderr string
}

func (e *RunnerError) Error() string {
	return fmt.Sprintf("the VM command failed (exit %d): %s", e.Exit, e.Stderr)
}

func tail(text string, n int) string {
	text = strings.TrimSpace(text)
	if len(text) <= n {
		return text
	}
	cut := text[len(text)-n:]
	for i := 0; i < 4 && i < len(cut); i++ {
		if (cut[i] & 0xC0) != 0x80 {
			return "…" + cut[i:]
		}
	}
	return "…" + cut
}
