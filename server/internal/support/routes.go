package support

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mail/supportmail"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

// readOnlyDetail is billing::guard::READ_ONLY_DETAIL.
const readOnlyDetail = "This workspace is read-only because it has no active subscription. Its data stays " +
	"readable and exportable; the owner can subscribe in Settings → Billing."

// Options are what the routes need.
type Options struct {
	DB      *db.Database
	Auth    *session.Authenticator
	Uploads *files.UploadService
	AppKey  *[32]byte
	// HooksOrigin is the origin of inbound URLs (ORBIT_PUBLIC_HOOKS_URL, else the public origin).
	HooksOrigin string
	// Development allows local SMTP hosts and any port (a local mail catcher).
	Development bool
}

type routes struct {
	Options
	store  *tasks.Store
	sender *Sender
}

// Register mounts the support routes.
func Register(r *httpx.Router, o Options) {
	o.HooksOrigin = strings.TrimRight(o.HooksOrigin, "/")
	h := &routes{Options: o, store: tasks.NewStore(o.DB), sender: NewSender(o.DB, o.AppKey, o.Development)}
	const mailbox = "/api/v1/workspaces/{workspace_id}/projects/{project_id}/support-mailbox"
	r.Handle("GET "+mailbox, h.getMailbox)
	r.Handle("POST "+mailbox, h.createMailbox)
	r.Handle("PUT "+mailbox, h.updateMailbox)
	r.Handle("DELETE "+mailbox, h.deleteMailbox)
	r.Handle("POST "+mailbox+"/rotate", h.rotateMailbox)
	r.Handle("POST "+mailbox+"/test", h.testMailbox)
	r.Handle("GET /api/v1/workspaces/{workspace_id}/tasks/{task_id}/support", h.getTicket)
	r.Handle("POST /api/v1/workspaces/{workspace_id}/tasks/{task_id}/support/replies", h.createReply)
	r.Handle("POST /api/v1/workspaces/{workspace_id}/support/messages/{message_id}/retry", h.retry)
	r.Handle("POST /api/v1/hooks/support/{mailbox_id}/{secret}", h.receive)
}

type mailboxBody struct {
	Address         string  `json:"address"`
	DisplayName     string  `json:"display_name" default:""`
	SMTPHost        *string `json:"smtp_host"`
	SMTPPort        *uint16 `json:"smtp_port"`
	SMTPSecurity    *string `json:"smtp_security"`
	SMTPUsername    *string `json:"smtp_username"`
	SMTPPassword    *string `json:"smtp_password"`
	MoveToPending   *bool   `json:"move_to_pending"`
	DefaultAssignee *string `json:"default_assignee_id"`
}

// mailboxResponse: InboundURL holds the secret and is returned only when the mailbox is made or rotated.
type mailboxResponse struct {
	Mailbox    *tasks.SupportMailbox `json:"mailbox"`
	InboundURL *string               `json:"inbound_url,omitempty"`
}

type replyBody struct {
	Body string `json:"body"`
}

type smtpTest struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func appKeyRequired() *httpx.Error {
	return httpx.NewError(http.StatusConflict, "app_key_required", "App key required",
		"Support mailboxes need ORBIT_APP_KEY on the server to encrypt the SMTP password and sign replies.")
}

func withSecret(created tasks.SupportMailboxWithSecret) mailboxResponse {
	url := created.Mailbox.InboundURLBase + "/" + created.Secret
	return mailboxResponse{Mailbox: &created.Mailbox, InboundURL: &url}
}

func (b *mailboxBody) input() (*tasks.SupportMailboxInput, error) {
	input := &tasks.SupportMailboxInput{Address: b.Address, DisplayName: b.DisplayName, SMTPHost: b.SMTPHost,
		SMTPPort: b.SMTPPort, SMTPSecurity: b.SMTPSecurity, SMTPUsername: b.SMTPUsername, SMTPPassword: b.SMTPPassword,
		MoveToPending: b.MoveToPending == nil || *b.MoveToPending}
	if b.DefaultAssignee != nil && *b.DefaultAssignee != "" {
		parsed, err := id.Parse(*b.DefaultAssignee)
		if err != nil {
			return nil, tasks.Problem(tasks.Invalid("default_assignee_id"))
		}
		input.DefaultAssignee = &parsed
	}
	return input, nil
}

// scope is the workspace, actor and one more path id.
func (h *routes) scope(c *httpx.Ctx, name string) (id.ID, id.ID, id.ID, error) {
	workspaceID, actorID, err := tasks.Scope(c, h.Auth)
	if err != nil {
		return id.ID{}, id.ID{}, id.ID{}, err
	}
	other, err := tasks.ParseID(c.Path(name))
	if err != nil {
		return id.ID{}, id.ID{}, id.ID{}, err
	}
	return workspaceID, actorID, other, nil
}

func (h *routes) getMailbox(c *httpx.Ctx) error {
	workspaceID, actorID, projectID, err := h.scope(c, "project_id")
	if err != nil {
		return err
	}
	mailbox, err := h.store.SupportMailbox(c.Context(), workspaceID, projectID, actorID, h.HooksOrigin)
	if err != nil {
		return tasks.Problem(err)
	}
	return c.OK(mailboxResponse{Mailbox: mailbox})
}

func (h *routes) createMailbox(c *httpx.Ctx) error {
	var body mailboxBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actorID, projectID, err := h.scope(c, "project_id")
	if err != nil {
		return err
	}
	if h.AppKey == nil {
		return appKeyRequired()
	}
	input, err := body.input()
	if err != nil {
		return err
	}
	created, err := h.store.CreateSupportMailbox(c.Context(), workspaceID, projectID, actorID, input, h.AppKey,
		h.Development, h.HooksOrigin, c.RequestID(), timestamp.Now())
	if err != nil {
		return tasks.Problem(err)
	}
	return c.Created(withSecret(created))
}

func (h *routes) updateMailbox(c *httpx.Ctx) error {
	var body mailboxBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actorID, projectID, err := h.scope(c, "project_id")
	if err != nil {
		return err
	}
	if h.AppKey == nil {
		return appKeyRequired()
	}
	input, err := body.input()
	if err != nil {
		return err
	}
	mailbox, err := h.store.UpdateSupportMailbox(c.Context(), workspaceID, projectID, actorID, input, h.AppKey,
		h.Development, h.HooksOrigin, c.RequestID(), timestamp.Now())
	if err != nil {
		return tasks.Problem(err)
	}
	return c.OK(mailboxResponse{Mailbox: &mailbox})
}

func (h *routes) deleteMailbox(c *httpx.Ctx) error {
	workspaceID, actorID, projectID, err := h.scope(c, "project_id")
	if err != nil {
		return err
	}
	if err := h.store.DeleteSupportMailbox(c.Context(), workspaceID, projectID, actorID, c.RequestID(),
		timestamp.Now()); err != nil {
		return tasks.Problem(err)
	}
	return c.NoContent()
}

func (h *routes) rotateMailbox(c *httpx.Ctx) error {
	workspaceID, actorID, projectID, err := h.scope(c, "project_id")
	if err != nil {
		return err
	}
	rotated, err := h.store.RotateSupportMailbox(c.Context(), workspaceID, projectID, actorID, h.HooksOrigin,
		c.RequestID(), timestamp.Now())
	if err != nil {
		return tasks.Problem(err)
	}
	return c.OK(withSecret(rotated))
}

// testMailbox signs in to the saved SMTP server and quits, without sending; 200 with ok false and the reason.
func (h *routes) testMailbox(c *httpx.Ctx) error {
	workspaceID, actorID, projectID, err := h.scope(c, "project_id")
	if err != nil {
		return err
	}
	settings, err := h.store.SupportSMTPSettings(c.Context(), workspaceID, projectID, actorID)
	if err != nil {
		return tasks.Problem(err)
	}
	if err := h.sender.TestConnection(c.Context(), settings); err != nil {
		return c.OK(smtpTest{OK: false, Message: err.Error()})
	}
	message := "Connected to " + settings.Host + " (no user name, no sign-in)."
	if settings.Username != nil {
		message = "Signed in to " + settings.Host + " as " + *settings.Username + "."
	}
	return c.OK(smtpTest{OK: true, Message: message})
}

func (h *routes) getTicket(c *httpx.Ctx) error {
	workspaceID, actorID, taskID, err := h.scope(c, "task_id")
	if err != nil {
		return err
	}
	ticket, err := h.store.SupportTicketOf(c.Context(), workspaceID, actorID, taskID)
	if err != nil {
		return tasks.Problem(err)
	}
	return c.OK(ticket)
}

func (h *routes) createReply(c *httpx.Ctx) error {
	var body replyBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actorID, taskID, err := h.scope(c, "task_id")
	if err != nil {
		return err
	}
	if h.AppKey == nil {
		return appKeyRequired()
	}
	message, err := h.store.ReplyToSupportTicket(c.Context(), workspaceID, actorID, taskID, body.Body, h.AppKey,
		c.RequestID(), timestamp.Now())
	if err != nil {
		return tasks.Problem(err)
	}
	return c.Created(message)
}

func (h *routes) retry(c *httpx.Ctx) error {
	workspaceID, actorID, messageID, err := h.scope(c, "message_id")
	if err != nil {
		return err
	}
	message, err := h.store.RetrySupportMessage(c.Context(), workspaceID, actorID, messageID, c.RequestID(),
		timestamp.Now())
	if err != nil {
		return tasks.Problem(err)
	}
	return c.OK(message)
}

// receive files a raw email (RFC 5322) for the mailbox. No session: the secret in the path is the credential; an
// unknown mailbox and a wrong secret both answer 404. Answers ok for a filed email or a redelivery, dropped for an
// auto-reply or bounce. Error bodies name only …/{mailbox_id}; nothing of the message is logged.
func (h *routes) receive(c *httpx.Ctx) error {
	mailbox := c.Path("mailbox_id")
	instance := "/api/v1/hooks/support/" + mailbox
	fail := func(err error) error {
		problem := httpx.AsError(tasks.Problem(err))
		return problem.WithInstance(instance)
	}
	notFound := httpx.NewError(http.StatusNotFound, "support_mailbox_not_found", "Mailbox not found",
		"No mailbox has this URL.").WithInstance(instance)
	mailboxID, err := id.Parse(mailbox)
	if err != nil {
		return notFound
	}
	target, err := h.store.FindSupportMailbox(c.Context(), mailboxID, c.Path("secret"))
	if err != nil {
		return fail(err)
	}
	if target == nil {
		return notFound
	}
	if h.AppKey == nil {
		return appKeyRequired().WithInstance(instance)
	}
	readOnly, err := hooks.WorkspaceReadOnly(c.Context(), target.WorkspaceID)
	if err != nil {
		return fail(err)
	}
	if readOnly {
		return httpx.NewError(http.StatusPaymentRequired, "workspace_read_only", "Workspace is read-only",
			readOnlyDetail).WithInstance(instance)
	}
	raw, err := io.ReadAll(io.LimitReader(c.R.Body, supportmail.MaxRawBytes+1))
	if err != nil || len(raw) > supportmail.MaxRawBytes {
		return httpx.NewError(http.StatusRequestEntityTooLarge, "email_too_large", "Email too large",
			"An email can be at most 36 MB.").WithInstance(instance)
	}
	email, err := supportmail.Parse(raw)
	if err != nil {
		var parseErr supportmail.ParseError
		detail := "The body is not an email (RFC 5322)."
		if errors.As(err, &parseErr) {
			detail = parseErr.Error()
		}
		return httpx.NewError(http.StatusUnprocessableEntity, "invalid_email", "Invalid email", detail).WithInstance(instance)
	}
	if email.Automatic {
		slog.Info("support email dropped: automatic reply or bounce", "mailbox_id", mailboxID.String())
		return hookAnswer(c, "dropped")
	}
	received, err := h.store.ReceiveSupportEmail(context.WithoutCancel(c.Context()), h.Uploads, target, email, h.AppKey,
		c.RequestID())
	if err != nil {
		return fail(err)
	}
	switch {
	case received.Duplicate:
		slog.Info("support email was already filed", "mailbox_id", mailboxID.String())
	case received.Created:
		slog.Info("support email made a ticket", "mailbox_id", mailboxID.String(), "task_id", received.TaskID.String())
	default:
		slog.Info("support email added to a ticket", "mailbox_id", mailboxID.String(), "task_id", received.TaskID.String())
	}
	return hookAnswer(c, "ok")
}

func hookAnswer(c *httpx.Ctx, text string) error {
	c.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.W.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(c.W, text)
	return nil
}
