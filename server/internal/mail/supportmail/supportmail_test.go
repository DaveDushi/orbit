package supportmail

import (
	"bytes"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// Fork (S6): inbound parsing, HTML cleaning and reply threading of the support desk.

func raw(headers, body string) []byte { return []byte(headers + "\r\n\r\n" + body) }

func TestAPlainMessageKeepsSenderSubjectAndText(t *testing.T) {
	email, err := Parse(raw("From: Ada Lovelace <Ada@Example.com>\r\nTo: support@orbit.test\r\nSubject: Login\r\n\tbroken\r\nMessage-ID: <abc@example.com>",
		"Hello,\r\nI cannot log in.\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if email.FromAddress != "ada@example.com" || email.FromName != "Ada Lovelace" || len(email.To) != 1 ||
		email.To[0] != "support@orbit.test" || email.Subject != "Login broken" || email.MessageID != "abc@example.com" ||
		!strings.Contains(email.Text, "I cannot log in.") || email.HTML != nil || email.Automatic || email.Unverified {
		t.Fatalf("%+v", email)
	}
}

func TestEncodedHeadersAreDecoded(t *testing.T) {
	email, err := Parse(raw("From: =?UTF-8?B?SsO8cmdlbg==?= <j@example.com>\r\nSubject: =?UTF-8?Q?Gr=C3=BC=C3=9Fe_aus_K=C3=B6ln?=", "x"))
	if err != nil || email.FromName != "Jürgen" || email.Subject != "Grüße aus Köln" {
		t.Fatalf("%v %+v", err, email)
	}
}

func TestMultipartKeepsTextHTMLAttachmentsAndContentIDs(t *testing.T) {
	body := "--outer\r\nContent-Type: multipart/related; boundary=\"rel\"\r\n\r\n--rel\r\n" +
		"Content-Type: multipart/alternative; boundary=\"alt\"\r\n\r\n" +
		"--alt\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nPlain body\r\n" +
		"--alt\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>HTML <img src=\"cid:logo@x\"></p>\r\n--alt--\r\n" +
		"--rel\r\nContent-Type: image/png\r\nContent-ID: <logo@x>\r\nContent-Disposition: inline; filename=\"logo.png\"\r\nContent-Transfer-Encoding: base64\r\n\r\niVBORw0KGgo=\r\n--rel--\r\n" +
		"--outer\r\nContent-Type: application/pdf; name=\"../../invoice.pdf\"\r\nContent-Disposition: attachment; filename=\"../../invoice.pdf\"\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQ=\r\n--outer--\r\n"
	email, err := Parse(raw("From: a@example.com\r\nSubject: Files\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=\"outer\"", body))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(email.Text, "Plain body") || email.HTML == nil || !strings.Contains(*email.HTML, "cid:logo@x") ||
		len(email.Attachments) != 2 {
		t.Fatalf("%+v", email)
	}
	logo := email.Attachments[0]
	if logo.ContentID == nil || *logo.ContentID != "logo@x" || !bytes.Equal(logo.Bytes, []byte("\x89PNG\r\n\x1a\n")) ||
		email.Attachments[1].Name != "invoice.pdf" || string(email.Attachments[1].Bytes) != "%PDF-1.4" {
		t.Fatalf("%+v", email.Attachments)
	}
}

func TestThreadingHeadersAndGeneratedIDs(t *testing.T) {
	email, _ := Parse(raw("From: a@example.com\r\nIn-Reply-To: <one@x>\r\nReferences: <zero@x> <one@x>", "x"))
	if strings.Join(email.InReplyTo, ",") != "one@x" || strings.Join(email.References, ",") != "zero@x,one@x" {
		t.Fatalf("%v %v", email.InReplyTo, email.References)
	}
	b := raw("From: a@example.com\r\nSubject: x", "x")
	first, _ := Parse(b)
	again, _ := Parse(b)
	if !strings.HasPrefix(first.MessageID, "generated-") || first.MessageID != again.MessageID {
		t.Fatal(first.MessageID)
	}
}

func TestAutoRepliesBouncesAndBulkMailAreAutomatic(t *testing.T) {
	for _, headers := range []string{"From: a@example.com\r\nAuto-Submitted: auto-replied", "From: a@example.com\r\nPrecedence: bulk",
		"From: a@example.com\r\nPrecedence: list", "From: a@example.com\r\nX-Autoreply: yes", "From: MAILER-DAEMON@example.com",
		"From: a@example.com\r\nReturn-Path: <>",
		"From: a@example.com\r\nContent-Type: multipart/report; report-type=delivery-status; boundary=\"r\""} {
		if email, _ := Parse(raw(headers, "x")); !email.Automatic {
			t.Error(headers)
		}
	}
	if email, _ := Parse(raw("From: a@example.com\r\nAuto-Submitted: no", "x")); email.Automatic {
		t.Error("Auto-Submitted: no")
	}
}

func TestFailedAuthenticationMarksTheSenderUnverified(t *testing.T) {
	check := func(results string) bool {
		email, _ := Parse(raw("From: a@example.com\r\nAuthentication-Results: mx.example; "+results, "x"))
		return email.Unverified
	}
	if !check("dmarc=fail (p=none) header.from=example.com") || !check("spf=fail smtp.mailfrom=example.com; dkim=none") ||
		check("spf=fail smtp.mailfrom=example.com; dkim=pass header.d=example.com") || check("spf=pass; dkim=pass; dmarc=pass") {
		t.Fatal("unverified: only a pass on SPF, DKIM and DMARC counts")
	}
}

const proof = "Authentication-Results: mx.cloudflare.net;\r\n\tdkim=none;\r\n\tdmarc=pass (p=QUARANTINE) header.from=acme.test;\r\n\tspf=pass smtp.mailfrom=acme.test"

func TestAForwardBySupportDomainKeepsTheOriginalCustomer(t *testing.T) {
	email, _ := Parse(raw(proof+"\r\nFrom: Acme Support <support@acme.test>\r\nSubject: FW: Export broken",
		"\r\n________________________________\r\nFrom: Ada Lovelace <ada@customer.test>\r\nSent: Monday\r\nSubject: Export broken\r\n\r\nHelp"))
	if got := email.Requester("support@acme.test"); got != (Sender{"ada@customer.test", "Ada Lovelace"}) || email.UnverifiedFor("support@acme.test") {
		t.Fatalf("%+v", got)
	}
	email, _ = Parse(raw(proof+"\r\nFrom: jane@acme.test\r\nSubject: Fwd: x",
		"---------- Forwarded message ---------\r\nFrom: Bob [mailto:bob@client.test]\r\n"))
	if email.Requester("support@acme.test").Address != "bob@client.test" {
		t.Fatal("gmail forward")
	}
	email, _ = Parse(raw("Authentication-Results: mx.cloudflare.net; dkim=pass header.d=acme.test header.s=s1\r\nFrom: support@acme.test\r\nReply-To: Ada <ada@customer.test>", "x"))
	if email.Requester("support@acme.test").Address != "ada@customer.test" {
		t.Fatal("reply-to")
	}
}

func TestAnUnprovenForwardKeepsFromAndIsUnverified(t *testing.T) {
	headers := "From: x@acme.test\r\nReply-To: eve@attacker.test"
	body := "-----Original Message-----\r\nFrom: Eve <eve@attacker.test>\r\n"
	for _, prefix := range []string{"", "Authentication-Results: mx.cloudflare.net; dmarc=none\r\n" + proof + "\r\n",
		"Authentication-Results: mx.attacker.test; dmarc=pass header.from=acme.test\r\n",
		"Authentication-Results: mx.cloudflare.net; dkim=pass header.d=attacker.test; dmarc=pass header.from=attacker.test\r\n",
		proof + "\r\nAuthentication-Results: spf.protection.outlook.com; dmarc=fail header.from=acme.test\r\n"} {
		email, _ := Parse(raw(prefix+headers, body))
		if email.Requester("support@acme.test").Address != "x@acme.test" || !email.UnverifiedFor("support@acme.test") {
			t.Errorf("%q", prefix)
		}
	}
	email, _ := Parse(raw(proof+"\r\n"+headers, body))
	if email.Requester("support@acme.test").Address != "eve@attacker.test" || email.UnverifiedFor("support@acme.test") {
		t.Fatal("proven forward")
	}
}

func TestNonEmailsAndMissingSendersAreRefused(t *testing.T) {
	if _, err := Parse(nil); err != NotEmail {
		t.Errorf("empty: %v", err)
	}
	for _, headers := range []string{"Subject: no sender", "From: not an address"} {
		if _, err := Parse(raw(headers, "x")); err != NoSender {
			t.Errorf("%s: %v", headers, err)
		}
	}
}

func TestHTMLIsCleaned(t *testing.T) {
	if out := SanitizeHTML("<p>Hi</p><script>alert(1)</script><style>p{color:red}</style><form action=\"https://evil.test\"><input name=\"x\"><button>Go</button></form><iframe src=\"https://evil.test\"></iframe><object data=\"x\"></object><svg><script>alert(2)</script></svg>", nil); out != "<p>Hi</p>" {
		t.Errorf("%q", out)
	}
	out := SanitizeHTML("<a href=\"https://example.com/x\">x</a>", nil)
	if !strings.Contains(out, `target="_blank"`) || !strings.Contains(out, `rel="noopener noreferrer nofollow"`) {
		t.Errorf("%q", out)
	}
	out = SanitizeHTML("<img src=\"cid:logo@x\" alt=\"Logo\"><img src=\"CID:<missing@x>\"><img src=\"https://tracker.test/pixel.gif\"><img src=\"/relative.png\"><a href=\"/admin\">r</a>",
		map[string]string{"logo@x": "/api/v1/workspaces/w/tasks/t/attachments/a/download"})
	if !strings.Contains(out, `src="/api/v1/workspaces/w/tasks/t/attachments/a/download"`) || strings.Contains(out, "missing") ||
		!strings.Contains(out, "tracker.test") || strings.Contains(out, "relative.png") || strings.Contains(out, "/admin") {
		t.Errorf("%q", out)
	}
}

func TestThreadIDsAndSubjects(t *testing.T) {
	key := &[32]byte{3}
	task := id.New()
	messageID := MessageID(key, task, "support.example.com")
	if got, ok := TaskOf(key, messageID); !ok || got != task || !strings.HasSuffix(messageID, "@support.example.com") {
		t.Fatal(messageID)
	}
	if _, ok := TaskOf(&[32]byte{4}, messageID); ok {
		t.Error("another key")
	}
	if _, ok := TaskOf(key, strings.Replace(messageID, task.String(), id.New().String(), 1)); ok {
		t.Error("forged task")
	}
	if _, ok := TaskOf(key, strings.Replace(messageID, "@", ".x@", 1)); ok {
		t.Error("extra part")
	}
	for subject, want := range map[string]string{"Re: Login [#SUP-12]": "SUP12", "[#x] then [#ab2-7]": "AB27", "[#SUP-0]": "",
		"[#SUP-12": "", "[#S P-1]": "", "SUP-12": ""} {
		key, number, ok := SubjectTag(subject)
		got := ""
		if ok {
			got = key + string(rune('0'+number%10))
			if number >= 10 {
				got = key + "12"
			}
		}
		if got != want {
			t.Errorf("%q: %q", subject, got)
		}
	}
	for in, want := range map[string]string{"Login": "Re: Login [#SUP-1]", "RE: re: Login [#SUP-1]": "Re: Login [#SUP-1]",
		"  ": "Re: Your request [#SUP-1]", "Ré": "Re: Ré [#SUP-1]"} {
		if got := ReplySubject(in, "SUP-1"); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
