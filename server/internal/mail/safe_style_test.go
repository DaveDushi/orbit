package mail

import (
	"strings"
	"testing"
)

func TestSafeStyleKeepsAllowedDeclarations(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"color:#1F6FEB;font-weight:bold", "color: #1f6feb; font-weight: bold"},
		{"COLOR: Red !important; background-color: rgb(1, 2,3)", "color: red; background-color: rgb(1, 2, 3)"},
		{"font-family: 'Helvetica Neue', Arial, sans-serif", "font-family: 'helvetica neue', arial, sans-serif"},
		{"font-family: Comic, Papyrus", ""},
		{"padding: 0 8px 4px; margin:0 auto; border: 1px solid #ccc; border-radius: 4px",
			"padding: 0 8px 4px; margin: 0 auto; border: 1px solid #ccc; border-radius: 4px"},
		{"width: 120px; max-width: 100%; height: 3em", "width: 120px; max-width: 100%"},
		{"line-height: 1.4; font-size: 13px; text-align: center; display: inline-block",
			"line-height: 1.4; font-size: 13px; text-align: center; display: inline-block"},
		{"display: flex; position: absolute; top: 0", ""},
		{"text-decoration: underline; vertical-align: middle; white-space: nowrap",
			"text-decoration: underline; vertical-align: middle; white-space: nowrap"},
	} {
		if got := SafeStyle(c.in); got != c.want {
			t.Errorf("SafeStyle(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSafeStyleDropsDangerousCSS(t *testing.T) {
	for _, in := range []string{
		"background: url(javascript:alert(1))",
		"background-image: url(https://x.test/a.png)",
		"color: expression(alert(1))",
		"width: expression(alert(1))",
		"@import 'https://x.test/a.css'",
		"color: red; behavior: url(x.htc)",
		"-moz-binding: url(x.xml#xss)",
		"color: var(--x)",
		"width: calc(100% - url(x))",
		"color: \\72 ed",
		"background: \\75 rl(javascript:alert(1))",
		"color: red /* comment */",
		"color: \"red; background: url(x)\"",
		"font-family: 'Arial; color: red",
		"color: red\x00",
		"color: réd",
		"position: fixed",
		"color: rgb(1, 2, url(x))",
	} {
		got := SafeStyle(in)
		for _, bad := range []string{"url", "expression", "import", "behavior", "binding", "var(", "calc", "\\", "/*", "position", "\""} {
			if strings.Contains(got, bad) {
				t.Errorf("SafeStyle(%q) = %q keeps %q", in, got, bad)
			}
		}
	}
	// a broken quote is not kept, nor the declaration it broke
	if got := SafeStyle("font-family: 'x;color:red"); strings.ContainsAny(got, "'\"") || strings.Contains(got, "font") {
		t.Errorf("broken quote: %q", got)
	}
}

func TestCleanHTMLKeepsSafeStylesAndTableAttributes(t *testing.T) {
	in := `<table width="100%" cellpadding="4" cellspacing="0" border="0" onclick="x()" style="border-collapse:collapse">` +
		`<tr><td valign="top" width="80" style="color:#0a5;padding:4px"><img src="https://a.test/logo.png" width="64" height="20" border="0" style="display:block"></td>` +
		`<td width="javascript:x" style="background:url(javascript:alert(1))" class="x">Ann</td></tr></table>`
	got := CleanHTML(in)
	for _, want := range []string{`width="100%"`, `cellpadding="4"`, `cellspacing="0"`, `border="0"`,
		`style="border-collapse: collapse"`, `valign="top"`, `width="80"`, `style="color: #0a5; padding: 4px"`,
		`width="64"`, `height="20"`, `style="display: block"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	for _, bad := range []string{"onclick", "javascript", "url(", "class="} {
		if strings.Contains(got, bad) {
			t.Errorf("%q survived in %s", bad, got)
		}
	}
	out := CleanOutgoingHTML(`<p style="color:red;position:absolute">Hi</p><img src="cid:a@b" style="width:10px">`)
	if !strings.Contains(out, `<p style="color: red">`) || !strings.Contains(out, `src="cid:a@b" style="width: 10px"`) {
		t.Error(out)
	}
	if sig := CleanOutgoingHTML(`<div class="orbit-signature x"><p class="orbit-signature">a</p></div><div class="orbit-signature">b</div>`); sig !=
		`<div><p>a</p></div><div class="orbit-signature">b</div>` {
		t.Error(sig)
	}
	// clean twice is the same (a draft is cleaned on save and again on send)
	if again := CleanHTML(got); again != got {
		t.Errorf("not stable:\n%s\n%s", got, again)
	}
}

func TestQuoteReplyKeepsTheDefaults(t *testing.T) {
	got := QuoteReply(`<p style="color:red">Hi</p>`, "", "a@b.test", 0)
	if strings.Contains(got, "style=") {
		t.Error(got)
	}
}
