package mailer

// Fork (S6): the support desk's replies leave through the SMTP server of their mailbox, not the instance's (Rust
// support/outbound.rs with mail::transport): the message as lettre 0.11 builds it with the threading headers, the
// server's answer to it, and a connection test.

import (
	"context"
	"crypto/tls"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/smtpclient"
)

// Server is a mailbox's SMTP server. Password is in plain text; Username nil signs in to nobody.
type Server struct {
	Host     string
	Port     uint16
	Security string
	Username *string
	Password string
}

// SupportReply is a reply of the support desk. IDs are without angle brackets; References is space-separated.
type SupportReply struct {
	FromName    string
	FromAddress string
	To          string
	Subject     string
	MessageID   string
	InReplyTo   *string
	References  string
	Body        string
}

// BuildSupportReply is lettre's Message::builder().from().to().subject().message_id().in_reply_to().references()
// .header(TEXT_PLAIN).body(): the headers in that order, then Content-Transfer-Encoding and Date.
func BuildSupportReply(r SupportReply, now time.Time) []byte {
	var out strings.Builder
	out.WriteString("From: ")
	w := newHeaderWriter(&out, len("From: "))
	if r.FromName != "" {
		w.quotedString(r.FromName)
		w.space()
		w.writeStr("<")
	}
	w.writeStr(r.FromAddress)
	if r.FromName != "" {
		w.writeStr(">")
	}
	w.flush()
	out.WriteString("\r\nTo: ")
	out.WriteString(r.To)
	out.WriteString("\r\nSubject: ")
	headerValue(&out, "Subject", r.Subject)
	out.WriteString("\r\nMessage-ID: ")
	headerValue(&out, "Message-ID", "<"+r.MessageID+">")
	if r.InReplyTo != nil {
		out.WriteString("\r\nIn-Reply-To: ")
		headerValue(&out, "In-Reply-To", "<"+*r.InReplyTo+">")
	}
	if r.References != "" {
		ids := strings.Fields(r.References)
		for i, id := range ids {
			ids[i] = "<" + id + ">"
		}
		out.WriteString("\r\nReferences: ")
		headerValue(&out, "References", strings.Join(ids, " "))
	}
	out.WriteString("\r\nContent-Type: text/plain; charset=utf-8\r\n")
	encoding, encoded := encodeBody(r.Body)
	out.WriteString("Content-Transfer-Encoding: ")
	out.WriteString(encoding)
	out.WriteString("\r\nDate: ")
	out.WriteString(now.UTC().Format("Mon, 02 Jan 2006 15:04:05") + " +0000")
	out.WriteString("\r\n\r\n")
	out.WriteString(encoded)
	return []byte(out.String())
}

// openServer is lettre's transport connection: TLS or STARTTLS as set, then AUTH when a user name is set.
func openServer(ctx context.Context, s Server) (*smtpclient.Client, error) {
	address := net.JoinHostPort(s.Host, strconv.Itoa(int(s.Port)))
	tlsConfig := &tls.Config{ServerName: s.Host}
	var wrapper *tls.Config
	if s.Security == "tls" {
		wrapper = tlsConfig
	}
	hello := smtpclient.Hostname()
	client, err := smtpclient.Connect(ctx, address, sendTimeout, hello, wrapper)
	if err != nil {
		return nil, err
	}
	if s.Security == "starttls" {
		if !client.CanStartTLS() {
			client.Close()
			return nil, &smtpclient.Error{Kind: smtpclient.KindClient, Message: "STARTTLS is not supported by this server"}
		}
		if err := client.StartTLS(ctx, tlsConfig, hello); err != nil {
			client.Close()
			return nil, err
		}
	}
	if s.Username != nil {
		if err := client.Auth([]smtpclient.Mechanism{smtpclient.Plain, smtpclient.Login}, *s.Username, s.Password); err != nil {
			client.Close()
			return nil, err
		}
	}
	return client, nil
}

// SendRaw sends message from → to through s and returns the first line of the server's answer to it.
func SendRaw(ctx context.Context, s Server, from, to string, message []byte) (string, error) {
	client, err := openServer(ctx, s)
	if err != nil {
		return "", err
	}
	defer client.Close()
	var parameters []string
	if !isASCII(from) || !isASCII(to) {
		if !client.Supports("SMTPUTF8") {
			return "", &smtpclient.Error{Kind: smtpclient.KindClient,
				Message: "Envelope contains non-ascii chars but server does not support SMTPUTF8"}
		}
		parameters = append(parameters, "SMTPUTF8")
	}
	if !isASCII(string(message)) {
		if !client.Supports("8BITMIME") {
			return "", &smtpclient.Error{Kind: smtpclient.KindClient,
				Message: "Message contains non-ascii chars but server does not support 8BITMIME"}
		}
		parameters = append(parameters, "BODY=8BITMIME")
	}
	if err := client.Mail(from, parameters...); err != nil {
		return "", err
	}
	if err := client.Rcpt(to); err != nil {
		return "", err
	}
	reply, err := client.DataReply(message, sendTimeout)
	if err != nil {
		return "", err
	}
	client.Quit(sendTimeout)
	if len(reply.Lines) == 0 {
		return "", nil
	}
	return reply.Lines[0], nil
}

// TestServer signs in to s and quits without sending (lettre's test_connection: the connection, then NOOP).
// connected is false when the server answered NOOP with an error.
func TestServer(ctx context.Context, s Server) (connected bool, err error) {
	client, err := openServer(ctx, s)
	if err != nil {
		return false, err
	}
	defer client.Close()
	_, noop := client.Command("NOOP")
	client.Quit(sendTimeout)
	return noop == nil, nil
}
