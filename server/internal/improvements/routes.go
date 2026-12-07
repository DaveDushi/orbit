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
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
)

type routes struct {
	db       *db.Database
	auth     *session.Authenticator
	identity *identity.Store
}

// Register adds the routes of "Suggest a change" (improvements::router).
func Register(r *httpx.Router, database *db.Database, auth *session.Authenticator) {
	h := &routes{db: database, auth: auth, identity: identity.NewStore(database)}
	r.HandleUndocumented("GET /api/v1/admin/improvements", h.list)
	r.HandleUndocumented("POST /api/v1/admin/improvements", h.create)
	r.HandleUndocumented("GET /api/v1/admin/improvements/settings", h.readSettings)
	r.HandleUndocumented("PUT /api/v1/admin/improvements/settings", h.saveSettings)
	r.HandleUndocumented("POST /api/v1/admin/improvements/{id}/withdraw", h.withdraw)
}

// problem is the route's problem: its title is the status's reason phrase.
func problem(status int, code, detail string) *httpx.Error {
	return httpx.NewError(status, code, http.StatusText(status), detail)
}

func unavailable(err error) *httpx.Error {
	slog.Warn("improvement requests", "error", err)
	return problem(http.StatusServiceUnavailable, "unavailable", "Try again in a moment.")
}

// installationAdmin is the signed-in installation admin, or the error to answer with.
func (h *routes) installationAdmin(c *httpx.Ctx) (id.ID, error) {
	s, err := h.auth.Require(c)
	if err != nil {
		return id.ID{}, err
	}
	admin, err := h.identity.IsInstallationAdmin(c.Context(), s.User.ID)
	if err != nil {
		return id.ID{}, problem(http.StatusServiceUnavailable, "unavailable", "Try again in a moment.")
	}
	if !admin {
		return id.ID{}, problem(http.StatusForbidden, "installation_admin_required",
			"Only an installation administrator may do this.")
	}
	return s.User.ID, nil
}

type settingsView struct {
	Enabled      bool `json:"enabled"`
	MaxTextChars int  `json:"max_text_chars"`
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
	return c.OK(settingsView{Enabled: enabled, MaxTextChars: MaxTextChars})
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
	return c.OK(settingsView{Enabled: body.Enabled, MaxTextChars: MaxTextChars})
}

func (h *routes) list(c *httpx.Ctx) error {
	if _, err := h.installationAdmin(c); err != nil {
		return err
	}
	items, err := List(c.Context(), h.db, nil)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"items": items})
}

type createBody struct {
	Text    string         `json:"text"`
	Context RequestContext `json:"context"`
}

func (h *routes) create(c *httpx.Ctx) error {
	var body createBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	admin, err := h.installationAdmin(c)
	if err != nil {
		return err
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
	created, err := Create(c.Context(), h.db, admin, text, context, c.RequestID())
	if err != nil {
		return unavailable(err)
	}
	return c.Created(created)
}

func (h *routes) withdraw(c *httpx.Ctx) error {
	admin, err := h.installationAdmin(c)
	if err != nil {
		return err
	}
	updated, err := Withdraw(c.Context(), h.db, admin, c.Path("id"), c.RequestID())
	switch {
	case errors.Is(err, ErrNotFound):
		return problem(http.StatusNotFound, "improvement_not_found", "This request does not exist.")
	case errors.Is(err, ErrNotNew), errors.Is(err, ErrWithdrawn):
		return problem(http.StatusConflict, "improvement_not_new",
			"The agent has picked up this request already, so it can no longer be withdrawn.")
	case err != nil:
		return unavailable(err)
	}
	return c.OK(updated)
}

// ---- `orbit improvements` ----------------------------------------------------------------------------------

// Usage is the help of `orbit improvements`.
const Usage = `Change requests from "Suggest a change", for the agent that builds them (docs/improvements.md)

Usage: orbit improvements <COMMAND>

Commands:
  list    Prints the requests, newest first
  update  Sets a request's status, and its note and link when given (an empty value clears them)`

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

// RunCommand runs `orbit improvements …` (args after "improvements") on an open, migrated database and returns
// what to print. The agent's side: it runs on the host against the database, never over HTTP.
func RunCommand(ctx context.Context, database *db.Database, args []string) (string, error) {
	if len(args) == 0 {
		return "", &UsageError{"error: 'orbit improvements' requires a subcommand: list, update\n\n" + Usage}
	}
	flags := flag.NewFlagSet("orbit improvements "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	statusText := flags.String("status", "", "")
	asJSON := flags.Bool("json", false, "")
	var note, link *string
	flags.Func("note", "", func(value string) error { note = &value; return nil })
	flags.Func("link", "", func(value string) error { link = &value; return nil })
	switch args[0] {
	case "list", "update":
	default:
		return "", &UsageError{fmt.Sprintf("error: unrecognized subcommand '%s'\n\n%s", args[0], Usage)}
	}
	// Go's flag package stops at the first positional argument: take the id of update first.
	rest := args[1:]
	var requestID string
	if args[0] == "update" {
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
	var status *Status
	if *statusText != "" {
		parsed, ok := ParseStatus(*statusText)
		if !ok {
			return "", &UsageError{fmt.Sprintf("error: invalid value '%s' for '--status <STATUS>'\n  "+
				"[possible values: new, building, review, live, declined]", *statusText)}
		}
		status = &parsed
	}
	if args[0] == "list" {
		if note != nil || link != nil {
			return "", &UsageError{"error: unexpected argument found"}
		}
		items, err := List(ctx, database, status)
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
	if requestID == "" || status == nil {
		return "", &UsageError{"error: the following required arguments were not provided:\n  <ID>\n  --status <STATUS>"}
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
	updated, err := Update(ctx, database, nil, requestID, *status, checkedNote, checkedLink, cliRequestID)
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
	case "--status", "--note", "--link", "-status", "-note", "-link":
		return true
	}
	return false
}
