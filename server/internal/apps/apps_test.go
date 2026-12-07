package apps

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Fork (S6): the Rust tests of apps/mod.rs.

const orbit = "https://orbit.example.com"

func TestAppURLsAreHTTPSWithoutCredentialsAndNeverOnOrbitsOrigin(t *testing.T) {
	u, detail := checkAppURL("HTTPS://App.Example.com:443/x?y=1", orbit, false)
	if detail != "" || u.String() != "https://app.example.com/x?y=1" {
		t.Fatalf("%q %v", detail, u)
	}
	for _, bad := range []string{"app.example.com", "/relative", "http://app.example.com", "javascript:alert(1)",
		"data:text/html,x", "https://user:pw@app.example.com", "https://user@app.example.com",
		"https://orbit.example.com/anything", "https://ORBIT.example.com:443/", "https://a;script-src*.example.com/",
		"https://a'b.example.com/"} {
		if _, detail := checkAppURL(bad, orbit, false); detail == "" {
			t.Error(bad)
		}
	}
	if _, detail := checkAppURL("http://127.0.0.1:4202/", "http://127.0.0.1:4201", true); detail != "" {
		t.Error(detail)
	}
	if _, detail := checkAppURL("http://127.0.0.1:4201/", "http://127.0.0.1:4201", true); detail == "" {
		t.Error("own origin")
	}
}

func TestRedirectURIsAreExactAndCarryNoResponseParameters(t *testing.T) {
	if detail := checkRedirectURI("https://app.example.com/cb", orbit, false); detail != "" {
		t.Error(detail)
	}
	for _, bad := range []string{"https://app.example.com", "https://App.example.com/cb", "https://app.example.com/cb#x",
		"https://app.example.com/cb?code=1", "https://orbit.example.com/cb", "http://app.example.com/cb"} {
		if checkRedirectURI(bad, orbit, false) == "" {
			t.Error(bad)
		}
	}
}

func TestTheWrapperEscapesHTMLAndAllowsOnlyTheAppsOrigin(t *testing.T) {
	app, err := parseWebURL("https://app.example.com/a?x=\"><script>&y='z")
	if err != nil {
		t.Fatal(err)
	}
	html := frameHTML("<b>\"Bad\" & 'name'</b>", app)
	for _, want := range []string{"&lt;b&gt;&quot;Bad&quot; &amp; &#39;name&#39;&lt;/b&gt;", "x=%22%3E%3Cscript%3E&amp;y=%27z",
		"<iframe data-src=\"https://app.example.com/a?", ` allow="fullscreen; clipboard-write" `} {
		if !strings.Contains(html, want) {
			t.Errorf("%q not in %s", want, html)
		}
	}
	if strings.Contains(html, "<script") || strings.Contains(html, "<b>") || strings.Contains(html, " src=") {
		t.Error(html)
	}
	if got := frameCSP(app, nil, false, ""); got != "default-src 'none'; style-src 'unsafe-inline'; frame-src https://app.example.com; frame-ancestors 'self'; base-uri 'none'; form-action 'none'" {
		t.Error(got)
	}
}

func TestSignInAddsOrbitAndTheRedirectOriginsToTheFrameSources(t *testing.T) {
	app, _ := parseWebURL("https://app.example.com/")
	if got := frameCSP(app, []string{"https://app.example.com/cb", "https://auth.example.com/cb"}, true, ""); !strings.Contains(got,
		"frame-src https://app.example.com 'self' https://auth.example.com;") {
		t.Error(got)
	}
	if got := frameCSP(app, []string{"https://auth.example.com/cb"}, true, "https://orbit-app.example.com"); !strings.Contains(got,
		"frame-src https://app.example.com 'self' https://orbit-app.example.com https://auth.example.com;") {
		t.Error(got)
	}
	if strings.Contains(frameCSP(app, nil, false, "https://orbit-app.example.com"), "orbit-app") {
		t.Error("app host without sign-in")
	}
	if unsafe, err := parseWebURL("https://a;b.example.com/"); err == nil && frameCSP(unsafe, nil, false, "") != "" {
		t.Error("unsafe host written")
	}
}

func TestTheIconsEqualTheWebListAndIncludeTheDefault(t *testing.T) {
	if !containsString(icons, defaultIcon) {
		t.Fatal("default icon")
	}
	source, err := os.ReadFile("../../../apps/web/src/features/apps/appIcons.ts")
	if err != nil {
		t.Skip("web source not here")
	}
	body := string(source)
	body = body[strings.Index(body, "APP_ICONS"):]
	body = body[strings.Index(body, "= {")+3 : strings.Index(body, "\n}")]
	var web []string
	for _, match := range regexp.MustCompile(`(?m)^\s*'?([a-z-]+)'?:`).FindAllStringSubmatch(body, -1) {
		web = append(web, match[1])
	}
	if strings.Join(web, ",") != strings.Join(icons, ",") {
		t.Errorf("%v", web)
	}
}

func TestSlugsComeFromNames(t *testing.T) {
	if slugFrom("My  Report App!") != "my-report-app" || slugFrom("!!!") != "" {
		t.Error(slugFrom("My  Report App!"))
	}
}
