// Package improvements is the fork's "Suggest a change": people send change requests (a bug or an idea, with an
// optional screenshot) from the app, and an agent outside Orbit (on the same host) reads them with
// `orbit improvements list` and reports back with `orbit improvements update` (docs/improvements.md). A member's
// request waits for an installation admin (pending_approval); the agent sees only approved requests and those of
// admins. Each change of the status, note or link tells the author (an inbox item and a push). Orbit only stores
// the requests: it never runs anything from them. The text is untrusted input; clients show it as plain text.
//
// Sending needs the switch in Admin → General (the admin list and the switch also work while it is off). Like the
// agent routes, the routes are not in the OpenAPI contract.
package improvements

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	MaxTextChars     = 4_000
	MaxNoteChars     = 2_000
	MaxLinkChars     = 500
	maxPathChars     = 2_048
	maxRevisionChars = 128
	// WithdrawnNote is the note of a request that an admin withdrew in the app.
	WithdrawnNote = "Withdrawn"
	// cliRequestID is the audit log's request id for changes made with the CLI.
	cliRequestID = "operator-cli"
	// viaCLI is the audit metadata "via" of an approval or decline made with the CLI for an admin (--by).
	viaCLI = "server CLI"
	// MaxScreenshotBytes is the largest screenshot: a PNG, JPEG or WebP (never SVG).
	MaxScreenshotBytes = 5 * 1024 * 1024
	// MaxMemberRequestsPerDay is how many requests a member (not an installation admin) may send in 24 hours, also
	// counting withdrawn ones, so the store cannot be filled with screenshots.
	MaxMemberRequestsPerDay = 20
	dayMillis               = 24 * 60 * 60 * 1000
	// agentActor stands for the agent (the CLI has no Orbit user) in the author's inbox item.
	agentActor = "Orbit"
)

// Status is where a request is. A member's request starts as pending_approval, an admin's as new. An admin approves
// (new) or declines a pending request; the agent sets every other status; an author or an admin can withdraw a
// request the agent has not picked up (it becomes declined, "Withdrawn").
type Status string

const (
	StatusPendingApproval Status = "pending_approval"
	StatusNew             Status = "new"
	StatusBuilding        Status = "building"
	StatusReview          Status = "review"
	StatusLive            Status = "live"
	StatusDeclined        Status = "declined"
)

// ParseStatus is one of the five statuses the agent may set (never pending_approval).
func ParseStatus(value string) (Status, bool) {
	switch status := Status(value); status {
	case StatusNew, StatusBuilding, StatusReview, StatusLive, StatusDeclined:
		return status, true
	}
	return "", false
}

// Category is what kind of change the author asks for.
type Category string

const (
	CategoryBug  Category = "bug"
	CategoryIdea Category = "idea"
)

// ParseCategory: bug or idea; empty is idea (clients built before the category).
func ParseCategory(value string) (Category, error) {
	switch Category(value) {
	case CategoryBug:
		return CategoryBug, nil
	case CategoryIdea, "":
		return CategoryIdea, nil
	}
	return "", &InvalidError{"The category must be bug or idea."}
}

// RequestContext is what the app knew when the request was sent.
type RequestContext struct {
	// The URL path of the page (no query, no host).
	Path string `json:"path"`
	// The window size, WIDTHxHEIGHT in CSS pixels.
	Viewport string `json:"viewport"`
	// The web build's revision (development on a dev server).
	Revision string `json:"revision"`
}

type Author struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Screenshot is a request's image. The app reads it from URL (the author or an installation admin); the agent
// saves it with `orbit improvements screenshot <id> --output <file>`.
type Screenshot struct {
	URL         string `json:"url"`
	ContentType string `json:"content_type"`
	Bytes       int64  `json:"bytes"`
	blobKey     string
}

// Request is one request, as the API and `orbit improvements list --json` show it. Keep this shape stable: scripts
// read it.
type Request struct {
	ID       string   `json:"id"`
	Status   Status   `json:"status"`
	Category Category `json:"category"`
	// Untrusted user input.
	Text    string         `json:"text"`
	Context RequestContext `json:"context"`
	Author  Author         `json:"author"`
	// The agent's short status note.
	Note *string `json:"note"`
	// A branch, commit or address the agent gave.
	Link      *string          `json:"link"`
	CreatedAt timestamp.Millis `json:"created_at"`
	UpdatedAt timestamp.Millis `json:"updated_at"`
	// Nil without a screenshot.
	Screenshot *Screenshot `json:"screenshot"`
	// The workspace the author sent it from (their inbox item goes there); nil when unknown.
	workspaceID *string
	// The agent may see it: an admin's request, or a member's that an admin approved.
	forAgent bool
}

// withdrawn: withdrawn by an admin in the app, not declined by the agent.
func (r Request) withdrawn() bool {
	return r.Status == StatusDeclined && r.Note != nil && *r.Note == WithdrawnNote
}

var (
	ErrNotFound  = errors.New("no request with this id")
	ErrNotNew    = errors.New("only a new request can be withdrawn")
	ErrWithdrawn = errors.New("this request was withdrawn: it cannot change any more")
	// ErrNotPending: only a request that waits for approval can be approved or declined.
	ErrNotPending = errors.New("this request does not wait for approval")
	// ErrTooManyRequests: the member sent MaxMemberRequestsPerDay requests in the last 24 hours.
	ErrTooManyRequests = errors.New("too many requests in 24 hours")
)

// InvalidError is a text, note, link or context that is not valid; the message is for the user.
type InvalidError struct{ Message string }

func (e *InvalidError) Error() string { return e.Message }

// isBidiControl: bidirectional overrides and isolates reorder what a terminal or a reviewer sees.
func isBidiControl(r rune) bool {
	return r >= '‪' && r <= '‮' || r >= '⁦' && r <= '⁩'
}

// cleanText is the text with line breaks as \n, no space around it, no control characters but line breaks and
// tabs, and no bidirectional overrides.
func cleanText(raw string) (string, error) {
	text := strings.TrimFunc(strings.ReplaceAll(raw, "\r\n", "\n"), unicode.IsSpace)
	for _, r := range text {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || isBidiControl(r) {
			return "", &InvalidError{"The text may not contain control characters."}
		}
	}
	return text, nil
}

// CheckedText is the request text as stored: 1 to 4,000 characters.
func CheckedText(raw string) (string, error) {
	text, err := cleanText(raw)
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", &InvalidError{"Describe what should change."}
	}
	if utf8.RuneCountInString(text) > MaxTextChars {
		return "", &InvalidError{"A request may have at most 4,000 characters."}
	}
	return text, nil
}

// checkedOptional is a note or link as stored: nil when empty, else at most max characters.
func checkedOptional(raw string, maxChars int, tooLong string) (*string, error) {
	text, err := cleanText(raw)
	if err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(text) > maxChars {
		return nil, &InvalidError{tooLong}
	}
	if text == "" {
		return nil, nil
	}
	return &text, nil
}

func CheckedNote(raw string) (*string, error) {
	return checkedOptional(raw, MaxNoteChars, "A note may have at most 2,000 characters.")
}

func CheckedLink(raw string) (*string, error) {
	link, err := checkedOptional(raw, MaxLinkChars, "A link may have at most 500 characters.")
	if err != nil {
		return nil, err
	}
	if link != nil && strings.Contains(*link, "\n") {
		return nil, &InvalidError{"A link is one line."}
	}
	return link, nil
}

func asciiDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// CheckedContext: the path is an absolute path, the viewport WIDTHxHEIGHT, the revision a short token.
func CheckedContext(context RequestContext) (RequestContext, error) {
	pathOK := strings.HasPrefix(context.Path, "/") && utf8.RuneCountInString(context.Path) <= maxPathChars &&
		!strings.ContainsFunc(context.Path, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
	viewportOK := false
	if width, height, found := strings.Cut(context.Viewport, "x"); found {
		viewportOK = true
		for _, side := range []string{width, height} {
			if len(side) < 1 || len(side) > 5 || !asciiDigits(side) {
				viewportOK = false
			}
		}
	}
	revisionOK := len(context.Revision) >= 1 && len(context.Revision) <= maxRevisionChars
	for i := 0; i < len(context.Revision); i++ {
		b := context.Revision[i]
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '.' || b == '-' || b == '_') {
			revisionOK = false
		}
	}
	if pathOK && viewportOK && revisionOK {
		return context, nil
	}
	return RequestContext{}, &InvalidError{"The page context is not valid."}
}

const selectRequests = "SELECT improvement_requests.id, improvement_requests.status, improvement_requests.body, " +
	"improvement_requests.context_path, improvement_requests.context_viewport, " +
	"improvement_requests.context_revision, improvement_requests.status_note, improvement_requests.link, " +
	"improvement_requests.created_at, improvement_requests.updated_at, users.id AS author_id, " +
	"users.display_name AS author_name, users.email AS author_email, improvement_requests.category, " +
	"improvement_requests.workspace_id, " +
	"CASE WHEN improvement_requests.needs_approval = 0 OR improvement_requests.approved_at IS NOT NULL " +
	"THEN 1 ELSE 0 END AS for_agent, " +
	"improvement_screenshots.mime_type, improvement_screenshots.byte_size, attachment_blobs.storage_key " +
	"FROM improvement_requests JOIN users ON users.id = improvement_requests.author_id " +
	"LEFT JOIN improvement_screenshots ON improvement_screenshots.request_id = improvement_requests.id " +
	"LEFT JOIN attachment_blobs ON attachment_blobs.id = improvement_screenshots.blob_id "

// forAgentSQL: the requests the agent sees (an admin's, or a member's that an admin approved).
const forAgentSQL = "(improvement_requests.needs_approval = 0 OR improvement_requests.approved_at IS NOT NULL)"

func scanRequest(scan func(...any) error) (Request, error) {
	var (
		r                    Request
		status, category     string
		createdAt, updatedAt int64
		forAgent             int64
		mimeType, blobKey    *string
		byteSize             *int64
	)
	if err := scan(&r.ID, &status, &r.Text, &r.Context.Path, &r.Context.Viewport, &r.Context.Revision, &r.Note,
		&r.Link, &createdAt, &updatedAt, &r.Author.ID, &r.Author.Name, &r.Author.Email, &category, &r.workspaceID,
		&forAgent, &mimeType, &byteSize, &blobKey); err != nil {
		return Request{}, err
	}
	// The CHECKs of the columns allow only these.
	parsed := Status(status)
	if _, ok := ParseStatus(status); !ok && parsed != StatusPendingApproval {
		parsed = StatusNew
	}
	r.Status, r.CreatedAt, r.UpdatedAt = parsed, timestamp.Millis(createdAt), timestamp.Millis(updatedAt)
	r.Category, _ = ParseCategory(category)
	r.forAgent = forAgent == 1
	if mimeType != nil && byteSize != nil && blobKey != nil {
		r.Screenshot = &Screenshot{URL: "/api/v1/improvements/" + r.ID + "/screenshot", ContentType: *mimeType,
			Bytes: *byteSize, blobKey: *blobKey}
	}
	return r, nil
}

// Enabled is whether admins may send requests (Admin → General).
func Enabled(ctx context.Context, database *db.Database) (bool, error) {
	var flag int64
	err := database.Pool().QueryRowContext(ctx, "SELECT improvement_requests_enabled FROM instance_settings WHERE id = 1").
		Scan(&flag)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return flag == 1, err
}

func SetEnabled(ctx context.Context, database *db.Database, actorID id.ID, enabled bool, requestID string) error {
	now := timestamp.Now()
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE instance_settings SET improvement_requests_enabled = $1, updated_at = $2 "+
		"WHERE id = 1", db.Flag(enabled), now); err != nil {
		return err
	}
	if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &actorID, Action: "instance.improvements_changed",
		Outcome: audit.Success, ResourceType: "installation", RequestID: requestID,
		Metadata: map[string]any{"enabled": enabled}, Now: now}); err != nil {
		return err
	}
	return tx.Commit()
}

// Filter picks requests for List.
type Filter struct {
	// Only those with this status.
	Status *Status
	// Only the requests the agent sees (`orbit improvements list`).
	ForAgent bool
	// Only this author's requests (My suggestions).
	Author *id.ID
	// With ForAgent: also the requests that wait for approval (`list --pending`).
	Pending bool
}

// List is the requests of the filter, newest first.
func List(ctx context.Context, database *db.Database, filter Filter) ([]Request, error) {
	query := db.NewSqlBuilder(selectRequests + "WHERE 1 = 1")
	if filter.Status != nil {
		query.Push(" AND improvement_requests.status = ").PushBind(string(*filter.Status))
	}
	if filter.ForAgent && filter.Pending {
		query.Push(" AND (" + forAgentSQL + " OR improvement_requests.status = 'pending_approval')")
	} else if filter.ForAgent {
		query.Push(" AND " + forAgentSQL)
	}
	if filter.Author != nil {
		query.Push(" AND improvement_requests.author_id = ").PushBind(filter.Author.String())
	}
	query.Push(" ORDER BY improvement_requests.created_at DESC, improvement_requests.id DESC")
	rows, err := database.Pool().QueryContext(ctx, query.SQL(), query.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	requests := []Request{}
	for rows.Next() {
		request, err := scanRequest(rows.Scan)
		if err != nil {
			return nil, err
		}
		requests = append(requests, request)
	}
	return requests, rows.Err()
}

func find(ctx context.Context, q db.Querier, requestID string) (*Request, error) {
	request, err := scanRequest(q.QueryRowContext(ctx, selectRequests+"WHERE improvement_requests.id = $1", requestID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &request, nil
}

// optionalID is the request id as an audit resource id, when it is one.
func optionalID(text string) *id.ID {
	parsed, err := id.Parse(text)
	if err != nil {
		return nil
	}
	return &parsed
}

// NewRequest is a checked request to store.
type NewRequest struct {
	Author   id.ID
	Text     string
	Context  RequestContext
	Category Category
	// The workspace the author sent it from, when they are a member of it.
	WorkspaceID *id.ID
	// A member's request: it waits for an installation admin.
	NeedsApproval bool
}

// PreparedScreenshot is a screenshot whose blob is in the store already (PrepareScreenshot); Create references it.
type PreparedScreenshot struct {
	finalization *files.UploadFinalization
	prepared     *files.PreparedBlob
	mimeType     string
	size         int64
}

// CheckedScreenshot is the image's type: PNG, JPEG or WebP by its first bytes, at most MaxScreenshotBytes. SVG and
// every other type are refused.
func CheckedScreenshot(image []byte) (string, error) {
	if len(image) == 0 {
		return "", &InvalidError{"The screenshot is empty."}
	}
	if len(image) > MaxScreenshotBytes {
		return "", &InvalidError{"A screenshot may have at most 5 MB."}
	}
	mimeType := identity.AvatarMimeType(image)
	if mimeType == "" {
		return "", &InvalidError{"A screenshot must be a PNG, JPEG or WebP image."}
	}
	return mimeType, nil
}

// PrepareScreenshot writes a checked image to the file store (before the write transaction: the store can be
// slow). Close it after Create; an unused one is reclaimed by reconcile.
func PrepareScreenshot(ctx context.Context, uploads *files.UploadService, authorID id.ID, mimeType string,
	image []byte) (*PreparedScreenshot, error) {
	finalization, err := uploads.BeginFinalization(ctx)
	if err != nil {
		return nil, err
	}
	// Grouped under the author, like a profile picture: no workspace's storage quota.
	prepared, err := finalization.PrepareUnmeteredBytes(ctx, authorID, image)
	if err != nil {
		finalization.Close()
		return nil, err
	}
	return &PreparedScreenshot{finalization: finalization, prepared: prepared, mimeType: mimeType,
		size: int64(len(image))}, nil
}

// Close releases the store's operation lock.
func (p *PreparedScreenshot) Close() {
	if p != nil {
		p.finalization.Close()
	}
}

// Create stores a new request; screenshot may be nil. The text and context must be checked already.
func Create(ctx context.Context, database *db.Database, request NewRequest, screenshot *PreparedScreenshot,
	requestID string) (Request, error) {
	now := timestamp.Now()
	newID := id.New()
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		if screenshot != nil {
			screenshot.finalization.Abandon(ctx, screenshot.prepared)
		}
		return Request{}, err
	}
	defer tx.Rollback()
	status := StatusNew
	if request.NeedsApproval {
		status = StatusPendingApproval
		var recent int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM improvement_requests WHERE author_id = $1 "+
			"AND created_at > $2", request.Author, int64(now)-dayMillis).Scan(&recent); err != nil {
			return Request{}, err
		}
		if recent >= MaxMemberRequestsPerDay {
			if screenshot != nil {
				screenshot.finalization.Abandon(ctx, screenshot.prepared)
			}
			return Request{}, ErrTooManyRequests
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO improvement_requests (id, author_id, body, context_path, "+
		"context_viewport, context_revision, status, created_at, updated_at, category, workspace_id, needs_approval) "+
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8, $9, $10, $11)",
		newID, request.Author, request.Text, request.Context.Path, request.Context.Viewport, request.Context.Revision,
		string(status), now, string(request.Category), request.WorkspaceID, db.Flag(request.NeedsApproval)); err != nil {
		return Request{}, err
	}
	if screenshot != nil {
		blob, err := screenshot.finalization.FinalizeBytesInTransaction(ctx, tx, screenshot.prepared)
		if err != nil {
			return Request{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO improvement_screenshots (request_id, mime_type, blob_id, "+
			"byte_size, created_at) VALUES ($1, $2, $3, $4, $5)", newID, screenshot.mimeType, blob.ID,
			screenshot.size, now); err != nil {
			return Request{}, err
		}
	}
	// Never the text: it is untrusted and can be long.
	if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &request.Author, Action: "improvement.created",
		Outcome: audit.Success, ResourceType: "improvement_request", ResourceID: &newID, RequestID: requestID,
		Metadata: map[string]any{"category": request.Category, "status": status, "screenshot": screenshot != nil},
		Now:      now}); err != nil {
		return Request{}, err
	}
	created, err := find(ctx, tx, newID.String())
	if err != nil {
		return Request{}, err
	}
	if created == nil {
		return Request{}, sql.ErrNoRows
	}
	var reviewers []review
	if status == StatusPendingApproval {
		if reviewers, err = notifyReviewers(ctx, tx, *created, now); err != nil {
			return Request{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Request{}, err
	}
	for _, r := range reviewers {
		live.Of(database).Signal(r.workspace, live.Users(r.user), "inbox", map[string]any{"type": "changed"})
	}
	return *created, nil
}

// review is an installation admin's inbox item about a request to approve, and its workspace.
type review struct{ user, workspace id.ID }

// notifyReviewers tells every installation admin that a member's request waits for approval: an inbox item (kind
// improvement_status, the author as actor) and its push, "<name> suggested: <first line>", opening Feedback & fixes
// at the request. Each item goes to the workspace the request was sent from while the admin is a member of it, else
// to the admin's oldest workspace; an admin with no workspace gets none.
func notifyReviewers(ctx context.Context, tx *sql.Tx, request Request, now timestamp.Millis) ([]review, error) {
	rows, err := tx.QueryContext(ctx, "SELECT u.id, (SELECT m.workspace_id FROM memberships m "+
		"JOIN workspaces w ON w.id = m.workspace_id AND w.deleted_at IS NULL WHERE m.user_id = u.id "+
		"ORDER BY CASE WHEN m.workspace_id = $1 THEN 0 ELSE 1 END, m.created_at, m.workspace_id LIMIT 1) AS workspace_id "+
		"FROM users u WHERE u.installation_admin = 1 AND u.suspended_at IS NULL AND u.id <> $2 ORDER BY u.id",
		request.workspaceID, request.Author.ID)
	if err != nil {
		return nil, err
	}
	var reviewers []review
	for rows.Next() {
		var userText string
		var workspaceText *string
		if err := rows.Scan(&userText, &workspaceText); err != nil {
			rows.Close()
			return nil, err
		}
		if workspaceText == nil {
			continue
		}
		user, userErr := id.Parse(userText)
		workspace, workspaceErr := id.Parse(*workspaceText)
		if userErr == nil && workspaceErr == nil {
			reviewers = append(reviewers, review{user: user, workspace: workspace})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, r := range reviewers {
		if _, err := tx.ExecContext(ctx, "INSERT INTO notifications (id, workspace_id, recipient_user_id, "+
			"actor_user_id, kind, improvement_request_id, dedupe_key, created_at) "+
			"VALUES ($1, $2, $3, $4, 'improvement_status', $5, $6, $7) ON CONFLICT (dedupe_key) DO NOTHING",
			id.New(), r.workspace, r.user, request.Author.ID, request.ID,
			"improvement_review:"+request.ID+":"+r.user.String(), now); err != nil {
			return nil, err
		}
	}
	return reviewers, nil
}

// PendingCount is how many members' requests wait for approval.
func PendingCount(ctx context.Context, database *db.Database) (int64, error) {
	var count int64
	err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM improvement_requests "+
		"WHERE status = 'pending_approval'").Scan(&count)
	return count, err
}

// change is one status change of a request, done in its own write transaction. apply checks the current request
// and sets the new values; the author is told when the status, note or link changed and they did not do it.
type change struct {
	action  string
	actorID *id.ID
	apply   func(current Request) (Status, *string, *string, error)
	// approve sets approved_at on a member's request that has none.
	approve bool
	// via is the audit metadata "via" (the CLI acting for an admin); empty in the app.
	via string
}

func (c change) run(ctx context.Context, database *db.Database, requestID, auditRequestID string) (Request, error) {
	now := timestamp.Now()
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return Request{}, err
	}
	defer tx.Rollback()
	current, err := find(ctx, tx, requestID)
	if err != nil {
		return Request{}, err
	}
	if current == nil {
		return Request{}, ErrNotFound
	}
	status, note, link, err := c.apply(*current)
	if err != nil {
		return Request{}, err
	}
	update := "UPDATE improvement_requests SET status = $1, status_note = $2, link = $3, updated_at = $4"
	if c.approve {
		update += ", approved_at = CASE WHEN needs_approval = 1 AND approved_at IS NULL THEN $4 ELSE approved_at END"
	}
	// The status it was read with: a parallel change makes this one a no-op (checked below).
	if _, err := tx.ExecContext(ctx, update+" WHERE id = $5 AND status = $6", string(status), note, link, now,
		requestID, string(current.Status)); err != nil {
		return Request{}, err
	}
	metadata := map[string]any{"from": current.Status, "to": status}
	if c.via != "" {
		metadata["via"] = c.via
	}
	actions := []string{c.action}
	// `update --approve` of a pending request is an approval too.
	if c.approve && current.Status == StatusPendingApproval && c.action != "improvement.approved" {
		actions = []string{"improvement.approved", c.action}
	}
	for _, action := range actions {
		if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: c.actorID, Action: action,
			Outcome: audit.Success, ResourceType: "improvement_request", ResourceID: optionalID(requestID),
			RequestID: auditRequestID, Metadata: metadata, Now: now}); err != nil {
			return Request{}, err
		}
	}
	// Once a request no longer waits, the admins' items about it are done: they show as read.
	if current.Status == StatusPendingApproval && status != StatusPendingApproval {
		if _, err := tx.ExecContext(ctx, "UPDATE notifications SET read_at = $1 WHERE improvement_request_id = $2 "+
			"AND recipient_user_id <> $3 AND read_at IS NULL", now, requestID, current.Author.ID); err != nil {
			return Request{}, err
		}
	}
	changed := status != current.Status || !sameText(note, current.Note) || !sameText(link, current.Link)
	var notified *id.ID
	if changed && (c.actorID == nil || c.actorID.String() != current.Author.ID) {
		if notified, err = notifyAuthor(ctx, tx, *current, c.actorID, now); err != nil {
			return Request{}, err
		}
	}
	updated, err := find(ctx, tx, requestID)
	if err != nil {
		return Request{}, err
	}
	if updated == nil || updated.Status != status {
		return Request{}, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return Request{}, err
	}
	if notified != nil {
		if author, err := id.Parse(current.Author.ID); err == nil {
			live.Of(database).Signal(*notified, live.Users(author), "inbox", map[string]any{"type": "changed"})
		}
	}
	return *updated, nil
}

func sameText(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// notifyAuthor writes the author's inbox item of the request: one item for each request, moved up, unread and
// pushed again by each change (the push reads the status and note then). It goes to the workspace the request was
// sent from while the author is a member of it, else to their oldest workspace; none when they have none. It
// returns the workspace.
func notifyAuthor(ctx context.Context, tx *sql.Tx, request Request, actorID *id.ID, now timestamp.Millis) (*id.ID,
	error) {
	var workspace string
	err := tx.QueryRowContext(ctx, "SELECT m.workspace_id FROM memberships m "+
		"JOIN workspaces w ON w.id = m.workspace_id AND w.deleted_at IS NULL WHERE m.user_id = $1 "+
		"ORDER BY CASE WHEN m.workspace_id = $2 THEN 0 ELSE 1 END, m.created_at, m.workspace_id LIMIT 1",
		request.Author.ID, request.workspaceID).Scan(&workspace)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	workspaceID, err := id.Parse(workspace)
	if err != nil {
		return nil, err
	}
	var actorUser, actorLogin *string
	if actorID != nil {
		text := actorID.String()
		actorUser = &text
	} else {
		login := agentActor
		actorLogin = &login
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_user_id, "+
		"actor_github_login, kind, improvement_request_id, dedupe_key, created_at) "+
		"VALUES ($1, $2, $3, $4, $5, 'improvement_status', $6, $7, $8) "+
		"ON CONFLICT (dedupe_key) DO UPDATE SET actor_user_id = excluded.actor_user_id, "+
		"actor_github_login = excluded.actor_github_login, created_at = excluded.created_at, read_at = NULL, "+
		"pushed_at = NULL",
		id.New(), workspaceID, request.Author.ID, actorUser, actorLogin, request.ID,
		"improvement_status:"+request.ID, now); err != nil {
		return nil, err
	}
	return &workspaceID, nil
}

// Update sets the status (the agent, through the CLI). note and link, when given, replace the stored ones (an empty
// value clears them); when not given they stay. A request that waits for approval, or that an admin declined
// before approval, is not the agent's: it answers like an unknown one, unless approve is set (`update --approve`)
// and it waits: then it is approved in the same change. actorID is the admin the CLI acts for (--by), else nil.
func Update(ctx context.Context, database *db.Database, actorID *id.ID, requestID string, status Status,
	note, link **string, approve bool, auditRequestID string) (Request, error) {
	return change{action: "improvement.status_changed", actorID: actorID, approve: approve, via: viaFor(actorID),
		apply: func(current Request) (Status, *string, *string, error) {
			if !current.forAgent && !(approve && current.Status == StatusPendingApproval) {
				return "", nil, nil, ErrNotFound
			}
			// An agent working from an older list must not bring back what an admin took back.
			if current.withdrawn() {
				return "", nil, nil, ErrWithdrawn
			}
			newNote, newLink := current.Note, current.Link
			if note != nil {
				newNote = *note
			}
			if link != nil {
				newLink = *link
			}
			return status, newNote, newLink, nil
		}}.run(ctx, database, requestID, auditRequestID)
}

// Approve: an installation admin lets a member's request through to the agent (pending_approval → new).
func Approve(ctx context.Context, database *db.Database, actorID id.ID, requestID, auditRequestID string) (Request,
	error) {
	return approval(&actorID, nil, "").run(ctx, database, requestID, auditRequestID)
}

// approval approves a pending request; note, when given, replaces the stored one. via is set for the CLI.
func approval(actorID *id.ID, note **string, via string) change {
	return change{action: "improvement.approved", actorID: actorID, approve: true, via: via,
		apply: func(current Request) (Status, *string, *string, error) {
			if current.Status != StatusPendingApproval {
				return "", nil, nil, ErrNotPending
			}
			newNote := current.Note
			if note != nil {
				newNote = *note
			}
			return StatusNew, newNote, current.Link, nil
		}}
}

// Decline: an installation admin refuses a member's request (pending_approval → declined), with an optional note
// for the author. The agent never sees it.
func Decline(ctx context.Context, database *db.Database, actorID id.ID, requestID string, note *string,
	auditRequestID string) (Request, error) {
	return refusal(&actorID, note, "").run(ctx, database, requestID, auditRequestID)
}

func refusal(actorID *id.ID, note *string, via string) change {
	return change{action: "improvement.declined", actorID: actorID, via: via,
		apply: func(current Request) (Status, *string, *string, error) {
			if current.Status != StatusPendingApproval {
				return "", nil, nil, ErrNotPending
			}
			return StatusDeclined, note, current.Link, nil
		}}
}

// viaFor is the audit "via" of a CLI change: "server CLI" when it acts for an admin (--by).
func viaFor(actorID *id.ID) string {
	if actorID == nil {
		return ""
	}
	return viaCLI
}

// ErrNoAdmin: the --by of the CLI is no installation admin (or is suspended).
var ErrNoAdmin = errors.New("--by is no installation admin: give the user id or email of an installation admin")

// findAdmin is the installation admin with this user id or email (case-insensitive), not suspended.
func findAdmin(ctx context.Context, database *db.Database, idOrEmail string) (id.ID, error) {
	var text string
	err := database.Pool().QueryRowContext(ctx, "SELECT id FROM users WHERE (id = $1 OR lower(email) = lower($1)) "+
		"AND installation_admin = 1 AND suspended_at IS NULL ORDER BY id LIMIT 1", strings.TrimSpace(idOrEmail)).
		Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return id.ID{}, ErrNoAdmin
	}
	if err != nil {
		return id.ID{}, err
	}
	return id.Parse(text)
}

// Withdraw takes back a request the agent has not picked up: it becomes declined, "Withdrawn". The author may
// withdraw their own pending or new request; an installation admin (admin) any new one.
func Withdraw(ctx context.Context, database *db.Database, actorID id.ID, admin bool, requestID,
	auditRequestID string) (Request, error) {
	note := WithdrawnNote
	return change{action: "improvement.withdrawn", actorID: &actorID,
		apply: func(current Request) (Status, *string, *string, error) {
			own := current.Author.ID == actorID.String()
			if !own && !admin {
				return "", nil, nil, ErrNotFound
			}
			if current.Status != StatusNew && !(own && current.Status == StatusPendingApproval) {
				return "", nil, nil, ErrNotNew
			}
			return StatusDeclined, &note, current.Link, nil
		}}.run(ctx, database, requestID, auditRequestID)
}

// Find is one request; nil when there is none.
func Find(ctx context.Context, database *db.Database, requestID string) (*Request, error) {
	return find(ctx, database.Pool(), requestID)
}

// summary is one line of `orbit improvements list`.
func summary(r Request) string {
	firstLine, _, _ := strings.Cut(r.Text, "\n")
	start := firstLine
	if utf8.RuneCountInString(start) > 80 {
		start = string([]rune(start)[:80])
	}
	if len(start) < len(r.Text) {
		start += "…"
	}
	screenshot := ""
	if r.Screenshot != nil {
		screenshot = "  [screenshot]"
	}
	return fmt.Sprintf("%s  %-8s  %-4s  %s  %s%s", r.ID, string(r.Status), string(r.Category), r.Author.Email, start,
		screenshot)
}
