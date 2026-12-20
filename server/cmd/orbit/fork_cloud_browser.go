package main

// Fork: the cloud browser's two processes (.ai/cloud-browser.md). `orbit cloud-browser-host` runs the browsers
// (orbit-cloud-browser.service, user orbit-browser); `orbit cloud-browser-sandbox` is the forwarder and Chromium
// launcher inside each browser's bwrap sandbox. Neither needs the database or the configuration, so they run from
// an init(), before the clap model parses the line; both are hidden from the help.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/coollabsio/orbit/server/internal/cloudbrowser/host"
)

func init() {
	rootCommand.subcommands = append(rootCommand.subcommands,
		&command{name: "cloud-browser-host", about: "The cloud browser host (deploy/cloud-browser)", hidden: true},
		&command{name: "cloud-browser-sandbox", about: "Inside a cloud browser's sandbox", hidden: true})
	if len(os.Args) < 2 {
		return
	}
	switch os.Args[1] {
	case "cloud-browser-host":
		os.Exit(runCloudBrowserHost(os.Args[2:]))
	case "cloud-browser-sandbox":
		os.Exit(runCloudBrowserSandbox(os.Args[2:]))
	}
}

type repeated []string

func (r *repeated) String() string     { return strings.Join(*r, ",") }
func (r *repeated) Set(v string) error { *r = append(*r, v); return nil }

func runCloudBrowserSandbox(args []string) int {
	flags := flag.NewFlagSet("cloud-browser-sandbox", flag.ContinueOnError)
	proxy := flags.String("proxy-socket", "/run/proxy.sock", "the host's proxy socket")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	return host.RunSandbox(*proxy, flags.Args())
}

func runCloudBrowserHost(args []string) int {
	flags := flag.NewFlagSet("cloud-browser-host", flag.ContinueOnError)
	socket := flags.String("socket", "/run/orbit-cloud-browser.sock",
		"the API socket (a socket unit's LISTEN_FDS socket wins)")
	state := flags.String("state", "/var/lib/orbit-cloud-browser", "profiles and running browsers")
	chrome := flags.String("chrome", "", "chrome-headless-shell")
	bwrap := flags.String("bwrap", "/usr/bin/bwrap", "bubblewrap")
	noCgroups := flags.Bool("no-cgroups", false, "no per-browser limits (no systemd Delegate=yes)")
	var allowUsers, testAllow repeated
	flags.Var(&allowUsers, "allow-user", "a user that may call the API (repeat; default orbit and root)")
	flags.Var(&testAllow, "test-allow", "a non-public host:port the browsers may open (e2e tests only; repeat)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, "cloud-browser-host:", err)
		return 1
	}
	if os.Geteuid() == 0 {
		return fail(errors.New("do not run the host as root: Chromium's own sandbox needs a normal user (orbit-browser)"))
	}
	if *chrome == "" {
		return fail(errors.New("--chrome is required"))
	}
	self, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	if len(allowUsers) == 0 {
		allowUsers = repeated{"orbit", "root"}
	}
	uids := []uint32{}
	for _, name := range allowUsers {
		found, err := user.Lookup(name)
		if err != nil {
			slog.Warn("cloud browser: no such user", "user", name)
			continue
		}
		uid, _ := strconv.ParseUint(found.Uid, 10, 32)
		uids = append(uids, uint32(uid))
	}
	if len(uids) == 0 {
		return fail(errors.New("no allowed caller"))
	}
	manager, err := host.NewManager(host.Config{StateDir: *state, Chrome: *chrome, Bwrap: *bwrap, Self: self,
		UserAgent: host.ChromeUserAgent(*chrome), TestAllow: testAllow, AllowUIDs: uids}, !*noCgroups)
	if err != nil {
		return fail(err)
	}
	var listener net.Listener
	if os.Getenv("LISTEN_FDS") == "1" && os.Getenv("LISTEN_PID") == strconv.Itoa(os.Getpid()) {
		listener, err = net.FileListener(os.NewFile(3, "socket"))
	} else {
		_ = os.Remove(*socket)
		listener, err = net.Listen("unix", *socket)
	}
	if err != nil {
		return fail(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("cloud browser host listening", "socket", listener.Addr().String())
	if err := manager.Serve(ctx, listener); err != nil {
		return fail(err)
	}
	return 0
}
