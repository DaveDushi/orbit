package mailer

// Fork (S6b): an invitation to a workspace with a logo also has an HTML part that shows the logo as an inline image
// (mail.rs invitation and message): multipart/alternative of the plain text and a multipart/related of the HTML
// and the logo (cid:logo), as lettre 0.11 builds it.

import (
	"crypto/rand"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"
)

// EmailImage is an image sent inside the email (a workspace logo), not as a link: mail clients block remote images,
// and the server may not be reachable from the reader's mail client.
type EmailImage struct {
	MimeType string
	Bytes    []byte
}

// InvitationWithLogo is templates::invitation with the workspace logo: with logo, the email also has an HTML part
// that shows it above the same text. nil logo is Invitation.
func InvitationWithLogo(to, workspace string, channels []string, url string, logo *EmailImage) OutgoingEmail {
	email := Invitation(to, workspace, channels, url)
	if logo == nil {
		return email
	}
	invited := escapeHTML(invitedText(workspace, channels))
	html := `<!doctype html><html><body style="font-family:system-ui,sans-serif;font-size:15px;line-height:1.5">` +
		`<p><img src="cid:logo" alt="" width="48" height="48" style="border-radius:10px"></p>` +
		`<p>You have been invited ` + invited + ` on Orbit.</p>` +
		`<p><a href="` + escapeHTML(url) + `">Accept the invitation</a></p>` +
		`<p>The link expires in 7 days. If you did not expect this invitation, ignore this email.</p>` +
		`</body></html>`
	email.HTML, email.Logo = &html, logo
	return email
}

func escapeHTML(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(text)
}

// buildRelatedMessage is mail.rs message() with an HTML part: the headers lettre writes for
// Message::builder().from().to().subject().multipart(), then the parts.
func buildRelatedMessage(fromName, fromAddress string, email OutgoingEmail, now time.Time) []byte {
	var out strings.Builder
	out.WriteString("From: ")
	w := newHeaderWriter(&out, len("From: "))
	if fromName != "" {
		w.quotedString(fromName)
		w.space()
		w.writeStr("<")
	}
	w.writeStr(fromAddress)
	if fromName != "" {
		w.writeStr(">")
	}
	w.flush()
	out.WriteString("\r\nTo: ")
	out.WriteString(email.To)
	out.WriteString("\r\nSubject: ")
	headerValue(&out, "Subject", email.Subject)
	out.WriteString("\r\nMIME-Version: 1.0\r\nDate: ")
	out.WriteString(now.UTC().Format("Mon, 02 Jan 2006 15:04:05") + " +0000")
	out.WriteString("\r\n")

	related := []string{textPart("text/html; charset=utf-8", *email.HTML)}
	if email.Logo != nil {
		encoding, encoded := encodeBinary(email.Logo.Bytes)
		related = append(related, "Content-ID: <logo>\r\nContent-Disposition: inline\r\nContent-Type: "+
			email.Logo.MimeType+"\r\nContent-Transfer-Encoding: "+encoding+"\r\n\r\n"+encoded)
	}
	alternative := []string{textPart("text/plain; charset=utf-8", email.Body), multipart("related", related)}
	out.WriteString(multipart("alternative", alternative))
	return []byte(out.String())
}

// textPart is SinglePart::plain / SinglePart::html: its headers, a blank line and the encoded body.
func textPart(contentType, body string) string {
	encoding, encoded := encodeBody(body)
	return "Content-Type: " + contentType + "\r\nContent-Transfer-Encoding: " + encoding + "\r\n\r\n" + encoded
}

// multipart is MultiPart's format: its Content-Type with a new boundary, a blank line, each part after the
// boundary line, and the closing boundary line.
func multipart(kind string, parts []string) string {
	boundary := makeBoundary()
	var out strings.Builder
	out.WriteString("Content-Type: ")
	headerValue(&out, "Content-Type", "multipart/"+kind+`; boundary="`+boundary+`"`)
	out.WriteString("\r\n\r\n")
	for _, part := range parts {
		out.WriteString("--" + boundary + "\r\n")
		out.WriteString(part)
		// A nested multipart ends with its closing boundary line already.
		if !strings.HasPrefix(part, "Content-Type: multipart/") {
			out.WriteString("\r\n")
		}
	}
	out.WriteString("--" + boundary + "--\r\n")
	return out.String()
}

// encodeBinary is lettre's Body::new for a Vec<u8>: bytes that are not UTF-8 are base64; others are chosen as text,
// without line ending changes.
func encodeBinary(b []byte) (string, string) {
	if !utf8.Valid(b) {
		return "base64", base64Lines(b)
	}
	switch encoding := chooseEncoding(string(b)); encoding {
	case "quoted-printable":
		return encoding, quotedPrintable(b)
	case "base64":
		return encoding, base64Lines(b)
	default:
		return encoding, string(b)
	}
}

// makeBoundary is lettre's make_boundary: 40 random letters and digits.
func makeBoundary() string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 40)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			panic(err)
		}
		b[i] = alphabet[n.Int64()]
	}
	return string(b)
}
