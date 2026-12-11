package mail

import (
	"strings"
	"testing"
)

func TestFillSignatureEscapesValuesAndDropsEmptyLines(t *testing.T) {
	values := SignatureValues{Name: `Erol "E" <script>`, Title: "", Email: "erol@wellrox.com", Phone: "{name}",
		Company: "Wellrox & Co"}
	got := FillSignature(`<p style="color:#0a5">{name}</p><p><span>{title}</span></p>{title}<br>`+
		`<div>Tel {phone}</div><a href="mailto:{email}">{email}</a> – {company}`, values)
	want := `<p style="color: #0a5">Erol "E" &lt;script&gt;</p><div>Tel {name}</div>` +
		`<a href="mailto:erol@wellrox.com" rel="noopener noreferrer">erol@wellrox.com</a> – Wellrox &amp; Co`
	if got != want {
		t.Fatalf("\n got: %s\nwant: %s", got, want)
	}
	// a value cannot open an attribute or a URL scheme
	got = FillSignature(`<a href="{phone}" title="{name}">x</a>`, SignatureValues{Phone: "javascript:alert(1)",
		Name: `" onclick="x()`})
	if strings.Contains(got, "javascript") || strings.Contains(got, `onclick="`) {
		t.Fatal(got)
	}
}
