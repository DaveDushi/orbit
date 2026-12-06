// Package support is the fork's support desk (Rust support_routes.rs, support/outbound.rs, docs/support.md): the
// mailbox, ticket and reply routes, the inbound hook POST /api/v1/hooks/support/{mailbox_id}/{secret}, and the
// support.send job that sends a queued reply with the SMTP server of its mailbox. The SQL is in tasks
// (fork_s6_support.go), the MIME side in mail/supportmail.
package support

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/netip"
	"strings"
	"time"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/mail/supportmail"
	"github.com/coollabsio/orbit/server/internal/mailer"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/smtpclient"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

// DailySends is the replies one mailbox may send in 24 hours (counted in email_sends).
const DailySends = 500

const cloudflareSMTPHost = "smtp.mx.cloudflare.net"

// Sender sends replies: SMTP, or for tests a list.
type Sender struct {
	store       *tasks.Store
	database    *db.Database
	appKey      *[32]byte
	development bool
	// Recorded keeps the messages instead of sending them (tests).
	Recorded *[][]byte
}

func NewSender(database *db.Database, appKey *[32]byte, development bool) *Sender {
	return &Sender{store: tasks.NewStore(database), database: database, appKey: appKey, development: development}
}

// failure is a failed attempt; retry when a later attempt may work.
type failure struct {
	text  string
	retry bool
}

func permanent(text string) *failure { return &failure{text: text} }

// Run is the support.send job handler.
func (s *Sender) Run(ctx context.Context, job jobs.JobContext) error {
	ctx = context.WithoutCancel(ctx)
	var payload struct {
		MessageID string `json:"message_id"`
	}
	_ = json.Unmarshal(job.Job.Payload, &payload)
	messageID, err := id.Parse(payload.MessageID)
	if err != nil {
		return jobs.Permanent("support.send needs a message_id")
	}
	last := job.Claim.Attempt >= job.Job.MaxAttempts
	if f := s.deliver(ctx, messageID, last); f != nil {
		if f.retry && !last {
			return jobs.Retryable(f.text)
		}
		return jobs.Permanent(f.text)
	}
	return nil
}

func (s *Sender) deliver(ctx context.Context, messageID id.ID, last bool) *failure {
	outgoing, err := s.store.SupportOutgoingOf(ctx, messageID)
	if err != nil {
		return &failure{text: "The reply could not be read.", retry: true}
	}
	// Sent, failed for good, or deleted meanwhile.
	if outgoing == nil {
		return nil
	}
	assigned, f := s.send(ctx, outgoing)
	var sendErr *string
	if f != nil {
		sendErr = &f.text
	}
	if err := s.store.FinishSupportSend(ctx, messageID, assigned, sendErr, f != nil && (last || !f.retry)); err != nil {
		return &failure{text: "The send result could not be saved.", retry: true}
	}
	return f
}

func (s *Sender) send(ctx context.Context, o *tasks.SupportOutgoing) (*string, *failure) {
	message, f := buildMessage(o, time.Now())
	if f != nil {
		return nil, f
	}
	allowed, err := identity.TakeEmailQuota(ctx, s.database, []identity.EmailQuota{{Scope: "support_mailbox",
		Subject: o.MailboxID.String(), PerDay: DailySends}}, timestamp.Now())
	if err != nil {
		return nil, &failure{text: "The send limit could not be checked.", retry: true}
	}
	if !allowed {
		return nil, permanent("The mailbox reached its limit of 500 emails in 24 hours.")
	}
	if s.Recorded != nil {
		*s.Recorded = append(*s.Recorded, message)
		return nil, nil
	}
	if o.SMTPHost == nil || o.SMTPPort == nil || o.SMTPSecurity == nil || !validSecurity(*o.SMTPSecurity) {
		return nil, permanent("The mailbox has no SMTP server.")
	}
	server := tasks.SupportSMTP{Host: *o.SMTPHost, Port: *o.SMTPPort, Security: *o.SMTPSecurity,
		Username: o.SMTPUsername, Password: o.SMTPPassword, FromAddress: o.FromAddress}
	if !s.development {
		if f := checkResolvedHost(ctx, server.Host, server.Port); f != nil {
			return nil, f
		}
	}
	smtp, password, f := s.server(server)
	if f != nil {
		return nil, f
	}
	answer, err := mailer.SendRaw(ctx, smtp, o.FromAddress, o.To, message)
	if err != nil {
		// The server's answer, never the message or the password.
		return nil, &failure{text: explain(err.Error(), password, server.Host), retry: !smtpclient.IsPermanent(err)}
	}
	return assignedMessageID(answer, o.HeaderID), nil
}

// server is the mailbox's SMTP server with its password opened (lettre's credentials: "" without a password).
func (s *Sender) server(settings tasks.SupportSMTP) (mailer.Server, string, *failure) {
	server := mailer.Server{Host: settings.Host, Port: settings.Port, Security: settings.Security,
		Username: settings.Username}
	if settings.Username != nil && settings.Password != nil {
		if s.appKey == nil {
			return server, "", permanent(mailer.ErrKey.Error())
		}
		password, err := secretbox.DecryptSecret(s.appKey, settings.Password)
		if err != nil {
			return server, "", permanent(mailer.ErrKey.Error())
		}
		server.Password = password
	}
	return server, server.Password, nil
}

// TestConnection signs in to the mailbox's SMTP server and quits; the error is the text to show.
func (s *Sender) TestConnection(ctx context.Context, settings tasks.SupportSMTP) error {
	if !s.development {
		if f := checkResolvedHost(ctx, settings.Host, settings.Port); f != nil {
			return textError(f.text)
		}
	}
	smtp, password, f := s.server(settings)
	if f != nil {
		return textError(scrub(f.text, password))
	}
	connected, err := mailer.TestServer(ctx, smtp)
	if err != nil {
		return textError(explain(err.Error(), password, settings.Host))
	}
	if !connected {
		return textError("The SMTP server closed the connection.")
	}
	return nil
}

type textError string

func (e textError) Error() string { return string(e) }

func validSecurity(value string) bool {
	return value == "tls" || value == "starttls" || value == "none"
}

// scrub removes the password (and its base64 form, as AUTH sends it) from a text.
func scrub(text, password string) string {
	if password == "" {
		return text
	}
	text = strings.ReplaceAll(text, password, "•••")
	return strings.ReplaceAll(text, base64.StdEncoding.EncodeToString([]byte(password)), "•••")
}

// assignedMessageID is the Message-ID in the server's answer (250 2.0.0 Ok <id@domain>) when it is not Orbit's.
func assignedMessageID(answer, ours string) *string {
	start := strings.IndexByte(answer, '<')
	if start < 0 {
		return nil
	}
	rest := answer[start+1:]
	end := strings.IndexByte(rest, '>')
	if end < 0 {
		return nil
	}
	found := rest[:end]
	valid := len(found) <= 500 && strings.Contains(found, "@") && !strings.ContainsFunc(found, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == '<'
	})
	if !valid || found == ours {
		return nil
	}
	return &found
}

// explain is what an SMTP failure means, with the fix for the common Microsoft 365 and Cloudflare answers.
func explain(text, password, host string) string {
	text = scrub(text, password)
	if strings.EqualFold(host, cloudflareSMTPHost) {
		if strings.Contains(text, "535") {
			return "Cloudflare refused the sign-in (535). The SMTP user name must be api_token and the password a " +
				"Cloudflare API token with the permission Email Sending: Edit. Server answer: " + text
		}
		if strings.Contains(text, "5.7.1") {
			return "Cloudflare refused the sender or the recipient (5.7.1). The support address's domain must be " +
				"onboarded in Cloudflare → Email Service → Email Sending on the token's account, and sending to " +
				"customers needs the Workers Paid plan (the Free plan sends only to verified addresses). " +
				"Server answer: " + text
		}
	}
	if strings.Contains(text, "5.7.139") {
		return "Microsoft 365 refused the sign-in: SMTP AUTH is off for this mailbox or the whole tenant (535 5.7.139). " +
			"Fix: Microsoft 365 admin center → Users → Active users → the mailbox → Mail → Manage email apps → turn on " +
			"Authenticated SMTP; if the error says \"for the Tenant\", Exchange admin center → Settings → Mail flow → " +
			"clear \"Turn off SMTP AUTH protocol for your organization\". Changes take up to an hour, then Test connection " +
			"again. Server answer: " + text
	}
	if strings.Contains(text, "5.7.30") {
		return "Microsoft 365 no longer accepts a password for SMTP in this tenant (550 5.7.30, Basic authentication is " +
			"off). An admin can allow it again for now in Exchange Online; see docs/support.md. Server answer: " + text
	}
	if strings.Contains(text, "535") {
		return "The SMTP server refused the user name or password (535). Check the SMTP user name (for Microsoft 365: the " +
			"full mailbox address) and the password. Server answer: " + text
	}
	return "The mail server refused: " + text
}

// checkResolvedHost: the host must still resolve to public addresses only.
func checkResolvedHost(ctx context.Context, host string, port uint16) *failure {
	if !tasks.SMTPHostAllowed(host, port, false) {
		return permanent("The SMTP server is not allowed.")
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", strings.Trim(host, "[]"))
	if err != nil {
		return &failure{text: "The SMTP server's name could not be resolved.", retry: true}
	}
	if len(addresses) == 0 {
		return permanent("The SMTP server resolves to a private address.")
	}
	for _, address := range addresses {
		if !files.IsPublicIP(netip.AddrFrom16(address.As16()).Unmap()) {
			return permanent("The SMTP server resolves to a private address.")
		}
	}
	return nil
}

// buildMessage is the reply as plain text with the threading headers; addresses, names and the subject are
// checked again so no line break can add a header.
func buildMessage(o *tasks.SupportOutgoing, now time.Time) ([]byte, *failure) {
	invalid := func(field string) *failure { return permanent("The reply has an invalid " + field + ".") }
	if !supportmail.ValidAddress(o.FromAddress) {
		return nil, invalid("sender address")
	}
	if !supportmail.ValidAddress(o.To) {
		return nil, invalid("recipient address")
	}
	inReplyTo := ""
	if o.InReplyTo != nil {
		inReplyTo = *o.InReplyTo
	}
	for _, value := range []string{o.Subject, o.HeaderID, o.References, inReplyTo} {
		if strings.ContainsAny(value, "\r\n") || len(value) > 998 {
			return nil, invalid("header")
		}
	}
	return mailer.BuildSupportReply(mailer.SupportReply{FromName: supportmail.OneLine(o.FromName, 80),
		FromAddress: o.FromAddress, To: o.To, Subject: o.Subject, MessageID: o.HeaderID, InReplyTo: o.InReplyTo,
		References: o.References, Body: o.Body}, now), nil
}
