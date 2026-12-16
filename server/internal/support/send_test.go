package support

import (
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/tasks"
)

// Fork (S6): the support desk's outbound mail rules.

func outgoing() *tasks.SupportOutgoing {
	parent := "abc@example.org"
	return &tasks.SupportOutgoing{FromAddress: "support@example.com", FromName: "Acme Support", To: "ada@example.org",
		Subject: "Re: Login [#SUP-1]", Body: "Hello Ada", HeaderID: "orbit.x.y.z@example.com", InReplyTo: &parent,
		References: "zero@example.org abc@example.org"}
}

func TestAReplyCarriesThreadingHeaders(t *testing.T) {
	message, f := buildMessage(outgoing(), time.Unix(0, 0))
	if f != nil {
		t.Fatal(f.text)
	}
	text := string(message)
	for _, want := range []string{"From: \"Acme Support\" <support@example.com>\r\nTo: ada@example.org\r\n",
		"Message-ID: <orbit.x.y.z@example.com>", "In-Reply-To: <abc@example.org>",
		"References: <zero@example.org> <abc@example.org>", "Hello Ada"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q not in %q", want, text)
		}
	}
}

func TestSMTPErrorsExplainAnswersAndNeverShowThePassword(t *testing.T) {
	text := explain("permanent error (535): 5.7.139 Authentication unsuccessful, SmtpClientAuthentication is disabled for the Mailbox. p@ss w0rd",
		"p@ss w0rd", "smtp.office365.com")
	if !strings.Contains(text, "Authenticated SMTP") || strings.Contains(text, "p@ss w0rd") {
		t.Error(text)
	}
	if !strings.Contains(explain("permanent error (550): 5.7.30 Basic authentication is not supported", "", "smtp.office365.com"), "5.7.30") {
		t.Error("5.7.30")
	}
	text = explain("permanent error (535): 5.7.3 Authentication unsuccessful cEBzcyB3MHJk", "p@ss w0rd", "smtp.office365.com")
	if !strings.Contains(text, "user name or password") || strings.Contains(text, "cEBzcyB3MHJk") {
		t.Error(text)
	}
	if !strings.Contains(explain("permanent error (535): 5.7.8 Authentication failed", "", "SMTP.mx.cloudflare.net"), "api_token") ||
		!strings.Contains(explain("permanent error (550): 5.7.1 Recipient denied", "", "smtp.mx.cloudflare.net"), "Workers Paid") ||
		!strings.HasPrefix(explain("permanent error (550): 5.7.1 Relay denied", "", "smtp.example.com"), "The mail server refused") {
		t.Error("cloudflare answers")
	}
}

func TestTheServersOwnMessageIDIsKept(t *testing.T) {
	ours := "orbit.x.y.z@example.com"
	if got := assignedMessageID("2.0.0 Ok <jZTWt0pQO4p2@example.com>", ours); got == nil || *got != "jZTWt0pQO4p2@example.com" {
		t.Error("cloudflare id")
	}
	for _, answer := range []string{"2.0.0 OK <orbit.x.y.z@example.com> [Hostname=X]", "2.0.0 Ok: queued as 4ABC",
		"Ok <no-at-sign>", "Ok <a b@example.com>", ""} {
		if got := assignedMessageID(answer, ours); got != nil {
			t.Errorf("%q: %q", answer, *got)
		}
	}
}

func TestLineBreaksCannotAddHeaders(t *testing.T) {
	for _, change := range []func(*tasks.SupportOutgoing){
		func(o *tasks.SupportOutgoing) { o.Subject = "Hi\r\nBcc: victim@example.com" },
		func(o *tasks.SupportOutgoing) { o.To = "ada@example.org\r\nBcc: victim@example.com" },
		func(o *tasks.SupportOutgoing) { o.To = "ada@example.org, eve@example.com" },
	} {
		bad := outgoing()
		change(bad)
		if _, f := buildMessage(bad, time.Now()); f == nil {
			t.Errorf("%+v", bad)
		}
	}
}

func TestSMTPHostsMustBePublicSMTPServersOutsideDevelopment(t *testing.T) {
	for host, want := range map[string]bool{"smtp.example.com": true, "127.0.0.1": false, "10.0.0.5": false,
		"[::1]": false, "localhost": false, "mail.internal": false, "smtp.example.com/x": false} {
		if got := tasks.SMTPHostAllowed(host, 587, false); got != want {
			t.Errorf("%s: %v", host, got)
		}
	}
	if !tasks.SMTPHostAllowed("smtp.example.com", 465, false) || tasks.SMTPHostAllowed("smtp.example.com", 6379, false) ||
		!tasks.SMTPHostAllowed("127.0.0.1", 1025, true) || tasks.SMTPHostAllowed("", 1025, true) {
		t.Error("ports")
	}
}
