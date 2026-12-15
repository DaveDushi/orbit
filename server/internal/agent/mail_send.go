package agent

// mail_send: the agent sends an email for its driver, in their DM with it only (mailCall checks that). It sends a
// draft of the driver's (draft_id), or a new message or a reply to a thread, from an address the driver may send as
// in Mail. Each email asks the driver first, with the whole email in the question (From, To, Cc, Bcc, subject,
// attachments, text): it is risky, so no general "Always allow" rule or mode skips the question, and a job cannot
// send. Only the driver's per-recipient rules for this agent do: when every recipient (To, Cc and Bcc) has one, the
// email goes without a question; else the question offers rules for the others. The
// send is Mail's own (mailstore.SendDraft): the driver's undo time, the send limits and the suppression list.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	netmail "net/mail"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mail"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// MailSendRisk is why mail_send asks (risky); Always allow is per recipient (RecipientOffer).
	MailSendRisk = "Sending email"
	// mailQuestionTail starts a question's reply instructions (sidecar approvalQuestion, approval_answers.go replyTail).
	mailQuestionTail = "Reply **yes** in this thread within 30 minutes"
	// mailQuestionRoom is the question's text around the email (sidecar approvalQuestion), in characters.
	mailQuestionRoom = 800
)

// mailSendArgs: draft_id alone, or the email.
type mailSendArgs struct {
	DraftID  *string  `json:"draft_id"`
	ThreadID *string  `json:"thread_id"`
	From     *string  `json:"from"`
	To       []string `json:"to"`
	Cc       []string `json:"cc"`
	Bcc      []string `json:"bcc"`
	Subject  *string  `json:"subject"`
	BodyHTML *string  `json:"body_html"`
	// Attachments are files the driver reads (mail_files.go), copied into the email.
	Attachments []mailFileRef `json:"attachments"`
}

// mailPreview is the email as the driver approves it: every recipient, every file and the whole text. added are the
// sources of the draft's files (the agent's new email); nil for a stored draft.
func mailPreview(from mailstore.FromAddress, draft *mailstore.Draft, inReplyTo string, added []mailFile) string {
	list := func(addresses []string) string {
		if len(addresses) == 0 {
			return "(none)"
		}
		return strings.Join(addresses, ", ")
	}
	files := fileList(draft.Files, added)
	lines := []string{"From: " + from.DisplayName + " <" + from.Address + ">", "To: " + list(draft.To),
		"Cc: " + list(draft.Cc), "Bcc: " + list(draft.Bcc), "Subject: " + draft.Subject,
		"Attachments: " + list(files)}
	if inReplyTo != "" {
		lines = append(lines, "In reply to: “"+inReplyTo+"”")
	}
	return strings.Join(lines, "\n") + "\n\n" + strings.TrimSpace(mail.HTMLToText(draft.BodyHTML))
}

func fileSize(bytes int64) string {
	switch {
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%d KB", bytes/(1<<10))
	}
	return fmt.Sprintf("%d bytes", bytes)
}

// sendAddress is the address the driver sends from: from when given (one they may send as), else the default.
func sendAddress(addresses []mailstore.FromAddress, from *string, fallback *id.ID) (mailstore.FromAddress, string) {
	if from != nil {
		for _, address := range addresses {
			if strings.EqualFold(address.Address, strings.TrimSpace(*from)) {
				return address, ""
			}
		}
		allowed := make([]string, 0, len(addresses))
		for _, address := range addresses {
			allowed = append(allowed, address.Address)
		}
		if len(allowed) == 0 {
			return mailstore.FromAddress{}, "The driver cannot send from " + *from + "."
		}
		return mailstore.FromAddress{}, "The driver cannot send from " + *from + ". They can send from: " +
			strings.Join(allowed, ", ") + "."
	}
	if fallback != nil {
		for _, address := range addresses {
			if address.AddressID == *fallback {
				return address, ""
			}
		}
	}
	if len(addresses) == 0 {
		return mailstore.FromAddress{}, "The driver has no address to send this from."
	}
	return addresses[0], ""
}

// mailSend sends a draft of the driver's, or a new email or a reply, after the driver's yes on the whole email.
func (s *Service) mailSend(c *httpx.Ctx, driver *Driver, body *driveCallBody, arguments map[string]any) error {
	ctx := c.Context()
	var args mailSendArgs
	if !strictObject(arguments, &args) {
		return refusedJSON(c, "Give draft_id alone, or the email: to, subject and body_html (cc, bcc and from "+
			"optional); thread_id to reply.")
	}
	if body.Job != nil {
		return refusedJSON(c, "A job cannot send email: send each email on its own, after the driver's yes.")
	}
	failed := func(err error) error {
		if text, ok := mailFailure(err); ok {
			return driveAnswer(c, "", nil, text)
		}
		return unavailable(err)
	}
	membership, err := s.mail.MailMembership(ctx, driver.WorkspaceID, driver.UserID)
	if err != nil {
		return failed(err)
	}
	var (
		draft     mailstore.Draft
		create    *mailstore.NewDraft
		from      mailstore.FromAddress
		inReplyTo string
		added     []mailFile
	)
	if args.DraftID != nil {
		if args.ThreadID != nil || args.From != nil || args.To != nil || args.Cc != nil || args.Bcc != nil ||
			args.Subject != nil || args.BodyHTML != nil || args.Attachments != nil {
			return refusedJSON(c, "Give draft_id alone: the draft is sent as it is (mail_attach changes its files).")
		}
		draftID, err := id.Parse(*args.DraftID)
		if err != nil {
			return driveAnswer(c, "", nil, "The draft is not one of the driver's drafts.")
		}
		if draft, err = s.mail.GetDraft(ctx, membership, draftID); err != nil {
			if errors.Is(err, mailstore.ErrNotFound) {
				return driveAnswer(c, "", nil, "The draft is not one of the driver's drafts.")
			}
			return failed(err)
		}
		addresses, err := s.mail.FromAddresses(ctx, membership, driver.WorkspaceID, nil)
		if err != nil {
			return unavailable(err)
		}
		i := slices.IndexFunc(addresses, func(a mailstore.FromAddress) bool { return a.AddressID == draft.FromAddressID })
		if i < 0 {
			return refusedJSON(c, "The driver can no longer send from this draft's address.")
		}
		from = addresses[i]
		if draft.ThreadID != nil {
			if detail, err := s.mail.GetThread(ctx, driver.WorkspaceID, driver.UserID, *draft.ThreadID); err == nil {
				inReplyTo = detail.Thread.Subject
			}
		}
	} else {
		if args.BodyHTML == nil || strings.TrimSpace(*args.BodyHTML) == "" || len(*args.BodyHTML) > 200_000 {
			return refusedJSON(c, "Give body_html (at most 200,000 bytes).")
		}
		if len(args.To) == 0 {
			return refusedJSON(c, "Give to: one or more addresses (for a reply, the addresses from mail_read).")
		}
		draft = mailstore.Draft{To: args.To, Cc: args.Cc, Bcc: args.Bcc, BodyHTML: *args.BodyHTML,
			Mode: mailstore.DraftModeNew}
		create = &mailstore.NewDraft{Mode: mailstore.DraftModeNew, To: &args.To, Cc: &args.Cc, Bcc: &args.Bcc,
			BodyHTML: args.BodyHTML}
		var (
			threadMailbox *id.ID
			fallback      *id.ID
		)
		if args.ThreadID != nil {
			threadID, err := id.Parse(*args.ThreadID)
			if err != nil {
				return driveAnswer(c, "", nil, "The mail thread or mailbox is not available to the driver.")
			}
			// The driver must read the thread; a reply goes from an address of the thread's mailbox (as in Mail).
			detail, err := s.mail.GetThread(ctx, driver.WorkspaceID, driver.UserID, threadID)
			if err != nil {
				return failed(err)
			}
			mailbox, err := s.mail.ThreadMailbox(ctx, driver.WorkspaceID, membership, threadID)
			if err != nil {
				return failed(err)
			}
			threadMailbox = &mailbox
			create.ThreadID, create.Mode = &threadID, mailstore.DraftModeReply
			draft.Mode = mailstore.DraftModeReply
			if n := len(detail.Messages); n > 0 {
				create.ParentMessageID = &detail.Messages[n-1].ID
				if fallback, err = s.mail.ReplyFrom(ctx, membership, detail.Messages[n-1].ID, mailbox); err != nil {
					return failed(err)
				}
			}
			inReplyTo = detail.Thread.Subject
			subject := detail.Thread.Subject
			if !strings.HasPrefix(strings.ToLower(subject), "re:") {
				subject = "Re: " + subject
			}
			draft.Subject = subject
		} else {
			// A new email leaves from the driver's own (personal) mailbox unless they name another address.
			personal, err := s.personalMailbox(ctx, membership)
			if err != nil {
				return unavailable(err)
			}
			addresses, err := s.mail.FromAddresses(ctx, membership, driver.WorkspaceID, nil)
			if err != nil {
				return unavailable(err)
			}
			if i := slices.IndexFunc(addresses, func(a mailstore.FromAddress) bool {
				return personal != nil && a.MailboxID == *personal
			}); i >= 0 {
				fallback = &addresses[i].AddressID
			}
			if args.Subject == nil || strings.TrimSpace(*args.Subject) == "" {
				return refusedJSON(c, "A new email needs a subject.")
			}
		}
		if args.Subject != nil {
			draft.Subject = *args.Subject
		}
		create.Subject = &draft.Subject
		addresses, err := s.mail.FromAddresses(ctx, membership, driver.WorkspaceID, threadMailbox)
		if err != nil {
			return unavailable(err)
		}
		var refused string
		if from, refused = sendAddress(addresses, args.From, fallback); refused != "" {
			return refusedJSON(c, refused)
		}
		draft.FromAddressID = from.AddressID
		create.FromAddressID = &from.AddressID
		// The email gets the address's signature, as a new message in Mail does.
		draft.BodyHTML = withSignature(draft.BodyHTML, from)
		create.BodyHTML = &draft.BodyHTML
		// Each file is one the driver reads now; the question shows them, and which go as links.
		if added, err = s.mailFiles(ctx, driver, args.Attachments); err != nil {
			if text, ok := attachFailure(err); ok {
				return driveAnswer(c, "", nil, text)
			}
			return unavailable(err)
		}
		draft.Files = plannedFiles(added, linkPlan(draft, nil, added, from.MaxMessageBytes))
	}

	preview := mailPreview(from, &draft, inReplyTo, added)
	// The apps and the answer cut a question at its reply instructions: an email with them would hide its rest.
	if strings.Contains(preview, mailQuestionTail) {
		return refusedJSON(c, "This email has the text of Orbit's approval question in it, so the driver could not "+
			"see all of it. Nothing was sent; save it with mail_draft and the driver sends it from Mail.")
	}
	maxChars, err := chat.NewStore(s.db).MessageMaxChars(ctx)
	if err != nil {
		return unavailable(err)
	}
	if room := maxChars - mailQuestionRoom; utf8.RuneCountInString(preview) > room {
		return refusedJSON(c, fmt.Sprintf("This email is too long to show the driver in full (%d characters; a "+
			"question holds %d). Save it with mail_draft instead: the driver sends it from Mail.",
			utf8.RuneCountInString(preview), max(room, 0)))
	}
	agentID := "default"
	if driver.Agent != nil {
		agentID = driver.Agent.String()
	}
	// Every recipient with the driver's rule for this agent: no question. Else the question offers the others.
	recipients := recipientAddresses(&draft)
	missing, err := s.unruledRecipients(ctx, driver, agentID, recipients)
	if err != nil {
		return unavailable(err)
	}
	var approval Approval
	byRule := len(missing) == 0
	if byRule {
		approval = Approval{Granted: true, ID: "recipient-rules"}
		if err := s.auditRecipientAllow(c, driver, agentID, len(recipients)); err != nil {
			return unavailable(err)
		}
	}
	// The yes is for this email as shown: a changed draft or other arguments ask again.
	policy := OrbitPolicy(driver.WorkspaceID, "mail_send", "Mail: send email", MailSendRisk)
	policy.Recipients = &RecipientOffer{Agent: agentID, Addresses: missing}
	if !byRule {
		var refused string
		approval, refused, err = s.ApproveInJob(ctx, nil, ApprovesMail(driver.WorkspaceID.String()), driver.UserID,
			body.ConversationID, body.RootMessageID, JobCall{Tool: "mail_send"},
			Hash(Canonical(arguments)+"\n"+preview), policy)
		if err != nil {
			return unavailable(err)
		}
		if refused != "" {
			return refusedJSON(c, refused)
		}
	}
	if !approval.Granted {
		return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
			"action": preview, "expires_at": approval.ExpiresAt}))
	}

	if create != nil {
		made, created, err := s.mail.CreateDraft(ctx, membership, driver.WorkspaceID, *create)
		if err != nil {
			return failed(err)
		}
		if !created {
			return refusedJSON(c, "Nothing was sent: the driver has a draft of this thread already (draft_id "+
				made.ID.String()+"). Ask them whether to send that draft or to change it in Mail.")
		}
		links := make([]bool, len(added))
		for i := range added {
			links[i] = draft.Files[i].AsLink
		}
		if _, err := s.attachMailFiles(ctx, driver, membership, made.ID, added, links); err != nil {
			text, ok := attachFailure(err)
			if !ok {
				return unavailable(err)
			}
			return driveAnswer(c, "", nil, "Not sent: "+text+" The email stays a draft in Mail (draft_id "+
				made.ID.String()+").")
		}
		draft = made
	}
	suppressed, err := s.mail.DraftSuppressions(ctx, membership, driver.WorkspaceID, draft.ID)
	if err != nil {
		return failed(err)
	}
	now, err := jobs.NewJobStore(s.db).DatabaseNow(ctx)
	if err != nil {
		return unavailable(err)
	}
	sent, err := s.mail.SendDraft(ctx, membership, draft.ID, nil, now)
	if err != nil {
		text, ok := mailFailure(err)
		if !ok {
			return unavailable(err)
		}
		return driveAnswer(c, "", nil, "Not sent: "+text+" The email stays a draft in Mail (draft_id "+
			draft.ID.String()+").")
	}
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, driver.WorkspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := audit.Record(ctx, tx, driver.WorkspaceID, audit.Entry{ActorID: &driver.UserID,
			Action: "agent_mail.sent", Outcome: audit.Success, ResourceType: "mail_outbound", ResourceID: &sent.ID,
			RequestID: c.RequestID(), Now: timestamp.Now(), Metadata: map[string]any{"tool": "mail_send",
				"agent_id": agentID, "driver_id": driver.UserID.String(), "approval_id": approval.ID,
				"outbound_id": sent.ID.String(), "draft_id": draft.ID.String(), "recipients": len(recipients),
				"approval":        map[bool]string{true: "auto-allowed by recipient rule", false: "asked"}[byRule],
				"conversation_id": body.ConversationID}}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}

	goes := time.UnixMilli(sent.ReleaseAt.Int64()).UTC()
	seconds := max((sent.ReleaseAt.Int64()-now.Int64()+999)/1000, 0)
	note := fmt.Sprintf("Sent from %s. It goes out at %s UTC (in %d seconds); until then the driver can undo it in "+
		"Mail → Outbox → Cancel, and it comes back as a draft.", from.Address, goes.Format("15:04:05"), seconds)
	switch {
	case sent.Status != "held":
		note = "This email was sent already; nothing new was sent."
	case sent.HoldReason != nil && *sent.HoldReason == "rate_limit":
		note += " It waits in the Outbox for the workspace's send limit."
	}
	blocked := make([]string, 0, len(suppressed))
	for _, entry := range suppressed {
		blocked = append(blocked, entry.Address)
	}
	if len(blocked) > 0 {
		note += " These addresses are on the suppression list and do not get it: " + strings.Join(blocked, ", ") + "."
	}
	return driveAnswer(c, "mail:sent", map[string]any{"outbound_id": sent.ID, "draft_id": draft.ID,
		"status": sent.Status, "goes_at": goes.Format(time.RFC3339), "undo_seconds": seconds,
		"recipients": len(recipients), "suppressed": blocked, "note": note}, "")
}

// personalMailbox is the member's own mailbox; nil when they have none.
func (s *Service) personalMailbox(ctx context.Context, membership id.ID) (*id.ID, error) {
	var found string
	err := s.db.Pool().QueryRowContext(ctx, "SELECT id FROM mailboxes WHERE owner_membership_id = $1 "+
		"AND kind = 'personal' AND status = 'active' ORDER BY created_at LIMIT 1", membership).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	parsed, err := id.Parse(found)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

// recipientAddresses is every recipient of the email (To, Cc and Bcc): the bare address in lower case, once each.
func recipientAddresses(draft *mailstore.Draft) []string {
	var all []string
	for _, list := range [][]string{draft.To, draft.Cc, draft.Bcc} {
		for _, entry := range list {
			address := strings.TrimSpace(entry)
			if parsed, err := netmail.ParseAddress(address); err == nil {
				address = parsed.Address
			}
			address = strings.ToLower(address)
			if address != "" && !slices.Contains(all, address) {
				all = append(all, address)
			}
		}
	}
	return all
}

// unruledRecipients is the recipients without the driver's "Always allow" rule for this agent (RecipientRuleKey).
func (s *Service) unruledRecipients(ctx context.Context, driver *Driver, agentID string, recipients []string) (
	[]string, error) {
	missing := slices.Clone(recipients)
	if len(recipients) == 0 {
		return missing, nil
	}
	query := db.NewSqlBuilder("SELECT rule_key FROM agent_approval_rules WHERE workspace_id = ")
	query.PushBind(driver.WorkspaceID.String())
	query.Push(" AND user_id = ")
	query.PushBind(driver.UserID.String())
	query.Push(" AND rule_key IN (")
	for i, address := range recipients {
		if i > 0 {
			query.Push(", ")
		}
		query.PushBind(RecipientRuleKey(agentID, address))
	}
	query.Push(")")
	keys, err := scanStrings(ctx, s.db.Pool(), query.SQL(), query.Args()...)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(missing, func(address string) bool {
		return slices.Contains(keys, RecipientRuleKey(agentID, address))
	}), nil
}

// auditRecipientAllow records an email that ran without a question: every recipient had the driver's rule.
func (s *Service) auditRecipientAllow(c *httpx.Ctx, driver *Driver, agentID string, recipients int) error {
	ctx := c.Context()
	tx, err := s.db.WorkspaceTransaction(ctx, driver.WorkspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := audit.Record(ctx, tx, driver.WorkspaceID, audit.Entry{ActorID: &driver.UserID,
		Action: "agent_approval.auto_allowed", Outcome: audit.Success, ResourceType: "agent_approval",
		RequestID: c.RequestID(), Now: timestamp.Now(), Metadata: map[string]any{"tool": "mail_send",
			"agent_id": agentID, "by": "recipient_rules", "note": "auto-allowed by recipient rule",
			"recipients": recipients}}); err != nil {
		return err
	}
	return tx.Commit()
}
