// Package cloudbrowser is Orbit's side of the cloud browser (.ai/cloud-browser.md): each person's Chromium on the
// browser host, the live view over Orbit's WebSocket, and the cloud backend of the agent browser tools. Orbit is the
// judge: it checks who may use a browser and whose it is, asks the driver what the desktop app would ask, and keeps
// "Take over" and "Stop". The host (package host) only runs browsers.
package cloudbrowser

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/cloudbrowser/host"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
)

const (
	// Topic is the live topic of questions and "needs you" for the person's other tabs and phones.
	Topic = "cloud_browser"
	// humanWait: how long a step waits for the driver to solve a captcha or type a code.
	humanWait = 90 * time.Second
	// consentLife: a run's consent ends this long after its last step (the desktop's 15 minutes).
	consentLife = 15 * time.Minute
	// workingShown: the live view keeps "Agent is working" this long after a step (the model thinks between steps).
	workingShown = 20 * time.Second
	// Stopped is the answer after the driver pressed Stop (the desktop's text).
	Stopped = agent.BrowserStopped
)

// Service is the cloud browser of this Orbit server. Take over, Stop and the runs' consent live in this process (one
// Orbit server, as for the desktop relay). Questions to the driver are approval cards in the chat (agent.CloudAsk).
type Service struct {
	db       *db.Database
	auth     *session.Authenticator
	identity *identity.Store
	client   *Client
	appKey   *[32]byte
	mu       sync.Mutex
	people   map[id.ID]*person
}

// person is one owner's live state on this server.
type person struct {
	// step: one agent step at a time
	step     sync.Mutex
	taken    bool
	stopped  map[string]bool
	consent  map[string]*runConsent
	needsYou string
	working  *Working
	// workedAt: when the last step ended (the banner stays a little)
	workedAt time.Time
	viewers  map[*clientViewer]struct{}
	// solved closes when the driver says the human check is done
	solved chan struct{}
}

type runConsent struct {
	allowed bool
	sites   []string
	last    time.Time
}

// Working is the agent that uses the browser now.
type Working struct {
	Agent string `json:"agent"`
	// AgentID: the agent's user (the live view shows its avatar on its tab); "" for the default agent
	AgentID        string `json:"agent_id,omitempty"`
	Step           string `json:"step"`
	ConversationID string `json:"conversation_id"`
	WorkspaceID    string `json:"workspace_id"`
}

// New makes the service; client nil: no host (the cloud browser is "not installed").
func New(database *db.Database, auth *session.Authenticator, client *Client, appKey *[32]byte) *Service {
	return &Service{db: database, auth: auth, identity: identity.NewStore(database), client: client, appKey: appKey,
		people: map[id.ID]*person{}}
}

func (s *Service) person(user id.ID) *person {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.people[user]
	if p == nil {
		p = &person{stopped: map[string]bool{}, consent: map[string]*runConsent{}, viewers: map[*clientViewer]struct{}{}}
		s.people[user] = p
	}
	return p
}

// Status is the owner's control state, as the live view shows it.
type Status struct {
	Type     string   `json:"type"`
	Agent    *Working `json:"agent"`
	Taken    bool     `json:"taken_over"`
	NeedsYou string   `json:"needs_you"`
}

func (s *Service) status(user id.ID) Status {
	p := s.person(user)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked(p)
}

func (s *Service) statusLocked(p *person) Status {
	status := Status{Type: "control", Taken: p.taken, NeedsYou: p.needsYou}
	if p.working != nil && (p.workedAt.IsZero() || time.Since(p.workedAt) < workingShown) {
		status.Agent = p.working
	}
	return status
}

// broadcast sends the control state to the owner's live views, and to their other tabs and phones (live topic).
func (s *Service) broadcast(user id.ID) {
	p := s.person(user)
	s.mu.Lock()
	status := s.statusLocked(p)
	data, _ := json.Marshal(status)
	for viewer := range p.viewers {
		viewer.send(data)
	}
	s.mu.Unlock()
	live.Of(s.db).SignalUser(user, false, Topic, status)
}

// Choose is the backend of a driver's step (agent.CloudBrowser).
func (s *Service) Choose(ctx context.Context, user id.ID, desktopOpen bool) (bool, string, error) {
	preference, err := s.Preference(ctx, user)
	if err != nil {
		return false, "", err
	}
	if preference == DesktopOnly {
		return false, "", nil
	}
	if preference == DesktopFirst && desktopOpen {
		return false, "", nil
	}
	allowed, why, err := s.Access(ctx, user)
	if err != nil {
		return false, "", err
	}
	if !allowed {
		if preference == CloudOnly {
			return false, "The driver's cloud browser is not available: " + why + " Tell the driver, or do the task " +
				"without the browser.", nil
		}
		return false, "", nil
	}
	return true, "", nil
}

// Start starts the person's browser with Orbit's settings (or keeps it running).
func (s *Service) Start(ctx context.Context, user id.ID) (host.Info, error) {
	if s.client == nil || s.appKey == nil {
		return host.Info{}, errors.New("The cloud browser is not installed on this server.")
	}
	settings, err := s.LoadSettings(ctx)
	if err != nil {
		return host.Info{}, err
	}
	key := host.ProfileKey(s.appKey, user.String())
	info, err := s.client.Start(ctx, user.String(), host.StartRequest{Key: base64.StdEncoding.EncodeToString(key[:]),
		MaxConcurrent: int(settings.MaxConcurrent), Limits: host.Limits{MemoryMB: settings.MemoryMB,
			IdleMinutes: settings.IdleMinutes}})
	clear(key[:])
	if errors.Is(err, ErrHostBusy) {
		return info, errors.New("All cloud browsers are in use. Try again in a few minutes.")
	}
	return info, err
}

// Control is Take over, Give back, Stop (the run's steps end, and the driver's agent runs in that conversation stop)
// and Done (a human check is solved).
func (s *Service) Control(user id.ID, action string) error {
	p := s.person(user)
	var stopRuns *Working
	s.mu.Lock()
	switch action {
	case "take":
		p.taken = true
	case "give":
		p.taken = false
	case "stop":
		p.taken = false
		if p.working != nil {
			working := *p.working
			stopRuns = &working
			for run, consent := range p.consent {
				if strings.HasPrefix(run, p.working.ConversationID+"/") {
					consent.allowed = false
					p.stopped[run] = true
				}
			}
			p.working = nil
		}
		if p.solved != nil {
			close(p.solved)
			p.solved = nil
		}
	case "done":
		if p.solved != nil {
			close(p.solved)
			p.solved = nil
		}
	default:
		s.mu.Unlock()
		return errors.New("unknown action")
	}
	s.mu.Unlock()
	s.broadcast(user)
	if stopRuns != nil {
		s.stopAgentRuns(user, *stopRuns)
	}
	return nil
}

// stopAgentRuns stops the whole agent run behind the browser's Stop, not only its browser steps.
func (s *Service) stopAgentRuns(user id.ID, working Working) {
	workspaceID, err1 := id.Parse(working.WorkspaceID)
	conversationID, err2 := id.Parse(working.ConversationID)
	if s.db == nil || errors.Join(err1, err2) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := agent.StopDriverRuns(ctx, s.db, workspaceID, conversationID, user); err != nil {
		slog.Warn("cloud browser: stopping the agent runs failed", "error", err.Error())
	}
}

// consentState is the run's consent: allowed, denied (or stopped), unknown.
func (p *person) consentState(run string, now time.Time) (*runConsent, bool) {
	for key, consent := range p.consent {
		if now.Sub(consent.last) > consentLife {
			delete(p.consent, key)
		}
	}
	if p.stopped[run] {
		return nil, true
	}
	return p.consent[run], false
}

// Step runs an agent's step on the driver's cloud browser (agent.CloudBrowser), as the desktop app would.
func (s *Service) Step(ctx context.Context, step agent.CloudStep) agent.BrowserResult {
	p := s.person(step.User)
	locked := make(chan struct{})
	go func() {
		p.step.Lock()
		close(locked)
	}()
	select {
	case <-locked:
	case <-ctx.Done():
		go func() {
			<-locked
			p.step.Unlock()
		}()
		return agent.BrowserResult{Status: "failed", Detail: "The call ended."}
	}
	defer p.step.Unlock()
	return s.step(ctx, p, step)
}

func refused(text string) agent.BrowserResult {
	return agent.BrowserResult{Status: "refused", Detail: text}
}

// stepTools that read without acting (a routine's grant covers them; the site question does not apply).
var siteSteps = []string{"browser_open", "browser_navigate"}

func (s *Service) step(ctx context.Context, p *person, step agent.CloudStep) agent.BrowserResult {
	user := step.User
	s.mu.Lock()
	taken := p.taken
	consent, stopped := p.consentState(step.Run, time.Now())
	s.mu.Unlock()
	if taken {
		return refused("The driver has taken over the cloud browser. Wait until they give it back, then take a new " +
			"snapshot.")
	}
	if stopped {
		return refused(Stopped)
	}
	info, err := s.Start(ctx, user)
	if err != nil {
		return refused("The driver's cloud browser did not start: " + err.Error())
	}
	address, _ := step.Command.Args["url"].(string)
	site := ""
	if address != "" {
		site = agent.BrowserSite(address)
	} else if info.State != nil {
		site = agent.BrowserSite(info.State.URL)
	}
	// ask: the step needs the driver's yes (an approval card in the chat), unless this call carries it
	ask := func(kind, key string) (*agent.CloudAsk, bool) {
		if step.Approved == key {
			return nil, true
		}
		return &agent.CloudAsk{Kind: kind, Host: site, Key: key}, false
	}
	asked := func(question *agent.CloudAsk) agent.BrowserResult {
		return agent.BrowserResult{Status: "ask", Ask: question}
	}
	siteKey := "site:" + site
	// an upload asks once per batch, on the page's site (also as the run's question)
	uploadKey := ""
	if step.Command.Tool == "browser_upload" {
		if site == "" {
			return refused("Open the page with the file field first.")
		}
		uploadKey = "upload:" + site + ":" + uploadDigest(step.Uploads)
	}
	askUpload := func() (*agent.CloudAsk, bool) {
		question, ok := ask("upload", uploadKey)
		if !ok {
			question.Name = agent.UploadSummary(step.Uploads)
		}
		return question, ok
	}
	result := agent.BrowserResult{}
	// a routine's read-only step on one of its sites: no question
	unattended := step.Unattended && step.Routine != nil && site != "" && !listed(step.Deny, site) &&
		listed(step.Routine.Sites, site)
	runSites := []string{}
	approvedRun := false
	if !unattended {
		siteStep := slices.Contains(siteSteps, step.Command.Tool)
		if siteStep {
			switch {
			case step.Orbit != "" && (site == step.Orbit || strings.HasSuffix(site, "."+step.Orbit)):
				return refused("The browser does not open Orbit itself; use your Orbit tools.")
			case listed(step.Deny, site):
				return refused("The driver never allows agents on " + site + ".")
			}
		}
		newSite := siteStep && !step.NeverAsk && !listed(step.Allow, site) &&
			(consent == nil || !slices.Contains(consent.sites, site))
		if consent == nil {
			if !step.NeverAsk && !step.RunsAllowed {
				// a new site's question, or an upload's, is also the run's: one card
				kind := "run"
				if newSite {
					kind = "site"
				}
				question, ok := ask(kind, siteKey)
				if uploadKey != "" {
					question, ok = askUpload()
				}
				if !ok {
					return asked(question)
				}
				approvedRun = true
			}
			s.mu.Lock()
			consent = &runConsent{allowed: true, sites: []string{}, last: time.Now()}
			p.consent[step.Run] = consent
			s.mu.Unlock()
		}
		if !consent.allowed {
			return refused(Stopped)
		}
		if newSite {
			if question, ok := ask("site", siteKey); !ok && !approvedRun {
				return asked(question)
			}
			s.mu.Lock()
			consent.sites = append(consent.sites, site)
			s.mu.Unlock()
		}
		if uploadKey != "" && !step.NeverAsk && !approvedRun {
			if question, ok := askUpload(); !ok {
				return asked(question)
			}
		}
		// the driver's yes to an upload is also a yes to the page's site for this run: the form's send goes there
		if uploadKey != "" && !slices.Contains(consent.sites, site) {
			s.mu.Lock()
			consent.sites = append(consent.sites, site)
			s.mu.Unlock()
		}
		s.mu.Lock()
		runSites = slices.Clone(consent.sites)
		s.mu.Unlock()
		if read, ok := step.Command.Args["read"].(string); ok && step.Command.Tool == "browser_downloads" && !step.NeverAsk {
			question, ok := ask("read", "read:"+read)
			if !ok {
				question.Name = read
				return asked(question)
			}
		}
	}
	allowed := slices.Concat(step.Allow, runSites)
	if step.Routine != nil && step.Unattended {
		allowed = append(allowed, step.Routine.Sites...)
	}
	// a routine's step that may change something needs the run's consent (Never ask, Always allow, or this card)
	changeKey := "change:" + site
	readonly := unattended && !step.NeverAsk && !step.RunsAllowed && step.Approved != changeKey
	hostStep := host.Step{Tool: step.Command.Tool, Args: step.Command.Args, Allowed: allowed, Any: step.NeverAsk,
		Deny: step.Deny, Orbit: step.Orbit, Readonly: readonly}
	s.working(user, &Working{Agent: step.Agent, AgentID: step.AgentID, Step: step.Label, ConversationID: step.ConversationID,
		WorkspaceID: step.WorkspaceID.String()})
	defer s.worked(user)
	if len(step.Uploads) > 0 {
		batch, err := s.sendUploads(ctx, user, step)
		if err != nil {
			return agent.BrowserResult{Status: "failed", Detail: "The files could not be copied to the cloud browser: " +
				err.Error()}
		}
		hostStep.Args = map[string]any{"ref": step.Command.Args["ref"], "batch": batch}
	}
	ran, err := s.client.Step(ctx, user.String(), hostStep)
	if err == nil && ran.Ask && readonly {
		// a routine's click that may change something: it did not run
		question, _ := ask("change", changeKey)
		return asked(question)
	}
	if err != nil {
		return agent.BrowserResult{Status: "failed", Detail: "The cloud browser did not answer: " + err.Error()}
	}
	s.mu.Lock()
	consent.last = time.Now()
	s.mu.Unlock()
	if ran.HumanCheck != "" && ran.Status == "ok" {
		ran.Notes = append(ran.Notes, s.waitForHuman(ctx, user, ran.HumanCheck))
	}
	result.Status, result.Detail, result.URL, result.Title = ran.Status, ran.Detail, ran.URL, ran.Title
	result.Text, result.Image, result.Frame, result.Notes = ran.Text, ran.Image, ran.Frame, ran.Notes
	if ran.Pointer != nil {
		x, _ := ran.Pointer["x"].(float64)
		y, _ := ran.Pointer["y"].(float64)
		result.Pointer = &agent.BrowserPoint{X: x, Y: y}
	}
	if ran.Capture != nil && step.Command.Tool == "browser_save_oauth_client" {
		result.Capture = &agent.OAuthCapture{ClientID: ran.Capture.ClientID, ClientSecret: ran.Capture.ClientSecret}
	}
	if ran.Document != nil {
		name, _ := ran.Document["name"].(string)
		mime, _ := ran.Document["mime"].(string)
		data, _ := ran.Document["data"].(string)
		result.Document = &agent.BrowserDocument{Name: name, Mime: mime, Data: data}
	}
	return result
}

// uploadDigest names a batch in its approval: the same files ask the same question.
func uploadDigest(uploads []agent.CloudUpload) string {
	hash := sha256.New()
	for _, upload := range uploads {
		fmt.Fprintf(hash, "%s\x00%d\x00", upload.Key, upload.Size)
	}
	return hex.EncodeToString(hash.Sum(nil))[:24]
}

// sendUploads copies an upload's files to the person's browser, one after the other; the live view's banner shows
// how far it is. The answer is the batch on the host.
func (s *Service) sendUploads(ctx context.Context, user id.ID, step agent.CloudStep) (string, error) {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	batch := hex.EncodeToString(raw)
	for i, upload := range step.Uploads {
		s.working(user, &Working{Agent: step.Agent, AgentID: step.AgentID, Step: fmt.Sprintf("Copying file %d of %d (%s)", i+1,
			len(step.Uploads), upload.Name), ConversationID: step.ConversationID, WorkspaceID: step.WorkspaceID.String()})
		err := func() error {
			body, err := upload.Open(ctx)
			if err != nil {
				return err
			}
			defer body.Close()
			// at most the size Orbit checked (a file that grew since is cut off by the host's limit too)
			return s.client.PutUpload(ctx, user.String(), batch, i, upload.Name, upload.Size,
				io.LimitReader(body, upload.Size))
		}()
		if err != nil {
			return "", fmt.Errorf("%s: %w", upload.Name, err)
		}
	}
	s.working(user, &Working{Agent: step.Agent, AgentID: step.AgentID, Step: step.Label, ConversationID: step.ConversationID,
		WorkspaceID: step.WorkspaceID.String()})
	return batch, nil
}

// waitForHuman shows "Needs you" and waits until the driver solved the check (Done, or the check is gone), up to
// humanWait; the note tells the agent what happened.
func (s *Service) waitForHuman(ctx context.Context, user id.ID, check string) string {
	what := "a human check (captcha)"
	if check == "code" {
		what = "a one-time code (2FA)"
	}
	p := s.person(user)
	solved := make(chan struct{})
	s.mu.Lock()
	p.needsYou, p.solved = check, solved
	s.mu.Unlock()
	s.broadcast(user)
	defer func() {
		s.mu.Lock()
		p.needsYou = ""
		if p.solved == solved {
			p.solved = nil
		}
		s.mu.Unlock()
		s.broadcast(user)
	}()
	deadline := time.After(humanWait)
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-solved:
			return fmt.Sprintf("The page asked for %s; the driver handled it in the cloud browser. Take a new snapshot.", what)
		case <-ticker.C:
			if current, err := s.client.HumanCheck(ctx, user.String()); err == nil && current == "" {
				return fmt.Sprintf("The page asked for %s; it is gone now (the driver handled it). Take a new snapshot.", what)
			}
		case <-deadline:
			return fmt.Sprintf("Needs you: the page asks for %s. Never try to solve it yourself: ask the driver to "+
				"handle it in the cloud browser (Orbit → Cloud browser), then stop and wait for their answer.", what)
		case <-ctx.Done():
			return ""
		}
	}
}

func (s *Service) working(user id.ID, work *Working) {
	p := s.person(user)
	s.mu.Lock()
	p.working, p.workedAt = work, time.Time{}
	s.mu.Unlock()
	s.broadcast(user)
}

// worked: the step ended; the banner stays workingShown, then goes (unless another step began).
func (s *Service) worked(user id.ID) {
	p := s.person(user)
	s.mu.Lock()
	p.workedAt = time.Now()
	at := p.workedAt
	s.mu.Unlock()
	time.AfterFunc(workingShown+time.Second, func() {
		s.mu.Lock()
		ended := p.workedAt.Equal(at)
		if ended {
			p.working = nil
		}
		s.mu.Unlock()
		if ended {
			s.broadcast(user)
		}
	})
}

// listed: a rule covers the site and its subdomains.
func listed(rules []string, site string) bool {
	return slices.ContainsFunc(rules, func(rule string) bool { return site == rule || strings.HasSuffix(site, "."+rule) })
}
