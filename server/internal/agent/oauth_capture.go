package agent

// oauth_capture.go: an agent sets up a registered OAuth app (oauth_apps.go) for its driver. The agent makes the
// client in the driver's browser (the provider's console, the app's setup guide), then calls
// browser_save_oauth_client while the console shows the new client. The BROWSER, not the model, reads the client ID
// and secret from the page (agent.js op oauth_client, on the desktop app and the cloud browser host alike) and sends
// them with the step's result (BrowserResult.Capture) over its own channel (the driver's session, the host's socket).
// Orbit checks the page's site and the shapes, seals the secret and saves the workspace's app with an audit row; the
// agent only gets "saved, client ID ending …". Every browser text for the agent has client secrets hidden
// (hideAppSecrets), so the agent cannot read one some other way (an outline, a download, a script).
//
// Only an owner or admin may drive it, and they say yes on an approval card first (Always allow is theirs).

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/policy"
)

// OAuthCapture is a client the browser read from the console page.
type OAuthCapture struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// captureGrantLife: after the driver's yes, how long the save may run (the card's yes starts a new run; that run may
// still have to ask the browser's own question first).
const captureGrantLife = 15 * time.Minute

// captureDesktop is the first desktop app version with the page script's oauth_client op.
const captureDesktop = "0.1.32"

func captureGrantKey(driver *Driver, conversation string, root *string, app string) string {
	return driver.WorkspaceID.String() + "/" + driver.UserID.String() + "/" + conversation + "/" + rootOf(root) + "/" + app
}

// mayManageApps: the driver is an owner or admin of the workspace now.
func (s *Service) mayManageApps(ctx context.Context, driver *Driver) (bool, error) {
	actor, err := access.Actor(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID)
	if err != nil {
		return false, err
	}
	return actor != nil && actor.Can(policy.AgentsManage), nil
}

// captureRefusal: why this driver cannot save the app at all ("" when they can): checked before the browser.
func (s *Service) captureRefusal(ctx context.Context, driver *Driver, command BrowserCommand) (string, error) {
	app := oauthAppByID(command.Args["provider"].(string))
	manage, err := s.mayManageApps(ctx, driver)
	if err != nil || manage && s.appKey != nil {
		return "", err
	}
	if !manage {
		return "Only a workspace owner or admin can save Orbit's " + app.Name + " app. Tell the driver: an owner or " +
			"admin asks you for it, or sets it up in Settings → Connectors.", nil
	}
	return "This Orbit server has no ORBIT_APP_KEY, so it cannot keep a client secret. Tell the driver.", nil
}

// captureGate: nil when the save may run now (the driver's yes); else the approval card's answer.
func (s *Service) captureGate(ctx context.Context, driver *Driver, conversation string, root *string,
	command BrowserCommand) (map[string]any, error) {
	app := oauthAppByID(command.Args["provider"].(string))
	key := captureGrantKey(driver, conversation, root, app.ID)
	s.browser.mu.Lock()
	granted, ok := s.browser.saveGrants[key]
	s.browser.mu.Unlock()
	if ok && time.Since(granted) < captureGrantLife {
		return nil, nil
	}
	agentName := s.browserAgentName(ctx, driver)
	rule := &Policy{WorkspaceID: driver.WorkspaceID,
		RuleKey:   "browser:oauth_app:" + browserAgentKey(driver) + ":" + app.ID,
		RuleLabel: "Browser: " + agentName + " saves the " + app.Name + " OAuth client it made as Orbit's " + app.Name + " app",
		Risky:     RiskAccess, NoMode: true}
	approval, err := Approve(ctx, s.db, ApprovesDrive(driver.WorkspaceID.String()), driver.UserID, conversation, root,
		"browser_save_oauth_client", Hash("oauth-app:"+app.ID), rule)
	if err != nil {
		return nil, err
	}
	if approval.Granted {
		s.browser.mu.Lock()
		for old, at := range s.browser.saveGrants {
			if time.Since(at) >= captureGrantLife {
				delete(s.browser.saveGrants, old)
			}
		}
		s.browser.saveGrants[key] = time.Now()
		s.browser.mu.Unlock()
		return nil, nil
	}
	return rule.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
		"expires_at": approval.ExpiresAt,
		"action": "Save the " + app.Name + " OAuth client shown in the browser (" + strings.Join(app.captureHosts, ", ") +
			") as this workspace's " + app.Name + " app (an admin setting: Settings → Connectors). The browser reads " +
			"the client ID and secret from the page and gives them to Orbit; " + agentName + " never sees the secret."}), nil
}

// desktopCaptures: why the driver's desktop app cannot read a client ("" when it can).
func (r *browserRelay) desktopCaptures(user id.ID) string {
	r.mu.Lock()
	version := r.versions[user]
	r.mu.Unlock()
	if versionAtLeast(version, captureDesktop) {
		return ""
	}
	return "The driver's Orbit desktop app is too old to save an OAuth client (it needs " + captureDesktop +
		" or later: they restart it to update). Tell the driver; or they set their agent browser to the cloud browser " +
		"(Settings → Agentic → You), then you make the client there."
}

// versionAtLeast compares dotted versions ("0.1.32"); an empty or odd one is older.
func versionAtLeast(version, least string) bool {
	parts, wanted := strings.Split(version, "."), strings.Split(least, ".")
	if len(parts) != len(wanted) {
		return false
	}
	for i := range parts {
		have, err := strconv.Atoi(parts[i])
		if err != nil {
			return false
		}
		want, _ := strconv.Atoi(wanted[i])
		if have != want {
			return have > want
		}
	}
	return true
}

// saveCapture saves the client the browser read and puts the agent's answer in result; the capture never stays in
// result.
func (s *Service) saveCapture(ctx context.Context, requestID string, driver *Driver, command BrowserCommand,
	result *BrowserResult) error {
	captured := result.Capture
	result.Capture = nil
	if result.Status != "ok" {
		return nil
	}
	app := oauthAppByID(command.Args["provider"].(string))
	fail := func(status, detail string) error {
		result.Status, result.Detail, result.Text = status, detail, ""
		return nil
	}
	if captured == nil {
		return fail("failed", "The browser read no client from the page.")
	}
	if !captureSite(app, result.URL) {
		return fail("refused", "Orbit saves a client only from "+strings.Join(app.captureHosts, ", ")+
			" itself; this page is not there.")
	}
	clientID, secret := strings.TrimSpace(captured.ClientID), strings.TrimSpace(captured.ClientSecret)
	if problem := capturedProblem(app, clientID, secret); problem != "" {
		return fail("failed", problem)
	}
	// the driver's role again: it may have changed since the card
	manage, err := s.mayManageApps(ctx, driver)
	if err != nil {
		return err
	}
	if !manage {
		return fail("refused", "Only a workspace owner or admin can save Orbit's "+app.Name+" app.")
	}
	metadata := map[string]any{"app": app.ID, "via": "agent_browser", "client_id_ending": clientEnding(app, clientID),
		"browser": browserName(result.cloud), "host": BrowserSite(result.URL)}
	if driver.Agent != nil {
		metadata["agent_user_id"] = driver.Agent.String()
	}
	if err := s.saveOAuthApp(ctx, driver.WorkspaceID, driver.UserID, app, clientID, secret, requestID, metadata); err != nil {
		return err
	}
	s.browser.mu.Lock()
	for key := range s.browser.saveGrants {
		if strings.HasPrefix(key, driver.WorkspaceID.String()+"/"+driver.UserID.String()+"/") &&
			strings.HasSuffix(key, "/"+app.ID) {
			delete(s.browser.saveGrants, key)
		}
	}
	s.browser.mu.Unlock()
	result.Text = fmt.Sprintf("Saved: the %s OAuth client with client ID ending %s is now this workspace's %s app "+
		"(Settings → Connectors). Its secret went from the browser to Orbit; you never see it. Next: call connect_card "+
		"for the connector the driver wants.", app.Name, clientEnding(app, clientID), app.Name)
	return nil
}
