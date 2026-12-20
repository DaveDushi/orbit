package host

// proxy.go: the only way out of a browser's sandbox. Chromium's proxy setting points at 127.0.0.1:3128 inside the
// sandbox's own network namespace; the sandbox's forwarder passes each connection to this proxy's Unix socket. The
// proxy resolves the name itself, refuses every address that is not public (loopback, private, link-local and so
// the cloud metadata address, CGNAT, multicast, reserved, IPv6 unique-local …: files.IsPublicIP) and connects to
// the address it checked, so a name that resolves to a VM-internal address (DNS rebinding) cannot reach Orbit,
// Postgres or any other service of the VM. HTTPS goes through CONNECT; plain HTTP as one absolute-form request per
// connection. There is no UDP path at all.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/files"
)

// blockedPorts: mail submission (a browser has no reason to speak SMTP; spam from the VM would hurt its IP).
var blockedPorts = []uint16{25, 465, 587, 2525}

const maxProxyConnections = 256

// Resolver finds a host's addresses (net.DefaultResolver; tests give their own).
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Proxy filters one browser's connections.
type Proxy struct {
	Resolver Resolver
	// TestAllow: host:port pairs that may be dialed although they are not public (an e2e test page on the VM).
	// Empty in production.
	TestAllow []string
	// Bytes counts what the browser sent and received.
	Bytes atomic.Int64
	open  atomic.Int64
}

// CheckTarget is the proxy's decision for host:port: the address to dial, or why not.
func (p *Proxy) CheckTarget(ctx context.Context, host string, port uint16) (netip.AddrPort, error) {
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if host == "" || port == 0 {
		return netip.AddrPort{}, errors.New("no host")
	}
	if slices.Contains(blockedPorts, port) {
		return netip.AddrPort{}, errors.New("port not allowed")
	}
	if slices.Contains(p.TestAllow, net.JoinHostPort(host, strconv.Itoa(int(port)))) {
		if ip, err := netip.ParseAddr(host); err == nil {
			return netip.AddrPortFrom(ip, port), nil
		}
	}
	var addresses []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addresses = []netip.Addr{ip}
	} else {
		resolver := p.Resolver
		if resolver == nil {
			resolver = net.DefaultResolver
		}
		lookup, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		found, err := resolver.LookupNetIP(lookup, "ip", host)
		if err != nil || len(found) == 0 {
			return netip.AddrPort{}, errors.New("host not found")
		}
		addresses = found
	}
	// Every address must be public: a name with one internal address is refused as a whole.
	for _, ip := range addresses {
		if !files.IsPublicIP(ip.Unmap()) {
			return netip.AddrPort{}, errors.New("address not allowed")
		}
	}
	return netip.AddrPortFrom(addresses[0].Unmap(), port), nil
}

// Serve answers the browser's connections until the listener closes.
func (p *Proxy) Serve(ctx context.Context, listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		if p.open.Load() >= maxProxyConnections {
			conn.Close()
			continue
		}
		p.open.Add(1)
		go func() {
			defer p.open.Add(-1)
			p.handle(ctx, conn)
		}()
	}
}

func (p *Proxy) handle(ctx context.Context, client net.Conn) {
	defer client.Close()
	_ = client.SetReadDeadline(time.Now().Add(30 * time.Second))
	reader := bufio.NewReader(client)
	request, err := http.ReadRequest(reader)
	if err != nil {
		return
	}
	_ = client.SetReadDeadline(time.Time{})
	refuse := func(status int, text string) {
		_, _ = io.WriteString(client, "HTTP/1.1 "+strconv.Itoa(status)+" "+http.StatusText(status)+
			"\r\nContent-Type: text/plain\r\nConnection: close\r\nContent-Length: "+strconv.Itoa(len(text))+"\r\n\r\n"+text)
	}
	host, portText := request.Host, ""
	if request.Method == http.MethodConnect {
		host, portText, err = net.SplitHostPort(request.Host)
	} else {
		if request.URL == nil || request.URL.Scheme != "http" || request.URL.Host == "" {
			refuse(http.StatusBadRequest, "The cloud browser proxy takes absolute http addresses only.")
			return
		}
		host, portText = request.URL.Hostname(), request.URL.Port()
		if portText == "" {
			portText = "80"
		}
	}
	port, perr := strconv.ParseUint(portText, 10, 16)
	if err != nil || perr != nil {
		refuse(http.StatusBadRequest, "Bad address.")
		return
	}
	target, err := p.CheckTarget(ctx, host, uint16(port))
	if err != nil {
		refuse(http.StatusForbidden, "The cloud browser does not open this address: "+err.Error()+".")
		return
	}
	dialer := net.Dialer{Timeout: 15 * time.Second}
	upstream, err := dialer.DialContext(ctx, "tcp", target.String())
	if err != nil {
		refuse(http.StatusBadGateway, "The site did not answer.")
		return
	}
	defer upstream.Close()
	if request.Method == http.MethodConnect {
		if _, err := io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
			return
		}
	} else {
		// one request per connection: a kept-alive connection could name another host next
		request.Header.Del("Proxy-Connection")
		request.Header.Del("Proxy-Authorization")
		request.Close = true
		request.Header.Set("Connection", "close")
		request.RequestURI = ""
		if err := request.Write(upstream); err != nil {
			return
		}
	}
	p.relay(client, reader, upstream)
}

// relay copies both ways until both sides end; what the client sent after its head comes from reader.
func (p *Proxy) relay(client net.Conn, reader *bufio.Reader, upstream net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		n, _ := io.Copy(upstream, reader)
		p.Bytes.Add(n)
		if tcp, ok := upstream.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		n, _ := io.Copy(client, upstream)
		p.Bytes.Add(n)
		if unix, ok := client.(*net.UnixConn); ok {
			_ = unix.CloseWrite()
		}
	}()
	wg.Wait()
}
