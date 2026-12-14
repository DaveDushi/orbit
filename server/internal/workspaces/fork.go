package workspaces

// Fork: the workspace features of the Rust fork that upstream lacks: the workspace logo, each person's Home layout
// and member suspension (repositories/workspaces.rs, repositories/workspaces/home_layout.rs, workspace_routes.rs).

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/mailer"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

// unusableAgentSQL is the SQL condition that the user in userColumn is an agent whose card lists only selected
// people, and the viewer bound at placeholder viewerParam is not one of them (unusable_agent_sql).
func unusableAgentSQL(userColumn string, viewerParam int) string {
	return fmt.Sprintf("EXISTS (SELECT 1 FROM agent_profiles uap WHERE uap.user_id = %s AND uap.selected_users_only = 1 "+
		"AND NOT EXISTS (SELECT 1 FROM agent_profile_users uau WHERE uau.agent_id = uap.id AND uau.user_id = $%d))",
		userColumn, viewerParam)
}

func (h *Routes) registerFork(r *httpx.Router, w string) {
	r.Handle("PUT "+w+"/logo", h.uploadLogo)
	r.Handle("DELETE "+w+"/logo", h.removeLogo)
	r.Handle("GET "+w+"/logo", h.getLogo)
	r.Handle("GET "+w+"/home-layout", h.getHomeLayout)
	r.Handle("PUT "+w+"/home-layout", h.putHomeLayout)
	r.Handle("POST "+w+"/members/{membership_id}/suspension", h.setSuspension)
}

// ---- logo ---------------------------------------------------------------------------------------------------

// LogoURL is the URL of a workspace's logo; it carries the upload time, so a new logo is a new URL.
func LogoURL(workspaceID id.ID, updatedAt *int64) *string {
	if updatedAt == nil {
		return nil
	}
	url := fmt.Sprintf("/api/v1/workspaces/%s/logo?v=%d", workspaceID, *updatedAt)
	return &url
}

func logoUpdatedAtInTx(ctx context.Context, q db.Querier, workspaceID id.ID) (*int64, error) {
	var updatedAt int64
	err := q.QueryRowContext(ctx, "SELECT updated_at FROM workspace_logos WHERE workspace_id = $1", workspaceID).
		Scan(&updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &updatedAt, nil
}

const maxLogoBytes = 512 * 1024

// readImageUpload reads the multipart field "file" (read_image_upload) with the logo's errors.
func readImageUpload(c *httpx.Ctx, boundary string) ([]byte, string, error) {
	invalidMultipart := httpx.NewError(http.StatusBadRequest, "invalid_multipart", "Invalid multipart upload",
		`Send the image as the multipart field "file".`)
	tooLarge := httpx.NewError(http.StatusRequestEntityTooLarge, "logo_too_large", "Image too large",
		"The image must be at most 512 KiB.")
	refusal := func(err error) error {
		var maxBytes *http.MaxBytesError
		if errors.As(err, &maxBytes) {
			return tooLarge
		}
		return invalidMultipart
	}
	reader := multipart.NewReader(http.MaxBytesReader(c.W, c.R.Body, maxLogoBytes+16*1024), boundary)
	var image []byte
	found := false
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, "", refusal(err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, "", refusal(err)
		}
		if part.FormName() == "file" {
			image, found = data, true
		}
	}
	if !found {
		return nil, "", invalidMultipart
	}
	if len(image) > maxLogoBytes {
		return nil, "", tooLarge
	}
	mimeType := identity.AvatarMimeType(image)
	if mimeType == "" {
		return nil, "", httpx.NewError(http.StatusUnprocessableEntity, "invalid_logo", "Invalid image",
			"Upload a PNG, JPEG or WebP image.")
	}
	return image, mimeType, nil
}

func (h *Routes) uploadLogo(c *httpx.Ctx) error {
	// A request without a multipart/form-data boundary is rejected before the handler, with a text 400.
	mediaType, params, mediaErr := mime.ParseMediaType(c.R.Header.Get("Content-Type"))
	if mediaErr != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		c.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
		c.W.WriteHeader(http.StatusBadRequest)
		_, _ = c.W.Write([]byte("Invalid `boundary` for `multipart/form-data` request"))
		return nil
	}
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	image, mimeType, err := readImageUpload(c, params["boundary"])
	if err != nil {
		return err
	}
	if h.Uploads == nil {
		return httpx.Internal(errors.New("upload storage not configured"))
	}
	workspace, err := h.Store.SetLogo(c.Context(), h.Uploads, workspaceID, actorID, mimeType, image, c.RequestID(),
		timestamp.Now())
	if err != nil {
		return h.problem(c, err)
	}
	return c.OK(workspace)
}

func (h *Routes) removeLogo(c *httpx.Ctx) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	workspace, err := h.Store.RemoveLogo(c.Context(), workspaceID, actorID, c.RequestID(), timestamp.Now())
	if err != nil {
		return h.problem(c, err)
	}
	return c.OK(workspace)
}

// getLogo is the workspace logo, for its members (guests too). A workspace without a logo and one the caller is
// not a member of look the same.
func (h *Routes) getLogo(c *httpx.Ctx) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	var mimeType, storageKey string
	err = h.Store.db.Pool().QueryRowContext(c.Context(), "SELECT l.mime_type, b.storage_key FROM workspace_logos l "+
		"JOIN attachment_blobs b ON b.id = l.blob_id "+
		"JOIN workspaces w ON w.id = l.workspace_id AND w.deleted_at IS NULL "+
		"JOIN memberships m ON m.workspace_id = l.workspace_id AND m.user_id = $2 "+
		"WHERE l.workspace_id = $1", workspaceID, actorID).Scan(&mimeType, &storageKey)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return h.problem(c, err)
	}
	if h.Uploads == nil {
		return httpx.Internal(errors.New("upload storage not configured"))
	}
	image, err := h.Uploads.ReadBlob(c.Context(), storageKey)
	if err != nil {
		return httpx.Internal(err)
	}
	header := c.W.Header()
	header.Set("Content-Type", mimeType)
	header.Set("X-Content-Type-Options", "nosniff")
	// The URL carries the upload time, so a new logo is a new URL.
	header.Set("Cache-Control", "private, max-age=31536000, immutable")
	c.W.WriteHeader(http.StatusOK)
	_, _ = c.W.Write(image)
	return nil
}

// SetLogo replaces the workspace logo, for owners and admins (workspace.update). The image is an attachment blob of
// the workspace, saved even at the storage quota; reconcile deletes the replaced one.
func (s *Store) SetLogo(ctx context.Context, uploads *files.UploadService, workspaceID, actorID id.ID, mimeType string,
	image []byte, requestID string, now timestamp.Millis) (Workspace, error) {
	// Checked again in the transaction; here it keeps a refused request from storing its bytes.
	actor, err := requireChatActor(ctx, s.db.Pool(), workspaceID, actorID)
	if err != nil {
		return Workspace{}, err
	}
	if !actor.Can(policy.WorkspaceUpdate) {
		return Workspace{}, ErrForbidden
	}
	finalization, err := uploads.BeginFinalization(ctx)
	if err != nil {
		return Workspace{}, err
	}
	defer finalization.Close()
	prepared, err := finalization.PrepareUnmeteredBytes(ctx, workspaceID, image)
	if err != nil {
		return Workspace{}, err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		finalization.Abandon(ctx, prepared)
		return Workspace{}, err
	}
	defer tx.Rollback()
	if actor, err = requireChatActor(ctx, tx, workspaceID, actorID); err != nil {
		return Workspace{}, err
	}
	if !actor.Can(policy.WorkspaceUpdate) {
		return Workspace{}, ErrForbidden
	}
	blob, err := finalization.FinalizeBytesInTransaction(ctx, tx, prepared)
	if err != nil {
		return Workspace{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO workspace_logos (workspace_id, mime_type, blob_id, updated_at) "+
		"VALUES ($1, $2, $3, $4) ON CONFLICT (workspace_id) DO UPDATE SET mime_type = excluded.mime_type, "+
		"blob_id = excluded.blob_id, updated_at = excluded.updated_at", workspaceID, mimeType, blob.ID, now); err != nil {
		return Workspace{}, err
	}
	if err := record(ctx, tx, workspaceID, &actorID, "workspace.logo_updated", audit.Success, "workspace",
		&workspaceID, requestID, empty(), now); err != nil {
		return Workspace{}, err
	}
	if err := tx.Commit(); err != nil {
		return Workspace{}, err
	}
	return s.Get(ctx, workspaceID, actorID)
}

// RemoveLogo removes the workspace logo, for owners and admins; nothing happens when it has none.
func (s *Store) RemoveLogo(ctx context.Context, workspaceID, actorID id.ID, requestID string,
	now timestamp.Millis) (Workspace, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return Workspace{}, err
	}
	defer tx.Rollback()
	actor, err := requireChatActor(ctx, tx, workspaceID, actorID)
	if err != nil {
		return Workspace{}, err
	}
	if !actor.Can(policy.WorkspaceUpdate) {
		return Workspace{}, ErrForbidden
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM workspace_logos WHERE workspace_id = $1", workspaceID)
	if err != nil {
		return Workspace{}, err
	}
	if removed, _ := result.RowsAffected(); removed > 0 {
		if err := record(ctx, tx, workspaceID, &actorID, "workspace.logo_removed", audit.Success, "workspace",
			&workspaceID, requestID, empty(), now); err != nil {
			return Workspace{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Workspace{}, err
	}
	return s.Get(ctx, workspaceID, actorID)
}

// ---- Home layout --------------------------------------------------------------------------------------------

// homeCards is every card, in picker order, with whether it shows chat data (the only cards a guest gets).
var homeCards = []struct {
	id   string
	chat bool
}{
	{"my_tasks", false}, {"due_soon", false}, {"overdue", false}, {"inbox", false}, {"activity", false},
	{"unread_chat", true}, {"recent_docs", false}, {"recent_files", false}, {"ask_donna", false},
	{"routines", false}, {"apps", false},
}

// defaultHomeCards is the layout of someone who never saved one.
var defaultHomeCards = []string{"overdue", "due_soon", "inbox", "recent_docs", "unread_chat"}

const (
	minCardLimit = 3
	maxCardLimit = 20
	maxHomeCards = 40
	// Upstream 5de2f9fe: the web shows the cards in 1 or 2 columns, and Orbit opens on the start page.
	defaultHomeColumns = 2
	defaultStartPage   = "home"
	maxStartPage       = 32
)

// HomeCard is one card of a Home layout.
type HomeCard struct {
	ID    string `json:"id"`
	Limit *int64 `json:"limit,omitempty" default:""`
}

// HomeLayout is the caller's Home cards in one workspace.
type HomeLayout struct {
	Cards     []HomeCard `json:"cards"`
	Available []string   `json:"available"`
	// false while the caller never saved a layout (the default shows).
	Customized bool `json:"customized"`
	// 1 or 2 (the web; the phone always shows one).
	Columns int64 `json:"columns"`
	// The page the apps open on (home, tasks, docs, chat, mail, inbox); a device can keep its own choice.
	StartPage string `json:"start_page"`
}

// homeSettings is the part of a saved layout that is not the cards.
type homeSettings struct {
	columns   int64
	startPage string
}

func defaultHomeSettings() homeSettings {
	return homeSettings{columns: defaultHomeColumns, startPage: defaultStartPage}
}

// validStartPage: 1 to 32 characters, a-z, 0-9 or _. The apps own the page ids and open Home for one they lack.
func validStartPage(value string) bool {
	if len(value) == 0 || len(value) > maxStartPage {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// chatCard: whether the card shows chat data; ok is false for an unknown card.
func chatCard(cardID string) (chat, ok bool) {
	for _, card := range homeCards {
		if card.id == cardID {
			return card.chat, true
		}
	}
	return false, false
}

func canUseHomeCard(actor *policy.Actor, chat bool) bool { return chat || !actor.IsGuest() }

// allowedCards is the known cards the caller may use, each once, with the limit moved into its range.
func allowedCards(cards []HomeCard, actor *policy.Actor) []HomeCard {
	kept := []HomeCard{}
	for _, card := range cards {
		chat, known := chatCard(card.ID)
		if !known || !canUseHomeCard(actor, chat) || containsCard(kept, card.ID) {
			continue
		}
		next := HomeCard{ID: card.ID}
		if card.Limit != nil {
			limit := min(max(*card.Limit, minCardLimit), maxCardLimit)
			next.Limit = &limit
		}
		kept = append(kept, next)
	}
	return kept
}

func containsCard(cards []HomeCard, cardID string) bool {
	for _, card := range cards {
		if card.ID == cardID {
			return true
		}
	}
	return false
}

// decodeCards: a row that no longer decodes falls back to the default rather than failing Home.
func decodeCards(cardsJSON string) []HomeCard {
	var cards []HomeCard
	if err := json.Unmarshal([]byte(cardsJSON), &cards); err != nil {
		return []HomeCard{}
	}
	return cards
}

func layoutFor(stored []HomeCard, settings homeSettings, customized bool, actor *policy.Actor) HomeLayout {
	cards := stored
	if !customized {
		cards = make([]HomeCard, 0, len(defaultHomeCards))
		for _, cardID := range defaultHomeCards {
			cards = append(cards, HomeCard{ID: cardID})
		}
	}
	available := []string{}
	for _, card := range homeCards {
		if canUseHomeCard(actor, card.chat) {
			available = append(available, card.id)
		}
	}
	return HomeLayout{Cards: allowedCards(cards, actor), Available: available, Customized: customized,
		Columns: settings.columns, StartPage: settings.startPage}
}

func storedCards(ctx context.Context, q db.Querier, userID id.ID) ([]HomeCard, homeSettings, bool, error) {
	var cardsJSON string
	settings := defaultHomeSettings()
	err := q.QueryRowContext(ctx, "SELECT cards_json, column_count, start_page FROM home_layouts WHERE user_id = $1",
		userID).Scan(&cardsJSON, &settings.columns, &settings.startPage)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, defaultHomeSettings(), false, nil
	}
	if err != nil {
		return nil, homeSettings{}, false, err
	}
	return decodeCards(cardsJSON), settings, true, nil
}

// HomeLayout is the caller's layout as workspaceID lets them see it; the default when none was saved.
func (s *Store) HomeLayout(ctx context.Context, workspaceID, actorID id.ID) (HomeLayout, error) {
	actor, err := requireChatActor(ctx, s.db.Pool(), workspaceID, actorID)
	if err != nil {
		return HomeLayout{}, err
	}
	stored, settings, customized, err := storedCards(ctx, s.db.Pool(), actorID)
	if err != nil {
		return HomeLayout{}, err
	}
	return layoutFor(stored, settings, customized, actor), nil
}

// SaveHomeLayout saves the caller's layout from workspaceID and returns it as read back. Cards the caller may not
// use here are dropped; saved cards that another workspace allows but this one does not stay, after the new ones.
// A nil columns or startPage keeps the saved value (an older app sends only the cards).
func (s *Store) SaveHomeLayout(ctx context.Context, workspaceID, actorID id.ID, cards []HomeCard, columns *int64,
	startPage *string, now timestamp.Millis) (HomeLayout, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return HomeLayout{}, err
	}
	defer tx.Rollback()
	actor, err := requireChatActor(ctx, tx, workspaceID, actorID)
	if err != nil {
		return HomeLayout{}, err
	}
	kept := allowedCards(cards, actor)
	stored, settings, _, err := storedCards(ctx, tx, actorID)
	if err != nil {
		return HomeLayout{}, err
	}
	if columns != nil {
		settings.columns = *columns
	}
	if startPage != nil {
		settings.startPage = *startPage
	}
	for _, card := range stored {
		chat, known := chatCard(card.ID)
		if known && !canUseHomeCard(actor, chat) && !containsCard(kept, card.ID) {
			kept = append(kept, card)
		}
	}
	cardsJSON, err := json.Marshal(kept)
	if err != nil {
		return HomeLayout{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO home_layouts (user_id, cards_json, column_count, start_page, updated_at) "+
		"VALUES ($1, $2, $3, $4, $5) ON CONFLICT (user_id) DO UPDATE SET cards_json = excluded.cards_json, "+
		"column_count = excluded.column_count, start_page = excluded.start_page, updated_at = excluded.updated_at",
		actorID, string(cardsJSON), settings.columns, settings.startPage, now); err != nil {
		return HomeLayout{}, err
	}
	if err := tx.Commit(); err != nil {
		return HomeLayout{}, err
	}
	return layoutFor(kept, settings, true, actor), nil
}

func (h *Routes) getHomeLayout(c *httpx.Ctx) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	layout, err := h.Store.HomeLayout(c.Context(), workspaceID, actorID)
	if err != nil {
		return h.problem(c, err)
	}
	return c.OK(layout)
}

type homeLayoutBody struct {
	Cards []HomeCard `json:"cards"`
	// Optional: 1 or 2. Missing keeps the saved value.
	Columns *int64 `json:"columns"`
	// Optional: 1 to 32 characters, a-z, 0-9 or _. Missing keeps the saved value.
	StartPage *string `json:"start_page"`
}

func (h *Routes) putHomeLayout(c *httpx.Ctx) error {
	var body homeLayoutBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	if len(body.Cards) > maxHomeCards {
		return httpx.NewError(http.StatusUnprocessableEntity, "invalid_home_layout", "Invalid Home layout",
			"A Home layout may have 40 cards.")
	}
	if body.Columns != nil && *body.Columns != 1 && *body.Columns != 2 ||
		body.StartPage != nil && !validStartPage(*body.StartPage) {
		return httpx.NewError(http.StatusUnprocessableEntity, "invalid_home_layout", "Invalid Home layout",
			"Send 1 or 2 columns and a start page id of 1 to 32 characters (a-z, 0-9 or _).")
	}
	layout, err := h.Store.SaveHomeLayout(c.Context(), workspaceID, actorID, body.Cards, body.Columns, body.StartPage,
		timestamp.Now())
	if err != nil {
		return h.problem(c, err)
	}
	return c.OK(layout)
}

// ---- member suspension --------------------------------------------------------------------------------------

// SuspensionRefusedError: Settings → Members cannot suspend or resume this account (Code is the problem code).
type SuspensionRefusedError struct{ Code string }

func (e *SuspensionRefusedError) Error() string {
	return "the member cannot be suspended or resumed here: " + e.Code
}

func suspensionProblem(err error) error {
	var refused *SuspensionRefusedError
	if !errors.As(err, &refused) {
		return nil
	}
	detail := "An instance admin suspended this account. Only an instance admin can reinstate it."
	switch refused.Code {
	case "installation_admin":
		detail = "An instance admin cannot be suspended from a workspace."
	case "member_elsewhere":
		detail = "This person is also a member of another workspace. Remove them instead, or ask an instance admin."
	}
	return httpx.NewError(http.StatusConflict, refused.Code, "Member cannot be suspended or resumed", detail)
}

type suspensionBody struct {
	Suspended bool `json:"suspended"`
}

func (h *Routes) setSuspension(c *httpx.Ctx) error {
	var body suspensionBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	membershipID, err := pathID(c, "membership_id")
	if err != nil {
		return err
	}
	if err := h.Store.SetMemberSuspended(c.Context(), workspaceID, membershipID, actorID, body.Suspended,
		c.RequestID(), timestamp.Now()); err != nil {
		if problem := suspensionProblem(err); problem != nil {
			return problem
		}
		return h.problem(c, err)
	}
	return c.NoContent()
}

// SetMemberSuspended suspends or resumes a member's account from Settings → Members. It reuses the account
// suspension of Admin → Users (users.suspended_at), so it only works for an account that is a member of no other
// workspace. users.suspended_workspace_id records the workspace, and only that workspace resumes the account.
func (s *Store) SetMemberSuspended(ctx context.Context, workspaceID, membershipID, actorID id.ID, suspended bool,
	requestID string, now timestamp.Millis) error {
	err := s.setMemberSuspended(ctx, workspaceID, membershipID, actorID, suspended, requestID, now)
	// Open live and co-editing sockets re-check their access right away.
	hooks.RevalidateDocs(&workspaceID)
	return err
}

func (s *Store) setMemberSuspended(ctx context.Context, workspaceID, membershipID, actorID id.ID, suspended bool,
	requestID string, now timestamp.Millis) error {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, err := requireActor(ctx, tx, workspaceID, actorID)
	if err != nil {
		return err
	}
	// The membership is looked up in this workspace only, so a member of another workspace is not found.
	target, err := loadTarget(ctx, tx, workspaceID, membershipID)
	if err != nil {
		return err
	}
	var (
		installationAdmin, elsewhere int64
		suspendedAt                  *int64
		suspendedWorkspace           *string
	)
	err = tx.QueryRowContext(ctx, "SELECT installation_admin, suspended_at, suspended_workspace_id, "+
		"(SELECT COUNT(*) FROM memberships other WHERE other.user_id = users.id AND other.workspace_id <> $1) "+
		"AS elsewhere FROM users WHERE id = $2", workspaceID, target.userID).
		Scan(&installationAdmin, &suspendedAt, &suspendedWorkspace, &elsewhere)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	suspendedHere := suspendedAt != nil && suspendedWorkspace != nil && *suspendedWorkspace == workspaceID.String()
	reason := ""
	switch check := actor.SuspendMember(target.userID, target.role); {
	case errors.Is(check, policy.RoleForbidden):
		reason = "role_forbidden"
	case check != nil && target.userID == actorID:
		reason = "own_account"
	case check != nil:
		reason = "owner_protected"
	// A workspace does not lock out an instance admin, or someone who also works in another workspace.
	case suspended && installationAdmin != 0:
		reason = "installation_admin"
	case suspended && elsewhere != 0:
		reason = "member_elsewhere"
	// An instance admin suspended the account: only Admin → Users reinstates it.
	case suspendedAt != nil && !suspendedHere:
		reason = "suspended_by_admin"
	}
	if reason != "" {
		if err := record(ctx, tx, workspaceID, &actorID, "membership.suspension_denied", audit.Failure, "membership",
			&membershipID, requestID, map[string]any{"reason": reason, "suspended": suspended}, now); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		switch reason {
		case "role_forbidden", "own_account", "owner_protected":
			return ErrForbidden
		}
		return &SuspensionRefusedError{Code: reason}
	}
	if suspended == suspendedHere {
		return nil
	}
	userID := target.userID
	type statement struct {
		sql  string
		args []any
	}
	statements := []statement{{"UPDATE users SET suspended_at = NULL, suspended_workspace_id = NULL, " +
		"version = version + 1, updated_at = $1 WHERE id = $2", []any{now, userID}}}
	if suspended {
		statements = []statement{
			{"UPDATE users SET suspended_at = $1, suspended_workspace_id = $2, version = version + 1, " +
				"updated_at = $1 WHERE id = $3 AND suspended_at IS NULL", []any{now, workspaceID, userID}},
			// Every way in ends now: sessions, the member's own API tokens, MCP grants, sign-ins to the workspace's
			// apps and push registrations. Revoked, they stay dead after a resume.
			{"UPDATE sessions SET revoked_at = $1 WHERE user_id = $2 AND revoked_at IS NULL", []any{now, userID}},
			{"UPDATE api_tokens SET revoked_at = $1 WHERE workspace_id = $2 AND created_by = $3 " +
				"AND service_account_id IS NULL AND revoked_at IS NULL", []any{now, workspaceID, userID}},
			{"UPDATE oauth_grants SET revoked_at = $1 WHERE workspace_id = $2 AND user_id = $3 " +
				"AND revoked_at IS NULL", []any{now, workspaceID, userID}},
			{"DELETE FROM push_subscriptions WHERE user_id = $1", []any{userID}},
			{"DELETE FROM push_devices WHERE user_id = $1", []any{userID}},
		}
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement.sql, statement.args...); err != nil {
			return err
		}
	}
	if suspended {
		if err := revokeAppSignIns(ctx, tx, workspaceID, userID); err != nil {
			return err
		}
	}
	action := "membership.resumed"
	if suspended {
		action = "membership.suspended"
	}
	if err := record(ctx, tx, workspaceID, &actorID, action, audit.Success, "membership", &membershipID, requestID,
		map[string]any{"user_id": userID.String()}, now); err != nil {
		return err
	}
	return tx.Commit()
}

// revokeAppSignIns ends the member's sign-ins to the workspace's apps (apps::revoke_member).
func revokeAppSignIns(ctx context.Context, tx *sql.Tx, workspaceID, userID id.ID) error {
	for _, table := range []string{"app_oidc_tokens", "app_oidc_codes"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE user_id = $1 AND app_id IN "+
			"(SELECT id FROM workspace_apps WHERE workspace_id = $2)", userID, workspaceID); err != nil {
			return err
		}
	}
	return nil
}

// forkRemoveMemberInTx is the fork's part of a member's removal: a suspension that this workspace set ends with the
// membership (it must not lock the person out of their whole account), their private agent memory here goes, and
// their sign-ins to the workspace's apps end. It reports whether a suspension was lifted.
func forkRemoveMemberInTx(ctx context.Context, tx *sql.Tx, workspaceID, userID id.ID, now timestamp.Millis) (bool, error) {
	result, err := tx.ExecContext(ctx, "UPDATE users SET suspended_at = NULL, suspended_workspace_id = NULL, "+
		"version = version + 1, updated_at = $1 WHERE id = $2 AND suspended_workspace_id = $3 "+
		"AND suspended_at IS NOT NULL", now, userID, workspaceID)
	if err != nil {
		return false, err
	}
	lifted, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_memory_scopes WHERE workspace_id = $1 AND owner_user_id = $2",
		workspaceID, userID); err != nil {
		return false, err
	}
	return lifted > 0, revokeAppSignIns(ctx, tx, workspaceID, userID)
}

// invitationLogo is the logo of an invitation's workspace as a data: URL. A logo that cannot be read is left out:
// the invitation works without it.
func (h *Routes) invitationLogo(ctx context.Context, workspaceID id.ID) *string {
	logo := h.invitationLogoImage(ctx, workspaceID)
	if logo == nil {
		return nil
	}
	url := "data:" + logo.MimeType + ";base64," + base64.StdEncoding.EncodeToString(logo.Bytes)
	return &url
}

// invitationLogoImage is the workspace's logo for the invitation page and email (Rust invitation_logo); nil without
// one or when it cannot be read.
func (h *Routes) invitationLogoImage(ctx context.Context, workspaceID id.ID) *mailer.EmailImage {
	if h.Uploads == nil {
		return nil
	}
	var mimeType, storageKey string
	if err := h.Store.db.Pool().QueryRowContext(ctx, "SELECT l.mime_type, b.storage_key FROM workspace_logos l "+
		"JOIN attachment_blobs b ON b.id = l.blob_id WHERE l.workspace_id = $1", workspaceID).
		Scan(&mimeType, &storageKey); err != nil {
		return nil
	}
	image, err := h.Uploads.ReadBlob(ctx, storageKey)
	if err != nil {
		return nil
	}
	return &mailer.EmailImage{MimeType: mimeType, Bytes: image}
}
