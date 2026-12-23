package improvements

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
)

type routes struct {
	db       *db.Database
	auth     *session.Authenticator
	identity *identity.Store
	uploads  *files.UploadService
}

// Register adds the routes of "Suggest a change": /admin/improvements for installation admins, /improvements for
// everyone who may send (an installation admin, or a member of a workspace).
func Register(r *httpx.Router, database *db.Database, auth *session.Authenticator, uploads *files.UploadService) {
	h := &routes{db: database, auth: auth, identity: identity.NewStore(database), uploads: uploads}
	r.HandleUndocumented("GET /api/v1/admin/improvements", h.list)
	r.HandleUndocumented("POST /api/v1/admin/improvements", h.create)
	r.HandleUndocumented("GET /api/v1/admin/improvements/settings", h.readSettings)
	r.HandleUndocumented("PUT /api/v1/admin/improvements/settings", h.saveSettings)
	r.HandleUndocumented("POST /api/v1/admin/improvements/{id}/withdraw", h.withdraw)
	r.HandleUndocumented("POST /api/v1/admin/improvements/{id}/approve", h.approve)
	r.HandleUndocumented("POST /api/v1/admin/improvements/{id}/decline", h.decline)
	r.HandleUndocumented("GET /api/v1/improvements/settings", h.readSenderSettings)
	r.HandleUndocumented("GET /api/v1/improvements/mine", h.mine)
	r.HandleUndocumented("POST /api/v1/improvements", h.create)
	r.HandleUndocumented("POST /api/v1/improvements/{id}/withdraw", h.withdraw)
	r.HandleUndocumented("GET /api/v1/improvements/{id}/screenshot", h.screenshot)
}

// problem is the route's problem: its title is the status's reason phrase.
func problem(status int, code, detail string) *httpx.Error {
	return httpx.NewError(status, code, http.StatusText(status), detail)
}

func unavailable(err error) *httpx.Error {
	slog.Warn("improvement requests", "error", err)
	return problem(http.StatusServiceUnavailable, "unavailable", "Try again in a moment.")
}

func notFound() *httpx.Error {
	return problem(http.StatusNotFound, "improvement_not_found", "This request does not exist.")
}

// caller is the signed-in person and what they may do here.
type caller struct {
	userID id.ID
	admin  bool
	// maySend: an installation admin, or a member (not only a guest) of a live workspace.
	maySend bool
}

func (h *routes) caller(c *httpx.Ctx) (caller, error) {
	s, err := h.auth.Require(c)
	if err != nil {
		return caller{}, err
	}
	admin, err := h.identity.IsInstallationAdmin(c.Context(), s.User.ID)
	if err != nil {
		return caller{}, unavailable(err)
	}
	result := caller{userID: s.User.ID, admin: admin, maySend: admin}
	if !admin {
		var member int64
		if err := h.db.Pool().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM memberships m "+
			"JOIN workspaces w ON w.id = m.workspace_id AND w.deleted_at IS NULL "+
			"WHERE m.user_id = $1 AND m.role <> 'guest'", s.User.ID).Scan(&member); err != nil {
			return caller{}, unavailable(err)
		}
		result.maySend = member > 0
	}
	return result, nil
}

// installationAdmin is the signed-in installation admin, or the error to answer with.
func (h *routes) installationAdmin(c *httpx.Ctx) (id.ID, error) {
	who, err := h.caller(c)
	if err != nil {
		return id.ID{}, err
	}
	if !who.admin {
		return id.ID{}, problem(http.StatusForbidden, "installation_admin_required",
			"Only an installation administrator may do this.")
	}
	return who.userID, nil
}

type settingsView struct {
	Enabled      bool `json:"enabled"`
	MaxTextChars int  `json:"max_text_chars"`
	// How many members' requests wait for an admin's approval.
	PendingCount int64 `json:"pending_count"`
}

type settingsBody struct {
	Enabled bool `json:"enabled"`
}

func (h *routes) readSettings(c *httpx.Ctx) error {
	if _, err := h.installationAdmin(c); err != nil {
		return err
	}
	enabled, err := Enabled(c.Context(), h.db)
	if err != nil {
		return unavailable(err)
	}
	pending, err := PendingCount(c.Context(), h.db)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(settingsView{Enabled: enabled, MaxTextChars: MaxTextChars, PendingCount: pending})
}

func (h *routes) saveSettings(c *httpx.Ctx) error {
	var body settingsBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	admin, err := h.installationAdmin(c)
	if err != nil {
		return err
	}
	if err := SetEnabled(c.Context(), h.db, admin, body.Enabled, c.RequestID()); err != nil {
		return unavailable(err)
	}
	pending, err := PendingCount(c.Context(), h.db)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(settingsView{Enabled: body.Enabled, MaxTextChars: MaxTextChars, PendingCount: pending})
}

// senderSettings is what the app needs to show Suggest a change to anyone.
type senderSettings struct {
	// Suggest a change is on and this person may send.
	Enabled bool `json:"enabled"`
	// Their requests wait for an installation admin.
	NeedsApproval      bool `json:"needs_approval"`
	MaxTextChars       int  `json:"max_text_chars"`
	MaxScreenshotBytes int  `json:"max_screenshot_bytes"`
}

func (h *routes) readSenderSettings(c *httpx.Ctx) error {
	who, err := h.caller(c)
	if err != nil {
		return err
	}
	enabled, err := Enabled(c.Context(), h.db)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(senderSettings{Enabled: enabled && who.maySend, NeedsApproval: !who.admin,
		MaxTextChars: MaxTextChars, MaxScreenshotBytes: MaxScreenshotBytes})
}

func (h *routes) list(c *httpx.Ctx) error {
	if _, err := h.installationAdmin(c); err != nil {
		return err
	}
	items, err := List(c.Context(), h.db, Filter{})
	if err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"items": items})
}

// mine is My suggestions: the caller's own requests, also while the switch is off.
func (h *routes) mine(c *httpx.Ctx) error {
	who, err := h.caller(c)
	if err != nil {
		return err
	}
	items, err := List(c.Context(), h.db, Filter{Author: &who.userID})
	if err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"items": items})
}

type createBody struct {
	Text     string         `json:"text"`
	Context  RequestContext `json:"context"`
	Category string         `json:"category" default:""`
	// The workspace the app shows; the author's inbox item goes there.
	WorkspaceID string `json:"workspace_id" default:""`
}

// readCreate is the request of a JSON body, or of a multipart body with the fields "request" (that JSON) and
// "screenshot" (the image).
func readCreate(c *httpx.Ctx) (createBody, []byte, error) {
	var body createBody
	mediaType, params, err := mime.ParseMediaType(c.R.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		return body, nil, c.DecodeJSON(&body)
	}
	invalid := problem(http.StatusBadRequest, "invalid_multipart",
		`Send the request as the multipart field "request" and the image as "screenshot".`)
	tooLarge := problem(http.StatusRequestEntityTooLarge, "screenshot_too_large",
		"A screenshot may have at most 5 MB.")
	reader := multipart.NewReader(http.MaxBytesReader(c.W, c.R.Body, MaxScreenshotBytes+64*1024), params["boundary"])
	var image []byte
	found := false
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		var maxBytes *http.MaxBytesError
		if errors.As(err, &maxBytes) {
			return body, nil, tooLarge
		}
		if err != nil {
			return body, nil, invalid
		}
		data, err := io.ReadAll(io.LimitReader(part, MaxScreenshotBytes+1))
		if errors.As(err, &maxBytes) || len(data) > MaxScreenshotBytes {
			return body, nil, tooLarge
		}
		if err != nil {
			return body, nil, invalid
		}
		switch part.FormName() {
		case "request":
			if json.Unmarshal(data, &body) != nil {
				return body, nil, invalid
			}
			found = true
		case "screenshot":
			image = data
		}
	}
	if !found {
		return body, nil, invalid
	}
	return body, image, nil
}

func (h *routes) create(c *httpx.Ctx) error {
	body, image, err := readCreate(c)
	if err != nil {
		return err
	}
	who, err := h.caller(c)
	if err != nil {
		return err
	}
	if !who.maySend {
		return problem(http.StatusForbidden, "improvements_forbidden",
			"Only members of a workspace may suggest a change.")
	}
	enabled, err := Enabled(c.Context(), h.db)
	if err != nil {
		return unavailable(err)
	}
	if !enabled {
		return problem(http.StatusNotFound, "improvements_disabled",
			"Suggest a change is off on this server. Turn it on in Admin → General.")
	}
	invalid := func(err error) error {
		return problem(http.StatusUnprocessableEntity, "validation_failed", err.Error())
	}
	text, err := CheckedText(body.Text)
	if err != nil {
		return invalid(err)
	}
	context, err := CheckedContext(body.Context)
	if err != nil {
		return invalid(err)
	}
	category, err := ParseCategory(body.Category)
	if err != nil {
		return invalid(err)
	}
	var mimeType string
	if image != nil {
		if mimeType, err = CheckedScreenshot(image); err != nil {
			return invalid(err)
		}
	}
	workspaceID, err := h.memberWorkspace(c, who.userID, body.WorkspaceID)
	if err != nil {
		return unavailable(err)
	}
	var screenshot *PreparedScreenshot
	if image != nil {
		if h.uploads == nil {
			return unavailable(errors.New("upload storage not configured"))
		}
		if screenshot, err = PrepareScreenshot(c.Context(), h.uploads, who.userID, mimeType, image); err != nil {
			return unavailable(err)
		}
		defer screenshot.Close()
	}
	created, err := Create(c.Context(), h.db, NewRequest{Author: who.userID, Text: text, Context: context,
		Category: category, WorkspaceID: workspaceID, NeedsApproval: !who.admin}, screenshot, c.RequestID())
	if errors.Is(err, ErrTooManyRequests) {
		return problem(http.StatusTooManyRequests, "too_many_requests",
			fmt.Sprintf("You sent %d suggestions in the last 24 hours. Try again tomorrow.", MaxMemberRequestsPerDay))
	}
	if err != nil {
		return unavailable(err)
	}
	return c.Created(created)
}

// memberWorkspace is the workspace id the app sent, when the user is a member of it; nil otherwise.
func (h *routes) memberWorkspace(c *httpx.Ctx, userID id.ID, text string) (*id.ID, error) {
	workspaceID, err := id.Parse(text)
	if err != nil {
		return nil, nil
	}
	var member int64
	if err := h.db.Pool().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM memberships WHERE workspace_id = $1 "+
		"AND user_id = $2", workspaceID, userID).Scan(&member); err != nil {
		return nil, err
	}
	if member == 0 {
		return nil, nil
	}
	return &workspaceID, nil
}

func changeError(err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return notFound()
	case errors.Is(err, ErrNotNew), errors.Is(err, ErrWithdrawn):
		return problem(http.StatusConflict, "improvement_not_new",
			"The agent has picked up this request already, so it can no longer be withdrawn.")
	case errors.Is(err, ErrNotPending):
		return problem(http.StatusConflict, "improvement_not_pending", "This request does not wait for approval.")
	case err != nil:
		return unavailable(err)
	}
	return nil
}

// withdraw: the author takes back their own pending or new request; an installation admin any new one. On
// /admin only an admin may call it.
func (h *routes) withdraw(c *httpx.Ctx) error {
	who, err := h.caller(c)
	if err != nil {
		return err
	}
	if strings.HasPrefix(c.R.URL.Path, "/api/v1/admin/") && !who.admin {
		return problem(http.StatusForbidden, "installation_admin_required",
			"Only an installation administrator may do this.")
	}
	updated, err := Withdraw(c.Context(), h.db, who.userID, who.admin, c.Path("id"), c.RequestID())
	if err != nil {
		return changeError(err)
	}
	return c.OK(updated)
}

func (h *routes) approve(c *httpx.Ctx) error {
	admin, err := h.installationAdmin(c)
	if err != nil {
		return err
	}
	updated, err := Approve(c.Context(), h.db, admin, c.Path("id"), c.RequestID())
	if err != nil {
		return changeError(err)
	}
	return c.OK(updated)
}

type declineBody struct {
	// A short reason for the author; empty for none.
	Note string `json:"note" default:""`
}

func (h *routes) decline(c *httpx.Ctx) error {
	var body declineBody
	if c.R.ContentLength != 0 {
		if err := c.DecodeJSON(&body); err != nil {
			return err
		}
	}
	admin, err := h.installationAdmin(c)
	if err != nil {
		return err
	}
	note, err := CheckedNote(body.Note)
	if err != nil {
		return problem(http.StatusUnprocessableEntity, "validation_failed", err.Error())
	}
	updated, err := Decline(c.Context(), h.db, admin, c.Path("id"), note, c.RequestID())
	if err != nil {
		return changeError(err)
	}
	return c.OK(updated)
}

// screenshot is a request's image, for its author and installation admins; everyone else gets 404, as for a
// request without one.
func (h *routes) screenshot(c *httpx.Ctx) error {
	who, err := h.caller(c)
	if err != nil {
		return err
	}
	request, err := Find(c.Context(), h.db, c.Path("id"))
	if err != nil {
		return unavailable(err)
	}
	if request == nil || request.Screenshot == nil || (!who.admin && request.Author.ID != who.userID.String()) {
		return notFound()
	}
	if h.uploads == nil {
		return unavailable(errors.New("upload storage not configured"))
	}
	reader, err := h.uploads.OpenBlob(c.Context(), request.Screenshot.blobKey)
	if err != nil {
		return unavailable(err)
	}
	defer reader.Close()
	header := c.W.Header()
	// Only PNG, JPEG or WebP were stored (checked by their bytes).
	header.Set("Content-Type", request.Screenshot.ContentType)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	header.Set("Cache-Control", "private, max-age=3600")
	c.W.WriteHeader(http.StatusOK)
	_, _ = io.Copy(c.W, reader)
	return nil
}

// ---- `orbit improvements` ----------------------------------------------------------------------------------

// Usage is the help of `orbit improvements`.
const Usage = `Change requests from "Suggest a change", for the agent that builds them (docs/improvements.md)

Usage: orbit improvements <COMMAND>

Commands:
  list        Prints the requests, newest first; --pending adds those that wait for an admin's approval
  update      Sets a request's status, and its note and link when given (an empty value clears them); a request
              that waits for approval needs --approve
  approve     Approves a request that waits: it becomes new (--by <USER ID or EMAIL> of the admin, --note)
  decline     Declines a request that waits (--by <USER ID or EMAIL> of the admin, --note for the author)
  screenshot  Saves a request's screenshot: orbit improvements screenshot <ID> --output <FILE>

  orbit improvements list [--status <STATUS>] [--pending] [--json]
  orbit improvements update <ID> --status <STATUS> [--note <TEXT>] [--link <TEXT>] [--approve] [--by <ADMIN>] [--json]
  orbit improvements approve <ID> [--by <ADMIN>] [--note <TEXT>] [--json]
  orbit improvements decline <ID> [--by <ADMIN>] [--note <TEXT>] [--json]`

// prettyJSON is serde_json::to_string_pretty: two spaces, no HTML escaping.
func prettyJSON(value any) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
	return strings.TrimSuffix(out.String(), "\n")
}

// UsageError is a command line that does not parse (exit code 2).
type UsageError struct{ Message string }

func (e *UsageError) Error() string { return e.Message }

// BlobOpener reads a stored file (files.UploadService).
type BlobOpener interface {
	OpenBlob(ctx context.Context, storageKey string) (io.ReadCloser, error)
}

// RunCommand runs `orbit improvements …` (args after "improvements") on an open, migrated database and returns
// what to print. The agent's side: it runs on the host against the database, never over HTTP. blobs opens the file
// store for `screenshot` only.
func RunCommand(ctx context.Context, database *db.Database, args []string,
	blobs func(context.Context) (BlobOpener, error)) (string, error) {
	if len(args) == 0 {
		return "", &UsageError{"error: 'orbit improvements' requires a subcommand: list, update, approve, decline, " +
			"screenshot\n\n" + Usage}
	}
	flags := flag.NewFlagSet("orbit improvements "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	statusText := flags.String("status", "", "")
	asJSON := flags.Bool("json", false, "")
	var note, link *string
	flags.Func("note", "", func(value string) error { note = &value; return nil })
	flags.Func("link", "", func(value string) error { link = &value; return nil })
	output := flags.String("output", "", "")
	pending := flags.Bool("pending", false, "")
	approve := flags.Bool("approve", false, "")
	by := flags.String("by", "", "")
	// The options each command takes; screenshot checks its own.
	allowed := map[string][]string{
		"list":    {"status", "pending", "json"},
		"update":  {"status", "note", "link", "approve", "by", "json"},
		"approve": {"note", "by", "json"},
		"decline": {"note", "by", "json"},
	}
	switch args[0] {
	case "list", "update", "approve", "decline", "screenshot":
	default:
		return "", &UsageError{fmt.Sprintf("error: unrecognized subcommand '%s'\n\n%s", args[0], Usage)}
	}
	// Go's flag package stops at the first positional argument: take the id first.
	rest := args[1:]
	var requestID string
	if args[0] != "list" {
		for i, arg := range rest {
			if !strings.HasPrefix(arg, "-") && (i == 0 || !takesValue(rest[i-1])) {
				requestID = arg
				rest = append(append([]string{}, rest[:i]...), rest[i+1:]...)
				break
			}
		}
	}
	if err := flags.Parse(rest); err != nil {
		return "", &UsageError{"error: " + err.Error()}
	}
	if flags.NArg() > 0 {
		return "", &UsageError{fmt.Sprintf("error: unexpected argument '%s' found", flags.Arg(0))}
	}
	if names, ok := allowed[args[0]]; ok {
		var unexpected string
		flags.Visit(func(f *flag.Flag) {
			if unexpected == "" && !slices.Contains(names, f.Name) {
				unexpected = f.Name
			}
		})
		if unexpected != "" {
			return "", &UsageError{fmt.Sprintf("error: unexpected argument '--%s' found", unexpected)}
		}
	}
	var status *Status
	if *statusText != "" {
		parsed, ok := ParseStatus(*statusText)
		if !ok {
			return "", &UsageError{fmt.Sprintf("error: invalid value '%s' for '--status <STATUS>'\n  "+
				"[possible values: new, building, review, live, declined]", *statusText)}
		}
		status = &parsed
	}
	if args[0] == "screenshot" {
		if requestID == "" || *output == "" {
			return "", &UsageError{"error: the following required arguments were not provided:\n  <ID>\n  --output <FILE>"}
		}
		return saveScreenshot(ctx, database, blobs, requestID, *output)
	}
	if args[0] == "list" {
		items, err := List(ctx, database, Filter{Status: status, ForAgent: true, Pending: *pending})
		if err != nil {
			return "", err
		}
		if *asJSON {
			return prettyJSON(items), nil
		}
		if len(items) == 0 {
			return "no requests", nil
		}
		lines := make([]string, 0, len(items))
		for _, item := range items {
			lines = append(lines, summary(item))
		}
		return strings.Join(lines, "\n"), nil
	}
	if requestID == "" {
		return "", &UsageError{"error: the following required arguments were not provided:\n  <ID>"}
	}
	if args[0] == "update" && status == nil {
		return "", &UsageError{"error: the following required arguments were not provided:\n  <ID>\n  --status <STATUS>"}
	}
	// The admin the CLI acts for: the audit log's actor and the author's inbox item name them.
	var actorID *id.ID
	if *by != "" {
		admin, err := findAdmin(ctx, database, *by)
		if err != nil {
			return "", err
		}
		actorID = &admin
	}
	var checkedNote, checkedLink **string
	if note != nil {
		value, err := CheckedNote(*note)
		if err != nil {
			return "", err
		}
		checkedNote = &value
	}
	if link != nil {
		value, err := CheckedLink(*link)
		if err != nil {
			return "", err
		}
		checkedLink = &value
	}
	var updated Request
	var err error
	switch args[0] {
	case "approve":
		updated, err = approval(actorID, checkedNote, viaFor(actorID)).run(ctx, database, requestID, cliRequestID)
	case "decline":
		var declineNote *string
		if checkedNote != nil {
			declineNote = *checkedNote
		}
		updated, err = refusal(actorID, declineNote, viaFor(actorID)).run(ctx, database, requestID, cliRequestID)
	default:
		updated, err = Update(ctx, database, actorID, requestID, *status, checkedNote, checkedLink, *approve,
			cliRequestID)
	}
	if err != nil {
		return "", err
	}
	if *asJSON {
		return prettyJSON(updated), nil
	}
	return fmt.Sprintf("%s is %s", updated.ID, updated.Status), nil
}

func takesValue(arg string) bool {
	switch arg {
	case "--status", "--note", "--link", "--output", "--by", "-status", "-note", "-link", "-output", "-by":
		return true
	}
	return false
}

// saveScreenshot writes the screenshot of a request the agent sees to a new file (never over an existing one).
func saveScreenshot(ctx context.Context, database *db.Database, blobs func(context.Context) (BlobOpener, error),
	requestID, path string) (string, error) {
	request, err := Find(ctx, database, requestID)
	if err != nil {
		return "", err
	}
	if request == nil || !request.forAgent {
		return "", ErrNotFound
	}
	if request.Screenshot == nil {
		return "", errors.New("this request has no screenshot")
	}
	opener, err := blobs(ctx)
	if err != nil {
		return "", err
	}
	reader, err := opener.OpenBlob(ctx, request.Screenshot.blobKey)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(file, io.LimitReader(reader, MaxScreenshotBytes+1)); err != nil {
		file.Close()
		os.Remove(path)
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s (%s, %d bytes)", path, request.Screenshot.ContentType, request.Screenshot.Bytes), nil
}
