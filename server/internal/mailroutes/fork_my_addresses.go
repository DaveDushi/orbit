package mailroutes

// Fork: the caller's other email addresses (confirmed by a code mailed to the address) and the senders the caller
// marked as not a lookalike. Every route acts on the caller's own rows only: no route takes a user id.

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mailer"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

func init() {
	addRoutes(
		route{pattern: "GET /api/v1/workspaces/{workspace_id}/mail/my-addresses", handler: (*handlers).listMyAddresses},
		route{pattern: "POST /api/v1/workspaces/{workspace_id}/mail/my-addresses", handler: (*handlers).addMyAddress},
		route{pattern: "POST /api/v1/workspaces/{workspace_id}/mail/my-addresses/{alias_id}/verify",
			handler: (*handlers).verifyMyAddress},
		route{pattern: "DELETE /api/v1/workspaces/{workspace_id}/mail/my-addresses/{alias_id}",
			handler: (*handlers).deleteMyAddress},
		route{pattern: "GET /api/v1/workspaces/{workspace_id}/mail/trusted-senders", handler: (*handlers).listTrustedSenders},
		route{pattern: "PUT /api/v1/workspaces/{workspace_id}/mail/trusted-senders", handler: (*handlers).setTrustedSender},
	)
	details["address_is_login"] = "This is already the email of your Orbit account."
	details["address_in_orbit"] = "This is an Orbit Mail address; it counts already."
	details["alias_taken"] = "Another Orbit account has confirmed this address."
	details["alias_verified"] = "You confirmed this address already."
	details["too_many_aliases"] = "You can keep up to 10 other addresses."
	details["code_expired"] = "This code expired. Send a new one."
	details["code_attempts"] = "Too many wrong codes. Send a new one."
	details["code_wrong"] = "This code is not right."
	details["code_wait"] = "A code was sent less than a minute ago. Wait a minute before you ask for a new one."
	details["mail_unavailable"] = "This Orbit server cannot send email, so the address cannot be confirmed."
}

type myAddressBody struct {
	Address string `json:"address"`
}

type myAddressCodeBody struct {
	Code string `json:"code"`
}

type trustedSenderBody struct {
	Address string `json:"address"`
	Trusted bool   `json:"trusted"`
}

func (h *handlers) listMyAddresses(c *httpx.Ctx) error {
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	list, err := h.Mail.MyAddresses(c.Context(), call.ActorID)
	if err != nil {
		return problem(err)
	}
	return c.OK(map[string]any{"items": list})
}

// mailerOn is the system mailer when a mail server is saved.
func (h *handlers) mailerOn(ctx context.Context) *mailer.Mailer {
	if h.Mailer == nil {
		return nil
	}
	if on, err := h.Mailer.Enabled(ctx); err != nil || !on {
		return nil
	}
	return h.Mailer
}

func (h *handlers) addMyAddress(c *httpx.Ctx) error {
	var body myAddressBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	m := h.mailerOn(ctx)
	if m == nil {
		return httpx.NewError(http.StatusConflict, "mail_unavailable", "Email is not set up",
			detail("mail_unavailable"))
	}
	alias, code, err := h.Mail.AddMyAddress(ctx, call.ActorID, body.Address, timestamp.Now())
	if err != nil {
		return problem(err)
	}
	var name string
	if err := h.Mail.Database().Pool().QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1",
		call.ActorID.String()).Scan(&name); err != nil {
		name = "A member"
	}
	if err := m.Send(ctx, mailer.MailAliasCode(alias.Address, name, code)); err != nil {
		slog.Warn("mail alias code not sent", "error", err.Error())
		return httpx.NewError(http.StatusBadGateway, "mail_send_failed", "Email not sent",
			"Orbit could not send the code. Try again in a minute.")
	}
	return c.JSON(http.StatusAccepted, alias)
}

func (h *handlers) verifyMyAddress(c *httpx.Ctx) error {
	var body myAddressCodeBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	aliasID, err := pathID(c, "alias_id")
	if err != nil {
		return err
	}
	alias, err := h.Mail.VerifyMyAddress(c.Context(), call.ActorID, aliasID, body.Code, timestamp.Now())
	if err != nil {
		return problem(err)
	}
	return c.OK(alias)
}

func (h *handlers) deleteMyAddress(c *httpx.Ctx) error {
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	aliasID, err := pathID(c, "alias_id")
	if err != nil {
		return err
	}
	if err := h.Mail.DeleteMyAddress(c.Context(), call.ActorID, aliasID); err != nil {
		return problem(err)
	}
	return c.NoContent()
}

func (h *handlers) listTrustedSenders(c *httpx.Ctx) error {
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	list, err := h.Mail.TrustedSenders(c.Context(), call.WorkspaceID, call.ActorID)
	if err != nil {
		return problem(err)
	}
	return c.OK(map[string]any{"items": list})
}

func (h *handlers) setTrustedSender(c *httpx.Ctx) error {
	var body trustedSenderBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	address, err := h.Mail.SetTrustedSender(c.Context(), call.WorkspaceID, call.ActorID, body.Address, body.Trusted,
		timestamp.Now())
	if err != nil {
		return problem(err)
	}
	return c.OK(trustedSenderBody{Address: address, Trusted: body.Trusted})
}
