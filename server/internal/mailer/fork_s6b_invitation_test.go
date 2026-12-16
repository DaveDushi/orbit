package mailer

import (
	"bytes"
	"encoding/base64"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Fork (S6b): the invitation with a logo is byte-equal to the golden message (testdata: captured from production
// release b1933fe through an SMTP stand-in; boundaries and Date differ on every message).
func TestInvitationWithLogoIsTheGoldenMessage(t *testing.T) {
	want, err := os.ReadFile("testdata/fork_s6b_invitation.eml")
	if err != nil {
		t.Fatal(err)
	}
	logo, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAQAAAAECAIAAAAmkwkpAAAAEElEQVR4nGP4z8AARwzEcQCukw/x0F8jngAAAABJRU5ErkJggg==")
	email := InvitationWithLogo("guest@example.test", "Orbit Development", nil,
		"http://127.0.0.1:4780/accept-invitation?token=Y1-cpG-1ZJTr9O-0kGpHx3kTn4-iYiEnLk8uVnqRJjI",
		&EmailImage{MimeType: "image/png", Bytes: logo})
	got := buildRelatedMessage("Orbit Dev", "orbit@example.test", email, time.Now())
	mask := func(message []byte) []byte {
		message = regexp.MustCompile(`Date: [^\r]*`).ReplaceAll(message, []byte("Date: X"))
		boundaries := regexp.MustCompile(`boundary="([A-Za-z0-9]{40})"`).FindAllSubmatch(message, -1)
		if len(boundaries) != 2 {
			t.Fatalf("boundaries: %d", len(boundaries))
		}
		for i, b := range boundaries {
			message = bytes.ReplaceAll(message, b[1], []byte{byte('A' + i)})
		}
		return message
	}
	if !bytes.Equal(mask(got), mask(want)) {
		t.Fatalf("got:\n%s\nwant:\n%s", mask(got), mask(want))
	}
	// The plain text part stays as without a logo.
	if plain := Invitation("guest@example.test", "Orbit Development", nil, "u"); plain.HTML != nil ||
		!strings.HasPrefix(InvitationWithLogo("g", "Orbit Development", nil, "u", nil).Body, "You have been invited to join") {
		t.Fatal("an invitation without a logo has an HTML part")
	}
}

// an_invitation_with_a_logo_shows_it_inline_and_escapes_the_names
func TestInvitationWithLogoEscapesTheNames(t *testing.T) {
	logo := &EmailImage{MimeType: "image/png", Bytes: []byte{1, 2, 3}}
	email := InvitationWithLogo("g@example.com", "<b>Acme</b> & Co", nil, "https://orbit.test/accept-invitation?token=a&b", logo)
	html := *email.HTML
	if !strings.Contains(html, `<img src="cid:logo"`) || !strings.Contains(html, "&quot;&lt;b&gt;Acme&lt;/b&gt; &amp; Co&quot;") ||
		!strings.Contains(html, `href="https://orbit.test/accept-invitation?token=a&amp;b"`) || email.Logo != logo ||
		!strings.HasPrefix(email.Body, `You have been invited to join the workspace "<b>Acme</b> & Co"`) {
		t.Fatalf("email: %+v %s", email, html)
	}
}
