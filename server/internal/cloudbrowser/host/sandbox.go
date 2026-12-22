package host

// sandbox.go: how a browser starts. Each browser runs in bwrap (bubblewrap) with new user, network, PID, IPC and UTS
// namespaces, read-only /usr and Chromium, its own profile and downloads folders as the only writable places
// (tmpfs /tmp and /dev/shm aside), and no network but its loopback. In it, `orbit cloud-browser-sandbox` listens on
// 127.0.0.1:3128 and passes each connection to the host's filtering proxy (proxy.go) through a Unix socket, then
// starts Chromium with that proxy and the DevTools pipe (fds 3 and 4). Chromium keeps its own sandbox inside.
// The bwrap process starts directly in the browser's cgroup (clone into cgroup), so memory, CPU and task limits hold
// from the first instruction.

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// The browser's viewport (CSS pixels): a laptop screen; phones zoom it to fit.
	viewWidth  = 1280
	viewHeight = 800
	// Per browser: one CPU, at most 512 tasks.
	browserCPUMax  = "100000 100000"
	browserPidsMax = 512
)

// cgroups is the host's delegated cgroup (systemd Delegate=yes): the host moves itself into a "host" leaf and makes
// one child per browser. Nil when the host runs without delegation (tests, a developer's machine): no per-browser
// limits then.
type cgroups struct{ root string }

// setupCgroups prepares the delegated cgroup; an error means no per-browser limits.
func setupCgroups() (*cgroups, error) {
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return nil, err
	}
	relative := ""
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if rest, ok := strings.CutPrefix(line, "0::"); ok {
			relative = rest
		}
	}
	if relative == "" {
		return nil, errors.New("no cgroup v2")
	}
	root := filepath.Join("/sys/fs/cgroup", relative)
	if filepath.Base(root) == "host" {
		root = filepath.Dir(root)
	}
	leaf := filepath.Join(root, "host")
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		return nil, fmt.Errorf("cgroup not delegated: %w", err)
	}
	if err := os.WriteFile(filepath.Join(leaf, "cgroup.procs"), []byte(strconv.Itoa(os.Getpid())), 0); err != nil {
		return nil, fmt.Errorf("cgroup not delegated: %w", err)
	}
	if err := os.WriteFile(filepath.Join(root, "cgroup.subtree_control"), []byte("+memory +pids +cpu"), 0); err != nil {
		return nil, fmt.Errorf("cgroup controllers: %w", err)
	}
	return &cgroups{root: root}, nil
}

// child makes a browser's cgroup with its limits; the caller removes it after the browser ended.
func (c *cgroups) child(name string, memoryBytes int64) (string, error) {
	dir := filepath.Join(c.root, name)
	_ = c.remove(dir)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", err
	}
	for file, value := range map[string]string{
		"memory.max":      strconv.FormatInt(memoryBytes, 10),
		"memory.swap.max": "0",
		"pids.max":        strconv.Itoa(browserPidsMax),
		"cpu.max":         browserCPUMax,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(value), 0); err != nil {
			_ = os.Remove(dir)
			return "", fmt.Errorf("%s: %w", file, err)
		}
	}
	return dir, nil
}

// remove kills what is left in a browser's cgroup and removes it.
func (c *cgroups) remove(dir string) error {
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	_ = os.WriteFile(filepath.Join(dir, "cgroup.kill"), []byte("1"), 0)
	var err error
	for range 50 {
		if err = os.Remove(dir); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// usage is a browser cgroup's memory now (bytes) and CPU time so far (microseconds).
func cgroupUsage(dir string) (memory, cpu int64) {
	if dir == "" {
		return 0, 0
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "memory.current")); err == nil {
		memory, _ = strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "cpu.stat")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if value, ok := strings.CutPrefix(line, "usage_usec "); ok {
				cpu, _ = strconv.ParseInt(value, 10, 64)
			}
		}
	}
	return memory, cpu
}

// launch is what a browser start needs.
type launch struct {
	bwrap, chrome, self string
	runDir              string
	userAgent           string
	cgroup              string
	noSandbox           bool
}

// bwrapArgs is the sandbox: only these paths exist inside.
func (l launch) bwrapArgs() []string {
	args := []string{
		"--unshare-user", "--unshare-net", "--unshare-pid", "--unshare-ipc", "--unshare-uts", "--unshare-cgroup-try",
		"--die-with-parent", "--new-session", "--hostname", "cloud-browser",
		"--ro-bind", "/usr", "/usr",
		"--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64", "--symlink", "usr/bin", "/bin",
		"--symlink", "usr/sbin", "/sbin",
		"--ro-bind-try", "/etc/fonts", "/etc/fonts", "--ro-bind-try", "/etc/localtime", "/etc/localtime",
		"--ro-bind-try", "/etc/ssl/certs", "/etc/ssl/certs",
		"--ro-bind", filepath.Dir(l.chrome), "/opt/chrome",
		"--ro-bind", l.self, "/opt/orbit",
		"--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--tmpfs", "/dev/shm",
		"--bind", filepath.Join(l.runDir, "profile"), "/profile",
		"--bind", filepath.Join(l.runDir, "downloads"), "/downloads",
		"--ro-bind", filepath.Join(l.runDir, "uploads"), "/uploads",
		"--bind", filepath.Join(l.runDir, "proxy.sock"), "/run/proxy.sock",
		"--clearenv", "--setenv", "HOME", "/profile", "--setenv", "LANG", "C.UTF-8", "--setenv", "TZ", "UTC",
		"--chdir", "/profile",
		"--", "/opt/orbit", "cloud-browser-sandbox", "--proxy-socket", "/run/proxy.sock", "--",
		"/opt/chrome/" + filepath.Base(l.chrome),
	}
	args = append(args, chromeFlags(l.userAgent)...)
	if l.noSandbox {
		args = append(args[:len(args)-1], "--no-sandbox", args[len(args)-1])
	}
	return args
}

// chromeFlags: the profile, the proxy (also for loopback: <-loopback>), no UDP for WebRTC, no Google background
// traffic, a small disk cache.
func chromeFlags(userAgent string) []string {
	flags := []string{
		"--remote-debugging-pipe", "--user-data-dir=/profile", "--no-first-run", "--no-default-browser-check",
		"--proxy-server=http://127.0.0.1:3128", "--proxy-bypass-list=<-loopback>",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--webrtc-ip-handling-policy=disable_non_proxied_udp",
		fmt.Sprintf("--window-size=%d,%d", viewWidth, viewHeight), "--disk-cache-size=33554432",
		"--disable-background-networking", "--disable-component-update", "--disable-sync", "--disable-breakpad",
		"--metrics-recording-only", "--password-store=basic", "--use-mock-keychain", "--mute-audio",
		"--disable-features=Translate,MediaRouter,OptimizationHints,DialMediaRouteProvider",
		"--renderer-process-limit=6", "--lang=en-US",
	}
	if userAgent != "" {
		flags = append(flags, "--user-agent="+userAgent)
	}
	return append(flags, "about:blank")
}

// process is a started browser: the DevTools pipe and the bwrap process.
type process struct {
	cmd    *exec.Cmd
	writer *os.File
	reader *os.File
	done   chan struct{}
}

// start runs bwrap in the browser's cgroup with the DevTools pipe as fds 3 (to Chromium) and 4 (from Chromium).
func (l launch) start() (*process, error) {
	toChrome, toWriter, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	fromReader, fromChrome, err := os.Pipe()
	if err != nil {
		toChrome.Close()
		toWriter.Close()
		return nil, err
	}
	cmd := exec.Command(l.bwrap, l.bwrapArgs()...)
	cmd.Env = []string{}
	cmd.ExtraFiles = []*os.File{toChrome, fromChrome}
	cmd.Stdin = nil
	cmd.Stdout = io.Discard
	cmd.Stderr = &chromeLog{}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var group *os.File
	if l.cgroup != "" {
		group, err = os.Open(l.cgroup)
		if err != nil {
			return nil, err
		}
		defer group.Close()
		cmd.SysProcAttr.UseCgroupFD = true
		cmd.SysProcAttr.CgroupFD = int(group.Fd())
	}
	err = cmd.Start()
	toChrome.Close()
	fromChrome.Close()
	if err != nil {
		toWriter.Close()
		fromReader.Close()
		return nil, err
	}
	p := &process{cmd: cmd, writer: toWriter, reader: fromReader, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// kill ends the browser at once (its whole process group).
func (p *process) kill() {
	if p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	}
}

// chromeLog keeps the last lines Chromium wrote, for the log when it ends early.
type chromeLog struct {
	mu   sync.Mutex
	tail []byte
}

func (c *chromeLog) Write(data []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tail = append(c.tail, data...)
	if len(c.tail) > 4096 {
		c.tail = c.tail[len(c.tail)-4096:]
	}
	return len(data), nil
}

// RunSandbox is `orbit cloud-browser-sandbox`, inside bwrap: the forwarder from 127.0.0.1:3128 (the sandbox's own
// loopback) to the host's proxy socket, and Chromium with the DevTools pipe it got as fds 3 and 4. It ends with
// Chromium.
func RunSandbox(proxySocket string, argv []string) int {
	if len(argv) == 0 {
		fmt.Fprintln(os.Stderr, "no browser to start")
		return 2
	}
	listener, err := net.Listen("tcp", "127.0.0.1:3128")
	if err != nil {
		fmt.Fprintln(os.Stderr, "sandbox proxy:", err)
		return 1
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go forward(conn, proxySocket)
		}
	}()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.ExtraFiles = []*os.File{os.NewFile(3, "cdp-in"), os.NewFile(4, "cdp-out")}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "browser:", err)
		return 1
	}
	_ = cmd.ExtraFiles[0].Close()
	_ = cmd.ExtraFiles[1].Close()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		for s := range signals {
			_ = cmd.Process.Signal(s)
		}
	}()
	if err := cmd.Wait(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		return 1
	}
	return 0
}

func forward(client net.Conn, proxySocket string) {
	defer client.Close()
	upstream, err := net.DialTimeout("unix", proxySocket, 5*time.Second)
	if err != nil {
		slog.Warn("cloud browser sandbox: proxy", "error", err.Error())
		return
	}
	defer upstream.Close()
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upstream, client)
		if unix, ok := upstream.(*net.UnixConn); ok {
			_ = unix.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(client, upstream)
		if tcp, ok := client.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
		done <- struct{}{}
	}()
	<-done
	<-done
}
