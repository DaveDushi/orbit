// Package supportmail is the mail side of the fork's support desk (Rust apps/server/src/support/{inbound,html,
// thread}.rs): a raw inbound email parsed into what a ticket keeps, its HTML body cleaned, and the signed
// Message-IDs that thread replies. It sits under mail/ to use the ports of mail-parser 0.11.9 (mimeparse) and
// ammonia (sanitize) that the Rust fork uses.
package supportmail

import (
	"crypto/sha256"
	"encoding/hex"
	netmail "net/mail"
	"strings"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/mail/internal/mimeparse"
)

const (
	// MaxRawBytes is the largest raw email Orbit takes: 25 MB of attachments in base64, plus bodies.
	MaxRawBytes = 36 * 1024 * 1024
	// MaxAttachmentBytes is all attachments of one email together; more are left out.
	MaxAttachmentBytes = 25 * 1024 * 1024
	// MaxAttachments is the attachments of one email; more are left out.
	MaxAttachments     = 20
	maxTextChars       = 200_000
	maxHTMLBytes       = 2 * 1024 * 1024
	maxSubjectChars    = 250
	maxNameChars       = 200
	maxAddresses       = 50
	maxThreadIDs       = 50
	maxMessageIDChars  = 500
	trustedAuthservID  = "mx.cloudflare.net"
	generatedIDPrefix  = "generated-"
	generatedIDDomain  = "@orbit.invalid"
	defaultAttachment  = "attachment"
	messageAttachment  = "message.eml"
	maxFileNameChars   = 200
	forwardScanLines   = 8
	maxSubjectTagChars = 20
)

// Sender is an address (lowercase) and a display name.
type Sender struct {
	Address string
	Name    string
}

// Email is a parsed inbound email.
type Email struct {
	FromAddress string
	FromName    string
	To          []string
	Cc          []string
	Subject     string
	// MessageID is without angle brackets. A message without one gets a stable id made from its bytes.
	MessageID  string
	InReplyTo  []string
	References []string
	Text       string
	// HTML is the HTML body as sent, not yet cleaned.
	HTML               *string
	Attachments        []Attachment
	SkippedAttachments int
	// Automatic: an auto-reply, bounce or bulk message, dropped so two auto-responders cannot loop.
	Automatic bool
	// Unverified: the provider's Authentication-Results say DMARC failed, or SPF failed without a DKIM pass.
	Unverified bool
	// ReplyTo, when it names one valid address.
	ReplyTo *Sender
	// ForwardedFrom is the sender of a forwarded email (X-Original-From or the forwarded block's From: line).
	ForwardedFrom *Sender
	// AuthenticatedDomains are the domains with dmarc=pass or dkim=pass in the topmost Authentication-Results,
	// only when Cloudflare Email Routing wrote it.
	AuthenticatedDomains []string
}

// Attachment is one attachment.
type Attachment struct {
	Name string
	// ContentID is without angle brackets: what cid: URLs in the HTML body name.
	ContentID *string
	Bytes     []byte
}

// ParseError is why an email is refused.
type ParseError int

const (
	// NotEmail: no headers.
	NotEmail ParseError = iota + 1
	// NoSender: no usable From address.
	NoSender
)

func (e ParseError) Error() string {
	if e == NoSender {
		return "The email has no valid From address."
	}
	return "The body is not an email (RFC 5322)."
}

// Requester is the customer of this email: a forward by the support domain that the receiving hop proved names
// the forwarded customer; otherwise From.
func (e *Email) Requester(mailboxAddress string) Sender {
	if customer, proven := e.forward(mailboxAddress); customer != nil && proven {
		return *customer
	}
	return Sender{Address: e.FromAddress, Name: e.FromName}
}

// UnverifiedFor is Unverified, or a forward from the support domain naming another customer without proof.
func (e *Email) UnverifiedFor(mailboxAddress string) bool {
	customer, proven := e.forward(mailboxAddress)
	return e.Unverified || customer != nil && !proven
}

func (e *Email) forward(mailboxAddress string) (*Sender, bool) {
	domain := func(address string) (string, bool) {
		at := strings.LastIndexByte(address, '@')
		if at < 0 {
			return "", false
		}
		return strings.ToLower(address[at+1:]), true
	}
	ours, ok := domain(mailboxAddress)
	if !ok {
		return nil, false
	}
	inside := func(address string) bool {
		d, ok := domain(address)
		return strings.EqualFold(address, mailboxAddress) || ok && d == ours
	}
	if !inside(e.FromAddress) {
		return nil, false
	}
	var customer *Sender
	for _, candidate := range []*Sender{e.ForwardedFrom, e.ReplyTo} {
		if candidate != nil && !inside(candidate.Address) {
			customer = candidate
			break
		}
	}
	if customer == nil {
		return nil, false
	}
	proven := !e.Unverified
	if proven {
		proven = false
		for _, d := range e.AuthenticatedDomains {
			if d == ours {
				proven = true
				break
			}
		}
	}
	return customer, proven
}

type rawHeader struct{ name, value string }

// Parse parses raw. A message that is not an email or names no sender is refused.
func Parse(raw []byte) (*Email, error) {
	message := mimeparse.Parse(raw)
	if message == nil || len(message.Parts) == 0 {
		return nil, NotEmail
	}
	var sender *mimeparse.Addr
	if value := message.Header(mimeparse.HeaderName{ID: mimeparse.HdrFrom}); value != nil && value.Address != nil {
		if list := value.Address.Iter(); len(list) > 0 {
			sender = &list[0]
		}
	}
	if sender == nil || sender.Address == nil {
		return nil, NoSender
	}
	fromAddress := strings.ToLower(strings.TrimSpace(*sender.Address))
	if !ValidAddress(fromAddress) {
		return nil, NoSender
	}
	fromName := OneLine(deref(sender.Name), maxNameChars)
	headers := rawHeaders(message)

	text, _ := message.BodyText(0)
	text = takeChars(text, maxTextChars)
	var html *string
	if len(message.HTMLBody) > 0 {
		if part := message.Part(message.HTMLBody[0]); part != nil && part.Body.Kind == mimeparse.BodyHTML {
			if contents, ok := part.TextContents(); ok && len(contents) <= maxHTMLBytes {
				html = &contents
			}
		}
	}

	email := &Email{FromAddress: fromAddress, FromName: fromName, Text: text, HTML: html}
	total := 0
	for _, partID := range message.Attachments {
		part := message.Part(partID)
		if part == nil {
			continue
		}
		bytes := part.Contents()
		if len(email.Attachments) >= MaxAttachments || len(bytes) == 0 || total+len(bytes) > MaxAttachmentBytes {
			email.SkippedAttachments++
			continue
		}
		total += len(bytes)
		name := ""
		if value, ok := part.AttachmentName(); ok {
			name = fileName(value)
		}
		if name == "" {
			name = defaultAttachment
			if part.Body.Kind == mimeparse.BodyMessage {
				name = messageAttachment
			}
		}
		var contentID *string
		if value, ok := part.ContentID(); ok {
			if id := BareID(value); id != "" {
				contentID = &id
			}
		}
		email.Attachments = append(email.Attachments, Attachment{Name: name, ContentID: contentID,
			Bytes: append([]byte(nil), bytes...)})
	}

	if value := message.Header(mimeparse.HeaderName{ID: mimeparse.HdrMessageID}); value != nil {
		if id, ok := value.AsText(); ok {
			if id = BareID(id); id != "" && len(id) <= maxMessageIDChars {
				email.MessageID = id
			}
		}
	}
	if email.MessageID == "" {
		// A redelivery of the same bytes keeps its id, so it is not filed twice.
		digest := sha256.Sum256(raw)
		email.MessageID = generatedIDPrefix + hex.EncodeToString(digest[:16]) + generatedIDDomain
	}
	email.Automatic = isAutomatic(headers, fromAddress, message)
	for _, header := range headers {
		if header.name == "x-original-from" {
			email.ForwardedFrom = senderIn(header.value)
			break
		}
	}
	if email.ForwardedFrom == nil {
		email.ForwardedFrom = forwardedSender(text)
	}
	email.To = addresses(message, mimeparse.HdrTo)
	email.Cc = addresses(message, mimeparse.HdrCc)
	if value := message.Header(mimeparse.HeaderName{ID: mimeparse.HdrSubject}); value != nil {
		subject, _ := value.AsText()
		email.Subject = OneLine(subject, maxSubjectChars)
	}
	email.InReplyTo = threadIDs(message.Header(mimeparse.HeaderName{ID: mimeparse.HdrInReplyTo}))
	email.References = threadIDs(message.Header(mimeparse.HeaderName{ID: mimeparse.HdrReferences}))
	email.Unverified = unverified(headers)
	email.AuthenticatedDomains = authenticatedDomains(headers)
	if value := message.Header(mimeparse.HeaderName{ID: mimeparse.HdrReplyTo}); value != nil && value.Address != nil {
		if list := value.Address.Iter(); len(list) > 0 && list[0].Address != nil {
			address := strings.ToLower(strings.TrimSpace(*list[0].Address))
			if ValidAddress(address) {
				email.ReplyTo = &Sender{Address: address, Name: OneLine(deref(list[0].Name), maxNameChars)}
			}
		}
	}
	return email, nil
}

// rawHeaders is mail-parser's headers_raw of the root part: lowercase names and trimmed raw values.
func rawHeaders(message *mimeparse.Message) []rawHeader {
	root := &message.Parts[0]
	headers := make([]rawHeader, 0, len(root.Headers))
	for _, header := range root.Headers {
		name := strings.TrimSpace(string(slice(message.Raw, header.OffsetField, header.OffsetStart)))
		name = strings.TrimSpace(strings.TrimSuffix(name, ":"))
		value := strings.TrimSpace(string(slice(message.Raw, header.OffsetStart, header.OffsetEnd)))
		headers = append(headers, rawHeader{name: strings.ToLower(name), value: value})
	}
	return headers
}

func slice(raw []byte, start, end uint32) []byte {
	if int(end) > len(raw) || start > end {
		return nil
	}
	return raw[start:end]
}

func addresses(message *mimeparse.Message, header uint8) []string {
	list := []string{}
	value := message.Header(mimeparse.HeaderName{ID: header})
	if value == nil || value.Address == nil {
		return list
	}
	for _, addr := range value.Address.Iter() {
		if addr.Address == nil {
			continue
		}
		address := strings.ToLower(strings.TrimSpace(*addr.Address))
		if ValidAddress(address) && len(list) < maxAddresses {
			list = append(list, address)
		}
	}
	return list
}

func isAutomatic(headers []rawHeader, fromAddress string, message *mimeparse.Message) bool {
	values := func(name string) []string {
		var found []string
		for _, header := range headers {
			if header.name == name {
				found = append(found, strings.ToLower(header.value))
			}
		}
		return found
	}
	any := func(list []string, match func(string) bool) bool {
		for _, value := range list {
			if match(value) {
				return true
			}
		}
		return false
	}
	autoSubmitted := any(values("auto-submitted"), func(v string) bool { return !strings.HasPrefix(v, "no") })
	bulk := any(values("precedence"), func(v string) bool { return v == "bulk" || v == "junk" || v == "list" })
	vacation := len(values("x-autoreply")) > 0 || len(values("x-autorespond")) > 0 ||
		any(values("x-auto-response-suppress"), func(v string) bool {
			return strings.Contains(v, "all") || strings.Contains(v, "oof")
		}) && len(values("x-ms-exchange-generated-message-source")) > 0
	nullSender := any(values("return-path"), func(v string) bool { return v == "<>" })
	local, _, _ := strings.Cut(fromAddress, "@")
	daemon := local == "mailer-daemon" || local == "postmaster"
	report := false
	if contentType := message.Parts[0].ContentType(); contentType != nil {
		report = strings.EqualFold(contentType.CType, "multipart") && contentType.CSubtype != nil &&
			strings.EqualFold(*contentType.CSubtype, "report")
	}
	return autoSubmitted || bulk || vacation || nullSender || daemon || report
}

// unverified: a failing Authentication-Results counts; a forged pass gains nothing.
func unverified(headers []rawHeader) bool {
	for _, header := range headers {
		if header.name != "authentication-results" {
			continue
		}
		words := strings.FieldsFunc(strings.ToLower(header.value), func(r rune) bool {
			return unicode.IsSpace(r) || r == ';'
		})
		has := func(result string) bool {
			for _, word := range words {
				if word == result {
					return true
				}
			}
			return false
		}
		// A forward breaks SPF but keeps the DKIM signature: SPF alone does not fail it.
		if has("dmarc=fail") || (has("spf=fail") || has("dkim=fail")) && !has("dkim=pass") {
			return true
		}
	}
	return false
}

// authenticatedDomains: only the topmost Authentication-Results, and only Cloudflare's.
func authenticatedDomains(headers []rawHeader) []string {
	domains := []string{}
	for _, header := range headers {
		if header.name != "authentication-results" {
			continue
		}
		clauses := strings.Split(strings.ToLower(header.value), ";")
		first := strings.Fields(strings.TrimSpace(clauses[0]))
		if len(first) == 0 || first[0] != trustedAuthservID {
			return domains
		}
		for _, clause := range clauses[1:] {
			words := strings.Fields(clause)
			if len(words) == 0 {
				continue
			}
			var property string
			switch words[0] {
			case "dmarc=pass":
				property = "header.from="
			case "dkim=pass":
				property = "header.d="
			default:
				continue
			}
			for _, word := range words[1:] {
				if rest, ok := strings.CutPrefix(word, property); ok {
					if d := strings.Trim(rest, `"`); d != "" {
						domains = append(domains, d)
					}
					break
				}
			}
		}
		return domains
	}
	return domains
}

func threadIDs(value *mimeparse.HeaderValue) []string {
	var raw []string
	if value != nil {
		switch value.Kind {
		case mimeparse.ValueText:
			raw = []string{value.Text}
		case mimeparse.ValueTextList:
			raw = value.TextList
		}
	}
	ids := []string{}
	for _, item := range raw {
		id := BareID(item)
		if id != "" && len(id) <= maxMessageIDChars && len(ids) < maxThreadIDs {
			ids = append(ids, id)
		}
	}
	return ids
}

// BareID is "<id@host>" as "id@host", without spaces or control characters.
func BareID(value string) string {
	value = strings.TrimLeft(strings.TrimSpace(value), "<")
	value = strings.TrimRight(value, ">")
	var b strings.Builder
	for _, r := range value {
		if !unicode.IsSpace(r) && !unicode.IsControl(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ValidAddress is one email address without a display name, no line breaks, at most 320 bytes.
func ValidAddress(value string) bool {
	if strings.ContainsAny(value, "\r\n") || len(value) > 320 || value == "" {
		return false
	}
	// mailer.ValidAddress (mail::valid_address); mail sits below mailer in the package layers.
	address, err := netmail.ParseAddress(value)
	return err == nil && address.Name == "" && address.Address == value && !strings.ContainsAny(value, "<> ")
}

// forwardedSender is the From: line of the first forwarded block of a text body.
func forwardedSender(text string) *Sender {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	separator := func(line string) bool {
		lower := strings.ToLower(line)
		return strings.HasPrefix(lower, "-----") || strings.HasPrefix(lower, "_____") ||
			strings.Contains(lower, "forwarded message") || strings.Contains(lower, "original message") ||
			strings.HasPrefix(lower, "begin forwarded message")
	}
	start := -1
	for i, line := range lines {
		if separator(line) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	for i := start + 1; i < len(lines) && i <= start+forwardScanLines; i++ {
		label, value, ok := strings.Cut(lines[i], ":")
		if !ok {
			continue
		}
		label = strings.ToLower(strings.TrimRight(strings.TrimLeft(strings.TrimSpace(label), "*"), "*"))
		if label == "from" || label == "von" || label == "de" || label == "van" {
			if found := senderIn(strings.TrimLeft(value, "*")); found != nil {
				return found
			}
		}
	}
	return nil
}

// senderIn is the address (and name) in "Name <a@b>", "Name [mailto:a@b]" or a bare "a@b".
func senderIn(value string) *Sender {
	value = strings.TrimSpace(value)
	var name, address string
	if before, rest, ok := strings.Cut(value, "<"); ok {
		name = before
		address, _, _ = strings.Cut(rest, ">")
	} else if before, rest, ok := strings.Cut(value, "[mailto:"); ok {
		name = before
		address, _, _ = strings.Cut(rest, "]")
	} else {
		for _, word := range strings.Fields(value) {
			if strings.Contains(word, "@") {
				address = word
				break
			}
		}
		if address == "" {
			return nil
		}
	}
	address = strings.ToLower(strings.TrimSpace(address))
	if !ValidAddress(address) {
		return nil
	}
	return &Sender{Address: address, Name: OneLine(strings.Trim(strings.TrimSpace(name), `"`), maxNameChars)}
}

// OneLine is text on one line: control characters become spaces, runs of spaces collapse, at most max chars.
func OneLine(value string, max int) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	return takeChars(strings.Join(strings.Fields(cleaned), " "), max)
}

// fileName is the last path segment of a file name, on one line, without characters file systems refuse.
func fileName(value string) string {
	base := value
	if i := strings.LastIndexAny(value, `/\`); i >= 0 {
		base = value[i+1:]
	}
	cleaned := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`"<>:|?*`, r) {
			return -1
		}
		return r
	}, OneLine(base, maxFileNameChars))
	return strings.Trim(cleaned, ".")
}

func takeChars(value string, max int) string {
	count := 0
	for i := range value {
		if count == max {
			return value[:i]
		}
		count++
	}
	return value
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
