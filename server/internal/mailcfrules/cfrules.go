// Package mailcfrules keeps a domain's Cloudflare Email Routing rules in step with its Orbit Mail addresses
// (fork): one literal rule "address → Worker" for each address. A sync runs after each address change (the mail
// routes), every 10 minutes (job mail.cloudflare_rules, the retry) and on "Check rules". Orbit deletes only the
// rules it made or adopted (an existing rule to the same Worker); every other rule is left alone and reported.
// The API token is used in the Authorization header only: it is never logged or returned.
package mailcfrules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// SyncJob is the recurring job that syncs every domain with rule settings (the retry of failed syncs).
const SyncJob = "mail.cloudflare_rules"

// SyncKind is SyncJob: one run at a time on the cluster.
func SyncKind() jobs.JobKind { return jobs.NewJobKind(SyncJob).WithConcurrencyLimit(1) }

// DefaultAPIBase is Cloudflare's API.
const DefaultAPIBase = "https://api.cloudflare.com/client/v4"

// Client calls Cloudflare's Email Routing rules API
// (https://developers.cloudflare.com/api/resources/email_routing/subresources/rules/).
type Client struct {
	// Base is the API base URL without a trailing slash (tests use a fake server).
	Base string
	HTTP *http.Client
}

// NewClient is a client of Cloudflare's API.
func NewClient() *Client {
	return &Client{Base: DefaultAPIBase, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// Rule is a routing rule as Cloudflare lists it.
type Rule struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Enabled  bool      `json:"enabled"`
	Matchers []Matcher `json:"matchers"`
	Actions  []Action  `json:"actions"`
}

type Matcher struct {
	Type  string `json:"type"`
	Field string `json:"field,omitempty"`
	Value string `json:"value,omitempty"`
}

type Action struct {
	Type  string   `json:"type"`
	Value []string `json:"value,omitempty"`
}

// Address is the rule's literal "to" address (lower case); "" for any other rule.
func (r Rule) Address() string {
	if len(r.Matchers) != 1 || r.Matchers[0].Type != "literal" || r.Matchers[0].Field != "to" {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(r.Matchers[0].Value))
}

// SendsTo is whether the rule is on and sends to the Worker only.
func (r Rule) SendsTo(worker string) bool {
	return r.Enabled && len(r.Actions) == 1 && r.Actions[0].Type == "worker" &&
		slices.Equal(r.Actions[0].Value, []string{worker})
}

// Target is where the rule sends mail, for the "rules without an address" list.
func (r Rule) Target() string {
	parts := []string{}
	for _, action := range r.Actions {
		part := action.Type
		if len(action.Value) > 0 {
			part += " " + strings.Join(action.Value, ", ")
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "; ")
}

// envelope is Cloudflare's answer.
type envelope struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Result     json.RawMessage `json:"result"`
	ResultInfo *struct {
		Page       int `json:"page"`
		TotalPages int `json:"total_pages"`
		TotalCount int `json:"total_count"`
		PerPage    int `json:"per_page"`
	} `json:"result_info"`
}

// errNotFound is a 404 from Cloudflare.
var errNotFound = errors.New("cloudflare: not found")

func (c *Client) call(ctx context.Context, token, method, path string, body any) (*envelope, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.Base+path, reader)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.HTTP.Do(request)
	if err != nil {
		// a url.Error names the URL, never the header
		return nil, fmt.Errorf("Cloudflare could not be reached: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("Cloudflare's answer could not be read: %w", err)
	}
	if response.StatusCode == http.StatusNotFound {
		return nil, errNotFound
	}
	var answer envelope
	if err := json.Unmarshal(data, &answer); err != nil {
		return nil, fmt.Errorf("Cloudflare answered %d", response.StatusCode)
	}
	if response.StatusCode >= 300 || !answer.Success {
		messages := []string{}
		for _, e := range answer.Errors {
			messages = append(messages, fmt.Sprintf("%s (%d)", e.Message, e.Code))
		}
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("Cloudflare refused the API token (%d): %s. It needs Zone → Email Routing "+
				"Rules → Edit on the zone", response.StatusCode, strings.Join(messages, "; "))
		}
		return nil, fmt.Errorf("Cloudflare answered %d: %s", response.StatusCode, strings.Join(messages, "; "))
	}
	return &answer, nil
}

// List is every rule of the zone.
func (c *Client) List(ctx context.Context, token, zone string) ([]Rule, error) {
	rules := []Rule{}
	for page := 1; page <= 100; page++ {
		answer, err := c.call(ctx, token, http.MethodGet, fmt.Sprintf("/zones/%s/email/routing/rules?page=%d&per_page=50",
			url.PathEscape(zone), page), nil)
		if errors.Is(err, errNotFound) {
			return nil, errors.New("Cloudflare does not know this zone id")
		}
		if err != nil {
			return nil, err
		}
		var batch []Rule
		if err := json.Unmarshal(answer.Result, &batch); err != nil {
			return nil, errors.New("Cloudflare's list of rules could not be read")
		}
		rules = append(rules, batch...)
		info := answer.ResultInfo
		if len(batch) == 0 || info == nil || (info.TotalPages > 0 && page >= info.TotalPages) ||
			(info.TotalPages == 0 && len(rules) >= info.TotalCount) {
			break
		}
	}
	return rules, nil
}

// Create makes the rule "address → worker" and returns its id.
func (c *Client) Create(ctx context.Context, token, zone, address, worker string) (string, error) {
	answer, err := c.call(ctx, token, http.MethodPost, "/zones/"+url.PathEscape(zone)+"/email/routing/rules", Rule{
		Name: "Orbit Mail: " + address, Enabled: true,
		Matchers: []Matcher{{Type: "literal", Field: "to", Value: address}},
		Actions:  []Action{{Type: "worker", Value: []string{worker}}},
	})
	if err != nil {
		return "", err
	}
	var rule Rule
	if err := json.Unmarshal(answer.Result, &rule); err != nil || rule.ID == "" {
		return "", errors.New("Cloudflare's new rule could not be read")
	}
	return rule.ID, nil
}

// Delete deletes a rule; one that is gone already is no error.
func (c *Client) Delete(ctx context.Context, token, zone, ruleID string) error {
	_, err := c.call(ctx, token, http.MethodDelete, "/zones/"+url.PathEscape(zone)+"/email/routing/rules/"+
		url.PathEscape(ruleID), nil)
	if errors.Is(err, errNotFound) {
		return nil
	}
	return err
}

// Service syncs the rules.
type Service struct {
	Mail   *mailstore.Store
	Client *Client
	// one sync of a domain at a time on this server
	locks sync.Map
}

// New is a Service with Cloudflare's API.
func New(mail *mailstore.Store) *Service { return &Service{Mail: mail, Client: NewClient()} }

// ForeignRule is a rule for an address of the domain that Orbit does not own: one without an Orbit address, or one
// that sends an Orbit address elsewhere. Orbit never deletes it.
type ForeignRule struct {
	RuleID  string `json:"rule_id"`
	Address string `json:"address"`
	Name    string `json:"name"`
	Target  string `json:"target"`
}

// Report is the result of a sync: the domain's state after it.
type Report struct {
	Routing mailstore.CloudflareRouting
	// Foreign is nil when Cloudflare could not be read.
	Foreign []ForeignRule
	// Problem is nil when every address has its rule.
	Problem *string
}

func (s *Service) lock(domainID id.ID) func() {
	value, _ := s.locks.LoadOrStore(domainID, &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	mutex.Lock()
	return mutex.Unlock
}

// Sync brings the domain's rules in step with its addresses and records the result. The error is a database
// error only; a Cloudflare failure is the report's Problem (and the domain's last_error).
func (s *Service) Sync(ctx context.Context, target *mailstore.CloudflareSyncTarget) (Report, error) {
	defer s.lock(target.DomainID)()
	// reload under the lock: another sync may have changed the rule rows
	fresh, err := s.Mail.CloudflareSyncTargetOf(ctx, target.DomainID)
	if err != nil {
		return Report{}, err
	}
	if fresh == nil {
		return Report{Routing: target.CloudflareRouting}, nil
	}
	foreign, problems, err := s.sync(ctx, fresh)
	if err != nil {
		return Report{}, err
	}
	var problem *string
	if len(problems) > 0 {
		text := strings.Join(problems, " ")
		problem = &text
	}
	now := timestamp.Now()
	if err := s.Mail.RecordCloudflareSync(ctx, fresh.DomainID, now, problem); err != nil {
		return Report{}, err
	}
	after, err := s.Mail.CloudflareSyncTargetOf(ctx, fresh.DomainID)
	if err != nil {
		return Report{}, err
	}
	if after == nil {
		after = fresh
	}
	return Report{Routing: after.CloudflareRouting, Foreign: foreign, Problem: problem}, nil
}

// sync does the Cloudflare calls; problems are what failed, for people.
func (s *Service) sync(ctx context.Context, target *mailstore.CloudflareSyncTarget) ([]ForeignRule, []string,
	error) {
	if !target.ProviderCloudflare {
		return nil, []string{"The domain's incoming provider is not a Cloudflare one, so Orbit does not set its rules."}, nil
	}
	rules, err := s.Client.List(ctx, target.Token, target.ZoneID)
	if err != nil {
		return nil, []string{err.Error() + "."}, nil
	}
	byID := map[string]Rule{}
	byAddress := map[string][]Rule{}
	for _, rule := range rules {
		byID[rule.ID] = rule
		if address := rule.Address(); address != "" {
			byAddress[address] = append(byAddress[address], rule)
		}
	}
	wanted := map[string]bool{}
	for _, address := range target.Addresses {
		wanted[address] = true
	}
	problems := []string{}
	now := timestamp.Now()
	owned := map[string]bool{}
	for _, row := range target.Rules {
		if _, ok := byID[row.RuleID]; !ok {
			// deleted in Cloudflare: forget it (a wanted address gets a new rule below)
			if err := s.Mail.RemoveCloudflareRule(ctx, target.DomainID, row); err != nil {
				return nil, nil, err
			}
			continue
		}
		if wanted[row.Address] {
			owned[row.RuleID] = true
			continue
		}
		if err := s.Client.Delete(ctx, target.Token, target.ZoneID, row.RuleID); err != nil {
			problems = append(problems, fmt.Sprintf("The rule of the removed address %s could not be deleted: %s.",
				row.Address, err.Error()))
			owned[row.RuleID] = true
			continue
		}
		if err := s.Mail.RemoveCloudflareRule(ctx, target.DomainID, row); err != nil {
			return nil, nil, err
		}
	}
	have := map[string]bool{}
	for _, row := range target.Rules {
		if owned[row.RuleID] {
			have[row.Address] = true
		}
	}
	for _, address := range target.Addresses {
		if have[address] {
			continue
		}
		existing := byAddress[address]
		adopted := false
		for _, rule := range existing {
			if rule.SendsTo(target.WorkerName) {
				if _, err := s.Mail.AddCloudflareRule(ctx, target.DomainID, mailstore.CloudflareRule{
					Address: address, RuleID: rule.ID, Origin: mailstore.RuleOriginAdopted}, now); err != nil {
					return nil, nil, err
				}
				owned[rule.ID], adopted = true, true
				break
			}
		}
		if adopted {
			continue
		}
		if len(existing) > 0 {
			problems = append(problems, fmt.Sprintf("Cloudflare rule missing for %s: a rule for it that Orbit does "+
				"not own is off or sends elsewhere. Change or delete it in Cloudflare.", address))
			continue
		}
		ruleID, err := s.Client.Create(ctx, target.Token, target.ZoneID, address, target.WorkerName)
		if err != nil {
			problems = append(problems, fmt.Sprintf("Cloudflare rule missing for %s: %s.", address, err.Error()))
			continue
		}
		added, err := s.Mail.AddCloudflareRule(ctx, target.DomainID, mailstore.CloudflareRule{
			Address: address, RuleID: ruleID, Origin: mailstore.RuleOriginCreated}, now)
		if err != nil || !added {
			// another sync recorded a rule meanwhile, or the settings were removed: undo this one
			if deleteErr := s.Client.Delete(ctx, target.Token, target.ZoneID, ruleID); deleteErr != nil {
				slog.Warn("cloudflare rule not undone", "domain_id", target.DomainID.String(), "rule_id", ruleID,
					"error", deleteErr.Error())
			}
			if err != nil {
				return nil, nil, err
			}
			continue
		}
		owned[ruleID] = true
	}
	foreign := []ForeignRule{}
	suffix := "@" + strings.ToLower(target.DomainName)
	for _, rule := range rules {
		address := rule.Address()
		if owned[rule.ID] || !strings.HasSuffix(address, suffix) {
			continue
		}
		foreign = append(foreign, ForeignRule{RuleID: rule.ID, Address: address, Name: rule.Name,
			Target: rule.Target()})
	}
	return foreign, problems, nil
}

// SyncDomain syncs one domain with rule settings; nothing for one without.
func (s *Service) SyncDomain(ctx context.Context, domainID id.ID) error {
	target, err := s.Mail.CloudflareSyncTargetOf(ctx, domainID)
	if err != nil || target == nil {
		return err
	}
	_, err = s.Sync(ctx, target)
	return err
}

// SyncWorkspace syncs every domain of the workspace with rule settings, after an address change. A failure is
// logged: the address change stands, and the job tries again.
func (s *Service) SyncWorkspace(ctx context.Context, workspaceID id.ID) {
	domains, err := s.Mail.CloudflareDomains(ctx, &workspaceID)
	if err != nil {
		slog.Warn("cloudflare rules sync", "workspace_id", workspaceID.String(), "error", err.Error())
		return
	}
	for _, domainID := range domains {
		if err := s.SyncDomain(ctx, domainID); err != nil {
			slog.Warn("cloudflare rules sync", "domain_id", domainID.String(), "error", err.Error())
		}
	}
}

// RunJob is SyncJob: every domain with rule settings.
func (s *Service) RunJob(ctx context.Context, _ jobs.JobContext) error {
	domains, err := s.Mail.CloudflareDomains(ctx, nil)
	if err != nil {
		return jobs.Retryable(err.Error())
	}
	for _, domainID := range domains {
		if err := s.SyncDomain(ctx, domainID); err != nil {
			return jobs.Retryable(err.Error())
		}
	}
	return nil
}
