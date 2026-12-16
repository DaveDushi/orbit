package mailroutes

// Fork: Cloudflare routing rules that Orbit manages for a domain (mailcfrules). Owners and admins only (the store
// checks mail.manage). The API token is write-only: no answer carries it.

import (
	"context"
	"time"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mailcfrules"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

func init() {
	const domain = "/api/v1/workspaces/{workspace_id}/mail/domains/{domain_id}/cloudflare-rules"
	addRoutes(
		route{pattern: "GET /api/v1/workspaces/{workspace_id}/mail/cloudflare-rules",
			handler: (*handlers).listCloudflareRules},
		route{pattern: "PUT " + domain, handler: (*handlers).putCloudflareRules},
		route{pattern: "DELETE " + domain, handler: (*handlers).deleteCloudflareRules},
		route{pattern: "POST " + domain + "/check", handler: (*handlers).checkCloudflareRules},
	)
	details["provider_not_cloudflare"] = "Route the domain to a Cloudflare provider first."
	details["cloudflare_rules_off"] = "Orbit does not manage this domain's Cloudflare rules. Turn it on first."
}

// mailCloudflareRules is MailCloudflareRules: a domain that receives through Cloudflare, and its rules.
type mailCloudflareRules struct {
	DomainID           id.ID                      `json:"domain_id"`
	DomainName         string                     `json:"domain_name"`
	ProviderCloudflare bool                       `json:"provider_cloudflare"`
	Enabled            bool                       `json:"enabled"`
	ZoneID             *string                    `json:"zone_id"`
	WorkerName         *string                    `json:"worker_name"`
	LastSyncedAt       *timestamp.Millis          `json:"last_synced_at"`
	LastError          *string                    `json:"last_error"`
	FailingSince       *timestamp.Millis          `json:"failing_since"`
	AddressCount       int                        `json:"address_count"`
	Missing            []string                   `json:"missing"`
	Rules              []mailstore.CloudflareRule `json:"rules"`
	// ForeignRules is only in the answer of a check: rules for the domain that Orbit does not own (it never
	// deletes them).
	ForeignRules []mailcfrules.ForeignRule `json:"foreign_rules"`
}

type putCloudflareRulesBody struct {
	ZoneID     string `json:"zone_id"`
	WorkerName string `json:"worker_name"`
	// Absent or null keeps the saved token.
	APIToken *string `json:"api_token"`
}

func cloudflareRulesView(routing *mailstore.CloudflareRouting) mailCloudflareRules {
	view := mailCloudflareRules{DomainID: routing.DomainID, DomainName: routing.DomainName,
		ProviderCloudflare: routing.ProviderCloudflare, Enabled: routing.Configured,
		LastSyncedAt: routing.LastSyncedAt, LastError: routing.LastError, FailingSince: routing.FailingSince,
		AddressCount: len(routing.Addresses), Missing: []string{}, Rules: []mailstore.CloudflareRule{}}
	if routing.Configured {
		view.ZoneID, view.WorkerName = &routing.ZoneID, &routing.WorkerName
		view.Missing = routing.Missing()
		if routing.Rules != nil {
			view.Rules = routing.Rules
		}
	}
	return view
}

func (h *handlers) listCloudflareRules(c *httpx.Ctx) error {
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	list, err := h.Mail.ListCloudflareRouting(c.Context(), call.WorkspaceID, call.ActorID)
	if err != nil {
		return problem(err)
	}
	items := []mailCloudflareRules{}
	for index := range list {
		items = append(items, cloudflareRulesView(&list[index]))
	}
	return c.OK(map[string]any{"items": items})
}

// syncContext is a context for a sync after the answer's work: it outlives a client that hung up.
func syncContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
}

// check syncs the domain now and answers its state with the rules Orbit does not own.
func (h *handlers) check(c *httpx.Ctx, call *call, domainID id.ID) error {
	target, err := h.Mail.CloudflareTarget(c.Context(), call.WorkspaceID, call.ActorID, domainID)
	if err != nil {
		return problem(err)
	}
	if h.Rules == nil {
		return c.OK(cloudflareRulesView(&target.CloudflareRouting))
	}
	ctx, cancel := syncContext(c.Context())
	defer cancel()
	report, err := h.Rules.Sync(ctx, target)
	if err != nil {
		return problem(err)
	}
	view := cloudflareRulesView(&report.Routing)
	view.ForeignRules = report.Foreign
	return c.OK(view)
}

func (h *handlers) putCloudflareRules(c *httpx.Ctx) error {
	var body putCloudflareRulesBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	domainID, err := pathID(c, "domain_id")
	if err != nil {
		return err
	}
	if err := h.Mail.SetCloudflareRouting(c.Context(), call.WorkspaceID, call.ActorID, domainID,
		mailstore.CloudflareRoutingInput{ZoneID: body.ZoneID, WorkerName: body.WorkerName, Token: body.APIToken},
		call.RequestID); err != nil {
		return problem(err)
	}
	return h.check(c, call, domainID)
}

func (h *handlers) deleteCloudflareRules(c *httpx.Ctx) error {
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	domainID, err := pathID(c, "domain_id")
	if err != nil {
		return err
	}
	if err := h.Mail.DeleteCloudflareRouting(c.Context(), call.WorkspaceID, call.ActorID, domainID,
		call.RequestID); err != nil {
		return problem(err)
	}
	return c.NoContent()
}

func (h *handlers) checkCloudflareRules(c *httpx.Ctx) error {
	call, err := h.enter(c)
	if err != nil {
		return err
	}
	domainID, err := pathID(c, "domain_id")
	if err != nil {
		return err
	}
	return h.check(c, call, domainID)
}

// syncRules syncs the workspace's Cloudflare rules after an address change. The change stands whatever happens:
// a failure shows on the settings page and the job tries again.
func (h *handlers) syncRules(c *httpx.Ctx, workspaceID id.ID) {
	if h.Rules == nil {
		return
	}
	ctx, cancel := syncContext(c.Context())
	defer cancel()
	h.Rules.SyncWorkspace(ctx, workspaceID)
}
