package scheduled

// Event triggers of routines: a public webhook URL that starts a run of the routine, as its creator, with the event
// as data (docs/agent.md, "Event triggers"). The URL is POST /api/v1/hooks/routines/{trigger_id}/{token}: Orbit keeps
// only the token's SHA-256, and shows the URL once (at creation and after a rotation). A delivery is checked by its
// mode: shopify (X-Shopify-Hmac-Sha256, base64 HMAC-SHA256 of the raw body with the app's client secret, taken from a
// Shopify HTTP integration or pasted), hmac-sha256 (a hex or base64 HMAC-SHA256 of the raw body in one of a few
// headers) or token-only. A checked delivery is stored (its payload up to MaxPayloadBytes, for 30 days), deduplicated
// by the provider's delivery id, limited per trigger, and answered at once; the runner then starts the run
// (startEvent). Management: the routine's creator makes, changes and rotates triggers; those who may stop the
// routine (its creator, owners and admins) see, turn off and delete them. A mail trigger (verify orbit-mail,
// mail_triggers.go) has no URL: each new mail in one Orbit Mail mailbox that the routine's creator reads starts a run.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/mail"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const (
	// MaxTriggersPerRoutine is the triggers one routine can have.
	MaxTriggersPerRoutine = 10
	// MaxPayloadBytes is the largest payload kept with an event; a larger one starts the run without it.
	MaxPayloadBytes = 256 * 1024
	// MaxHookBodyBytes is the largest body the hook reads (the gateway's limit too).
	MaxHookBodyBytes = 1 << 20
	// TriggerEventsKeptMs: events are deleted 30 days after they came.
	TriggerEventsKeptMs = 30 * 24 * 60 * 60 * 1000
	// TriggerRatePerMinute is the deliveries per trigger and minute that may start runs; more get 429.
	TriggerRatePerMinute = 60
	// triggerMaxAgeMs: a Shopify delivery triggered longer ago than this is ignored (replays).
	triggerMaxAgeMs = 48 * 60 * 60 * 1000
	// triggerEventsKept is the newest events kept per trigger.
	triggerEventsKept = 500
	// eventsShown is the newest events of each trigger in its list.
	eventsShown = 10
	hookPrefix  = "/api/v1/hooks/routines/"
)

// SignatureHeaders are the headers a hmac-sha256 trigger can read its signature from (the hooks gateway passes only
// these).
var SignatureHeaders = []string{"X-Hub-Signature-256", "X-Signature-256", "X-Signature", "X-Webhook-Signature"}

// TriggerRecord is a trigger as the apps and the agent read it: never its token or secret.
type TriggerRecord struct {
	ID              string   `json:"id"`
	RoutineID       string   `json:"routine_id"`
	Name            string   `json:"name"`
	Verify          string   `json:"verify"`
	SignatureHeader *string  `json:"signature_header"`
	IntegrationID   *string  `json:"integration_id"`
	IntegrationName *string  `json:"integration_name"`
	MailboxID       *string  `json:"mailbox_id"`
	MailboxName     *string  `json:"mailbox_name"`
	HasSecret       bool     `json:"has_secret"`
	Topics          []string `json:"topics"`
	// A mail trigger's "Only mail from" list: exact sender addresses (lower case); empty: every sender.
	FromAddresses []string       `json:"from_addresses"`
	Enabled       bool           `json:"enabled"`
	CreatedAt     int64          `json:"created_at"`
	UpdatedAt     int64          `json:"updated_at"`
	LastEventAt   *int64         `json:"last_event_at"`
	Events        []TriggerEvent `json:"events"`
	CanEdit       bool           `json:"can_edit"`
	CanStop       bool           `json:"can_stop"`
}

// TriggerEvent is one delivery of a trigger, without its payload.
type TriggerEvent struct {
	ID           string  `json:"id"`
	Status       string  `json:"status"`
	Topic        *string `json:"topic"`
	Detail       *string `json:"detail"`
	RunID        *string `json:"run_id"`
	PayloadBytes int64   `json:"payload_bytes"`
	ReceivedAt   int64   `json:"received_at"`
}

// NewTrigger is a new trigger. Secret: a hmac-sha256 or shopify secret to paste (the provider's); without one a
// hmac-sha256 trigger gets a new secret from Orbit, and a shopify trigger needs IntegrationID. An orbit-mail trigger
// needs MailboxID (a mailbox the routine's creator reads), and can have FromAddresses (only mail from these senders
// starts a run; the From domain must be authenticated).
type NewTrigger struct {
	Name            string   `json:"name"`
	Verify          string   `json:"verify"`
	SignatureHeader *string  `json:"signature_header"`
	Secret          *string  `json:"secret"`
	IntegrationID   *id.ID   `json:"integration_id"`
	MailboxID       *id.ID   `json:"mailbox_id"`
	Topics          []string `json:"topics" default:""`
	FromAddresses   []string `json:"from_addresses" default:""`
}

// TriggerChange is a change of a trigger; absent fields stay.
type TriggerChange struct {
	Name    *string   `json:"name"`
	Enabled *bool     `json:"enabled"`
	Topics  *[]string `json:"topics"`
	// A mail trigger's whole new "Only mail from" list; [] for every sender.
	FromAddresses *[]string `json:"from_addresses"`
}

// TriggerRotation is what a rotation renews: always the URL; a hmac-sha256 trigger's secret with NewSecret (Orbit
// makes one) or Secret (pasted).
type TriggerRotation struct {
	NewSecret bool    `json:"new_secret" default:""`
	Secret    *string `json:"secret"`
}

// TriggerSecrets is a trigger with its URL and, when Orbit made one, its secret: shown once. A mail trigger has no
// URL ("").
type TriggerSecrets struct {
	Trigger *TriggerRecord `json:"trigger"`
	URL     string         `json:"url"`
	Secret  *string        `json:"secret"`
}

// WithHooks gives the store the app key (secrets) and the origin of the trigger URLs.
func (s *Store) WithHooks(appKey *[32]byte, hooksOrigin string) *Store {
	s.appKey, s.hooksOrigin = appKey, strings.TrimRight(hooksOrigin, "/")
	return s
}

func (s *Store) triggerURL(triggerID, token string) string {
	return s.hooksOrigin + hookPrefix + triggerID + "/" + token
}

func newToken() string {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func secretAAD(triggerID string) []byte { return []byte("routine-trigger:" + triggerID) }

// NormalTopic is a topic as triggers compare it: lower case, "/" and "." as "_" (Shopify's header
// fulfillment_orders/fulfillment_request_rejected matches the GraphQL FULFILLMENT_ORDERS_FULFILLMENT_REQUEST_REJECTED).
func NormalTopic(topic string) string {
	return strings.NewReplacer("/", "_", ".", "_", "-", "_").Replace(strings.ToLower(strings.TrimSpace(topic)))
}

func cleanTopics(topics []string) ([]string, error) {
	out := []string{}
	for _, topic := range topics {
		topic = strings.TrimSpace(topic)
		if topic == "" {
			continue
		}
		if utf8.RuneCountInString(topic) > 120 || strings.ContainsAny(topic, "\n\r\t") {
			return nil, invalid("A topic can have at most 120 characters, on one line.")
		}
		out = append(out, topic)
	}
	if len(out) > 30 {
		return nil, invalid("A trigger can filter at most 30 topics.")
	}
	return out, nil
}

// MaxFromAddresses is the senders of one mail trigger's "Only mail from" list.
const MaxFromAddresses = 20

// cleanFromAddresses is an "Only mail from" list as kept: each an exact address (no wildcards), normalized (lower
// case, IDNA domain), without blanks and repeats.
func cleanFromAddresses(addresses []string) ([]string, error) {
	out := []string{}
	for _, address := range addresses {
		address = strings.TrimSpace(address)
		if address == "" {
			continue
		}
		normal, err := mail.NormalizeAddress(address)
		if err != nil || strings.Contains(address, "*") {
			return nil, invalid("“" + cutText(address, 80) + "” is not a mail address: give exact sender addresses " +
				"such as orders@example.com, without names or wildcards.")
		}
		if text := normal.String(); !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	if len(out) > MaxFromAddresses {
		return nil, invalid(fmt.Sprintf("A mail trigger can have at most %d sender addresses.", MaxFromAddresses))
	}
	return out, nil
}

func cleanSecret(secret string) (string, error) {
	secret = strings.TrimSpace(secret)
	if len(secret) < 16 || len(secret) > 256 {
		return "", invalid("The signing secret must have 16 to 256 characters.")
	}
	for _, r := range secret {
		if r < 0x21 || r > 0x7e {
			return "", invalid("The signing secret must be printable characters without spaces.")
		}
	}
	return secret, nil
}

func signatureHeader(name *string) (*string, error) {
	if name == nil || strings.TrimSpace(*name) == "" {
		value := SignatureHeaders[0]
		return &value, nil
	}
	for _, known := range SignatureHeaders {
		if strings.EqualFold(known, strings.TrimSpace(*name)) {
			value := known
			return &value, nil
		}
	}
	return nil, invalid("The signature header must be one of " + strings.Join(SignatureHeaders, ", ") + ".")
}

const triggerSelect = "SELECT t.id, t.routine_id, t.name, t.verify, t.signature_header, t.integration_id, i.name, " +
	"CASE WHEN t.sealed_secret IS NOT NULL THEN 1 ELSE 0 END, t.topics, t.enabled, t.created_at, t.updated_at, " +
	"t.last_event_at, t.mailbox_id, mb.name, t.from_addresses FROM agent_routine_triggers t LEFT JOIN agent_integrations i " +
	"ON i.id = t.integration_id LEFT JOIN mailboxes mb ON mb.id = t.mailbox_id"

func scanTrigger(row interface{ Scan(...any) error }) (*TriggerRecord, error) {
	var t TriggerRecord
	var header, integration, integrationName, mailbox, mailboxName sql.NullString
	var hasSecret, enabled db.Flag
	var topics, fromAddresses string
	var last sql.NullInt64
	if err := row.Scan(&t.ID, &t.RoutineID, &t.Name, &t.Verify, &header, &integration, &integrationName, &hasSecret,
		&topics, &enabled, &t.CreatedAt, &t.UpdatedAt, &last, &mailbox, &mailboxName, &fromAddresses); err != nil {
		return nil, err
	}
	t.SignatureHeader, t.IntegrationID, t.IntegrationName = ns(header), ns(integration), ns(integrationName)
	t.MailboxID, t.MailboxName = ns(mailbox), ns(mailboxName)
	t.HasSecret, t.Enabled, t.LastEventAt = bool(hasSecret), bool(enabled), ni(last)
	if json.Unmarshal([]byte(topics), &t.Topics) != nil || t.Topics == nil {
		t.Topics = []string{}
	}
	if json.Unmarshal([]byte(fromAddresses), &t.FromAddresses) != nil || t.FromAddresses == nil {
		t.FromAddresses = []string{}
	}
	t.Events = []TriggerEvent{}
	return &t, nil
}

func triggerEvents(ctx context.Context, q db.Querier, triggerID string) ([]TriggerEvent, error) {
	rows, err := q.QueryContext(ctx, "SELECT id, status, topic, detail, run_id, payload_bytes, received_at FROM "+
		"agent_routine_trigger_events WHERE trigger_id = $1 ORDER BY received_at DESC, id DESC LIMIT $2", triggerID, eventsShown)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []TriggerEvent{}
	for rows.Next() {
		var e TriggerEvent
		var topic, detail, run sql.NullString
		if err := rows.Scan(&e.ID, &e.Status, &topic, &detail, &run, &e.PayloadBytes, &e.ReceivedAt); err != nil {
			return nil, err
		}
		e.Topic, e.Detail, e.RunID = ns(topic), ns(detail), ns(run)
		events = append(events, e)
	}
	return events, rows.Err()
}

// routineTriggers is the triggers of a routine the caller may see, each with its newest events.
func routineTriggers(ctx context.Context, q db.Querier, routine *RoutineRecord) ([]*TriggerRecord, error) {
	rows, err := q.QueryContext(ctx, triggerSelect+" WHERE t.routine_id = $1 ORDER BY t.created_at, t.id", routine.ID)
	if err != nil {
		return nil, err
	}
	list := []*TriggerRecord{}
	for rows.Next() {
		trigger, err := scanTrigger(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		trigger.CanEdit, trigger.CanStop = routine.CanEdit, routine.CanStop
		list = append(list, trigger)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, trigger := range list {
		if trigger.Events, err = triggerEvents(ctx, q, trigger.ID); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// loadTrigger is a trigger of a routine the caller may see, and the routine.
func loadTrigger(ctx context.Context, q db.Querier, workspaceID, triggerID id.ID, actor *policy.Actor) (*TriggerRecord,
	*RoutineRecord, error) {
	trigger, err := scanTrigger(q.QueryRowContext(ctx, triggerSelect+" WHERE t.id = $1 AND t.workspace_id = $2",
		triggerID, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	routineID, err := id.Parse(trigger.RoutineID)
	if err != nil {
		return nil, nil, ErrNotFound
	}
	routine, err := loadRoutine(ctx, q, workspaceID, routineID, actor)
	if err != nil {
		return nil, nil, err
	}
	trigger.CanEdit, trigger.CanStop = routine.CanEdit, routine.CanStop
	if trigger.Events, err = triggerEvents(ctx, q, trigger.ID); err != nil {
		return nil, nil, err
	}
	return trigger, routine, nil
}

// ListTriggers is the triggers of a routine the caller may see.
func (s *Store) ListTriggers(ctx context.Context, workspaceID, userID, routineID id.ID) ([]*TriggerRecord, error) {
	pool := s.db.Pool()
	actor, err := member(ctx, pool, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	routine, err := loadRoutine(ctx, pool, workspaceID, routineID, actor)
	if err != nil {
		return nil, err
	}
	return routineTriggers(ctx, pool, routine)
}

// ListOwnTriggers is the triggers of the caller's own routines (the agent's list_routine_triggers without a routine).
func (s *Store) ListOwnTriggers(ctx context.Context, workspaceID, userID id.ID) ([]*TriggerRecord, error) {
	pool := s.db.Pool()
	actor, err := member(ctx, pool, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	rows, err := pool.QueryContext(ctx, "SELECT id FROM agent_routines WHERE workspace_id = $1 AND creator_id = $2 "+
		"ORDER BY created_at, id", workspaceID, userID)
	if err != nil {
		return nil, err
	}
	var routineIDs []id.ID
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			rows.Close()
			return nil, err
		}
		if parsed, err := id.Parse(text); err == nil {
			routineIDs = append(routineIDs, parsed)
		}
	}
	rows.Close()
	all := []*TriggerRecord{}
	for _, routineID := range routineIDs {
		routine, err := loadRoutine(ctx, pool, workspaceID, routineID, actor)
		if err != nil {
			return nil, err
		}
		list, err := routineTriggers(ctx, pool, routine)
		if err != nil {
			return nil, err
		}
		all = append(all, list...)
	}
	return all, nil
}

// checkedTrigger is a new trigger's checked fields.
type checkedTrigger struct {
	name, verify string
	header       *string
	secret       *string
	made         bool // Orbit made the secret: it is shown once
	integration  *id.ID
	mailbox      *id.ID
	mailboxName  string
	topics       string
	from         []string
}

func (s *Store) checkTrigger(ctx context.Context, q db.Querier, workspaceID, userID id.ID, input NewTrigger) (
	*checkedTrigger, error) {
	name, err := cleanText(oneLine(input.Name), 80, "Give the trigger a name.", "The name can have at most 80 characters.")
	if err != nil {
		return nil, err
	}
	topics, err := cleanTopics(input.Topics)
	if err != nil {
		return nil, err
	}
	from, err := cleanFromAddresses(input.FromAddresses)
	if err != nil {
		return nil, err
	}
	checked := &checkedTrigger{name: name, verify: input.Verify, topics: jsonText(topics), from: from}
	if input.MailboxID != nil && input.Verify != "orbit-mail" {
		return nil, invalid("Only a mail trigger (orbit-mail) has a mailbox.")
	}
	if len(from) > 0 && input.Verify != "orbit-mail" {
		return nil, invalid("Only a mail trigger (orbit-mail) has an “Only mail from” list.")
	}
	switch input.Verify {
	case "shopify":
		switch {
		case input.IntegrationID != nil && input.Secret != nil:
			return nil, invalid("Give the Shopify integration or the app's secret, not both.")
		case input.IntegrationID != nil:
			if _, err := agent.IntegrationClientSecret(ctx, q, s.appKey, workspaceID, *input.IntegrationID); err != nil {
				if errors.Is(err, agent.ErrNoClientSecret) {
					return nil, invalid("This integration has no OAuth client secret that Orbit can check Shopify's signature with. Paste the app's client secret instead.")
				}
				return nil, err
			}
			checked.integration = input.IntegrationID
		case input.Secret != nil:
			secret, err := cleanSecret(*input.Secret)
			if err != nil {
				return nil, err
			}
			checked.secret = &secret
		default:
			return nil, invalid("A Shopify trigger needs the Shopify integration (its app's client secret) or the app's secret.")
		}
	case "hmac-sha256":
		if input.IntegrationID != nil {
			return nil, invalid("Only a Shopify trigger uses an integration's secret.")
		}
		if checked.header, err = signatureHeader(input.SignatureHeader); err != nil {
			return nil, err
		}
		if input.Secret != nil {
			secret, err := cleanSecret(*input.Secret)
			if err != nil {
				return nil, err
			}
			checked.secret = &secret
		} else {
			secret := newToken()
			checked.secret, checked.made = &secret, true
		}
	case "token-only":
		if input.IntegrationID != nil || input.Secret != nil {
			return nil, invalid("A token-only trigger has no secret: the URL is its only key.")
		}
	case "orbit-mail":
		if input.IntegrationID != nil || input.Secret != nil || input.SignatureHeader != nil {
			return nil, invalid("A mail trigger has no URL, secret or integration: give its mailbox only.")
		}
		if len(topics) > 0 {
			return nil, invalid("A mail trigger runs on every new mail of its mailbox: it has no topics.")
		}
		if input.MailboxID == nil {
			return nil, invalid("A mail trigger needs the mailbox whose new mail starts the routine.")
		}
		mailboxName, err := readMailbox(ctx, q, workspaceID, userID, *input.MailboxID)
		if err != nil {
			return nil, err
		}
		checked.mailbox, checked.mailboxName = input.MailboxID, mailboxName
	default:
		return nil, invalid("The verification must be shopify, hmac-sha256, token-only or orbit-mail.")
	}
	if checked.secret != nil && s.appKey == nil {
		return nil, invalid("The server has no ORBIT_APP_KEY to keep the secret.")
	}
	return checked, nil
}

func (s *Store) seal(triggerID string, secret *string) ([]byte, error) {
	if secret == nil {
		return nil, nil
	}
	return secretbox.Seal(s.appKey, secretAAD(triggerID), []byte(*secret))
}

func recordTrigger(ctx context.Context, tx *sql.Tx, workspaceID, actorID, triggerID id.ID, action string, metadata any,
	now int64) error {
	return audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: action, Outcome: audit.Success,
		ResourceType: "routine_trigger", ResourceID: &triggerID, Metadata: metadata, Now: timestamp.Millis(now)})
}

// PreviewTrigger is the checked new trigger as the driver reads it in the agent's approval question.
func (s *Store) PreviewTrigger(ctx context.Context, workspaceID, userID, routineID id.ID, input NewTrigger) (string, error) {
	pool := s.db.Pool()
	actor, err := member(ctx, pool, workspaceID, userID)
	if err != nil {
		return "", err
	}
	routine, err := loadRoutine(ctx, pool, workspaceID, routineID, actor)
	if err != nil {
		return "", err
	}
	if !routine.CanEdit {
		return "", forbidden("Only the person who made this routine can add triggers: its runs run as them.")
	}
	checked, err := s.checkTrigger(ctx, pool, workspaceID, userID, input)
	if err != nil {
		return "", err
	}
	if checked.verify == "orbit-mail" {
		return fmt.Sprintf("Add the mail trigger “%s” to the routine “%s”: each new mail in the mailbox “%s”%s starts a "+
			"run of it (as you, posted where it posts), with the mail as data.", checked.name, routine.Name,
			checked.mailboxName, fromText(checked.from)), nil
	}
	filter := "every event"
	if checked.topics != "[]" {
		filter = "only the topics " + checked.topics
	}
	return fmt.Sprintf("Add the event trigger “%s” to the routine “%s”: a public webhook URL that starts a run of it "+
		"(as you, posted where it posts) on %s, checked by %s.", checked.name, routine.Name, filter,
		verifyText(checked)), nil
}

// fromText is an "Only mail from" list in an approval question.
func fromText(from []string) string {
	if len(from) == 0 {
		return ""
	}
	return " from " + strings.Join(from, ", ")
}

func verifyText(checked *checkedTrigger) string {
	switch checked.verify {
	case "shopify":
		if checked.integration != nil {
			return "Shopify's signature (the Shopify integration's app secret)"
		}
		return "Shopify's signature"
	case "hmac-sha256":
		return "an HMAC-SHA256 signature in " + *checked.header
	}
	return "the URL's token only"
}

// CreateTrigger adds a trigger to the caller's own routine; its URL (and a secret Orbit made) are in the answer only.
func (s *Store) CreateTrigger(ctx context.Context, workspaceID, userID, routineID id.ID, input NewTrigger, now int64) (
	*TriggerSecrets, error) {
	checked, err := s.checkTrigger(ctx, s.db.Pool(), workspaceID, userID, input)
	if err != nil {
		return nil, err
	}
	triggerID, token := id.New(), newToken()
	var hash *string
	if checked.mailbox == nil {
		value := tokenHash(token)
		hash = &value
	}
	sealed, err := s.seal(triggerID.String(), checked.secret)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	routine, err := loadRoutine(ctx, tx, workspaceID, routineID, actor)
	if err != nil {
		return nil, err
	}
	if !routine.CanEdit {
		return nil, forbidden("Only the person who made this routine can add triggers: its runs run as them.")
	}
	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_routine_triggers WHERE routine_id = $1", routineID).
		Scan(&count); err != nil {
		return nil, err
	}
	if count >= MaxTriggersPerRoutine {
		return nil, limit(fmt.Sprintf("A routine can have at most %d triggers.", MaxTriggersPerRoutine))
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_routine_triggers (id, workspace_id, routine_id, name, token_hash, "+
		"verify, signature_header, sealed_secret, integration_id, topics, enabled, created_by, created_at, updated_at, "+
		"mailbox_id, from_addresses) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 1, $11, $12, $12, $13, $14)",
		triggerID, workspaceID, routineID, checked.name, hash, checked.verify, checked.header, sealed, checked.integration,
		checked.topics, userID, now, checked.mailbox, jsonText(checked.from)); err != nil {
		return nil, err
	}
	if err := recordTrigger(ctx, tx, workspaceID, userID, triggerID, "routine_trigger.created", map[string]any{
		"routine_id": routineID.String(), "verify": checked.verify, "integration": checked.integration != nil,
		"topics": checked.topics != "[]", "from_addresses": len(checked.from)}, now); err != nil {
		return nil, err
	}
	trigger, _, err := loadTrigger(ctx, tx, workspaceID, triggerID, actor)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := &TriggerSecrets{Trigger: trigger}
	if hash != nil {
		out.URL = s.triggerURL(triggerID.String(), token)
	}
	if checked.made {
		out.Secret = checked.secret
	}
	return out, nil
}

// UpdateTrigger renames a trigger, changes its topics or turns it on (the routine's creator) or off (also those who
// may stop the routine).
func (s *Store) UpdateTrigger(ctx context.Context, workspaceID, userID, triggerID id.ID, change TriggerChange, now int64) (
	*TriggerRecord, error) {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	current, _, err := loadTrigger(ctx, tx, workspaceID, triggerID, actor)
	if err != nil {
		return nil, err
	}
	edits := change.Name != nil || change.Topics != nil || change.FromAddresses != nil ||
		(change.Enabled != nil && *change.Enabled)
	if edits && !current.CanEdit {
		return nil, forbidden("Only the person who made this routine can change or turn on its triggers.")
	}
	name, topics, enabled := current.Name, jsonText(current.Topics), current.Enabled
	from := current.FromAddresses
	if change.FromAddresses != nil {
		if from, err = cleanFromAddresses(*change.FromAddresses); err != nil {
			return nil, err
		}
		if len(from) > 0 && current.Verify != "orbit-mail" {
			return nil, invalid("Only a mail trigger (orbit-mail) has an “Only mail from” list.")
		}
	}
	if change.Name != nil {
		if name, err = cleanText(oneLine(*change.Name), 80, "Give the trigger a name.",
			"The name can have at most 80 characters."); err != nil {
			return nil, err
		}
	}
	if change.Topics != nil {
		list, err := cleanTopics(*change.Topics)
		if err != nil {
			return nil, err
		}
		if len(list) > 0 && current.Verify == "orbit-mail" {
			return nil, invalid("A mail trigger runs on every new mail of its mailbox: it has no topics.")
		}
		topics = jsonText(list)
	}
	if change.Enabled != nil {
		enabled = *change.Enabled
	}
	flag := int64(0)
	if enabled {
		flag = 1
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agent_routine_triggers SET name = $1, topics = $2, enabled = $3, "+
		"updated_at = $4, from_addresses = $5 WHERE id = $6", name, topics, flag, now, jsonText(from), triggerID); err != nil {
		return nil, err
	}
	if err := recordTrigger(ctx, tx, workspaceID, userID, triggerID, "routine_trigger.updated", map[string]any{
		"enabled": enabled, "renamed": name != current.Name, "topics": topics != "[]",
		"from_addresses": len(from)}, now); err != nil {
		return nil, err
	}
	trigger, _, err := loadTrigger(ctx, tx, workspaceID, triggerID, actor)
	if err != nil {
		return nil, err
	}
	return trigger, tx.Commit()
}

// RotateTrigger gives a trigger a new URL (the old one stops at once) and, if asked, a hmac-sha256 trigger a new
// secret. Only the routine's creator.
func (s *Store) RotateTrigger(ctx context.Context, workspaceID, userID, triggerID id.ID, rotation TriggerRotation,
	now int64) (*TriggerSecrets, error) {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	current, _, err := loadTrigger(ctx, tx, workspaceID, triggerID, actor)
	if err != nil {
		return nil, err
	}
	if !current.CanEdit {
		return nil, forbidden("Only the person who made this routine can rotate its triggers.")
	}
	if current.Verify == "orbit-mail" {
		return nil, invalid("A mail trigger has no URL to rotate.")
	}
	var secret *string
	made := false
	switch {
	case rotation.NewSecret && rotation.Secret != nil:
		return nil, invalid("Ask for a new secret or paste one, not both.")
	case (rotation.NewSecret || rotation.Secret != nil) && current.Verify == "token-only":
		return nil, invalid("A token-only trigger has no secret.")
	case (rotation.NewSecret || rotation.Secret != nil) && current.IntegrationID != nil:
		return nil, invalid("This trigger uses the integration's secret: change it in the integration.")
	case rotation.NewSecret && current.Verify == "shopify":
		return nil, invalid("Shopify makes the app's secret: paste the new one.")
	case rotation.NewSecret:
		value := newToken()
		secret, made = &value, true
	case rotation.Secret != nil:
		value, err := cleanSecret(*rotation.Secret)
		if err != nil {
			return nil, err
		}
		secret = &value
	}
	token := newToken()
	if secret != nil {
		if s.appKey == nil {
			return nil, invalid("The server has no ORBIT_APP_KEY to keep the secret.")
		}
		sealed, err := s.seal(triggerID.String(), secret)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE agent_routine_triggers SET sealed_secret = $1 WHERE id = $2", sealed,
			triggerID); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agent_routine_triggers SET token_hash = $1, updated_at = $2 WHERE id = $3",
		tokenHash(token), now, triggerID); err != nil {
		return nil, err
	}
	if err := recordTrigger(ctx, tx, workspaceID, userID, triggerID, "routine_trigger.rotated", map[string]any{
		"secret": secret != nil}, now); err != nil {
		return nil, err
	}
	trigger, _, err := loadTrigger(ctx, tx, workspaceID, triggerID, actor)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := &TriggerSecrets{Trigger: trigger, URL: s.triggerURL(triggerID.String(), token)}
	if made {
		out.Secret = secret
	}
	return out, nil
}

// DeleteTrigger deletes a trigger and its events, for those who may stop the routine.
func (s *Store) DeleteTrigger(ctx context.Context, workspaceID, userID, triggerID id.ID, now int64) error {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return err
	}
	current, _, err := loadTrigger(ctx, tx, workspaceID, triggerID, actor)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_routine_triggers WHERE id = $1", triggerID); err != nil {
		return err
	}
	if err := recordTrigger(ctx, tx, workspaceID, userID, triggerID, "routine_trigger.deleted", map[string]any{
		"routine_id": current.RoutineID, "verify": current.Verify}, now); err != nil {
		return err
	}
	return tx.Commit()
}

// ---------------------------------------------------------------------------------------------
// Deliveries

// Delivery is one POST to a trigger URL.
type Delivery struct {
	TriggerID, Token string
	Header           http.Header
	Body             []byte
}

// Received is the answer to a delivery: the HTTP status, and the event (when one was queued for a run).
type Received struct {
	Status  int
	Outcome string
	EventID *id.ID
}

// deliveryTrigger is what a delivery needs of its trigger.
type deliveryTrigger struct {
	id, workspace, routine, verify, topics string
	hash, header, integration              sql.NullString
	sealed                                 []byte
	enabled                                bool
}

func (s *Store) secretOf(ctx context.Context, t *deliveryTrigger) ([]byte, error) {
	if t.integration.Valid {
		workspaceID, errW := id.Parse(t.workspace)
		integrationID, errI := id.Parse(t.integration.String)
		if errW != nil || errI != nil {
			return nil, agent.ErrNoClientSecret
		}
		secret, err := agent.IntegrationClientSecret(ctx, s.db.Pool(), s.appKey, workspaceID, integrationID)
		return []byte(secret), err
	}
	if t.sealed == nil || s.appKey == nil {
		return nil, agent.ErrNoClientSecret
	}
	return secretbox.Open(s.appKey, secretAAD(t.id), t.sealed)
}

// signed: header carries the HMAC-SHA256 of body under secret, as hex or base64, with an optional "sha256=" prefix.
func signed(secret, body []byte, header string, base64Only bool) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	want := mac.Sum(nil)
	value := header
	if !base64Only {
		value = strings.TrimPrefix(strings.TrimPrefix(value, "sha256="), "SHA256=")
		if raw, err := hex.DecodeString(value); err == nil && hmac.Equal(raw, want) {
			return true
		}
	}
	if raw, err := base64.StdEncoding.DecodeString(value); err == nil && hmac.Equal(raw, want) {
		return true
	}
	return false
}

// topicOf is the event's topic: Shopify's header, else X-Event-Type, else a top-level "topic", "event" or "type".
func topicOf(verify string, header http.Header, body []byte) string {
	if verify == "shopify" {
		return header.Get("X-Shopify-Topic")
	}
	if topic := header.Get("X-Event-Type"); topic != "" {
		return topic
	}
	var object map[string]any
	if json.Unmarshal(body, &object) == nil {
		for _, key := range []string{"topic", "event", "type"} {
			if text, ok := object[key].(string); ok && text != "" {
				return text
			}
		}
	}
	return ""
}

// deliveryID is the provider's id of the delivery, for dedupe: Shopify's X-Shopify-Webhook-Id (one per delivery, the
// same on its retries; X-Shopify-Event-Id is shared by every delivery of one merchant action, also of other topics, so
// it is not used), else Idempotency-Key or X-Webhook-Id.
func deliveryID(verify string, header http.Header) string {
	names := []string{"Idempotency-Key", "X-Webhook-Id"}
	if verify == "shopify" {
		names = []string{"X-Shopify-Webhook-Id"}
	}
	for _, name := range names {
		if value := strings.TrimSpace(header.Get(name)); value != "" {
			if len(value) > 200 {
				value = value[:200]
			}
			return value
		}
	}
	return ""
}

func topicAllowed(topics string, topic string) bool {
	var list []string
	if json.Unmarshal([]byte(topics), &list) != nil || len(list) == 0 {
		return true
	}
	want := NormalTopic(topic)
	for _, item := range list {
		if NormalTopic(item) == want {
			return true
		}
	}
	return false
}

func cutText(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max])
}

// Receive checks and stores a delivery. It never logs the token or the payload.
func (s *Store) Receive(ctx context.Context, delivery Delivery, now int64) (Received, error) {
	notFound := Received{Status: http.StatusNotFound, Outcome: "not_found"}
	triggerID, err := id.Parse(delivery.TriggerID)
	if err != nil {
		return notFound, nil
	}
	pool := s.db.Pool()
	var t deliveryTrigger
	var enabled db.Flag
	err = pool.QueryRowContext(ctx, "SELECT id, workspace_id, routine_id, verify, topics, token_hash, signature_header, "+
		"integration_id, sealed_secret, enabled FROM agent_routine_triggers WHERE id = $1", triggerID).Scan(&t.id,
		&t.workspace, &t.routine, &t.verify, &t.topics, &t.hash, &t.header, &t.integration, &t.sealed, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound, nil
	}
	if err != nil {
		return Received{}, err
	}
	t.enabled = bool(enabled)
	// A mail trigger (no token) has no URL.
	if !t.hash.Valid || subtle.ConstantTimeCompare([]byte(tokenHash(delivery.Token)), []byte(t.hash.String)) != 1 {
		return notFound, nil
	}
	refused := Received{Status: http.StatusUnauthorized, Outcome: "bad_signature"}
	switch t.verify {
	case "shopify", "hmac-sha256":
		secret, err := s.secretOf(ctx, &t)
		if err != nil {
			if errors.Is(err, agent.ErrNoClientSecret) || errors.Is(err, secretbox.ErrOpen) {
				slog.Warn("routine trigger has no usable secret", "trigger_id", t.id)
				return refused, nil
			}
			return Received{}, err
		}
		headerName, base64Only := "X-Shopify-Hmac-Sha256", true
		if t.verify == "hmac-sha256" {
			headerName, base64Only = t.header.String, false
		}
		if !signed(secret, delivery.Body, delivery.Header.Get(headerName), base64Only) {
			slog.Warn("routine trigger signature refused", "trigger_id", t.id)
			return refused, nil
		}
	}
	topic := cutText(strings.TrimSpace(topicOf(t.verify, delivery.Header, delivery.Body)), 120)
	delivered := deliveryID(t.verify, delivery.Header)
	status, detail := "queued", ""
	switch {
	case !t.enabled:
		status, detail = "ignored", "The trigger is off."
	case !topicAllowed(t.topics, topic):
		status, detail = "filtered", "Not one of the trigger's topics."
	}
	if status == "queued" && t.verify == "shopify" {
		if at, err := time.Parse(time.RFC3339Nano, delivery.Header.Get("X-Shopify-Triggered-At")); err == nil &&
			now-at.UnixMilli() > triggerMaxAgeMs {
			status, detail = "ignored", "Too old: Shopify triggered it more than 48 hours ago."
		}
	}
	tx, err := s.db.WorkspaceTransaction(ctx, t.workspace)
	if err != nil {
		return Received{}, err
	}
	defer tx.Rollback()
	if status == "queued" {
		var recent int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_routine_trigger_events WHERE trigger_id = $1 "+
			"AND received_at > $2 AND status IN ('queued', 'claimed', 'started')", t.id, now-60_000).Scan(&recent); err != nil {
			return Received{}, err
		}
		if recent >= TriggerRatePerMinute {
			slog.Warn("routine trigger rate limited", "trigger_id", t.id)
			return Received{Status: http.StatusTooManyRequests, Outcome: "rate_limited"}, nil
		}
	}
	var payload *string
	if status == "queued" {
		if len(delivery.Body) <= MaxPayloadBytes && utf8.Valid(delivery.Body) {
			text := string(delivery.Body)
			payload = &text
		} else {
			detail = fmt.Sprintf("The payload (%d bytes) was too large or not text: the run got only its topic.",
				len(delivery.Body))
		}
	}
	var deliveredValue, topicValue, detailValue *string
	if delivered != "" {
		deliveredValue = &delivered
	}
	if topic != "" {
		topicValue = &topic
	}
	if detail != "" {
		detailValue = &detail
	}
	eventID := id.New()
	result, err := tx.ExecContext(ctx, "INSERT INTO agent_routine_trigger_events (id, trigger_id, workspace_id, routine_id, "+
		"delivery_id, topic, status, detail, payload, payload_bytes, received_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, "+
		"$10, $11) ON CONFLICT (trigger_id, delivery_id) DO NOTHING", eventID, t.id, t.workspace, t.routine, deliveredValue,
		topicValue, status, detailValue, payload, int64(len(delivery.Body)), now)
	if err != nil {
		return Received{}, err
	}
	if inserted, err := result.RowsAffected(); err != nil {
		return Received{}, err
	} else if inserted == 0 {
		slog.Info("routine trigger event", "trigger_id", t.id, "status", "duplicate")
		return Received{Status: http.StatusOK, Outcome: "duplicate"}, nil
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agent_routine_triggers SET last_event_at = $1 WHERE id = $2", now, t.id); err != nil {
		return Received{}, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_routine_trigger_events WHERE trigger_id = $1 AND id NOT IN "+
		"(SELECT id FROM agent_routine_trigger_events WHERE trigger_id = $1 ORDER BY received_at DESC, id DESC LIMIT $2)",
		t.id, triggerEventsKept); err != nil {
		return Received{}, err
	}
	if err := tx.Commit(); err != nil {
		return Received{}, err
	}
	slog.Info("routine trigger event", "trigger_id", t.id, "status", status, "topic", topic, "bytes", len(delivery.Body))
	if status != "queued" {
		return Received{Status: http.StatusOK, Outcome: status}, nil
	}
	return Received{Status: http.StatusOK, Outcome: "accepted", EventID: &eventID}, nil
}
