package mailroutes

// The workspace signature (mailstore/workspace_signatures.go): the template, members' titles and phones, shared
// mailbox signatures and the preview. The template and mailbox routes need mail.manage; a member reads and sets
// their own title and phone (membership_id `me`).

import (
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

func init() {
	const mail = "/api/v1/workspaces/{workspace_id}/mail"
	addRoutes(
		route{pattern: "GET " + mail + "/workspace-signature", handler: (*handlers).getMailWorkspaceSignature},
		route{pattern: "PUT " + mail + "/workspace-signature", handler: (*handlers).putMailWorkspaceSignature},
		route{pattern: "POST " + mail + "/workspace-signature/preview",
			handler: (*handlers).previewMailWorkspaceSignature},
		route{pattern: "GET " + mail + "/signature-fields/{membership_id}", handler: (*handlers).getMailSignatureFields},
		route{pattern: "PUT " + mail + "/signature-fields/{membership_id}", handler: (*handlers).putMailSignatureFields},
		route{pattern: "PUT " + mail + "/mailboxes/{mailbox_id}/signature", handler: (*handlers).putMailboxSignature},
	)
}

type MailSignatureFields struct {
	MembershipID id.ID  `json:"membership_id"`
	Name         string `json:"name"`
	// The member's personal mailbox address, else their account email.
	Email string `json:"email"`
	Title string `json:"title"`
	Phone string `json:"phone"`
}

type MailSharedMailboxSignature struct {
	MailboxID id.ID  `json:"mailbox_id"`
	Name      string `json:"name"`
	Address   string `json:"address"`
	// "" when the mailbox has none: it uses the template with {name} = the mailbox name.
	BodyHTML string `json:"body_html"`
}

type MailWorkspaceSignature struct {
	// "" when there is none.
	TemplateHTML string                       `json:"template_html"`
	Company      string                       `json:"company"`
	Members      []MailSignatureFields        `json:"members"`
	Mailboxes    []MailSharedMailboxSignature `json:"mailboxes"`
}

type putMailWorkspaceSignatureBody struct {
	// Sanitized on save; up to 20,000 bytes. Placeholders: {name}, {title}, {email}, {phone}, {company}. "" removes it.
	TemplateHTML string `json:"template_html"`
}

type previewMailWorkspaceSignatureBody struct {
	// The template to try; null: the stored one.
	TemplateHTML *string `json:"template_html"`
	// The member to fill it for; give this or mailbox_id.
	MembershipID *string `json:"membership_id"`
	// The shared mailbox to fill it for.
	MailboxID *string `json:"mailbox_id"`
}

type MailSignaturePreview struct {
	// The signature as it would be added; "" when there is none.
	HTML string `json:"html"`
}

type putMailSignatureFieldsBody struct {
	Title string `json:"title" default:""`
	Phone string `json:"phone" default:""`
}

type putMailboxSignatureBody struct {
	// Sanitized on save; up to 20,000 bytes. "" removes it (the mailbox then uses the workspace template).
	BodyHTML string `json:"body_html"`
}

type MailMailboxSignature struct {
	MailboxID id.ID  `json:"mailbox_id"`
	BodyHTML  string `json:"body_html"`
}

func fieldsView(member mailstore.SignatureMember) MailSignatureFields {
	return MailSignatureFields{MembershipID: member.MembershipID, Name: member.Name, Email: member.Email,
		Title: member.Title, Phone: member.Phone}
}

func (h *handlers) workspaceSignatureView(c *httpx.Ctx, call *call) error {
	found, err := h.Mail.WorkspaceSignature(c.Context(), call.WorkspaceID, call.ActorID)
	if err != nil {
		return problem(err)
	}
	view := MailWorkspaceSignature{TemplateHTML: found.TemplateHTML, Company: found.Company,
		Members: []MailSignatureFields{}, Mailboxes: []MailSharedMailboxSignature{}}
	for _, member := range found.Members {
		view.Members = append(view.Members, fieldsView(member))
	}
	for _, mailbox := range found.Mailboxes {
		view.Mailboxes = append(view.Mailboxes, MailSharedMailboxSignature{MailboxID: mailbox.MailboxID,
			Name: mailbox.Name, Address: mailbox.Address, BodyHTML: mailbox.BodyHTML})
	}
	return c.OK(view)
}

// getMailWorkspaceSignature: the template, every member's title and phone and every shared mailbox's signature.
func (h *handlers) getMailWorkspaceSignature(c *httpx.Ctx) error {
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	return h.workspaceSignatureView(c, call)
}

// putMailWorkspaceSignature sets the workspace signature template.
func (h *handlers) putMailWorkspaceSignature(c *httpx.Ctx) error {
	var body putMailWorkspaceSignatureBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	if _, err := h.Mail.PutWorkspaceSignature(c.Context(), call.WorkspaceID, call.ActorID, body.TemplateHTML,
		call.RequestID); err != nil {
		return problem(err)
	}
	return h.workspaceSignatureView(c, call)
}

// previewMailWorkspaceSignature fills a template for a member or a shared mailbox (it saves nothing).
func (h *handlers) previewMailWorkspaceSignature(c *httpx.Ctx) error {
	var body previewMailWorkspaceSignatureBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	membership, err := optionalBodyID(body.MembershipID, "membership_id")
	if err != nil {
		return err
	}
	mailbox, err := optionalBodyID(body.MailboxID, "mailbox_id")
	if err != nil {
		return err
	}
	html, err := h.Mail.PreviewSignature(c.Context(), call.WorkspaceID, call.ActorID, body.TemplateHTML, membership,
		mailbox)
	if err != nil {
		return problem(err)
	}
	return c.OK(MailSignaturePreview{HTML: html})
}

// fieldsMembership is the membership of the path: `me` is the caller's.
func (h *handlers) fieldsMembership(c *httpx.Ctx) (*call, id.ID, error) {
	call, err := h.enter(c)
	if err != nil {
		return nil, id.ID{}, err
	}
	if c.Path("membership_id") == "me" {
		membership, err := h.Mail.MailMembership(c.Context(), call.WorkspaceID, call.ActorID)
		if err != nil {
			return nil, id.ID{}, problem(err)
		}
		return call, membership, nil
	}
	membership, err := pathID(c, "membership_id")
	return call, membership, err
}

// getMailSignatureFields: a member's title and phone (the member, or owners and admins).
func (h *handlers) getMailSignatureFields(c *httpx.Ctx) error {
	call, membership, err := h.fieldsMembership(c)
	if err != nil {
		return err
	}
	member, err := h.Mail.SignatureFields(c.Context(), call.WorkspaceID, call.ActorID, membership)
	if err != nil {
		return problem(err)
	}
	return c.OK(fieldsView(member))
}

// putMailSignatureFields sets a member's title and phone for the workspace signature (the member, or owners and
// admins); "" clears one.
func (h *handlers) putMailSignatureFields(c *httpx.Ctx) error {
	var body putMailSignatureFieldsBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	call, membership, err := h.fieldsMembership(c)
	if err != nil {
		return err
	}
	member, err := h.Mail.PutSignatureFields(c.Context(), call.WorkspaceID, call.ActorID, membership, body.Title,
		body.Phone, call.RequestID)
	if err != nil {
		return problem(err)
	}
	return c.OK(fieldsView(member))
}

// putMailboxSignature sets a shared mailbox's signature.
func (h *handlers) putMailboxSignature(c *httpx.Ctx) error {
	var body putMailboxSignatureBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	call, mailboxID, err := h.enterMailbox(c)
	if err != nil {
		return err
	}
	stored, err := h.Mail.PutMailboxSignature(c.Context(), call.WorkspaceID, call.ActorID, mailboxID, body.BodyHTML,
		call.RequestID)
	if err != nil {
		return problem(err)
	}
	return c.OK(MailMailboxSignature{MailboxID: mailboxID, BodyHTML: stored})
}
