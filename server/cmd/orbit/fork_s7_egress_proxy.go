package main

// Fork (S7): `orbit egress-proxy`, the egress proxy of agent sandboxes (Rust cli.rs EgressProxy; package
// agent/egress). It needs no database, so it does not go through forkCommands (they open one): this file adds it to
// clap's command list (help and usage errors as Rust) and runs it from an init(), before run() parses the line.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/coollabsio/orbit/server/internal/agent/egress"
)

var egressProxyCommand = leaf("egress-proxy",
	"The egress proxy of agent sandboxes (docs/agent-sandbox-design.md, section 4). Needs no database",
	option{long: "listen", value: "LISTEN", help: "[default: 0.0.0.0:3128]"},
	option{long: "orbit-url", value: "ORBIT_URL",
		help: "Orbit's loopback URL, for the egress decisions and byte reports [default: http://127.0.0.1:8000]"},
	option{long: "orbit-internal", value: "ORBIT_INTERNAL", help: "Where `orbit.internal` goes [default: 127.0.0.1:8000]"},
	option{long: "service-token-file", value: "SERVICE_TOKEN_FILE", required: true,
		help: "The sandbox service bearer (`broker.py service-token`), not the broker key"},
	option{long: "calls-dir", value: "CALLS_DIR", help: "The broker's call files [default: /run/orbit-sandbox/egress]"},
	option{long: "call-max-bytes", value: "CALL_MAX_BYTES", help: "[default: 104857600]"},
	option{long: "call-max-connections", value: "CALL_MAX_CONNECTIONS", help: "[default: 20]"},
)

func init() {
	// Before the hidden Go-only `version`, as in Rust's list (egress-proxy is its last command).
	subcommands := rootCommand.subcommands
	at := len(subcommands)
	if at > 0 && subcommands[at-1].hidden {
		at--
	}
	rootCommand.subcommands = append(subcommands[:at:at], append([]*command{egressProxyCommand}, subcommands[at:]...)...)
	if len(os.Args) > 1 {
		if code, ok := runEgressProxyCommand(os.Args[1:]); ok {
			os.Exit(code)
		}
	}
}

// runEgressProxyCommand runs args when their command is egress-proxy; ok is false otherwise.
func runEgressProxyCommand(args []string) (code int, ok bool) {
	split := -1
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !isFlag(arg) {
			if arg == egressProxyCommand.name {
				split = i
			}
			break
		}
		if name, _, hasValue := cutFlag(arg); !hasValue && takesGlobalValue(name) {
			i++
		}
	}
	if split < 0 {
		return 0, false
	}
	if exit := checkArgs(args); exit != nil {
		return printClapExit(exit), true
	}
	config, listen, exit := egressProxyConfig(args[split+1:])
	if exit != nil {
		return printClapExit(exit), true
	}
	if err := serveEgressProxy(config, listen); err != nil {
		fmt.Fprintln(os.Stderr, failureMessage(err.Error()))
		return 1, true
	}
	return 0, true
}

// egressProxyConfig reads the options (clap has checked names, repeats and the required one).
func egressProxyConfig(args []string) (egress.Config, string, *clapExit) {
	config := egress.Config{OrbitURL: "http://127.0.0.1:8000", OrbitInternal: "127.0.0.1:8000",
		CallsDir: "/run/orbit-sandbox/egress", CallMaxBytes: 100 * 1024 * 1024, CallMaxConnections: 20}
	listen, tokenFile := "0.0.0.0:3128", ""
	for i := 0; i < len(args); i++ {
		name, value, hasValue := cutFlag(args[i])
		if !hasValue {
			i++
			value = args[i]
		}
		name = strings.TrimPrefix(name, "--")
		opt, _ := findOption(egressProxyCommand, name)
		invalid := func(problem string) *clapExit {
			return plainError(fmt.Sprintf("invalid value '%s' for '--%s <%s>': %s", value, opt.long, opt.value, problem))
		}
		switch name {
		case "listen":
			listen = value
		case "orbit-url":
			config.OrbitURL = strings.TrimRight(value, "/")
		case "orbit-internal":
			if _, err := netip.ParseAddrPort(value); err != nil {
				return config, "", invalid("invalid socket address syntax")
			}
			config.OrbitInternal = value
		case "service-token-file":
			tokenFile = value
		case "calls-dir":
			config.CallsDir = value
		case "call-max-bytes":
			n, problem := clapUint(value, 64)
			if problem != "" {
				return config, "", invalid(problem)
			}
			config.CallMaxBytes = n
		case "call-max-connections":
			n, problem := clapUint(value, strconv.IntSize)
			if problem != "" {
				return config, "", invalid(problem)
			}
			config.CallMaxConnections = int(n)
		}
	}
	raw, err := os.ReadFile(tokenFile)
	if err != nil {
		text := err.Error()
		var errno syscall.Errno
		if errors.As(err, &errno) {
			text = fmt.Sprintf("%s (os error %d)", osErrorText(errno), int(errno))
		}
		return config, "", &clapExit{code: 1, text: failureMessage(tokenFile + ": " + text)}
	}
	config.ServiceToken = strings.TrimSpace(string(raw))
	if len(config.ServiceToken) < 32 {
		return config, "", &clapExit{code: 1, text: failureMessage("the service token is too short")}
	}
	return config, listen, nil
}

// clapUint is clap's parse of an unsigned number and its error text.
func clapUint(value string, bits int) (uint64, string) {
	if value == "" {
		return 0, "cannot parse integer from empty string"
	}
	digits := strings.TrimPrefix(value, "+")
	n, err := strconv.ParseUint(digits, 10, bits)
	if err != nil {
		if digits != "" && strings.Trim(digits, "0123456789") == "" {
			return 0, "number too large to fit in target type"
		}
		return 0, "invalid digit found in string"
	}
	return n, ""
}

func serveEgressProxy(config egress.Config, listen string) error {
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("egress proxy listening", "listen", listen)
	return egress.Serve(ctx, config, egress.SystemDialer{}, listener)
}
