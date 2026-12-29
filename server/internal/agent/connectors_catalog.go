package agent

import (
	"slices"
	"strings"
)

// The Connectors catalog: services Orbit can add in one step. Each MCP entry is a remote MCP server whose sign-in
// works with Orbit's Connect: OAuth with dynamic client registration or a client ID metadata document, or (OAuthApp)
// with an OAuth app an owner or admin registers once (Google); the sources are in .ai/connectors-ux.md. A bundle has
// more than one server (one integration each).
//
// Reads and Asks are what agents do without a question and what needs the driver's yes, in plain words; Orbit's
// approvals decide it per call (a tool that is not marked read-only always asks).

// CatalogServer is one MCP server of an entry.
type CatalogServer struct {
	// Name is added to the entry's name when the entry has more than one server ("Cloudflare Observability").
	Name string `json:"name,omitempty"`
	URL  string `json:"url"`
	// Native: no MCP server answers at URL; Orbit runs all of its tools itself (google_tools.go).
	Native bool `json:"-"`
}

// CatalogEntry is one service of the catalog.
type CatalogEntry struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Publisher   string   `json:"publisher"`
	Category    string   `json:"category"`
	Description string   `json:"description"`
	Reads       []string `json:"reads"`
	Asks        []string `json:"asks"`
	// Mode is the connect mode it is added with; Modes the ones an admin may choose.
	Mode  string   `json:"connect_mode"`
	Modes []string `json:"connect_modes"`
	// Servers: the MCP servers. Empty for an entry with its own form (Setup).
	Servers []CatalogServer `json:"servers"`
	// Setup: "shopify" is an HTTP API with an OAuth client (the store's custom app), set up with a form.
	Setup string `json:"setup,omitempty"`
	Docs  string `json:"docs"`
	// OAuthApp: the sign-in needs the workspace's registered app of that id first (oauth_apps.go).
	OAuthApp string `json:"oauth_app,omitempty"`
	// Scopes: the only scopes its sign-in asks for, when the server offers more than agents need (more for a turned-on
	// tool of its Google tool set, catalogScope).
	Scopes []string `json:"-"`
}

func (e *CatalogEntry) allows(mode string) bool { return slices.Contains(e.Modes, mode) }

var allModes = []string{"team", "personal", "either"}

// Catalog is the catalog, in the order the gallery shows it.
var Catalog = []CatalogEntry{
	{ID: "shopify", Name: "Shopify", Publisher: "Shopify", Category: "Commerce",
		Description: "Orders, products, stock and the blog of your store.",
		Reads:       []string{"Look up orders and customers", "Read products, prices and stock"},
		Asks:        []string{"Change products, prices or stock", "Refund or cancel orders", "Publish blog posts"},
		Mode:        "team", Modes: []string{"team"}, Servers: []CatalogServer{}, Setup: "shopify",
		Docs: "https://shopify.dev/docs/apps/build/authentication-authorization/access-tokens/client-credentials-grant"},
	{ID: "klaviyo", Name: "Klaviyo", Publisher: "Klaviyo", Category: "Marketing",
		Description: "Email and SMS campaigns, flows, lists and their results.",
		Reads:       []string{"Read campaigns, flows, lists and metrics"},
		Asks:        []string{"Change lists, profiles or campaigns"},
		Mode:        "team", Modes: allModes, Servers: []CatalogServer{{URL: "https://mcp.klaviyo.com/mcp"}},
		Docs: "https://developers.klaviyo.com/en/docs/connect_to_the_klaviyo_mcp_server"},
	// Google's remote MCP server of the GA4 Data API: four read-only tools (run_report, run_realtime_report,
	// get_metadata, check_compatibility). Not in Google's published docs yet; checked live on 2026-12-28 (tools/list,
	// its protected resource metadata names accounts.google.com and the analytics.readonly scope). The Admin API's
	// property list comes from Orbit's Google tool set (google_tools.go), with the same token and scope.
	{ID: "google_analytics", Name: "Google Analytics", Publisher: "Google", Category: "Marketing",
		Description: "Reports and realtime data of the GA4 properties you can see.",
		Reads: []string{"Find your accounts, properties and data streams",
			"Run reports: users, sessions, traffic sources, pages, events and conversions",
			"Read realtime users", "List the dimensions and metrics of a property"},
		Asks: []string{}, Mode: "personal", Modes: allModes,
		Servers:  []CatalogServer{{URL: "https://analyticsdata.googleapis.com/mcp/v1"}},
		OAuthApp: "google", Scopes: []string{"https://www.googleapis.com/auth/analytics.readonly"},
		Docs: "https://developers.google.com/analytics/devguides/MCP"},
	// Google's remote MCP server of the Search Console API: query (searchanalytics.query) and sites_list, both
	// read-only. Not in Google's published docs yet; checked live on 2026-12-29 (tools/list, its protected resource
	// metadata names accounts.google.com and webmasters / webmasters.readonly). URL inspection comes from Orbit's
	// Google tool set.
	{ID: "google_search_console", Name: "Google Search Console", Publisher: "Google", Category: "Marketing",
		Description: "Search clicks, impressions, positions and index status of your sites.",
		Reads: []string{"List your sites", "Query clicks, impressions, CTR and position by date, page, query, " +
			"country or device", "Inspect a URL in Google's index"},
		Asks: []string{}, Mode: "personal", Modes: allModes,
		Servers:  []CatalogServer{{URL: "https://searchconsole.googleapis.com/mcp"}},
		OAuthApp: "google", Scopes: []string{"https://www.googleapis.com/auth/webmasters.readonly"},
		Docs: "https://developers.google.com/webmaster-tools/v1/api_reference_index"},
	// YouTube has no Google MCP server: Orbit's Google tool set calls the YouTube Data and Analytics APIs. Reading
	// comments and editing videos need youtube.force-ssl (Google has no read-only comment scope): those tools are off
	// until an admin turns them on (Advanced), and only then does the sign-in ask for it.
	{ID: "youtube", Name: "YouTube", Publisher: "Google", Category: "Marketing",
		Description: "Your channel's videos, playlists and analytics.",
		Reads: []string{"Read your channels, videos and playlists",
			"Run analytics reports: views, watch time, subscribers, traffic sources, countries",
			"Read comments (when an admin turns it on)"},
		Asks: []string{"Change a video's title, description or tags (when an admin turns it on)"},
		Mode: "personal", Modes: allModes,
		Servers:  []CatalogServer{{URL: "https://youtube.googleapis.com/youtube/v3", Native: true}},
		OAuthApp: "google", Scopes: []string{"https://www.googleapis.com/auth/youtube.readonly",
			"https://www.googleapis.com/auth/yt-analytics.readonly"},
		Docs: "https://developers.google.com/youtube/v3/docs"},
	{ID: "tiktok", Name: "TikTok Social", Publisher: "TikTok", Category: "Marketing",
		Description: "Videos, comments and stats of the brand's TikTok account.",
		Reads:       []string{"Read videos, comments and stats"},
		Asks:        []string{"Reply to or hide comments"},
		Mode:        "team", Modes: []string{"team"},
		Servers: []CatalogServer{{URL: "https://business-api.tiktok.com/open_mcp/tt-ads-mcp-organic-social"}},
		Docs:    "https://business-api.tiktok.com/portal"},
	{ID: "stripe", Name: "Stripe", Publisher: "Stripe", Category: "Finance",
		Description: "Payments, customers, invoices and subscriptions.",
		Reads:       []string{"Read payments, customers and invoices"},
		Asks:        []string{"Refund payments, send invoices or change subscriptions"},
		Mode:        "team", Modes: []string{"team"}, Servers: []CatalogServer{{URL: "https://mcp.stripe.com"}},
		Docs: "https://docs.stripe.com/mcp"},
	{ID: "notion", Name: "Notion", Publisher: "Notion", Category: "Productivity",
		Description: "Search and read pages and databases; write when you say yes.",
		Reads:       []string{"Search and read the pages you can see"},
		Asks:        []string{"Create or edit pages and databases"},
		Mode:        "personal", Modes: allModes, Servers: []CatalogServer{{URL: "https://mcp.notion.com/mcp"}},
		Docs: "https://developers.notion.com/docs/mcp"},
	{ID: "linear", Name: "Linear", Publisher: "Linear", Category: "Developer",
		Description: "Issues, projects and cycles.",
		Reads:       []string{"Read issues, projects and comments"},
		Asks:        []string{"Create, change or comment on issues"},
		Mode:        "personal", Modes: allModes, Servers: []CatalogServer{{URL: "https://mcp.linear.app/mcp"}},
		Docs: "https://linear.app/docs/mcp"},
	{ID: "sentry", Name: "Sentry", Publisher: "Sentry", Category: "Developer",
		Description: "Errors, issues and releases of your apps.",
		Reads:       []string{"Read issues, events and releases"},
		Asks:        []string{"Resolve, assign or change issues"},
		Mode:        "team", Modes: allModes, Servers: []CatalogServer{{URL: "https://mcp.sentry.dev/mcp"}},
		Docs: "https://docs.sentry.io/product/sentry-mcp/"},
	{ID: "cloudflare", Name: "Cloudflare", Publisher: "Cloudflare", Category: "Developer",
		Description: "Your Cloudflare account (API) and the logs and analytics of your Workers: two servers, one tile.",
		Reads:       []string{"Read zones, DNS, Workers, logs and analytics"},
		Asks:        []string{"Change DNS, deploy or delete anything"},
		Mode:        "team", Modes: []string{"team"},
		Servers: []CatalogServer{{Name: "API", URL: "https://mcp.cloudflare.com/mcp"},
			{Name: "Observability", URL: "https://observability.mcp.cloudflare.com/mcp"}},
		Docs: "https://developers.cloudflare.com/agents/model-context-protocol/mcp-servers-for-cloudflare/"},
	{ID: "intercom", Name: "Intercom", Publisher: "Intercom", Category: "Support",
		Description: "Customer conversations, contacts and help articles.",
		Reads:       []string{"Read conversations, contacts and articles"},
		Asks:        []string{"Reply to customers or change contacts"},
		Mode:        "team", Modes: []string{"team"}, Servers: []CatalogServer{{URL: "https://mcp.intercom.com/mcp"}},
		Docs: "https://developers.intercom.com/docs/guides/mcp"},
}

// catalogScope is the scope a sign-in to the integration asks for: its catalog entry's scopes and those of its turned-on
// Google tools, separated by spaces; "" for what the server names.
func catalogScope(i *Integration) string {
	if i.CatalogID == nil {
		return ""
	}
	entry := CatalogEntryOf(*i.CatalogID)
	if entry == nil || len(entry.Scopes) == 0 {
		return ""
	}
	scopes := slices.Clone(entry.Scopes)
	for _, tool := range nativeToolsOf(i) {
		if tool.scope != "" && slices.Contains(i.enabledTools, tool.name) && !slices.Contains(scopes, tool.scope) {
			scopes = append(scopes, tool.scope)
		}
	}
	return strings.Join(scopes, " ")
}

// CatalogEntryOf is the entry whose id or name (any case) is text; nil when none.
func CatalogEntryOf(text string) *CatalogEntry {
	wanted := strings.ToLower(strings.TrimSpace(text))
	for index := range Catalog {
		entry := &Catalog[index]
		if entry.ID == wanted || strings.ToLower(entry.Name) == wanted {
			return entry
		}
	}
	return nil
}
