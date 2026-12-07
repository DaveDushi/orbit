package tasks

// Fork (S6): support mailboxes and the emails of their tickets (Rust repositories/support.rs, docs/support.md). A
// ticket is a task in a project with a connected mailbox: an inbound email finds its ticket or makes a new task in
// the mailbox's Open status (ReceiveSupportEmail); a member's reply is queued as an outbound message that the
// support.send job sends with the mailbox's own SMTP server. Owners and admins (integrations.manage) set up
// mailboxes; a ticket's emails, customer and reply follow the task's access.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/mail/supportmail"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const (
	supportServiceAccount = "Support email"
	// SupportSendJob is the job kind that sends a queued reply.
	SupportSendJob      = "support.send"
	maxReplyChars       = 50_000
	maxReferences       = 20
	otherTicketsShown   = 10
	supportSendAttempts = 5
)

var supportStatuses = [4]struct{ name, category, color string }{
	{"Open", "unstarted", "#3b82f6"},
	{"Pending", "started", "#f59e0b"},
	{"Solved", "completed", "#22c55e"},
	{"Closed", "cancelled", "#6b7280"},
}

// smtpPorts a mailbox may use outside development.
var smtpPorts = []uint16{25, 465, 587, 2525}

// SupportSendKind is the support.send job kind: 5 attempts, backoff 30 s, 2 min, 10 min, 30 min.
func SupportSendKind() jobs.JobKind {
	return jobs.NewJobKind(SupportSendJob).WithRetryPolicy(supportSendAttempts,
		[]time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute})
}

// SupportMailbox is a project's mailbox, without its secrets.
type SupportMailbox struct {
	ID              id.ID             `json:"id"`
	ProjectID       id.ID             `json:"project_id"`
	Address         string            `json:"address"`
	DisplayName     string            `json:"display_name"`
	SMTPHost        *string           `json:"smtp_host"`
	SMTPPort        *uint16           `json:"smtp_port"`
	SMTPSecurity    *string           `json:"smtp_security"`
	SMTPUsername    *string           `json:"smtp_username"`
	SMTPPasswordSet bool              `json:"smtp_password_set"`
	MoveToPending   bool              `json:"move_to_pending"`
	DefaultAssignee *id.ID            `json:"default_assignee_id"`
	InboundURLBase  string            `json:"inbound_url_base"`
	CreatedAt       timestamp.Millis  `json:"created_at"`
	UpdatedAt       timestamp.Millis  `json:"updated_at"`
	RotatedAt       *timestamp.Millis `json:"rotated_at"`
	LastReceivedAt  *timestamp.Millis `json:"last_received_at"`
}

// SupportMailboxWithSecret is a mailbox with the secret of its inbound URL: only when it is made or rotated.
type SupportMailboxWithSecret struct {
	Mailbox SupportMailbox
	Secret  string
}

// SupportMailboxInput is what an owner or admin sets. SMTPPassword nil keeps the saved one, "" clears it.
type SupportMailboxInput struct {
	Address         string
	DisplayName     string
	SMTPHost        *string
	SMTPPort        *uint16
	SMTPSecurity    *string
	SMTPUsername    *string
	SMTPPassword    *string
	MoveToPending   bool
	DefaultAssignee *id.ID
}

// SupportTarget is the mailbox an inbound URL names.
type SupportTarget struct {
	MailboxID       id.ID
	WorkspaceID     id.ID
	ProjectID       id.ID
	CreatedBy       id.ID
	OpenStatusID    string
	DefaultAssignee *id.ID
	Address         string
}

// SupportReceived is what happened to an inbound email.
type SupportReceived struct {
	TaskID    id.ID
	Created   bool
	Duplicate bool
}

type SupportAttachment struct {
	ID        id.ID  `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
	Size      uint64 `json:"size"`
	Inline    bool   `json:"inline"`
}

type SupportMessage struct {
	ID                 id.ID               `json:"id"`
	TaskID             id.ID               `json:"task_id"`
	Direction          string              `json:"direction"`
	AuthorID           *id.ID              `json:"author_id"`
	FromAddress        string              `json:"from_address"`
	FromName           string              `json:"from_name"`
	To                 []string            `json:"to"`
	Cc                 []string            `json:"cc"`
	Subject            string              `json:"subject"`
	BodyText           string              `json:"body_text"`
	BodyHTML           *string             `json:"body_html"`
	Attachments        []SupportAttachment `json:"attachments"`
	SkippedAttachments uint32              `json:"skipped_attachments"`
	Unverified         bool                `json:"unverified"`
	SendState          *string             `json:"send_state"`
	SendError          *string             `json:"send_error"`
	SentAt             *timestamp.Millis   `json:"sent_at"`
	CreatedAt          timestamp.Millis    `json:"created_at"`
}

type SupportContact struct {
	ID    id.ID  `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

type SupportOtherTicket struct {
	TaskID     id.ID            `json:"task_id"`
	ProjectID  id.ID            `json:"project_id"`
	Identifier string           `json:"identifier"`
	Title      string           `json:"title"`
	StatusID   id.ID            `json:"status_id"`
	CreatedAt  timestamp.Millis `json:"created_at"`
}

type SupportTicketInfo struct {
	Contact        SupportContact       `json:"contact"`
	MailboxAddress *string              `json:"mailbox_address"`
	CanReply       bool                 `json:"can_reply"`
	OtherTickets   []SupportOtherTicket `json:"other_tickets"`
}

// SupportTicket is the emails of a task; Ticket is nil for a task that is no support ticket.
type SupportTicket struct {
	Ticket   *SupportTicketInfo `json:"ticket"`
	Messages []SupportMessage   `json:"messages"`
}

// SupportSMTP is a mailbox's saved SMTP server (password still sealed).
type SupportSMTP struct {
	Host        string
	Port        uint16
	Security    string
	Username    *string
	Password    []byte
	FromAddress string
}

// SupportOutgoing is a queued reply, as the send job needs it.
type SupportOutgoing struct {
	MessageID    id.ID
	WorkspaceID  id.ID
	MailboxID    id.ID
	FromAddress  string
	FromName     string
	To           string
	Subject      string
	Body         string
	HeaderID     string
	InReplyTo    *string
	References   string
	SMTPHost     *string
	SMTPPort     *uint16
	SMTPSecurity *string
	SMTPUsername *string
	SMTPPassword []byte
}

type storedAttachments struct {
	Items   []SupportAttachment `json:"items"`
	Skipped uint32              `json:"skipped"`
}

func supportInboundBase(hooksOrigin string, mailboxID id.ID) string {
	return strings.TrimRight(hooksOrigin, "/") + "/api/v1/hooks/support/" + mailboxID.String()
}

const mailboxColumns = "id, project_id, address, display_name, smtp_host, smtp_port, smtp_security, smtp_username, " +
	"smtp_password, pending_status_id, default_assignee_id, created_at, updated_at, rotated_at, last_received_at"

func scanMailbox(scan func(dest ...any) error, hooksOrigin string) (SupportMailbox, error) {
	var m SupportMailbox
	var port sql.NullInt64
	var password []byte
	var pending, assignee *string
	if err := scan(&m.ID, &m.ProjectID, &m.Address, &m.DisplayName, &m.SMTPHost, &port, &m.SMTPSecurity,
		&m.SMTPUsername, &password, &pending, &assignee, &m.CreatedAt, &m.UpdatedAt, &m.RotatedAt,
		&m.LastReceivedAt); err != nil {
		return SupportMailbox{}, err
	}
	if port.Valid && port.Int64 >= 0 && port.Int64 <= 65535 {
		value := uint16(port.Int64)
		m.SMTPPort = &value
	}
	m.SMTPPasswordSet = password != nil
	m.MoveToPending = pending != nil
	if assignee != nil {
		parsed, err := parseStoredID(*assignee)
		if err != nil {
			return SupportMailbox{}, err
		}
		m.DefaultAssignee = &parsed
	}
	m.InboundURLBase = supportInboundBase(hooksOrigin, m.ID)
	return m, nil
}

const messageColumns = "id, task_id, direction, author_id, from_address, from_name, to_addresses, cc_addresses, " +
	"subject, body_text, body_html, attachments_json, unverified, send_state, send_error, sent_at, created_at"

func splitList(value string) []string {
	list := []string{}
	for _, item := range strings.Split(value, ",") {
		if item != "" {
			list = append(list, item)
		}
	}
	return list
}

func scanSupportMessage(scan func(dest ...any) error) (SupportMessage, error) {
	var m SupportMessage
	var author *string
	var to, cc, attachments string
	var unverified int64
	if err := scan(&m.ID, &m.TaskID, &m.Direction, &author, &m.FromAddress, &m.FromName, &to, &cc, &m.Subject,
		&m.BodyText, &m.BodyHTML, &attachments, &unverified, &m.SendState, &m.SendError, &m.SentAt,
		&m.CreatedAt); err != nil {
		return SupportMessage{}, err
	}
	if author != nil {
		parsed, err := parseStoredID(*author)
		if err != nil {
			return SupportMessage{}, err
		}
		m.AuthorID = &parsed
	}
	m.To, m.Cc = splitList(to), splitList(cc)
	var stored storedAttachments
	if json.Unmarshal([]byte(attachments), &stored) != nil {
		stored = storedAttachments{}
	}
	if stored.Items == nil {
		stored.Items = []SupportAttachment{}
	}
	m.Attachments, m.SkippedAttachments = stored.Items, stored.Skipped
	m.Unverified = unverified != 0
	return m, nil
}

func newSupportSecret() (string, []byte) {
	// orbit_platform::generate_opaque_token: 32 random bytes, base64url without padding.
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	secret := base64.RawURLEncoding.EncodeToString(b[:])
	hash := sha256.Sum256([]byte(secret))
	return secret, hash[:]
}

// domainOf is the domain of an address, for Message-IDs.
func domainOf(address string) string {
	if at := strings.LastIndexByte(address, '@'); at >= 0 {
		return address[at+1:]
	}
	return "orbit.invalid"
}

// SMTPHostAllowed: a public name or address and an SMTP port; development also takes local hosts and any port.
func SMTPHostAllowed(host string, port uint16, development bool) bool {
	if host == "" || len(host) > 253 || strings.ContainsFunc(host, func(r rune) bool { return isSpace(r) || r == '/' }) {
		return false
	}
	if development {
		return port > 0
	}
	allowedPort := false
	for _, p := range smtpPorts {
		allowedPort = allowedPort || p == port
	}
	if !allowedPort {
		return false
	}
	if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		return files.IsPublicIP(ip)
	}
	name := strings.ToLower(host)
	if !strings.Contains(name, ".") || name == "localhost" {
		return false
	}
	for _, suffix := range []string{".localhost", ".local", ".internal", ".lan", ".home.arpa"} {
		if strings.HasSuffix(name, suffix) {
			return false
		}
	}
	return true
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' || r == 0x85 || r == 0xA0 ||
		r > 0xff && strings.ContainsRune("                　", r)
}

type cleanMailbox struct {
	address, displayName                 string
	smtpHost, smtpSecurity, smtpUsername *string
	smtpPort                             *uint16
	passwordSet                          bool // a password field was given
	password                             []byte
}

func cleanMailboxInput(input *SupportMailboxInput, key *[32]byte, development bool) (cleanMailbox, error) {
	var c cleanMailbox
	c.address = strings.ToLower(strings.TrimSpace(input.Address))
	if !supportmail.ValidAddress(c.address) {
		return c, Invalid("address")
	}
	c.displayName = supportmail.OneLine(input.DisplayName, 80)
	if input.SMTPHost != nil {
		if host := strings.ToLower(strings.TrimSpace(*input.SMTPHost)); host != "" {
			if input.SMTPPort == nil {
				return c, Invalid("smtp_port")
			}
			if !SMTPHostAllowed(host, *input.SMTPPort, development) {
				return c, Invalid("smtp_host")
			}
			if input.SMTPSecurity == nil || !validSecurity(*input.SMTPSecurity) {
				return c, Invalid("smtp_security")
			}
			if *input.SMTPSecurity == "none" && !development {
				return c, Invalid("smtp_security")
			}
			security := *input.SMTPSecurity
			port := *input.SMTPPort
			c.smtpHost, c.smtpPort, c.smtpSecurity = &host, &port, &security
		}
	}
	if input.SMTPUsername != nil {
		if name := strings.TrimSpace(*input.SMTPUsername); name != "" {
			if len(name) > 320 || strings.ContainsAny(name, "\r\n") {
				return c, Invalid("smtp_username")
			}
			c.smtpUsername = &name
		}
	}
	// Microsoft 365 and most providers sign in with the mailbox address.
	if c.smtpUsername == nil && c.smtpHost != nil && input.SMTPPassword != nil && *input.SMTPPassword != "" {
		address := c.address
		c.smtpUsername = &address
	}
	if input.SMTPPassword != nil {
		c.passwordSet = true
		switch password := *input.SMTPPassword; {
		case password == "":
		case len(password) > 1024:
			return c, Invalid("smtp_password")
		default:
			sealed, err := secretbox.EncryptSecret(key, password)
			if err != nil {
				return c, ErrConflict
			}
			c.password = sealed
		}
	}
	return c, nil
}

func validSecurity(value string) bool {
	return value == "tls" || value == "starttls" || value == "none"
}

// requireSupportManager: owners, admins and custom roles with integrations.manage, of a live project they see.
func requireSupportManager(ctx context.Context, tx *sql.Tx, workspaceID, projectID, actorID id.ID) error {
	actor, err := access.Actor(ctx, tx, workspaceID, actorID)
	if err != nil {
		return err
	}
	if actor == nil {
		return ErrNotFound
	}
	var live db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE id = $1 AND workspace_id = $2 "+
		"AND deleted_at IS NULL AND "+access.ScopeOf(actor).Project("projects.id")+")", projectID, workspaceID).Scan(&live); err != nil {
		return err
	}
	if !live {
		return ErrNotFound
	}
	if !actor.Can(policy.IntegrationsManage) {
		return ErrForbidden
	}
	return nil
}

func checkSupportAssignee(ctx context.Context, tx *sql.Tx, workspaceID, projectID id.ID, userID *id.ID) error {
	if userID == nil {
		return nil
	}
	member, err := access.Actor(ctx, tx, workspaceID, *userID)
	if err != nil {
		return err
	}
	sees := false
	if member != nil {
		if sees, err = access.UserSeesProject(ctx, tx, projectID, *userID); err != nil {
			return err
		}
	}
	if !sees {
		return Invalid("default_assignee_id")
	}
	return nil
}

// ensureSupportStatuses is the ids of the project's Open and Pending statuses; missing support statuses are added.
func ensureSupportStatuses(ctx context.Context, tx *sql.Tx, workspaceID, projectID, actorID id.ID, requestID string,
	now timestamp.Millis) (string, string, error) {
	ids := make([]string, 0, len(supportStatuses))
	for _, status := range supportStatuses {
		var existing string
		err := tx.QueryRowContext(ctx, "SELECT id FROM task_statuses WHERE workspace_id = $1 AND project_id = $2 "+
			"AND lower(name) = lower($3) ORDER BY position, id LIMIT 1", workspaceID, projectID, status.name).Scan(&existing)
		if err == nil {
			ids = append(ids, existing)
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", "", err
		}
		statusID := id.New()
		var position int64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(position) + 1, 0) FROM task_statuses WHERE workspace_id = $1 "+
			"AND project_id = $2", workspaceID, projectID).Scan(&position); err != nil {
			return "", "", err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO task_statuses (id, workspace_id, project_id, name, description, color, "+
			"category, position, version, created_at, updated_at) VALUES ($1, $2, $3, $4, '', $5, $6, $7, 0, $8, $8)",
			statusID, workspaceID, projectID, status.name, status.color, status.category, position, now); err != nil {
			return "", "", err
		}
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "status.created",
			Outcome: audit.Success, ResourceType: "status", ResourceID: &statusID, RequestID: requestID, Now: now}); err != nil {
			return "", "", err
		}
		ids = append(ids, statusID.String())
	}
	return ids[0], ids[1], nil
}

// liveStatus is the status when it is still in the project.
func liveStatus(ctx context.Context, tx *sql.Tx, projectID id.ID, statusID *string) (*id.ID, error) {
	if statusID == nil {
		return nil, nil
	}
	var found string
	err := tx.QueryRowContext(ctx, "SELECT id FROM task_statuses WHERE id = $1 AND project_id = $2", *statusID, projectID).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	parsed, err := parseStoredID(found)
	return &parsed, err
}

func supportServiceAccountInTx(ctx context.Context, tx *sql.Tx, workspaceID, actorID id.ID, now timestamp.Millis) (id.ID, error) {
	var existing string
	err := tx.QueryRowContext(ctx, "UPDATE service_accounts SET disabled_at = NULL WHERE workspace_id = $1 "+
		"AND lower(name) = lower($2) RETURNING id", workspaceID, supportServiceAccount).Scan(&existing)
	if err == nil {
		return parseStoredID(existing)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return id.ID{}, err
	}
	accountID := id.New()
	_, err = tx.ExecContext(ctx, "INSERT INTO service_accounts (id, workspace_id, name, created_by, created_at) "+
		"VALUES ($1, $2, $3, $4, $5)", accountID, workspaceID, supportServiceAccount, actorID, now)
	return accountID, err
}

// moveTicket moves a ticket to statusID, as actorID or, with serviceAccount, as that account.
func (s *Store) moveTicket(ctx context.Context, tx *sql.Tx, workspaceID, taskID, statusID, actorID id.ID,
	serviceAccount *id.ID, requestID string, now timestamp.Millis) error {
	current, err := taskInTx(ctx, tx, s.db.Backend(), access.ScopeAll, workspaceID, taskID, false)
	if err != nil {
		return err
	}
	if current.StatusID == statusID {
		return nil
	}
	update := TaskUpdate{ID: taskID, ExpectedVersion: current.Version, Changes: TaskChanges{StatusID: &statusID}}
	if _, err := updateTaskInTx(ctx, tx, s.db.Backend(), access.ScopeAll, workspaceID, actorID, &update, requestID, now,
		serviceAccount == nil, false); err != nil {
		return err
	}
	metadata := map[string]any{"changes": map[string]any{"status": map[string]any{"from": current.StatusID, "to": statusID}}}
	entry := audit.Entry{Action: "task.updated", Outcome: audit.Success, ResourceType: "task", ResourceID: &taskID,
		RequestID: requestID, Metadata: metadata, Now: now}
	if serviceAccount != nil {
		metadata["actor_service_account_id"] = *serviceAccount
		metadata["actor_service_account_name"] = supportServiceAccount
	} else {
		entry.ActorID = &actorID
	}
	return audit.Record(ctx, tx, workspaceID, entry)
}

func recordMessageEvent(ctx context.Context, tx *sql.Tx, workspaceID id.ID, actorID *id.ID, action string, messageID,
	taskID id.ID, requestID string, now timestamp.Millis) error {
	return audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: actorID, Action: action, Outcome: audit.Success,
		ResourceType: "support_message", ResourceID: &messageID, RequestID: requestID,
		Metadata: map[string]any{"task_id": taskID}, Now: now})
}

// notifySupportPeople writes inbox notifications for the ticket's assignees and followers who see it, from the
// customer's address (actor_github_login holds an external author; actor_user_id is NULL).
func notifySupportPeople(ctx context.Context, tx *sql.Tx, workspaceID, taskID, messageID id.ID, fromAddress string,
	now timestamp.Millis) error {
	recipients, err := stringColumn(ctx, tx, "SELECT users.id FROM users WHERE users.suspended_at IS NULL "+
		"AND (users.id IN (SELECT user_id FROM task_assignees WHERE task_id = $1) "+
		"OR users.id IN (SELECT user_id FROM task_followers WHERE task_id = $2)) AND "+
		access.UserSeesTaskSQL("$3", "users.id")+" ORDER BY users.id", taskID, taskID, taskID)
	if err != nil {
		return err
	}
	actor := fromAddress
	if utf8.RuneCountInString(actor) > 100 {
		actor = string([]rune(actor)[:100])
	}
	for _, recipient := range recipients {
		if _, err := tx.ExecContext(ctx, "INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_user_id, "+
			"actor_github_login, kind, task_id, comment_id, dedupe_key, created_at) "+
			"VALUES ($1, $2, $3, NULL, $4, 'task_commented', $5, NULL, $6, $7) ON CONFLICT DO NOTHING",
			id.New(), workspaceID, recipient, actor, taskID,
			fmt.Sprintf("%s:%s:support_message:%s", workspaceID, recipient, messageID), now); err != nil {
			return err
		}
	}
	return nil
}

func loadMailboxInTx(ctx context.Context, tx *sql.Tx, workspaceID, projectID id.ID, hooksOrigin string) (SupportMailbox, error) {
	mailbox, err := scanMailbox(tx.QueryRowContext(ctx, "SELECT "+mailboxColumns+" FROM support_mailboxes "+
		"WHERE workspace_id = $1 AND project_id = $2", workspaceID, projectID).Scan, hooksOrigin)
	if errors.Is(err, sql.ErrNoRows) {
		return SupportMailbox{}, ErrNotFound
	}
	return mailbox, err
}

// SupportMailbox is the project's mailbox, or nil. Owners and admins only.
func (s *Store) SupportMailbox(ctx context.Context, workspaceID, projectID, actorID id.ID, hooksOrigin string) (*SupportMailbox, error) {
	tx, err := s.db.Transaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := requireSupportManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return nil, err
	}
	mailbox, err := loadMailboxInTx(ctx, tx, workspaceID, projectID, hooksOrigin)
	if errors.Is(err, ErrNotFound) {
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	return &mailbox, tx.Commit()
}

// CreateSupportMailbox connects a mailbox to the project (one per project) and adds the support statuses it lacks.
func (s *Store) CreateSupportMailbox(ctx context.Context, workspaceID, projectID, actorID id.ID, input *SupportMailboxInput,
	key *[32]byte, development bool, hooksOrigin, requestID string, now timestamp.Millis) (SupportMailboxWithSecret, error) {
	clean, err := cleanMailboxInput(input, key, development)
	if err != nil {
		return SupportMailboxWithSecret{}, err
	}
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return SupportMailboxWithSecret{}, err
	}
	defer tx.Rollback()
	if err := requireSupportManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return SupportMailboxWithSecret{}, err
	}
	if err := checkSupportAssignee(ctx, tx, workspaceID, projectID, input.DefaultAssignee); err != nil {
		return SupportMailboxWithSecret{}, err
	}
	var taken db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM support_mailboxes WHERE project_id = $1)", projectID).Scan(&taken); err != nil {
		return SupportMailboxWithSecret{}, err
	}
	if taken {
		return SupportMailboxWithSecret{}, ErrConflict
	}
	open, pending, err := ensureSupportStatuses(ctx, tx, workspaceID, projectID, actorID, requestID, now)
	if err != nil {
		return SupportMailboxWithSecret{}, err
	}
	mailboxID := id.New()
	secret, hash := newSupportSecret()
	var pendingID *string
	if input.MoveToPending {
		pendingID = &pending
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO support_mailboxes (id, workspace_id, project_id, address, display_name, "+
		"secret_hash, smtp_host, smtp_port, smtp_security, smtp_username, smtp_password, open_status_id, pending_status_id, "+
		"default_assignee_id, created_by, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $16)",
		mailboxID, workspaceID, projectID, clean.address, clean.displayName, hash, clean.smtpHost, portValue(clean.smtpPort),
		clean.smtpSecurity, clean.smtpUsername, clean.password, open, pendingID, input.DefaultAssignee, actorID, now); err != nil {
		return SupportMailboxWithSecret{}, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "support_mailbox.created",
		Outcome: audit.Success, ResourceType: "support_mailbox", ResourceID: &mailboxID, RequestID: requestID,
		Metadata: map[string]any{"project_id": projectID, "address": clean.address}, Now: now}); err != nil {
		return SupportMailboxWithSecret{}, err
	}
	mailbox, err := loadMailboxInTx(ctx, tx, workspaceID, projectID, hooksOrigin)
	if err != nil {
		return SupportMailboxWithSecret{}, err
	}
	return SupportMailboxWithSecret{Mailbox: mailbox, Secret: secret}, tx.Commit()
}

func portValue(port *uint16) *int64 {
	if port == nil {
		return nil
	}
	value := int64(*port)
	return &value
}

// UpdateSupportMailbox changes the project's mailbox. The inbound secret stays.
func (s *Store) UpdateSupportMailbox(ctx context.Context, workspaceID, projectID, actorID id.ID, input *SupportMailboxInput,
	key *[32]byte, development bool, hooksOrigin, requestID string, now timestamp.Millis) (SupportMailbox, error) {
	clean, err := cleanMailboxInput(input, key, development)
	if err != nil {
		return SupportMailbox{}, err
	}
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return SupportMailbox{}, err
	}
	defer tx.Rollback()
	if err := requireSupportManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return SupportMailbox{}, err
	}
	if err := checkSupportAssignee(ctx, tx, workspaceID, projectID, input.DefaultAssignee); err != nil {
		return SupportMailbox{}, err
	}
	current, err := loadMailboxInTx(ctx, tx, workspaceID, projectID, hooksOrigin)
	if err != nil {
		return SupportMailbox{}, err
	}
	var pending *string
	if input.MoveToPending {
		_, pendingID, err := ensureSupportStatuses(ctx, tx, workspaceID, projectID, actorID, requestID, now)
		if err != nil {
			return SupportMailbox{}, err
		}
		pending = &pendingID
	}
	// A new host or user without a new password drops the old one: it belongs to the old server.
	serverChanged := !sameString(clean.smtpHost, current.SMTPHost) || !sameString(clean.smtpUsername, current.SMTPUsername)
	password := clean.password
	if !clean.passwordSet && !serverChanged {
		if err := tx.QueryRowContext(ctx, "SELECT smtp_password FROM support_mailboxes WHERE id = $1", current.ID).Scan(&password); err != nil {
			return SupportMailbox{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE support_mailboxes SET address = $1, display_name = $2, smtp_host = $3, "+
		"smtp_port = $4, smtp_security = $5, smtp_username = $6, smtp_password = $7, pending_status_id = $8, "+
		"default_assignee_id = $9, updated_at = $10 WHERE id = $11", clean.address, clean.displayName, clean.smtpHost,
		portValue(clean.smtpPort), clean.smtpSecurity, clean.smtpUsername, password, pending, input.DefaultAssignee, now,
		current.ID); err != nil {
		return SupportMailbox{}, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "support_mailbox.updated",
		Outcome: audit.Success, ResourceType: "support_mailbox", ResourceID: &current.ID, RequestID: requestID,
		Metadata: map[string]any{"project_id": projectID, "address": clean.address}, Now: now}); err != nil {
		return SupportMailbox{}, err
	}
	mailbox, err := loadMailboxInTx(ctx, tx, workspaceID, projectID, hooksOrigin)
	if err != nil {
		return SupportMailbox{}, err
	}
	return mailbox, tx.Commit()
}

func sameString(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// SupportSMTPSettings is the saved SMTP server of the project's mailbox, for the connection test. ErrConflict
// without an SMTP server.
func (s *Store) SupportSMTPSettings(ctx context.Context, workspaceID, projectID, actorID id.ID) (SupportSMTP, error) {
	tx, err := s.db.Transaction(ctx)
	if err != nil {
		return SupportSMTP{}, err
	}
	defer tx.Rollback()
	if err := requireSupportManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return SupportSMTP{}, err
	}
	var settings SupportSMTP
	var host, security *string
	var port sql.NullInt64
	err = tx.QueryRowContext(ctx, "SELECT address, smtp_host, smtp_port, smtp_security, smtp_username, smtp_password "+
		"FROM support_mailboxes WHERE workspace_id = $1 AND project_id = $2", workspaceID, projectID).Scan(
		&settings.FromAddress, &host, &port, &security, &settings.Username, &settings.Password)
	if errors.Is(err, sql.ErrNoRows) {
		return SupportSMTP{}, ErrNotFound
	}
	if err != nil {
		return SupportSMTP{}, err
	}
	if err := tx.Commit(); err != nil {
		return SupportSMTP{}, err
	}
	if host == nil || !port.Valid || port.Int64 < 0 || port.Int64 > 65535 || security == nil || !validSecurity(*security) {
		return SupportSMTP{}, ErrConflict
	}
	settings.Host, settings.Port, settings.Security = *host, uint16(port.Int64), *security
	return settings, nil
}

// RotateSupportMailbox gives a new inbound secret; the old URL stops working at once.
func (s *Store) RotateSupportMailbox(ctx context.Context, workspaceID, projectID, actorID id.ID, hooksOrigin, requestID string,
	now timestamp.Millis) (SupportMailboxWithSecret, error) {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return SupportMailboxWithSecret{}, err
	}
	defer tx.Rollback()
	if err := requireSupportManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return SupportMailboxWithSecret{}, err
	}
	current, err := loadMailboxInTx(ctx, tx, workspaceID, projectID, hooksOrigin)
	if err != nil {
		return SupportMailboxWithSecret{}, err
	}
	secret, hash := newSupportSecret()
	if _, err := tx.ExecContext(ctx, "UPDATE support_mailboxes SET secret_hash = $1, rotated_at = $2 WHERE id = $3",
		hash, now, current.ID); err != nil {
		return SupportMailboxWithSecret{}, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "support_mailbox.rotated",
		Outcome: audit.Success, ResourceType: "support_mailbox", ResourceID: &current.ID, RequestID: requestID,
		Metadata: map[string]any{"project_id": projectID}, Now: now}); err != nil {
		return SupportMailboxWithSecret{}, err
	}
	mailbox, err := loadMailboxInTx(ctx, tx, workspaceID, projectID, hooksOrigin)
	if err != nil {
		return SupportMailboxWithSecret{}, err
	}
	return SupportMailboxWithSecret{Mailbox: mailbox, Secret: secret}, tx.Commit()
}

// DeleteSupportMailbox disconnects the mailbox. Its tickets and emails stay; queued replies fail.
func (s *Store) DeleteSupportMailbox(ctx context.Context, workspaceID, projectID, actorID id.ID, requestID string,
	now timestamp.Millis) error {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requireSupportManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return err
	}
	var stored string
	err = tx.QueryRowContext(ctx, "SELECT id FROM support_mailboxes WHERE workspace_id = $1 AND project_id = $2",
		workspaceID, projectID).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	mailboxID, err := parseStoredID(stored)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE support_messages SET send_state = 'failed', send_error = 'The mailbox was "+
		"disconnected.' WHERE mailbox_id = $1 AND send_state = 'queued'", mailboxID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM support_mailboxes WHERE id = $1", mailboxID); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "support_mailbox.deleted",
		Outcome: audit.Success, ResourceType: "support_mailbox", ResourceID: &mailboxID, RequestID: requestID,
		Metadata: map[string]any{"project_id": projectID}, Now: now}); err != nil {
		return err
	}
	return tx.Commit()
}

// FindSupportMailbox is the mailbox whose id and secret match, of a live project in a live workspace; nil for an
// unknown id, a wrong secret or a deleted mailbox alike.
func (s *Store) FindSupportMailbox(ctx context.Context, mailboxID id.ID, secret string) (*SupportTarget, error) {
	var t SupportTarget
	var workspace, project, createdBy string
	var hash []byte
	var assignee *string
	err := s.db.Pool().QueryRowContext(ctx, "SELECT m.workspace_id, m.project_id, m.created_by, m.secret_hash, "+
		"m.open_status_id, m.address, m.default_assignee_id FROM support_mailboxes m "+
		"JOIN workspaces w ON w.id = m.workspace_id JOIN projects p ON p.id = m.project_id "+
		"WHERE m.id = $1 AND w.deleted_at IS NULL AND p.deleted_at IS NULL", mailboxID).Scan(&workspace, &project,
		&createdBy, &hash, &t.OpenStatusID, &t.Address, &assignee)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	supplied := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare(hash, supplied[:]) != 1 {
		return nil, nil
	}
	t.MailboxID = mailboxID
	if t.WorkspaceID, err = parseStoredID(workspace); err != nil {
		return nil, err
	}
	if t.ProjectID, err = parseStoredID(project); err != nil {
		return nil, err
	}
	if t.CreatedBy, err = parseStoredID(createdBy); err != nil {
		return nil, err
	}
	if assignee != nil {
		parsed, err := parseStoredID(*assignee)
		if err != nil {
			return nil, err
		}
		t.DefaultAssignee = &parsed
	}
	return &t, nil
}

// threadTask is the ticket of email: a signed Message-ID of one of Orbit's replies, an earlier email of the thread,
// or the subject tag when the sender is the ticket's customer. Only tickets of this mailbox; a trashed task or one
// in a Cancelled (Closed) status is no match.
func threadTask(ctx context.Context, tx *sql.Tx, target *SupportTarget, email *supportmail.Email, key *[32]byte) (*id.ID, error) {
	ids := append([]string{}, email.InReplyTo...)
	for i := len(email.References) - 1; i >= 0; i-- {
		ids = append(ids, email.References[i])
	}
	var candidates []id.ID
	for _, messageID := range ids {
		if task, ok := supportmail.TaskOf(key, messageID); ok {
			candidates = append(candidates, task)
		}
	}
	for _, messageID := range ids {
		var task string
		err := tx.QueryRowContext(ctx, "SELECT task_id FROM support_messages WHERE workspace_id = $1 AND mailbox_id = $2 "+
			"AND message_id = $3 ORDER BY created_at DESC LIMIT 1", target.WorkspaceID, target.MailboxID, messageID).Scan(&task)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		parsed, err := parseStoredID(task)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, parsed)
	}
	if key, number, ok := supportmail.SubjectTag(email.Subject); ok {
		var task string
		err := tx.QueryRowContext(ctx, "SELECT support_tickets.task_id FROM support_tickets "+
			"JOIN tasks ON tasks.id = support_tickets.task_id JOIN projects ON projects.id = tasks.project_id "+
			"JOIN support_contacts ON support_contacts.id = support_tickets.contact_id "+
			"WHERE support_tickets.mailbox_id = $1 AND upper(projects.project_key) = $2 AND tasks.number = $3 "+
			"AND support_contacts.email = $4", target.MailboxID, key, number,
			email.Requester(target.Address).Address).Scan(&task)
		switch {
		case err == nil:
			parsed, err := parseStoredID(task)
			if err != nil {
				return nil, err
			}
			candidates = append(candidates, parsed)
		case !errors.Is(err, sql.ErrNoRows):
			return nil, err
		}
	}
	for _, taskID := range candidates {
		var category string
		err := tx.QueryRowContext(ctx, "SELECT task_statuses.category FROM support_tickets "+
			"JOIN tasks ON tasks.id = support_tickets.task_id JOIN task_statuses ON task_statuses.id = tasks.status_id "+
			"WHERE support_tickets.task_id = $1 AND support_tickets.mailbox_id = $2 AND tasks.workspace_id = $3 "+
			"AND tasks.deleted_at IS NULL", taskID, target.MailboxID, target.WorkspaceID).Scan(&category)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if category != "cancelled" {
			found := taskID
			return &found, nil
		}
	}
	return nil, nil
}

// ReceiveSupportEmail files an inbound email: a reply goes to its ticket (a Solved or Pending ticket moves back to
// Open), any other email makes a new ticket in Open. Attachments become task attachments of the ticket. The caller
// dropped automatic mail already.
func (s *Store) ReceiveSupportEmail(ctx context.Context, uploads *files.UploadService, target *SupportTarget,
	email *supportmail.Email, key *[32]byte, requestID string) (SupportReceived, error) {
	// CPU work first, outside the write transaction: types, inline images and the cleaned HTML. Inline images get
	// a placeholder of this email that the transaction swaps for their attachment's URL.
	nonce := id.New().String()
	placeholder := func(index int) string { return fmt.Sprintf("/__orbit_inline__/%s/%d", nonce, index) }
	mediaTypes := make([]string, len(email.Attachments))
	inline := make([]bool, len(email.Attachments))
	inlineImages := map[string]string{}
	for index, attachment := range email.Attachments {
		mediaTypes[index] = files.DetectMediaTypeNamed(attachment.Bytes, attachment.Name)
		if attachment.ContentID != nil && isInlineImageType(mediaTypes[index]) && email.HTML != nil &&
			strings.Contains(*email.HTML, *attachment.ContentID) {
			inline[index] = true
			inlineImages[*attachment.ContentID] = placeholder(index)
		}
	}
	var bodyHTML *string
	if email.HTML != nil {
		if cleaned := supportmail.SanitizeHTML(*email.HTML, inlineImages); strings.TrimSpace(cleaned) != "" {
			bodyHTML = &cleaned
		}
	}
	requester := email.Requester(target.Address)
	const known = "SELECT EXISTS(SELECT 1 FROM support_messages WHERE workspace_id = $1 AND mailbox_id = $2 AND message_id = $3)"
	// A redelivery stores no bytes. The transaction checks again.
	var seen db.Flag
	if err := s.db.Pool().QueryRowContext(ctx, known, target.WorkspaceID, target.MailboxID, email.MessageID).Scan(&seen); err != nil {
		return SupportReceived{}, err
	}
	if seen {
		return SupportReceived{Duplicate: true}, nil
	}
	finalization, err := uploads.BeginFinalization(ctx)
	if err != nil {
		return SupportReceived{}, err
	}
	defer finalization.Close()
	// The bytes go to the store before the write transaction; nil is an attachment over the quota.
	blobs := make([]*files.PreparedBlob, len(email.Attachments))
	abandon := func() {
		for _, blob := range blobs {
			if blob != nil {
				finalization.Abandon(ctx, blob)
			}
		}
	}
	for index, attachment := range email.Attachments {
		prepared, err := finalization.PrepareBytes(ctx, target.WorkspaceID, attachment.Bytes)
		var quota *files.StorageQuotaExceededError
		switch {
		case errors.As(err, &quota):
		case err != nil:
			slog.Warn("support attachment could not be stored", "error", err.Error())
			abandon()
			return SupportReceived{}, ErrConflict
		default:
			blobs[index] = prepared
		}
	}
	received, err := s.receiveInTx(ctx, finalization, target, email, key, requestID, requester, mediaTypes, inline,
		blobs, bodyHTML, placeholder)
	// Bytes that got no reference stop counting toward the storage now.
	if err != nil || received.Duplicate {
		abandon()
	}
	return received, err
}

func isInlineImageType(mediaType string) bool {
	for _, kind := range files.InlineImageTypes {
		if kind == mediaType {
			return true
		}
	}
	return false
}

func (s *Store) receiveInTx(ctx context.Context, finalization *files.UploadFinalization, target *SupportTarget,
	email *supportmail.Email, key *[32]byte, requestID string, requester supportmail.Sender, mediaTypes []string,
	inline []bool, blobs []*files.PreparedBlob, bodyHTML *string, placeholder func(int) string) (SupportReceived, error) {
	now := timestamp.Now()
	tx, err := s.db.WorkspaceTransaction(ctx, target.WorkspaceID.String())
	if err != nil {
		return SupportReceived{}, err
	}
	defer tx.Rollback()
	var seen db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM support_messages WHERE workspace_id = $1 "+
		"AND mailbox_id = $2 AND message_id = $3)", target.WorkspaceID, target.MailboxID, email.MessageID).Scan(&seen); err != nil {
		return SupportReceived{}, err
	}
	if seen {
		return SupportReceived{Duplicate: true}, nil
	}
	account, err := supportServiceAccountInTx(ctx, tx, target.WorkspaceID, target.CreatedBy, now)
	if err != nil {
		return SupportReceived{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO support_contacts (id, workspace_id, email, name, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $4, $5, $5) ON CONFLICT (workspace_id, email) DO UPDATE SET "+
		"name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE support_contacts.name END, "+
		"updated_at = excluded.updated_at", id.New(), target.WorkspaceID, requester.Address, requester.Name, now); err != nil {
		return SupportReceived{}, err
	}
	var contactID string
	if err := tx.QueryRowContext(ctx, "SELECT id FROM support_contacts WHERE workspace_id = $1 AND email = $2",
		target.WorkspaceID, requester.Address).Scan(&contactID); err != nil {
		return SupportReceived{}, err
	}
	open, err := liveStatus(ctx, tx, target.ProjectID, &target.OpenStatusID)
	if err != nil {
		return SupportReceived{}, err
	}
	existing, err := threadTask(ctx, tx, target, email, key)
	if err != nil {
		return SupportReceived{}, err
	}
	var received SupportReceived
	if existing != nil {
		task, err := taskInTx(ctx, tx, s.db.Backend(), access.ScopeAll, target.WorkspaceID, *existing, false)
		if err != nil {
			return SupportReceived{}, err
		}
		var category string
		if err := tx.QueryRowContext(ctx, "SELECT category FROM task_statuses WHERE id = $1", task.StatusID).Scan(&category); err != nil &&
			!errors.Is(err, sql.ErrNoRows) {
			return SupportReceived{}, err
		}
		var pending *string
		if err := tx.QueryRowContext(ctx, "SELECT pending_status_id FROM support_mailboxes WHERE id = $1",
			target.MailboxID).Scan(&pending); err != nil {
			return SupportReceived{}, err
		}
		waiting := pending != nil && *pending == task.StatusID.String()
		// The open status of the ticket's own project (it may have moved).
		if (category == "completed" || waiting) && task.ProjectID == target.ProjectID && open != nil {
			if err := s.moveTicket(ctx, tx, target.WorkspaceID, *existing, *open, target.CreatedBy, &account, requestID,
				now); err != nil {
				return SupportReceived{}, err
			}
		}
		received.TaskID = *existing
	} else {
		statusID := open
		if statusID == nil {
			if statusID, err = defaultStatusIDInTx(ctx, tx, target.WorkspaceID, target.ProjectID); err != nil {
				return SupportReceived{}, err
			}
			if statusID == nil {
				return SupportReceived{}, ErrNotFound
			}
		}
		taskID := id.New()
		title := email.Subject
		if title == "" {
			title = "Email from " + requester.Address
		}
		var position int64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(position) + 1, 0) FROM tasks WHERE workspace_id = $1 "+
			"AND project_id = $2 AND status_id = $3 AND deleted_at IS NULL", target.WorkspaceID, target.ProjectID,
			*statusID).Scan(&position); err != nil {
			return SupportReceived{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO tasks (id, workspace_id, project_id, status_id, title, description, "+
			"priority, position, creator_id, creator_service_account_id, version, created_at, updated_at) "+
			"VALUES ($1, $2, $3, $4, $5, '', 'none', $6, $7, $8, 0, $9, $9)", taskID, target.WorkspaceID, target.ProjectID,
			*statusID, title, position, target.CreatedBy, account, now); err != nil {
			return SupportReceived{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO support_tickets (task_id, workspace_id, mailbox_id, contact_id, "+
			"subject, created_at) VALUES ($1, $2, $3, $4, $5, $6)", taskID, target.WorkspaceID, target.MailboxID,
			contactID, email.Subject, now); err != nil {
			return SupportReceived{}, err
		}
		if err := recordPrincipalMutation(ctx, tx, target.WorkspaceID, target.CreatedBy,
			&ServiceAccount{ID: account, Name: supportServiceAccount}, "task.created", "task", taskID, requestID, now); err != nil {
			return SupportReceived{}, err
		}
		if target.DefaultAssignee != nil {
			if err := assignSupportDefault(ctx, tx, target, taskID, *target.DefaultAssignee, now); err != nil {
				return SupportReceived{}, err
			}
		}
		received = SupportReceived{TaskID: taskID, Created: true}
	}

	// Attachments: task attachments of the ticket, owned by the mailbox's creator.
	stored := storedAttachments{Items: []SupportAttachment{}, Skipped: uint32(min(email.SkippedAttachments, 1<<32-1))}
	for index, attachment := range email.Attachments {
		if blobs[index] == nil {
			stored.Skipped++
			continue
		}
		blob, err := finalization.FinalizeBytesInTransaction(ctx, tx, blobs[index])
		if err != nil {
			slog.Warn("support attachment could not be stored", "error", err.Error())
			return SupportReceived{}, ErrConflict
		}
		attachmentID := id.New()
		if _, err := tx.ExecContext(ctx, "INSERT INTO attachment_references (id, workspace_id, task_id, comment_id, owner_id, "+
			"blob_id, display_name, media_type, byte_size, created_at, inline) "+
			"VALUES ($1, $2, $3, NULL, $4, $5, $6, $7, $8, $9, $10)", attachmentID, target.WorkspaceID, received.TaskID,
			target.CreatedBy, blob.ID, attachment.Name, mediaTypes[index], int64(len(attachment.Bytes)), now,
			boolFlag(inline[index])); err != nil {
			return SupportReceived{}, err
		}
		if inline[index] && bodyHTML != nil {
			replaced := strings.ReplaceAll(*bodyHTML, placeholder(index), fmt.Sprintf(
				"/api/v1/workspaces/%s/tasks/%s/attachments/%s/download", target.WorkspaceID, received.TaskID, attachmentID))
			bodyHTML = &replaced
		}
		stored.Items = append(stored.Items, SupportAttachment{ID: attachmentID, Name: attachment.Name,
			MediaType: mediaTypes[index], Size: uint64(len(attachment.Bytes)), Inline: inline[index]})
	}
	// An inline image that was not stored (storage quota) loses its source.
	if bodyHTML != nil {
		replaced := *bodyHTML
		for index := range email.Attachments {
			replaced = strings.ReplaceAll(replaced, placeholder(index), "")
		}
		bodyHTML = &replaced
	}
	attachmentsJSON, err := json.Marshal(stored)
	if err != nil {
		return SupportReceived{}, ErrConflict
	}
	var inReplyTo *string
	if len(email.InReplyTo) > 0 {
		inReplyTo = &email.InReplyTo[0]
	}
	messageID := id.New()
	if _, err := tx.ExecContext(ctx, "INSERT INTO support_messages (id, workspace_id, task_id, mailbox_id, direction, "+
		"author_id, from_address, from_name, to_addresses, cc_addresses, subject, message_id, in_reply_to, "+
		"references_header, body_text, body_html, attachments_json, unverified, send_state, created_at) "+
		"VALUES ($1, $2, $3, $4, 'in', NULL, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, NULL, $17)",
		messageID, target.WorkspaceID, received.TaskID, target.MailboxID, requester.Address, requester.Name,
		strings.Join(email.To, ","), strings.Join(email.Cc, ","), email.Subject, email.MessageID, inReplyTo,
		strings.Join(email.References, " "), email.Text, bodyHTML, string(attachmentsJSON),
		boolFlag(email.UnverifiedFor(target.Address)), now); err != nil {
		return SupportReceived{}, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE support_mailboxes SET last_received_at = $1 WHERE id = $2", now,
		target.MailboxID); err != nil {
		return SupportReceived{}, err
	}
	if err := notifySupportPeople(ctx, tx, target.WorkspaceID, received.TaskID, messageID, requester.Address, now); err != nil {
		return SupportReceived{}, err
	}
	if err := recordMessageEvent(ctx, tx, target.WorkspaceID, nil, "support_message.received", messageID,
		received.TaskID, requestID, now); err != nil {
		return SupportReceived{}, err
	}
	return received, tx.Commit()
}

// assignSupportDefault assigns a new ticket to the mailbox's default assignee, when they can still be assigned.
func assignSupportDefault(ctx context.Context, tx *sql.Tx, target *SupportTarget, taskID, userID id.ID, now timestamp.Millis) error {
	var membershipID string
	err := tx.QueryRowContext(ctx, "SELECT memberships.id FROM memberships JOIN users ON users.id = memberships.user_id "+
		"WHERE memberships.workspace_id = $1 AND memberships.user_id = $2 AND memberships.role <> 'guest' "+
		"AND users.suspended_at IS NULL", target.WorkspaceID, userID).Scan(&membershipID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	sees, err := access.UserSeesProject(ctx, tx, target.ProjectID, userID)
	if err != nil || !sees {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO task_assignees (task_id, membership_id, user_id) VALUES ($1, $2, $3)",
		taskID, membershipID, userID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO task_followers (task_id, user_id, created_at) VALUES ($1, $2, $3) "+
		"ON CONFLICT DO NOTHING", taskID, userID, now)
	return err
}

// SupportTicketOf is the emails of a task the actor sees, with its customer when it is a ticket.
func (s *Store) SupportTicketOf(ctx context.Context, workspaceID, actorID, taskID id.ID) (SupportTicket, error) {
	tx, err := s.db.Transaction(ctx)
	if err != nil {
		return SupportTicket{}, err
	}
	defer tx.Rollback()
	actor, err := access.Require(ctx, tx, workspaceID, actorID)
	if err != nil {
		return SupportTicket{}, err
	}
	scope := access.ScopeOf(actor)
	if _, err := taskInTx(ctx, tx, s.db.Backend(), scope, workspaceID, taskID, false); err != nil {
		return SupportTicket{}, err
	}
	view := SupportTicket{Messages: []SupportMessage{}}
	rows, err := tx.QueryContext(ctx, "SELECT "+messageColumns+" FROM support_messages WHERE workspace_id = $1 "+
		"AND task_id = $2 ORDER BY created_at, id", workspaceID, taskID)
	if err != nil {
		return SupportTicket{}, err
	}
	for rows.Next() {
		message, err := scanSupportMessage(rows.Scan)
		if err != nil {
			rows.Close()
			return SupportTicket{}, err
		}
		view.Messages = append(view.Messages, message)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return SupportTicket{}, err
	}
	var contact SupportContact
	var contactID string
	var mailboxAddress, smtpHost *string
	err = tx.QueryRowContext(ctx, "SELECT support_contacts.id, support_contacts.email, support_contacts.name, "+
		"support_mailboxes.address, support_mailboxes.smtp_host FROM support_tickets "+
		"JOIN support_contacts ON support_contacts.id = support_tickets.contact_id "+
		"LEFT JOIN support_mailboxes ON support_mailboxes.id = support_tickets.mailbox_id "+
		"WHERE support_tickets.task_id = $1 AND support_tickets.workspace_id = $2", taskID, workspaceID).Scan(
		&contactID, &contact.Email, &contact.Name, &mailboxAddress, &smtpHost)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return SupportTicket{}, err
	default:
		if contact.ID, err = parseStoredID(contactID); err != nil {
			return SupportTicket{}, err
		}
		others, err := tx.QueryContext(ctx, fmt.Sprintf("SELECT tasks.id, tasks.project_id, tasks.number, tasks.title, "+
			"tasks.status_id, tasks.created_at, projects.project_key FROM support_tickets "+
			"JOIN tasks ON tasks.id = support_tickets.task_id JOIN projects ON projects.id = tasks.project_id "+
			"WHERE support_tickets.contact_id = $1 AND support_tickets.workspace_id = $2 AND tasks.id <> $3 "+
			"AND tasks.deleted_at IS NULL AND projects.deleted_at IS NULL AND %s ORDER BY tasks.created_at DESC LIMIT %d",
			scope.Project("tasks.project_id"), otherTicketsShown), contactID, workspaceID, taskID)
		if err != nil {
			return SupportTicket{}, err
		}
		info := &SupportTicketInfo{Contact: contact, MailboxAddress: mailboxAddress,
			CanReply: mailboxAddress != nil && smtpHost != nil, OtherTickets: []SupportOtherTicket{}}
		for others.Next() {
			var other SupportOtherTicket
			var number *int64
			var key string
			if err := others.Scan(&other.TaskID, &other.ProjectID, &number, &other.Title, &other.StatusID,
				&other.CreatedAt, &key); err != nil {
				others.Close()
				return SupportTicket{}, err
			}
			n := int64(0)
			if number != nil {
				n = *number
			}
			other.Identifier = fmt.Sprintf("%s-%d", key, n)
			info.OtherTickets = append(info.OtherTickets, other)
		}
		others.Close()
		if err := others.Err(); err != nil {
			return SupportTicket{}, err
		}
		view.Ticket = info
	}
	return view, tx.Commit()
}

// ReplyToSupportTicket queues a reply to the ticket's customer (plain text) and, when the mailbox says so, moves the
// ticket to Pending. The support.send job sends it.
func (s *Store) ReplyToSupportTicket(ctx context.Context, workspaceID, actorID, taskID id.ID, body string, key *[32]byte,
	requestID string, now timestamp.Millis) (SupportMessage, error) {
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > maxReplyChars {
		return SupportMessage{}, Invalid("body")
	}
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return SupportMessage{}, err
	}
	defer tx.Rollback()
	actor, err := access.Require(ctx, tx, workspaceID, actorID)
	if err != nil {
		return SupportMessage{}, err
	}
	task, err := taskInTx(ctx, tx, s.db.Backend(), access.ScopeOf(actor), workspaceID, taskID, false)
	if err != nil {
		return SupportMessage{}, err
	}
	var subject, to, mailbox, address, displayName, projectKey string
	var pending, smtpHost *string
	err = tx.QueryRowContext(ctx, "SELECT support_tickets.subject, support_contacts.email, support_mailboxes.id, "+
		"support_mailboxes.address, support_mailboxes.display_name, support_mailboxes.pending_status_id, "+
		"support_mailboxes.smtp_host, projects.project_key FROM support_tickets "+
		"JOIN support_contacts ON support_contacts.id = support_tickets.contact_id "+
		"JOIN support_mailboxes ON support_mailboxes.id = support_tickets.mailbox_id "+
		"JOIN projects ON projects.id = $3 WHERE support_tickets.task_id = $1 AND support_tickets.workspace_id = $2",
		taskID, workspaceID, task.ProjectID).Scan(&subject, &to, &mailbox, &address, &displayName, &pending, &smtpHost,
		&projectKey)
	if errors.Is(err, sql.ErrNoRows) {
		return SupportMessage{}, ErrConflict
	}
	if err != nil {
		return SupportMessage{}, err
	}
	if smtpHost == nil {
		return SupportMessage{}, ErrConflict
	}
	// A forward with no customer in it made the support address the "customer": a reply to it would loop.
	if !supportmail.ValidAddress(to) || to == address {
		return SupportMessage{}, Invalid("to")
	}
	replySubject := supportmail.ReplySubject(subject, fmt.Sprintf("%s-%d", projectKey, task.Number))
	var inReplyTo *string
	references := ""
	var parent, chain string
	err = tx.QueryRowContext(ctx, "SELECT message_id, references_header FROM support_messages WHERE task_id = $1 "+
		"AND direction = 'in' ORDER BY created_at DESC, id DESC LIMIT 1", taskID).Scan(&parent, &chain)
	switch {
	case err == nil:
		ids := append(strings.Fields(chain), parent)
		if len(ids) > maxReferences {
			ids = ids[len(ids)-maxReferences:]
		}
		inReplyTo, references = &parent, strings.Join(ids, " ")
	case !errors.Is(err, sql.ErrNoRows):
		return SupportMessage{}, err
	}
	mailboxID, err := parseStoredID(mailbox)
	if err != nil {
		return SupportMessage{}, err
	}
	messageID := id.New()
	if _, err := tx.ExecContext(ctx, "INSERT INTO support_messages (id, workspace_id, task_id, mailbox_id, direction, "+
		"author_id, from_address, from_name, to_addresses, cc_addresses, subject, message_id, in_reply_to, "+
		"references_header, body_text, body_html, attachments_json, unverified, send_state, created_at) "+
		"VALUES ($1, $2, $3, $4, 'out', $5, $6, $7, $8, '', $9, $10, $11, $12, $13, NULL, '{}', 0, 'queued', $14)",
		messageID, workspaceID, taskID, mailboxID, actorID, address, displayName, to, replySubject,
		supportmail.MessageID(key, taskID, domainOf(address)), inReplyTo, references, body, now); err != nil {
		return SupportMessage{}, err
	}
	if err := enqueueSupportSend(ctx, tx, workspaceID, messageID, now); err != nil {
		return SupportMessage{}, err
	}
	pendingStatus, err := liveStatus(ctx, tx, task.ProjectID, pending)
	if err != nil {
		return SupportMessage{}, err
	}
	if pendingStatus != nil {
		if err := s.moveTicket(ctx, tx, workspaceID, taskID, *pendingStatus, actorID, nil, requestID, now); err != nil {
			return SupportMessage{}, err
		}
	}
	if err := recordMessageEvent(ctx, tx, workspaceID, &actorID, "support_message.created", messageID, taskID,
		requestID, now); err != nil {
		return SupportMessage{}, err
	}
	message, err := loadSupportMessage(ctx, tx, workspaceID, messageID)
	if err != nil {
		return SupportMessage{}, err
	}
	return message, tx.Commit()
}

// RetrySupportMessage queues a failed reply again.
func (s *Store) RetrySupportMessage(ctx context.Context, workspaceID, actorID, messageID id.ID, requestID string,
	now timestamp.Millis) (SupportMessage, error) {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return SupportMessage{}, err
	}
	defer tx.Rollback()
	actor, err := access.Require(ctx, tx, workspaceID, actorID)
	if err != nil {
		return SupportMessage{}, err
	}
	message, err := loadSupportMessage(ctx, tx, workspaceID, messageID)
	if err != nil {
		return SupportMessage{}, err
	}
	// The task's access decides, as for its other content.
	if _, err := taskInTx(ctx, tx, s.db.Backend(), access.ScopeOf(actor), workspaceID, message.TaskID, false); err != nil {
		return SupportMessage{}, err
	}
	if message.SendState == nil || *message.SendState != "failed" {
		return SupportMessage{}, ErrConflict
	}
	var connected db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM support_messages JOIN support_mailboxes "+
		"ON support_mailboxes.id = support_messages.mailbox_id WHERE support_messages.id = $1 "+
		"AND support_mailboxes.smtp_host IS NOT NULL)", messageID).Scan(&connected); err != nil {
		return SupportMessage{}, err
	}
	if !connected {
		return SupportMessage{}, ErrConflict
	}
	if _, err := tx.ExecContext(ctx, "UPDATE support_messages SET send_state = 'queued', send_error = NULL WHERE id = $1",
		messageID); err != nil {
		return SupportMessage{}, err
	}
	if err := enqueueSupportSend(ctx, tx, workspaceID, messageID, now); err != nil {
		return SupportMessage{}, err
	}
	if err := recordMessageEvent(ctx, tx, workspaceID, &actorID, "support_message.retried", messageID, message.TaskID,
		requestID, now); err != nil {
		return SupportMessage{}, err
	}
	message, err = loadSupportMessage(ctx, tx, workspaceID, messageID)
	if err != nil {
		return SupportMessage{}, err
	}
	return message, tx.Commit()
}

// SupportOutgoingOf is a queued reply with its mailbox's SMTP settings, for the send job; nil once it is no longer
// queued.
func (s *Store) SupportOutgoingOf(ctx context.Context, messageID id.ID) (*SupportOutgoing, error) {
	o := SupportOutgoing{MessageID: messageID}
	var workspace, mailbox string
	var port sql.NullInt64
	err := s.db.Pool().QueryRowContext(ctx, "SELECT m.workspace_id, m.mailbox_id, m.from_address, m.from_name, "+
		"m.to_addresses, m.subject, m.body_text, m.message_id, m.in_reply_to, m.references_header, b.smtp_host, "+
		"b.smtp_port, b.smtp_security, b.smtp_username, b.smtp_password FROM support_messages m "+
		"JOIN support_mailboxes b ON b.id = m.mailbox_id WHERE m.id = $1 AND m.direction = 'out' "+
		"AND m.send_state = 'queued'", messageID).Scan(&workspace, &mailbox, &o.FromAddress, &o.FromName, &o.To,
		&o.Subject, &o.Body, &o.HeaderID, &o.InReplyTo, &o.References, &o.SMTPHost, &port, &o.SMTPSecurity,
		&o.SMTPUsername, &o.SMTPPassword)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if o.WorkspaceID, err = parseStoredID(workspace); err != nil {
		return nil, err
	}
	if o.MailboxID, err = parseStoredID(mailbox); err != nil {
		return nil, err
	}
	if port.Valid && port.Int64 >= 0 && port.Int64 <= 65535 {
		value := uint16(port.Int64)
		o.SMTPPort = &value
	}
	return &o, nil
}

// FinishSupportSend records a send attempt: sendErr nil is sent (assigned: the Message-ID the SMTP server gave the
// reply, when not Orbit's); otherwise failed, and last means no retry follows.
func (s *Store) FinishSupportSend(ctx context.Context, messageID id.ID, assigned *string, sendErr *string, last bool) error {
	now := timestamp.Now()
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var workspace, task string
	err = tx.QueryRowContext(ctx, "SELECT workspace_id, task_id FROM support_messages WHERE id = $1 AND send_state = 'queued'",
		messageID).Scan(&workspace, &task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	workspaceID, err := parseStoredID(workspace)
	if err != nil {
		return err
	}
	taskID, err := parseStoredID(task)
	if err != nil {
		return err
	}
	action := "support_message.sent"
	if sendErr == nil {
		if _, err := tx.ExecContext(ctx, "UPDATE support_messages SET send_state = 'sent', send_error = NULL, sent_at = $1, "+
			"message_id = COALESCE($2, message_id) WHERE id = $3", now, assigned, messageID); err != nil {
			return err
		}
	} else {
		text := *sendErr
		if utf8.RuneCountInString(text) > 500 {
			text = string([]rune(text)[:500])
		}
		state := "queued"
		if last {
			state = "failed"
		}
		if _, err := tx.ExecContext(ctx, "UPDATE support_messages SET send_state = $1, send_error = $2 WHERE id = $3",
			state, text, messageID); err != nil {
			return err
		}
		if !last {
			return tx.Commit()
		}
		action = "support_message.failed"
	}
	if err := recordMessageEvent(ctx, tx, workspaceID, nil, action, messageID, taskID, "job", now); err != nil {
		return err
	}
	return tx.Commit()
}

func loadSupportMessage(ctx context.Context, tx *sql.Tx, workspaceID, messageID id.ID) (SupportMessage, error) {
	message, err := scanSupportMessage(tx.QueryRowContext(ctx, "SELECT "+messageColumns+" FROM support_messages "+
		"WHERE id = $1 AND workspace_id = $2", messageID, workspaceID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return SupportMessage{}, ErrNotFound
	}
	return message, err
}

func enqueueSupportSend(ctx context.Context, tx *sql.Tx, workspaceID, messageID id.ID, now timestamp.Millis) error {
	payload, _ := json.Marshal(map[string]string{"message_id": messageID.String()})
	job := jobs.NewJob(SupportSendKind(), payload, now).WithWorkspace(workspaceID.String())
	if _, err := jobs.EnqueueIn(ctx, tx, job); err != nil {
		return ErrConflict
	}
	return nil
}
