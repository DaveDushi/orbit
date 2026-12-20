package agent

// browser_cloud.go: the driver's cloud browser as a second backend of the browser tools (.ai/cloud-browser.md,
// package cloudbrowser). browserCall checks a step as before; then CloudBrowser.Choose says whether it goes to the
// cloud browser (the person's setting: desktop first, cloud only, desktop only; the desktop app's presence) and
// CloudBrowser.Step runs it there, asking the driver what the desktop app would ask. The result comes back as the
// desktop's would, so the audit row, the "Always allow" rules and the preview frame are the same.

import (
	"context"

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
	Run     string
	Agent   string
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
}

// CloudRoutine is a routine's browser access.
type CloudRoutine struct {
	Name  string
	Sites []string
}

// SetCloudBrowser plugs in the cloud backend (app wiring).
func (s *Service) SetCloudBrowser(cloud CloudBrowser) { s.cloud = cloud }
