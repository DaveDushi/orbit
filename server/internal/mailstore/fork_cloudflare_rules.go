package mailstore

// Fork: Orbit manages a domain's Cloudflare Email Routing rules (one literal rule "address → Worker" for each
// address). The settings (zone, Worker, sealed API token) are per domain, set by owners and admins; the rule rows
// are the rules Orbit made or adopted, kept by address text so the rule of a removed address can still be deleted.
// mailcfrules does the Cloudflare calls; this file only reads and writes the database (short statements, no
// network inside a transaction). The token never leaves the store except to mailcfrules.

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// CloudflareNoteAfterMs is how long the rules of a domain fail before its owners and admins get an inbox note.
const CloudflareNoteAfterMs int64 = 60 * 60 * 1000

// Rule origins: Orbit made the rule, or it was there (to the same Worker) and Orbit took it over.
const (
	RuleOriginCreated = "created"
	RuleOriginAdopted = "adopted"
)

// CloudflareRule is a rule that Orbit made or adopted.
type CloudflareRule struct {
	Address string `json:"address"`
	RuleID  string `json:"rule_id"`
	Origin  string `json:"origin"`
}

// CloudflareRouting is a domain whose mail arrives through a Cloudflare provider, or that has rule settings.
type CloudflareRouting struct {
	DomainID   id.ID
	DomainName string
	// ProviderCloudflare: the domain's incoming provider is a Cloudflare one (else the rules are not synced).
	ProviderCloudflare bool
	// Configured: Orbit manages the rules (settings saved).
	Configured   bool
	ZoneID       string
	WorkerName   string
	LastSyncedAt *timestamp.Millis
	LastError    *string
	FailingSince *timestamp.Millis
	// Addresses are the domain's addresses, lower case, sorted.
	Addresses []string
	Rules     []CloudflareRule
}

// Missing is the addresses without a rule.
func (r *CloudflareRouting) Missing() []string {
	have := map[string]bool{}
	for _, rule := range r.Rules {
		have[rule.Address] = true
	}
	missing := []string{}
	for _, address := range r.Addresses {
		if !have[address] {
			missing = append(missing, address)
		}
	}
	return missing
}

// CloudflareRoutingInput is new settings. Token nil keeps the saved token (required the first time).
type CloudflareRoutingInput struct {
	ZoneID     string
	WorkerName string
	Token      *string
}

// CloudflareSyncTarget is what a sync of one domain needs, with the token.
type CloudflareSyncTarget struct {
	CloudflareRouting
	WorkspaceID id.ID
	Token       string
}

var (
	cloudflareZonePattern   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	cloudflareWorkerPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
)

func cloudflareRoutingAAD(domainID id.ID) []byte {
	return []byte("mail-cloudflare-routing:" + domainID.String())
}

// cloudflareDomainColumns read a domain (d) with its provider (p) and settings (c).
const cloudflareDomainColumns = "d.id, d.workspace_id, d.name, COALESCE(p.kind = 'cloudflare', FALSE), " +
	"c.domain_id IS NOT NULL, c.zone_id, c.worker_name, c.token_sealed, c.last_synced_at, c.last_error, " +
	"c.failing_since FROM mail_domains d LEFT JOIN mail_providers p ON p.id = d.provider_id " +
	"LEFT JOIN mail_cloudflare_routing c ON c.domain_id = d.id "

func (s *Store) scanCloudflareDomain(row interface{ Scan(...any) error }) (CloudflareSyncTarget, error) {
	var (
		target                CloudflareSyncTarget
		domainID, workspaceID string
		provider, configured  bool
		zone, worker          sql.NullString
		sealed                []byte
		synced, failing       sql.NullInt64
	)
	if err := row.Scan(&domainID, &workspaceID, &target.DomainName, &provider, &configured, &zone, &worker, &sealed,
		&synced, &target.LastError, &failing); err != nil {
		return CloudflareSyncTarget{}, err
	}
	var err error
	if target.DomainID, err = parseID(domainID); err != nil {
		return CloudflareSyncTarget{}, err
	}
	if target.WorkspaceID, err = parseID(workspaceID); err != nil {
		return CloudflareSyncTarget{}, err
	}
	target.ProviderCloudflare, target.Configured = provider, configured
	target.ZoneID, target.WorkerName = zone.String, worker.String
	target.LastSyncedAt, target.FailingSince = millisPtr(synced), millisPtr(failing)
	if configured {
		plain, err := secretbox.Open(&s.appKey, cloudflareRoutingAAD(target.DomainID), sealed)
		if err != nil {
			return CloudflareSyncTarget{}, ErrCrypto
		}
		target.Token = string(plain)
	}
	return target, nil
}

// loadCloudflareDetails fills the addresses and rule rows of target.
func loadCloudflareDetails(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, target *CloudflareSyncTarget) error {
	rows, err := q.QueryContext(ctx, "SELECT lower(a.local_part) || '@' || d.name FROM mail_addresses a "+
		"JOIN mail_domains d ON d.id = a.domain_id WHERE a.domain_id = $1 ORDER BY 1", target.DomainID)
	if err != nil {
		return err
	}
	if target.Addresses, err = scanStrings(rows); err != nil {
		return err
	}
	rows, err = q.QueryContext(ctx, "SELECT address, rule_id, origin FROM mail_cloudflare_rules "+
		"WHERE domain_id = $1 ORDER BY address", target.DomainID)
	if err != nil {
		return err
	}
	defer rows.Close()
	target.Rules = []CloudflareRule{}
	for rows.Next() {
		var rule CloudflareRule
		if err := rows.Scan(&rule.Address, &rule.RuleID, &rule.Origin); err != nil {
			return err
		}
		target.Rules = append(target.Rules, rule)
	}
	return rows.Err()
}

// ListCloudflareRouting is the workspace's domains that use a Cloudflare provider or have rule settings, by name.
// Owners and admins only. The token is not in the result.
func (s *Store) ListCloudflareRouting(ctx context.Context, workspaceID, actorID id.ID) ([]CloudflareRouting,
	error) {
	tx, err := s.database.Transaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := manager(ctx, tx, workspaceID, actorID); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+cloudflareDomainColumns+"WHERE d.workspace_id = $1 "+
		"AND (p.kind = 'cloudflare' OR c.domain_id IS NOT NULL) ORDER BY d.name", workspaceID)
	if err != nil {
		return nil, err
	}
	targets := []CloudflareSyncTarget{}
	for rows.Next() {
		target, err := s.scanCloudflareDomain(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		targets = append(targets, target)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	list := []CloudflareRouting{}
	for index := range targets {
		if err := loadCloudflareDetails(ctx, tx, &targets[index]); err != nil {
			return nil, err
		}
		list = append(list, targets[index].CloudflareRouting)
	}
	return list, tx.Commit()
}

// CloudflareTarget is the domain of the workspace for a sync started by an owner or admin ("Check rules"):
// ErrNotFound when the workspace has no such domain, Conflict("cloudflare_rules_off") without settings.
func (s *Store) CloudflareTarget(ctx context.Context, workspaceID, actorID, domainID id.ID) (*CloudflareSyncTarget,
	error) {
	tx, err := s.database.Transaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := manager(ctx, tx, workspaceID, actorID); err != nil {
		return nil, err
	}
	target, err := s.scanCloudflareDomain(tx.QueryRowContext(ctx, "SELECT "+cloudflareDomainColumns+
		"WHERE d.id = $1 AND d.workspace_id = $2", domainID, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !target.Configured {
		return nil, Conflict("cloudflare_rules_off")
	}
	if err := loadCloudflareDetails(ctx, tx, &target); err != nil {
		return nil, err
	}
	return &target, tx.Commit()
}

// CloudflareSyncTargetOf is the domain's sync target for the background sync (no caller); nil when it has no
// settings (any more).
func (s *Store) CloudflareSyncTargetOf(ctx context.Context, domainID id.ID) (*CloudflareSyncTarget, error) {
	pool := s.database.Pool()
	target, err := s.scanCloudflareDomain(pool.QueryRowContext(ctx, "SELECT "+cloudflareDomainColumns+
		"WHERE d.id = $1 AND c.domain_id IS NOT NULL", domainID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := loadCloudflareDetails(ctx, pool, &target); err != nil {
		return nil, err
	}
	return &target, nil
}

// CloudflareDomains is the domains with rule settings: of one workspace, or of every workspace with nil.
func (s *Store) CloudflareDomains(ctx context.Context, workspaceID *id.ID) ([]id.ID, error) {
	rows, err := s.database.Pool().QueryContext(ctx, "SELECT domain_id FROM mail_cloudflare_routing "+
		"WHERE CAST($1 AS TEXT) IS NULL OR workspace_id = $1 ORDER BY domain_id", idText(workspaceID))
	if err != nil {
		return nil, err
	}
	texts, err := scanStrings(rows)
	if err != nil {
		return nil, err
	}
	ids := make([]id.ID, 0, len(texts))
	for _, text := range texts {
		parsed, err := parseID(text)
		if err != nil {
			return nil, err
		}
		ids = append(ids, parsed)
	}
	return ids, nil
}

// SetCloudflareRouting saves the rule settings of a domain whose incoming provider is a Cloudflare one.
func (s *Store) SetCloudflareRouting(ctx context.Context, workspaceID, actorID, domainID id.ID,
	input CloudflareRoutingInput, requestID string) error {
	zone := strings.ToLower(strings.TrimSpace(input.ZoneID))
	if !cloudflareZonePattern.MatchString(zone) {
		return Invalid("zone_id")
	}
	worker := strings.TrimSpace(input.WorkerName)
	if !cloudflareWorkerPattern.MatchString(worker) {
		return Invalid("worker_name")
	}
	var sealed []byte
	if input.Token != nil {
		token := strings.TrimSpace(*input.Token)
		if len(token) < 20 || len(token) > 200 || strings.ContainsAny(token, " \t\r\n") {
			return Invalid("api_token")
		}
		var err error
		if sealed, err = secretbox.Seal(&s.appKey, cloudflareRoutingAAD(domainID), []byte(token)); err != nil {
			return ErrCrypto
		}
	}
	now, err := s.databaseNow(ctx)
	if err != nil {
		return err
	}
	tx, err := s.database.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := manager(ctx, tx, workspaceID, actorID); err != nil {
		return err
	}
	var kind sql.NullString
	err = tx.QueryRowContext(ctx, "SELECT p.kind FROM mail_domains d LEFT JOIN mail_providers p "+
		"ON p.id = d.provider_id WHERE d.id = $1 AND d.workspace_id = $2", domainID, workspaceID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if kind.String != string(ProviderKindCloudflare) {
		return Conflict("provider_not_cloudflare")
	}
	if sealed == nil {
		// keep the saved token; without one, a token is required
		result, err := tx.ExecContext(ctx, "UPDATE mail_cloudflare_routing SET zone_id = $1, worker_name = $2, "+
			"updated_at = $3 WHERE domain_id = $4", zone, worker, int64(now), domainID)
		if err != nil {
			return err
		}
		if changed, err := result.RowsAffected(); err != nil {
			return err
		} else if changed == 0 {
			return Invalid("api_token")
		}
	} else if _, err := tx.ExecContext(ctx, "INSERT INTO mail_cloudflare_routing (domain_id, workspace_id, zone_id, "+
		"worker_name, token_sealed, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $6) "+
		"ON CONFLICT (domain_id) DO UPDATE SET zone_id = excluded.zone_id, worker_name = excluded.worker_name, "+
		"token_sealed = excluded.token_sealed, updated_at = excluded.updated_at",
		domainID, workspaceID, zone, worker, sealed, int64(now)); err != nil {
		return err
	}
	if err := recordMailAudit(ctx, tx, workspaceID, actorID, "mail.cloudflare_rules_updated", "mail_domain",
		domainID, requestID, map[string]any{"zone_id": zone, "worker_name": worker,
			"token_changed": sealed != nil}, now); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteCloudflareRouting stops managing the rules of a domain: the settings and rule rows go; the rules stay in
// Cloudflare. ErrNotFound when the domain has no settings.
func (s *Store) DeleteCloudflareRouting(ctx context.Context, workspaceID, actorID, domainID id.ID,
	requestID string) error {
	now, err := s.databaseNow(ctx)
	if err != nil {
		return err
	}
	tx, err := s.database.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := manager(ctx, tx, workspaceID, actorID); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM mail_cloudflare_routing WHERE domain_id = $1 "+
		"AND workspace_id = $2", domainID, workspaceID)
	if err != nil {
		return err
	}
	if removed, err := result.RowsAffected(); err != nil {
		return err
	} else if removed == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM notifications WHERE mail_domain_id = $1", domainID); err != nil {
		return err
	}
	if err := recordMailAudit(ctx, tx, workspaceID, actorID, "mail.cloudflare_rules_removed", "mail_domain",
		domainID, requestID, map[string]any{}, now); err != nil {
		return err
	}
	return tx.Commit()
}

// AddCloudflareRule records a rule Orbit made or adopted; false when the address has a rule row already (another
// sync made one meanwhile) or the settings are gone.
func (s *Store) AddCloudflareRule(ctx context.Context, domainID id.ID, rule CloudflareRule,
	now timestamp.Millis) (bool, error) {
	result, err := s.database.Pool().ExecContext(ctx, "INSERT INTO mail_cloudflare_rules (domain_id, address, "+
		"rule_id, origin, created_at) SELECT $1, $2, $3, $4, $5 WHERE EXISTS (SELECT 1 FROM mail_cloudflare_routing "+
		"WHERE domain_id = $1) ON CONFLICT (domain_id, address) DO NOTHING",
		domainID, rule.Address, rule.RuleID, rule.Origin, int64(now))
	if err != nil {
		return false, err
	}
	added, err := result.RowsAffected()
	return added == 1, err
}

// RemoveCloudflareRule forgets the rule row of an address (after Orbit deleted the rule, or it was gone).
func (s *Store) RemoveCloudflareRule(ctx context.Context, domainID id.ID, rule CloudflareRule) error {
	_, err := s.database.Pool().ExecContext(ctx, "DELETE FROM mail_cloudflare_rules WHERE domain_id = $1 "+
		"AND address = $2 AND rule_id = $3", domainID, rule.Address, rule.RuleID)
	return err
}

// RecordCloudflareSync records the result of a sync (problem nil: every address has its rule). A domain that has
// failed for CloudflareNoteAfterMs gets one inbox note for each owner and admin; a good sync ends the failure and
// marks the notes read.
func (s *Store) RecordCloudflareSync(ctx context.Context, domainID id.ID, now timestamp.Millis,
	problem *string) error {
	pool := s.database.Pool()
	if problem == nil {
		if _, err := pool.ExecContext(ctx, "UPDATE mail_cloudflare_routing SET last_synced_at = $1, "+
			"last_error = NULL, failing_since = NULL, notified_at = NULL WHERE domain_id = $2",
			int64(now), domainID); err != nil {
			return err
		}
		_, err := pool.ExecContext(ctx, "UPDATE notifications SET read_at = $1 WHERE mail_domain_id = $2 "+
			"AND read_at IS NULL", int64(now), domainID)
		return err
	}
	text := truncateChars(*problem, 500)
	if _, err := pool.ExecContext(ctx, "UPDATE mail_cloudflare_routing SET last_synced_at = $1, last_error = $2, "+
		"failing_since = COALESCE(failing_since, $1) WHERE domain_id = $3", int64(now), text, domainID); err != nil {
		return err
	}
	// Claimed first, so one server notes it once.
	var workspace string
	var failingSince int64
	err := pool.QueryRowContext(ctx, "UPDATE mail_cloudflare_routing SET notified_at = $1 WHERE domain_id = $2 "+
		"AND notified_at IS NULL AND failing_since <= $3 RETURNING workspace_id, failing_since",
		int64(now), domainID, int64(now)-CloudflareNoteAfterMs).Scan(&workspace, &failingSince)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := pool.QueryContext(ctx, "SELECT m.user_id FROM memberships m JOIN users u ON u.id = m.user_id "+
		"WHERE m.workspace_id = $1 AND m.role IN ('owner', 'admin') AND u.suspended_at IS NULL ORDER BY m.user_id",
		workspace)
	if err != nil {
		return err
	}
	users, err := scanStrings(rows)
	if err != nil {
		return err
	}
	for _, user := range users {
		// actor_user_id must be set (or actor_github_login): the note names Orbit, as a system item.
		if _, err := pool.ExecContext(ctx, "INSERT INTO notifications (id, workspace_id, recipient_user_id, "+
			"actor_github_login, kind, mail_domain_id, dedupe_key, created_at) "+
			"VALUES ($1, $2, $3, 'Orbit', 'mail_rules_failed', $4, $5, $6) ON CONFLICT (dedupe_key) DO NOTHING",
			id.New(), workspace, user, domainID, "mail_rules_failed:"+domainID.String()+":"+user+":"+
				strconv.FormatInt(failingSince, 10), int64(now)); err != nil {
			return err
		}
	}
	return nil
}
