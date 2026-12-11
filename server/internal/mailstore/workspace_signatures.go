package mailstore

// The workspace signature: owners and admins (mail.manage) set a template with {name}, {title}, {email}, {phone}
// and {company}, each member's title and phone (a member also sets their own), and the signature of a shared
// mailbox. A member's effective signature for an address (FromAddresses) is their own signature for it when they
// set one; else, for a shared mailbox, the mailbox's signature or the template filled with the mailbox's name;
// else the template filled with the member's values.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/mail"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const signatureFieldMaxChars = 100

// Where an effective signature comes from (FromAddress.SignatureSource).
const (
	SignatureOwn       = "own"
	SignatureMailbox   = "mailbox"
	SignatureWorkspace = "workspace"
)

type SignatureMember struct {
	MembershipID id.ID
	Name         string
	// Email is the member's personal mailbox address, else their account email.
	Email string
	Title string
	Phone string
}

type SharedMailboxSignature struct {
	MailboxID id.ID
	Name      string
	Address   string
	// "" when the mailbox has none (it uses the template).
	BodyHTML string
}

type WorkspaceSignature struct {
	// "" when the workspace has no template.
	TemplateHTML string
	Company      string
	Members      []SignatureMember
	Mailboxes    []SharedMailboxSignature
}

// signatureContext is what filling the template needs for a workspace.
type signatureContext struct {
	template, company string
}

func loadSignatureContext(ctx context.Context, q db.Querier, workspaceID id.ID) (signatureContext, error) {
	var found signatureContext
	err := q.QueryRowContext(ctx, "SELECT w.name, COALESCE(s.template_html, '') FROM workspaces w "+
		"LEFT JOIN mail_workspace_signatures s ON s.workspace_id = w.id WHERE w.id = $1",
		workspaceID).Scan(&found.company, &found.template)
	if errors.Is(err, sql.ErrNoRows) {
		return found, ErrNotFound
	}
	return found, err
}

// memberValues are a member's name, title and phone; ErrNotFound unless the membership is of the workspace.
func memberValues(ctx context.Context, q db.Querier, workspaceID, membershipID id.ID) (SignatureMember, error) {
	member := SignatureMember{MembershipID: membershipID}
	var personal string
	err := q.QueryRowContext(ctx, "SELECT u.display_name, u.email, COALESCE(f.title, ''), COALESCE(f.phone, ''), "+
		personalAddress+" FROM memberships ms JOIN users u ON u.id = ms.user_id "+
		"LEFT JOIN mail_signature_fields f ON f.membership_id = ms.id "+
		"WHERE ms.id = $1 AND ms.workspace_id = $2 AND ms.role <> 'guest'", membershipID, workspaceID).
		Scan(&member.Name, &member.Email, &member.Title, &member.Phone, &personal)
	if errors.Is(err, sql.ErrNoRows) {
		return member, ErrNotFound
	}
	if personal != "" {
		member.Email = personal
	}
	return member, err
}

// personalAddress is the primary address of the personal mailbox of membership ms, or ”.
const personalAddress = "COALESCE((SELECT a.local_part || '@' || d.name FROM mailboxes mb " +
	"JOIN mail_addresses a ON a.mailbox_id = mb.id AND a.kind = 'primary' " +
	"JOIN mail_domains d ON d.id = a.domain_id WHERE mb.owner_membership_id = ms.id), '')"

// fill is the template filled for a member or a mailbox; "" without a template.
func (c signatureContext) fill(name, title, email, phone string) string {
	if strings.TrimSpace(c.template) == "" {
		return ""
	}
	return mail.FillSignature(c.template, mail.SignatureValues{Name: name, Title: title, Email: email, Phone: phone,
		Company: c.company})
}

// effectiveSignature picks a signature: the member's own, the shared mailbox's, the filled template.
func effectiveSignature(own string, shared bool, mailboxSignature string, filled string) (string, string) {
	switch {
	case strings.TrimSpace(own) != "":
		return own, SignatureOwn
	case shared && strings.TrimSpace(mailboxSignature) != "":
		return mailboxSignature, SignatureMailbox
	case strings.TrimSpace(filled) != "":
		return filled, SignatureWorkspace
	}
	return "", ""
}

// WorkspaceSignature is the template, every member's values and every shared mailbox's signature (mail.manage).
func (s *Store) WorkspaceSignature(ctx context.Context, workspaceID, actorID id.ID) (WorkspaceSignature, error) {
	tx, err := s.database.Transaction(ctx)
	if err != nil {
		return WorkspaceSignature{}, err
	}
	defer tx.Rollback()
	if _, err := manager(ctx, tx, workspaceID, actorID); err != nil {
		return WorkspaceSignature{}, err
	}
	sig, err := loadSignatureContext(ctx, tx, workspaceID)
	if err != nil {
		return WorkspaceSignature{}, err
	}
	out := WorkspaceSignature{TemplateHTML: sig.template, Company: sig.company,
		Members: []SignatureMember{}, Mailboxes: []SharedMailboxSignature{}}
	rows, err := tx.QueryContext(ctx, "SELECT ms.id, u.display_name, u.email, COALESCE(f.title, ''), "+
		"COALESCE(f.phone, ''), "+personalAddress+" FROM memberships ms JOIN users u ON u.id = ms.user_id "+
		"LEFT JOIN mail_signature_fields f ON f.membership_id = ms.id "+
		"WHERE ms.workspace_id = $1 AND ms.role <> 'guest' ORDER BY lower(u.display_name), ms.id", workspaceID)
	if err != nil {
		return WorkspaceSignature{}, err
	}
	for rows.Next() {
		var member SignatureMember
		var mailbox string
		if err := rows.Scan(&member.MembershipID, &member.Name, &member.Email, &member.Title, &member.Phone,
			&mailbox); err != nil {
			rows.Close()
			return WorkspaceSignature{}, err
		}
		if mailbox != "" {
			member.Email = mailbox
		}
		out.Members = append(out.Members, member)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return WorkspaceSignature{}, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT mb.id, mb.name, COALESCE((SELECT a.local_part || '@' || d.name "+
		"FROM mail_addresses a JOIN mail_domains d ON d.id = a.domain_id "+
		"WHERE a.mailbox_id = mb.id AND a.kind = 'primary'), ''), COALESCE(s.body_html, '') FROM mailboxes mb "+
		"LEFT JOIN mail_mailbox_signatures s ON s.mailbox_id = mb.id "+
		"WHERE mb.workspace_id = $1 AND mb.kind = 'shared' ORDER BY lower(mb.name), mb.id", workspaceID)
	if err != nil {
		return WorkspaceSignature{}, err
	}
	for rows.Next() {
		var mailbox SharedMailboxSignature
		if err := rows.Scan(&mailbox.MailboxID, &mailbox.Name, &mailbox.Address, &mailbox.BodyHTML); err != nil {
			rows.Close()
			return WorkspaceSignature{}, err
		}
		out.Mailboxes = append(out.Mailboxes, mailbox)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return WorkspaceSignature{}, err
	}
	return out, tx.Commit()
}

// PutWorkspaceSignature sets the template (sanitized; "" removes it) and returns what is stored (mail.manage).
func (s *Store) PutWorkspaceSignature(ctx context.Context, workspaceID, actorID id.ID, templateHTML,
	requestID string) (string, error) {
	template, err := signaturesCleanBody(templateHTML, signatureMaxBytes, "template_html")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(template) == "" {
		template = ""
	}
	now, err := s.databaseNow(ctx)
	if err != nil {
		return "", err
	}
	tx, err := s.database.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := manager(ctx, tx, workspaceID, actorID); err != nil {
		return "", err
	}
	if template == "" {
		_, err = tx.ExecContext(ctx, "DELETE FROM mail_workspace_signatures WHERE workspace_id = $1", workspaceID)
	} else {
		_, err = tx.ExecContext(ctx, "INSERT INTO mail_workspace_signatures (workspace_id, template_html, updated_at) "+
			"VALUES ($1, $2, $3) ON CONFLICT (workspace_id) DO UPDATE SET template_html = excluded.template_html, "+
			"updated_at = excluded.updated_at", workspaceID, template, now)
	}
	if err != nil {
		return "", err
	}
	if err := recordMailAudit(ctx, tx, workspaceID, actorID, "mail.workspace_signature_updated", "workspace",
		workspaceID, requestID, map[string]any{"removed": template == "", "bytes": len(template)}, now); err != nil {
		return "", err
	}
	return template, tx.Commit()
}

func cleanSignatureField(value, field string) (string, error) {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > signatureFieldMaxChars || draftsHasControl(value) {
		return "", Invalid(field)
	}
	return value, nil
}

// fieldsWriter is ErrNotFound for an outsider or a membership of another workspace, Forbidden unless the actor
// is the member or may manage mail.
func fieldsWriter(ctx context.Context, tx *sql.Tx, workspaceID, actorID, membershipID id.ID) error {
	actor, err := access.Actor(ctx, tx, workspaceID, actorID)
	if err != nil {
		return err
	}
	if actor == nil || actor.IsGuest() {
		return ErrNotFound
	}
	var userID id.ID
	err = tx.QueryRowContext(ctx, "SELECT user_id FROM memberships WHERE id = $1 AND workspace_id = $2 "+
		"AND role <> 'guest'", membershipID, workspaceID).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if userID != actorID && !actor.Can(policy.MailManage) {
		return Forbidden("mail_forbidden")
	}
	return nil
}

// SignatureFields is a member's values (the member or mail.manage).
func (s *Store) SignatureFields(ctx context.Context, workspaceID, actorID, membershipID id.ID) (SignatureMember,
	error) {
	tx, err := s.database.Transaction(ctx)
	if err != nil {
		return SignatureMember{}, err
	}
	defer tx.Rollback()
	if err := fieldsWriter(ctx, tx, workspaceID, actorID, membershipID); err != nil {
		return SignatureMember{}, err
	}
	member, err := memberValues(ctx, tx, workspaceID, membershipID)
	if err != nil {
		return SignatureMember{}, err
	}
	return member, tx.Commit()
}

// PutSignatureFields sets a member's title and phone (the member or mail.manage); "" clears one.
func (s *Store) PutSignatureFields(ctx context.Context, workspaceID, actorID, membershipID id.ID, title,
	phone, requestID string) (SignatureMember, error) {
	title, err := cleanSignatureField(title, "title")
	if err != nil {
		return SignatureMember{}, err
	}
	if phone, err = cleanSignatureField(phone, "phone"); err != nil {
		return SignatureMember{}, err
	}
	now, err := s.databaseNow(ctx)
	if err != nil {
		return SignatureMember{}, err
	}
	tx, err := s.database.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return SignatureMember{}, err
	}
	defer tx.Rollback()
	if err := fieldsWriter(ctx, tx, workspaceID, actorID, membershipID); err != nil {
		return SignatureMember{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO mail_signature_fields "+
		"(membership_id, workspace_id, title, phone, updated_at) VALUES ($1, $2, $3, $4, $5) "+
		"ON CONFLICT (membership_id) DO UPDATE SET title = excluded.title, phone = excluded.phone, "+
		"updated_at = excluded.updated_at", membershipID, workspaceID, title, phone, now); err != nil {
		return SignatureMember{}, err
	}
	if err := recordMailAudit(ctx, tx, workspaceID, actorID, "mail.signature_fields_updated", "membership",
		membershipID, requestID, map[string]any{"title": title, "phone_set": phone != ""}, now); err != nil {
		return SignatureMember{}, err
	}
	member, err := memberValues(ctx, tx, workspaceID, membershipID)
	if err != nil {
		return SignatureMember{}, err
	}
	return member, tx.Commit()
}

// PutMailboxSignature sets a shared mailbox's signature (sanitized; "" removes it) (mail.manage). A personal
// mailbox is Conflict("mailbox_personal").
func (s *Store) PutMailboxSignature(ctx context.Context, workspaceID, actorID, mailboxID id.ID, bodyHTML,
	requestID string) (string, error) {
	body, err := signaturesCleanBody(bodyHTML, signatureMaxBytes, "body_html")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(body) == "" {
		body = ""
	}
	now, err := s.databaseNow(ctx)
	if err != nil {
		return "", err
	}
	tx, err := s.database.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := manager(ctx, tx, workspaceID, actorID); err != nil {
		return "", err
	}
	var kind string
	err = tx.QueryRowContext(ctx, "SELECT kind FROM mailboxes WHERE id = $1 AND workspace_id = $2",
		mailboxID, workspaceID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if kind != "shared" {
		return "", Conflict("mailbox_personal")
	}
	if body == "" {
		_, err = tx.ExecContext(ctx, "DELETE FROM mail_mailbox_signatures WHERE mailbox_id = $1", mailboxID)
	} else {
		_, err = tx.ExecContext(ctx, "INSERT INTO mail_mailbox_signatures (mailbox_id, workspace_id, body_html, "+
			"updated_at) VALUES ($1, $2, $3, $4) ON CONFLICT (mailbox_id) DO UPDATE SET body_html = "+
			"excluded.body_html, updated_at = excluded.updated_at", mailboxID, workspaceID, body, now)
	}
	if err != nil {
		return "", err
	}
	if err := recordMailAudit(ctx, tx, workspaceID, actorID, "mail.mailbox_signature_updated", "mailbox",
		mailboxID, requestID, map[string]any{"removed": body == "", "bytes": len(body)}, now); err != nil {
		return "", err
	}
	return body, tx.Commit()
}

// PreviewSignature is the signature a member (membershipID) or a shared mailbox (mailboxID) gets from a template
// (templateHTML; nil is the stored one), without their own signatures (mail.manage).
func (s *Store) PreviewSignature(ctx context.Context, workspaceID, actorID id.ID, templateHTML *string,
	membershipID, mailboxID *id.ID) (string, error) {
	if templateHTML != nil && len(*templateHTML) > signatureMaxBytes {
		return "", Invalid("template_html")
	}
	if (membershipID == nil) == (mailboxID == nil) {
		return "", Invalid("membership_id")
	}
	tx, err := s.database.Transaction(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := manager(ctx, tx, workspaceID, actorID); err != nil {
		return "", err
	}
	sig, err := loadSignatureContext(ctx, tx, workspaceID)
	if err != nil {
		return "", err
	}
	if templateHTML != nil {
		sig.template = mail.CleanHTML(*templateHTML)
	}
	if membershipID != nil {
		member, err := memberValues(ctx, tx, workspaceID, *membershipID)
		if err != nil {
			return "", err
		}
		return sig.fill(member.Name, member.Title, member.Email, member.Phone), tx.Commit()
	}
	var name, address, body string
	err = tx.QueryRowContext(ctx, "SELECT mb.name, COALESCE((SELECT a.local_part || '@' || d.name "+
		"FROM mail_addresses a JOIN mail_domains d ON d.id = a.domain_id "+
		"WHERE a.mailbox_id = mb.id AND a.kind = 'primary'), ''), COALESCE(s.body_html, '') FROM mailboxes mb "+
		"LEFT JOIN mail_mailbox_signatures s ON s.mailbox_id = mb.id "+
		"WHERE mb.id = $1 AND mb.workspace_id = $2 AND mb.kind = 'shared'", *mailboxID, workspaceID).
		Scan(&name, &address, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	html, _ := effectiveSignature("", true, body, sig.fill(name, "", address, ""))
	return html, tx.Commit()
}

// addressSignatures fills in the effective signature of each address (FromAddresses). own are the member's own
// signatures by address.
func (s *Store) addressSignatures(ctx context.Context, workspaceID, membershipID id.ID, addresses []FromAddress,
	kinds map[id.ID]string, mailboxNames map[id.ID]string, own map[id.ID]string) error {
	pool := s.database.Pool()
	sig, err := loadSignatureContext(ctx, pool, workspaceID)
	if err != nil {
		return err
	}
	var member SignatureMember
	if strings.TrimSpace(sig.template) != "" {
		if member, err = memberValues(ctx, pool, workspaceID, membershipID); err != nil {
			return err
		}
	}
	mailboxSignatures := map[id.ID]string{}
	rows, err := pool.QueryContext(ctx, "SELECT mailbox_id, body_html FROM mail_mailbox_signatures "+
		"WHERE workspace_id = $1", workspaceID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var mailboxID id.ID
		var body string
		if err := rows.Scan(&mailboxID, &body); err != nil {
			rows.Close()
			return err
		}
		mailboxSignatures[mailboxID] = body
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range addresses {
		address := &addresses[i]
		shared := kinds[address.MailboxID] == "shared"
		var filled string
		if shared {
			filled = sig.fill(mailboxNames[address.MailboxID], "", address.Address, "")
		} else {
			filled = sig.fill(member.Name, member.Title, address.Address, member.Phone)
		}
		html, source := effectiveSignature(own[address.AddressID], shared, mailboxSignatures[address.MailboxID],
			filled)
		if html != "" {
			address.SignatureHTML, address.SignatureSource = &html, source
		}
	}
	return nil
}
