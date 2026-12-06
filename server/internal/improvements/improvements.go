// Package improvements is the fork's "Suggest a change" (apps/server/src/improvements.rs): installation admins
// send change requests from the app, and an agent outside Orbit (on the same host) reads them with
// `orbit improvements list` and reports back with `orbit improvements update` (docs/improvements.md). Orbit only
// stores the requests: it never runs anything from them. The text is untrusted input; clients show it as plain
// text.
//
// The routes are for installation admins only and only while the switch in Admin → General is on (the list and the
// switch also work while it is off). Like the agent routes, they are not in the OpenAPI contract.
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
	"github.com/coollabsio/orbit/server/internal/platform/db"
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
)

// Status is where a request is. The agent sets every status but new; an admin can only withdraw a new request (it
// becomes declined).
type Status string

const (
	StatusNew      Status = "new"
	StatusBuilding Status = "building"
	StatusReview   Status = "review"
	StatusLive     Status = "live"
	StatusDeclined Status = "declined"
)

// ParseStatus is one of the five statuses of the column's CHECK.
func ParseStatus(value string) (Status, bool) {
	switch status := Status(value); status {
	case StatusNew, StatusBuilding, StatusReview, StatusLive, StatusDeclined:
		return status, true
	}
	return "", false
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

// Request is one request, as the API and `orbit improvements list --json` show it. Keep this shape stable: scripts
// read it.
type Request struct {
	ID     string `json:"id"`
	Status Status `json:"status"`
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
}

// withdrawn: withdrawn by an admin in the app, not declined by the agent.
func (r Request) withdrawn() bool {
	return r.Status == StatusDeclined && r.Note != nil && *r.Note == WithdrawnNote
}

var (
	ErrNotFound  = errors.New("no request with this id")
	ErrNotNew    = errors.New("only a new request can be withdrawn")
	ErrWithdrawn = errors.New("an admin withdrew this request: it cannot change any more")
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
	"users.display_name AS author_name, users.email AS author_email " +
	"FROM improvement_requests JOIN users ON users.id = improvement_requests.author_id "

func scanRequest(scan func(...any) error) (Request, error) {
	var (
		r                    Request
		status               string
		createdAt, updatedAt int64
	)
	if err := scan(&r.ID, &status, &r.Text, &r.Context.Path, &r.Context.Viewport, &r.Context.Revision, &r.Note,
		&r.Link, &createdAt, &updatedAt, &r.Author.ID, &r.Author.Name, &r.Author.Email); err != nil {
		return Request{}, err
	}
	// The CHECK of the column allows only these.
	parsed, ok := ParseStatus(status)
	if !ok {
		parsed = StatusNew
	}
	r.Status, r.CreatedAt, r.UpdatedAt = parsed, timestamp.Millis(createdAt), timestamp.Millis(updatedAt)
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

// List is every request, newest first; only those with status when it is set.
func List(ctx context.Context, database *db.Database, status *Status) ([]Request, error) {
	query, args := selectRequests, []any{}
	if status != nil {
		query += "WHERE improvement_requests.status = $1 "
		args = append(args, string(*status))
	}
	rows, err := database.Pool().QueryContext(ctx, query+
		"ORDER BY improvement_requests.created_at DESC, improvement_requests.id DESC", args...)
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

// Create stores a new request of authorID. The text and context must be checked already.
func Create(ctx context.Context, database *db.Database, authorID id.ID, text string, context RequestContext,
	requestID string) (Request, error) {
	now := timestamp.Now()
	newID := id.New()
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return Request{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO improvement_requests (id, author_id, body, context_path, "+
		"context_viewport, context_revision, status, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $4, $5, $6, 'new', $7, $7)",
		newID, authorID, text, context.Path, context.Viewport, context.Revision, now); err != nil {
		return Request{}, err
	}
	// Never the text: it is untrusted and can be long.
	if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &authorID, Action: "improvement.created",
		Outcome: audit.Success, ResourceType: "improvement_request", ResourceID: &newID, RequestID: requestID,
		Metadata: map[string]any{}, Now: now}); err != nil {
		return Request{}, err
	}
	created, err := find(ctx, tx, newID.String())
	if err != nil {
		return Request{}, err
	}
	if created == nil {
		return Request{}, sql.ErrNoRows
	}
	return *created, tx.Commit()
}

// Update sets the status (the agent, through the CLI). note and link, when given, replace the stored ones (an empty
// value clears them); when not given they stay.
func Update(ctx context.Context, database *db.Database, actorID *id.ID, requestID string, status Status,
	note, link **string, auditRequestID string) (Request, error) {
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
	// An agent working from an older list must not bring back what an admin took back.
	if current.withdrawn() {
		return Request{}, ErrWithdrawn
	}
	newNote, newLink := current.Note, current.Link
	if note != nil {
		newNote = *note
	}
	if link != nil {
		newLink = *link
	}
	if _, err := tx.ExecContext(ctx, "UPDATE improvement_requests SET status = $1, status_note = $2, link = $3, "+
		"updated_at = $4 WHERE id = $5", string(status), newNote, newLink, now, requestID); err != nil {
		return Request{}, err
	}
	if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: actorID, Action: "improvement.status_changed",
		Outcome: audit.Success, ResourceType: "improvement_request", ResourceID: optionalID(requestID),
		RequestID: auditRequestID, Metadata: map[string]any{"from": current.Status, "to": status}, Now: now}); err != nil {
		return Request{}, err
	}
	updated, err := find(ctx, tx, requestID)
	if err != nil {
		return Request{}, err
	}
	if updated == nil {
		return Request{}, ErrNotFound
	}
	return *updated, tx.Commit()
}

// Withdraw: an admin takes back a request the agent has not picked up: it becomes declined, "Withdrawn".
func Withdraw(ctx context.Context, database *db.Database, actorID id.ID, requestID, auditRequestID string) (Request,
	error) {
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
	if current.Status != StatusNew {
		return Request{}, ErrNotNew
	}
	if _, err := tx.ExecContext(ctx, "UPDATE improvement_requests SET status = 'declined', status_note = $1, "+
		"updated_at = $2 WHERE id = $3 AND status = 'new'", WithdrawnNote, now, requestID); err != nil {
		return Request{}, err
	}
	if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &actorID, Action: "improvement.withdrawn",
		Outcome: audit.Success, ResourceType: "improvement_request", ResourceID: optionalID(requestID),
		RequestID: auditRequestID, Metadata: map[string]any{}, Now: now}); err != nil {
		return Request{}, err
	}
	updated, err := find(ctx, tx, requestID)
	if err != nil {
		return Request{}, err
	}
	if updated == nil {
		return Request{}, ErrNotFound
	}
	return *updated, tx.Commit()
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
	return fmt.Sprintf("%s  %-8s  %s  %s", r.ID, string(r.Status), r.Author.Email, start)
}
