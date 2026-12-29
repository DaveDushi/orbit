package agent

// browser_cloud.go: the driver's cloud browser as a second backend of the browser tools (.ai/cloud-browser.md,
// package cloudbrowser). browserCall checks a step as before; then CloudBrowser.Choose says whether it goes to the
// cloud browser (the person's setting: desktop first, cloud only, desktop only; the desktop app's presence) and
// CloudBrowser.Step runs it there. Where the desktop app would ask the driver, the cloud step answers with the question
// (BrowserResult.Ask) instead: browserCall makes it a normal approval card in the chat (Approve), and the same call
// after the driver's yes passes it (CloudStep.Approved). The result comes back as the desktop's would, so the audit
// row, the "Always allow" rules and the preview frame are the same.

import (
	"context"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// CloudBrowser is the cloud backend; nil: none.
type CloudBrowser interface {
	// Choose: whether this driver's step runs on the cloud browser. refusal: why neither browser can take it (only
	// when the person chose the cloud browser alone); "" with cloud false: the desktop path as before.
	Choose(ctx context.Context, user id.ID, desktopOpen bool) (cloud bool, refusal string, err error)
	// Step runs a checked step on the driver's cloud browser.
	Step(ctx context.Context, step CloudStep) BrowserResult
}

// CloudStep is a checked browser step with what the desktop app's command carries.
type CloudStep struct {
	User           id.ID
	WorkspaceID    id.ID
	ConversationID string
	RootMessageID  string
	// Run is the run's key (its consent): conversation / root / run id.
	Run   string
	Agent string
	// AgentID: the agent's user (its avatar marks its tab in the live view); empty for the default agent
	AgentID string
	Label   string
	Command BrowserCommand
	// The driver's sites: allowed, never allowed; approvals: Never ask, Always allow runs.
	Allow, Deny []string
	NeverAsk    bool
	RunsAllowed bool
	// A routine's run with browser access: its name and sites; Unattended: a read-only step it covers.
	Routine    *CloudRoutine
	Unattended bool
	// Orbit's own site: the browser never opens it.
	Orbit string
	// Approved is the key of the question (CloudAsk.Key) that the driver allowed for this call; "" for none.
	Approved string
	// Uploads: browser_upload's files (checked: the driver may read them, the limits); the step asks once for them.
	Uploads []CloudUpload
}

// CloudAsk is a question of either browser to the driver: the step waits for their yes in the chat.
type CloudAsk struct {
	// Kind: run (the agent uses the browser for this task), site (a new site; also the run's consent), read (a
	// download), change (a routine's step that may change something), upload (files to the page's site; also the
	// run's consent on the cloud), eval (JavaScript on the page's site; desktop only), data (the site's data
	// responses, a site the driver turned off; asked by the server, browser_data.go).
	Kind string `json:"kind"`
	Host string `json:"host"`
	// Name: the download (read); the files (upload: UploadSummary); the code (eval).
	Name string `json:"name"`
	// Key is what the approval is for: the same call after the yes asks the same key.
	Key string `json:"key"`
}

// CloudRoutine is a routine's browser access.
type CloudRoutine struct {
	Name  string
	Sites []string
}

// SetCloudBrowser plugs in the cloud backend (app wiring).
func (s *Service) SetCloudBrowser(cloud CloudBrowser) { s.cloud = cloud }

// cloudAskTool is the tool of a cloud browser question's approval.
const cloudAskTool = "browser_cloud"

// browserSiteRulePrefix: "Always allow" on a site's question (key browser:site:<agent>:<host>) saves the site in the
// driver's allowed sites (agent_browser_sites, as the desktop's Always allow does) and the agent's browser:run rule,
// so the next run on that site asks nothing (saveApprovalRule).
const browserSiteRulePrefix = "browser:site:"

// browserUploadRuleKey: "Always allow" on an upload card lets this agent upload the driver's files to the site.
func browserUploadRuleKey(agent, site string) string { return "browser:upload:" + agent + ":" + site }

// browserReadRuleKey: "Always allow" on a download's card lets this agent read the driver's downloads.
func browserReadRuleKey(agent string) string { return "browser:read:" + agent }

// cloudAskPolicy is what the question offers: every browser question has an "Always allow" (David, 2026-12-17: also
// the risky ones, his choice). Site, uploads and JavaScript are per site; the run and downloads per agent. NoMode:
// risky_only never skips a browser question.
func cloudAskPolicy(driver *Driver, agentName string, ask *CloudAsk) *Policy {
	switch ask.Kind {
	case "site":
		return &Policy{WorkspaceID: driver.WorkspaceID, RuleKey: browserSiteRulePrefix + browserAgentKey(driver) + ":" +
			ask.Host, RuleLabel: "Browser: " + agentName + " opens " + ask.Host, NoMode: true}
	case "upload":
		return &Policy{WorkspaceID: driver.WorkspaceID, RuleKey: browserUploadRuleKey(browserAgentKey(driver), ask.Host),
			RuleLabel: "Browser: " + agentName + " uploads files to " + ask.Host, NoMode: true}
	case "read":
		return &Policy{WorkspaceID: driver.WorkspaceID, RuleKey: browserReadRuleKey(browserAgentKey(driver)),
			RuleLabel: "Browser: " + agentName + " reads your downloads", NoMode: true}
	case "eval":
		return &Policy{WorkspaceID: driver.WorkspaceID, RuleKey: browserEvalRuleKey(browserAgentKey(driver), ask.Host),
			RuleLabel: "Browser: " + agentName + " runs JavaScript on " + ask.Host, Risky: browserEvalRisk, NoMode: true}
	case "data":
		return &Policy{WorkspaceID: driver.WorkspaceID, RuleKey: browserDataRuleKey(browserAgentKey(driver), ask.Host),
			RuleLabel: "Browser: " + agentName + " reads data responses of " + ask.Host, NoMode: true}
	case "run", "change":
		return &Policy{WorkspaceID: driver.WorkspaceID, RuleKey: browserRunsRuleKey(browserAgentKey(driver)),
			RuleLabel: "Browser: " + agentName + " uses your Orbit browser", NoMode: true}
	}
	return nil
}

// cloudAskAction is the question's words in the card, after "I need your approval to use your cloud browser:".
func cloudAskAction(ask *CloudAsk, routine *CloudRoutine) string {
	on := ""
	if ask.Host != "" {
		on = " on " + ask.Host
	}
	switch ask.Kind {
	case "site":
		return "Open " + ask.Host
	case "read":
		return "Read the download " + ask.Name
	case "upload":
		return "Upload " + ask.Name + " to " + ask.Host
	case "eval":
		return "Run this JavaScript on " + ask.Host + ":\n" + ask.Name
	case "data":
		return "Read the data responses (network requests) of " + ask.Host + "; passwords, tokens, cookies and card " +
			"numbers are removed"
	case "change":
		name := "a routine"
		if routine != nil {
			name = "the routine " + strings.TrimSpace(routine.Name)
		}
		return "Do a step that may change something" + on + ", for " + name
	}
	return "Use it for this task" + on
}
