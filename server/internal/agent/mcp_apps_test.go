package agent

// Unit tests of the MCP Apps rules (mcp_apps.go).

import (
	"strings"
	"testing"
)

func TestToolsKeepTheirAppAndWhoMayCallThem(t *testing.T) {
	kept := keptUI(map[string]any{"_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://a/b",
		"visibility": []any{"app", "admin"}}}})
	if Canonical(kept) != `{"resourceUri":"ui://a/b","visibility":["app"]}` {
		t.Fatal(Canonical(kept))
	}
	tool := map[string]any{"ui": decodedObject(Canonical(kept))}
	if resourceURI(tool) != "ui://a/b" || !visibleTo(tool, "app") || visibleTo(tool, "model") {
		t.Fatal("kept app tool")
	}
	// The deprecated flat key, and the default visibility.
	flat := map[string]any{"ui": keptUI(map[string]any{"_meta": map[string]any{"ui/resourceUri": "ui://flat"}})}
	if resourceURI(flat) != "ui://flat" || !visibleTo(flat, "model") || !visibleTo(flat, "app") {
		t.Fatal("flat key")
	}
	if keptUI(map[string]any{"name": "plain"}) != nil || !visibleTo(map[string]any{"name": "plain"}, "model") {
		t.Fatal("plain tool")
	}
	// Not a ui:// URI: no app.
	for _, uri := range []string{"https://evil.example.com", "ui://", "ui://a b", "ui://a\nb"} {
		if keptUI(map[string]any{"_meta": map[string]any{"ui": map[string]any{"resourceUri": uri}}}) != nil {
			t.Errorf("%q", uri)
		}
	}
}

func TestCSPSourcesArePlainOrigins(t *testing.T) {
	https := []string{"https"}
	for entry, want := range map[string]string{"https://CDN.example.com/": "https://cdn.example.com",
		"https://*.example.com:8443": "https://*.example.com:8443"} {
		if got, ok := cspDomain(entry, https); !ok || got != want {
			t.Errorf("%s: %q", entry, got)
		}
	}
	if got, ok := cspDomain("wss://live.example.com", []string{"https", "wss"}); !ok || got != "wss://live.example.com" {
		t.Error(got)
	}
	for _, bad := range []string{"*", "'unsafe-eval'", "data:", "https:", "http://cdn.example.com", "wss://live.example.com",
		"https://localhost", "https://cdn.example.com/path", "https://cdn.example.com; script-src *",
		"https://a.example.com 'unsafe-inline'", "https://*.*.example.com", "https://a..example.com",
		"https://-a.example.com", "https://a.example.com:", "https://a.example.com:123456", "https://a.example.com?x"} {
		if _, ok := cspDomain(bad, https); ok {
			t.Errorf("%q is dropped", bad)
		}
	}
}

func resourceOf(item map[string]any) any { return map[string]any{"contents": []any{item}} }

func TestAResourceMustBeAnMcpAppOfThatURIAndSmall(t *testing.T) {
	ok, err := checkAppResource("ui://a", resourceOf(map[string]any{"uri": "ui://a",
		"mimeType": "text/html; profile=mcp-app", "text": "<p>x</p>"}))
	if err != nil || ok.html != "<p>x</p>" || Canonical(ok.meta) != `{"csp":{},"permissions":{}}` {
		t.Fatal(ok, err)
	}
	blob, err := checkAppResource("ui://a", resourceOf(map[string]any{"uri": "ui://a",
		"mimeType": mcpAppMimeType, "blob": "PHA+eDwvcD4="}))
	if err != nil || blob.html != "<p>x</p>" {
		t.Fatal(blob, err)
	}
	for _, bad := range []struct {
		uri  string
		item map[string]any
	}{
		{"ui://b", map[string]any{"uri": "ui://a", "mimeType": mcpAppMimeType, "text": "x"}},
		{"ui://a", map[string]any{"uri": "ui://a", "mimeType": "text/html", "text": "x"}},
		{"ui://a", map[string]any{"uri": "ui://a", "mimeType": mcpAppMimeType}},
		{"ui://a", map[string]any{"uri": "ui://a", "mimeType": mcpAppMimeType, "text": "  "}},
		{"ui://a", map[string]any{"uri": "ui://a", "mimeType": mcpAppMimeType, "blob": "not base64!"}},
		{"ui://a", map[string]any{"uri": "ui://a", "mimeType": mcpAppMimeType, "blob": "//79"}},
		{"ui://a", map[string]any{"uri": "ui://a", "mimeType": mcpAppMimeType, "text": strings.Repeat("x", 2*1024*1024+1)}},
	} {
		if _, err := checkAppResource(bad.uri, resourceOf(bad.item)); err == nil {
			t.Errorf("%v is refused", bad.item["mimeType"])
		}
	}
	if _, err := checkAppResource("ui://a", map[string]any{}); err == nil {
		t.Fatal("no contents")
	}
}

func TestThePolicyHasTheDeclaredDomainsButNeverOrbit(t *testing.T) {
	checked, err := checkAppResource("ui://a", resourceOf(map[string]any{"uri": "ui://a", "mimeType": mcpAppMimeType,
		"text": "<p>x</p>", "_meta": map[string]any{"ui": map[string]any{
			"csp": map[string]any{
				"connectDomains":  []any{"https://api.example.net", "https://orbit.example.com", "https://*.example.com"},
				"resourceDomains": []any{"https://cdn.example.net"},
				"frameDomains":    []any{"https://www.youtube.com"},
				"baseUriDomains":  []any{"https://cdn.example.net"},
			},
			"permissions": map[string]any{"camera": map[string]any{}, "geolocation": map[string]any{},
				"clipboardWrite": map[string]any{}},
		}}}))
	if err != nil {
		t.Fatal(err)
	}
	if Canonical(checked.meta["permissions"]) != `{"clipboardWrite":{}}` {
		t.Fatal(Canonical(checked.meta))
	}
	want := "default-src 'none'; script-src 'unsafe-inline' https://cdn.example.net; " +
		"style-src 'unsafe-inline' https://cdn.example.net; img-src data: blob: https://cdn.example.net; " +
		"font-src data: https://cdn.example.net; media-src data: blob: https://cdn.example.net; " +
		"connect-src https://api.example.net; frame-src https://www.youtube.com; " +
		"base-uri https://cdn.example.net; object-src 'none'; form-action 'none'; " +
		"frame-ancestors https://orbit.example.com; sandbox allow-scripts"
	// As built from the stored (decoded) metadata, too.
	for _, meta := range []map[string]any{checked.meta, decodedObject(Canonical(checked.meta))} {
		if got := appContentSecurityPolicy(meta, "https://orbit.example.com"); got != want {
			t.Fatalf("%s\nwant %s", got, want)
		}
	}
	// Nothing declared: the restrictive default.
	policy := appContentSecurityPolicy(map[string]any{}, "http://127.0.0.1:4797")
	if !strings.Contains(policy, "script-src 'unsafe-inline';") || !strings.Contains(policy, "connect-src 'none';") ||
		!strings.Contains(policy, "frame-src 'none';") || !strings.Contains(policy, "base-uri 'none';") ||
		strings.Contains(policy, "'self'") {
		t.Fatal(policy)
	}
	for _, source := range []string{"https://orbit.example.com", "https://orbit.example.com:443", "https://*.example.com",
		"https://*.orbit.example.com", "https://app.orbit.example.com", "wss://orbit.example.com"} {
		if !namesOrbit(source, "orbit.example.com") {
			t.Errorf("%s names Orbit", source)
		}
	}
	for _, source := range []string{"https://example.com", "https://other.example.com", "https://*.other.example.com",
		"https://orbit.example.com.evil.net", "https://notorbit.example.com"} {
		if namesOrbit(source, "orbit.example.com") {
			t.Errorf("%s does not name Orbit", source)
		}
	}
	if appPlainText("Demo <@everyone> *counter*\n[x](y)", 150) != "Demo @everyone counter x (y)" {
		t.Fatal(appPlainText("Demo <@everyone> *counter*\n[x](y)", 150))
	}
}
