package drive

// Public links to one Drive file or folder (/s/<token>, repositories/drive_shares.rs and drive_share_routes.rs).
// Only the token's SHA-256 is stored. A link works while it is not revoked, not expired, and its file or folder is
// live; a folder link reaches only what is below that folder. Members make and see links; the creator, or a member
// with drive.shares.manage, turns one off. A link with a password answers only locked until the password is given;
// then the browser gets a pass (an HMAC of the link id and an expiry, keyed by a subkey of the app key) for one
// hour. Every failure answers the same 404 drive_share_not_found.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"golang.org/x/crypto/hkdf"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/password"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
	"github.com/coollabsio/orbit/server/internal/session"
)

const (
	passLifetimeMillis = 60 * 60 * 1000
	passHeader         = "X-Orbit-Share-Pass"
	shareColumns       = "id, node_id, created_by, created_at, expires_at, password_hash, download_count, revoked_at"
)

// Share is a public link as members see it (the token is shown once, when the link is made).
type Share struct {
	ID            id.ID             `json:"id"`
	NodeID        id.ID             `json:"node_id"`
	CreatedBy     *id.ID            `json:"created_by"`
	CreatedAt     timestamp.Millis  `json:"created_at"`
	ExpiresAt     *timestamp.Millis `json:"expires_at"`
	HasPassword   bool              `json:"has_password"`
	DownloadCount int64             `json:"download_count"`
	RevokedAt     *timestamp.Millis `json:"revoked_at"`
	CanRevoke     bool              `json:"can_revoke"`
}

// ShareAccess is a link that works now, found by its token.
type ShareAccess struct {
	ShareID, WorkspaceID, NodeID id.ID
	PasswordHash                 *string
	ExpiresAt                    *timestamp.Millis
}

// ShareRepository is DriveShareRepository.
type ShareRepository struct{ db *db.Database }

func NewShareRepository(database *db.Database) *ShareRepository {
	return &ShareRepository{db: database}
}

// Create makes a link to a live file or folder.
func (r *ShareRepository) Create(ctx context.Context, workspaceID, userID, nodeID id.ID, tokenHash string,
	expiresAt *timestamp.Millis, passwordHash *string, requestID string, now timestamp.Millis) (Share, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Share{}, err
	}
	defer tx.Rollback()
	actor, err := RequireActor(ctx, tx, workspaceID, userID)
	if err != nil {
		return Share{}, err
	}
	if _, err := LiveChain(ctx, tx, workspaceID, nodeID, &userID); err != nil {
		return Share{}, err
	}
	shareID := id.New()
	var expires *int64
	if expiresAt != nil {
		value := int64(*expiresAt)
		expires = &value
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO drive_shares (id, workspace_id, node_id, token_hash, created_by, "+
		"created_at, expires_at, password_hash) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)",
		shareID, workspaceID, nodeID, tokenHash, userID, int64(now), expires, passwordHash); err != nil {
		return Share{}, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &userID, Action: "drive.share_created",
		Outcome: audit.Success, ResourceType: "drive_node", ResourceID: &nodeID, RequestID: requestID,
		Metadata: map[string]any{"share_id": shareID.String(), "expires_at": expires}, Now: now}); err != nil {
		return Share{}, err
	}
	share, err := loadShare(ctx, tx, workspaceID, shareID, actor)
	if err != nil {
		return Share{}, err
	}
	return share, tx.Commit()
}

// List is the links of a live file or folder, newest first, also revoked and expired ones.
func (r *ShareRepository) List(ctx context.Context, workspaceID, userID, nodeID id.ID) ([]Share, error) {
	q := r.db.Pool()
	actor, err := RequireActor(ctx, q, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	if _, err := LiveChain(ctx, q, workspaceID, nodeID, &userID); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, "SELECT "+shareColumns+" FROM drive_shares WHERE workspace_id = $1 AND "+
		"node_id = $2 ORDER BY created_at DESC, id DESC LIMIT 200", workspaceID, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	shares := []Share{}
	for rows.Next() {
		share, err := scanShare(rows, actor)
		if err != nil {
			return nil, err
		}
		shares = append(shares, share)
	}
	return shares, rows.Err()
}

// Revoke turns a link off at once. Turning off a link that is already off changes nothing.
func (r *ShareRepository) Revoke(ctx context.Context, workspaceID, userID, shareID id.ID, requestID string,
	now timestamp.Millis) (Share, error) {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return Share{}, err
	}
	defer tx.Rollback()
	actor, err := RequireActor(ctx, tx, workspaceID, userID)
	if err != nil {
		return Share{}, err
	}
	share, err := loadShare(ctx, tx, workspaceID, shareID, actor)
	if err != nil {
		return Share{}, err
	}
	if !share.CanRevoke {
		return Share{}, ErrForbidden
	}
	if share.RevokedAt == nil {
		if _, err := tx.ExecContext(ctx, "UPDATE drive_shares SET revoked_at = $1 WHERE id = $2", int64(now), shareID); err != nil {
			return Share{}, err
		}
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &userID, Action: "drive.share_revoked",
			Outcome: audit.Success, ResourceType: "drive_node", ResourceID: &share.NodeID, RequestID: requestID,
			Metadata: map[string]any{"share_id": shareID.String()}, Now: now}); err != nil {
			return Share{}, err
		}
	}
	if share, err = loadShare(ctx, tx, workspaceID, shareID, actor); err != nil {
		return Share{}, err
	}
	return share, tx.Commit()
}

// Resolve is the link with this token hash when it works now: not revoked, not expired, its node live.
func (r *ShareRepository) Resolve(ctx context.Context, tokenHash string, now timestamp.Millis) (*ShareAccess, error) {
	q := r.db.Pool()
	var access ShareAccess
	var expiresAt sql.NullInt64
	err := q.QueryRowContext(ctx, "SELECT id, workspace_id, node_id, password_hash, expires_at FROM drive_shares "+
		"WHERE token_hash = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > $2)", tokenHash,
		int64(now)).Scan(&access.ShareID, &access.WorkspaceID, &access.NodeID, &access.PasswordHash, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if expiresAt.Valid {
		value := timestamp.Millis(expiresAt.Int64)
		access.ExpiresAt = &value
	}
	if _, err := LiveChain(ctx, q, access.WorkspaceID, access.NodeID, nil); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &access, nil
}

// SharedNode is the shared file or folder itself.
func (r *ShareRepository) SharedNode(ctx context.Context, access *ShareAccess) (Node, error) {
	return LoadNode(ctx, r.db.Pool(), access.WorkspaceID, access.NodeID)
}

// Folder is a folder of a folder link (nil: the shared folder) and the folders from the shared one down to it, with
// its items by name.
func (r *ShareRepository) Folder(ctx context.Context, access *ShareAccess, folderID *id.ID, paging Paging) ([]Crumb, NodePage, error) {
	q := r.db.Pool()
	folder := access.NodeID
	if folderID != nil {
		folder = *folderID
	}
	path, err := belowShare(ctx, q, access, folder, Folder)
	if err != nil {
		return nil, NodePage{}, err
	}
	scope, err := ScopeOf(ctx, q, &access.NodeID)
	if err != nil {
		return nil, NodePage{}, err
	}
	page, err := ListChildren(ctx, q, access.WorkspaceID, &folder, SortName, false, paging, Visible{Scope: scope})
	return path, page, err
}

// Object is where the bytes of a live file of the link are: the shared file, or a file below the shared folder.
func (r *ShareRepository) Object(ctx context.Context, access *ShareAccess, nodeID id.ID) (Object, error) {
	q := r.db.Pool()
	if _, err := belowShare(ctx, q, access, nodeID, File); err != nil {
		return Object{}, err
	}
	object, found, err := readyObject(ctx, q, nodeID)
	if err != nil {
		return Object{}, err
	}
	if !found {
		return Object{}, ErrNotFound
	}
	return object, nil
}

// CountDownload counts a download of the link.
func (r *ShareRepository) CountDownload(ctx context.Context, shareID id.ID) error {
	tx, err := r.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE drive_shares SET download_count = download_count + 1 WHERE id = $1",
		shareID); err != nil {
		return err
	}
	return tx.Commit()
}

// belowShare is the folders from the shared node down to nodeID (both included) when nodeID is a live node of kind
// at or below the shared node; ErrNotFound otherwise, so nothing outside the link can be named.
func belowShare(ctx context.Context, q db.Querier, access *ShareAccess, nodeID id.ID, kind Kind) ([]Crumb, error) {
	chain, err := LiveChain(ctx, q, access.WorkspaceID, nodeID, nil)
	if err != nil {
		return nil, err
	}
	start := -1
	for i, link := range chain {
		if link.ID == access.NodeID {
			start = i
			break
		}
	}
	if start < 0 || chain[len(chain)-1].Kind != kind {
		return nil, ErrNotFound
	}
	// A chat folder nested below the shared folder is not part of the link.
	for _, link := range chain[start:] {
		if !sameScope(link.Scope, chain[start].Scope) {
			return nil, ErrNotFound
		}
	}
	crumbs := make([]Crumb, 0, len(chain)-start)
	for _, link := range chain[start:] {
		crumbs = append(crumbs, Crumb{ID: link.ID, Name: link.Name})
	}
	return crumbs, nil
}

func sameScope(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func loadShare(ctx context.Context, q db.Querier, workspaceID, shareID id.ID, actor *policy.Actor) (Share, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+shareColumns+" FROM drive_shares WHERE id = $1 AND workspace_id = $2",
		shareID, workspaceID)
	if err != nil {
		return Share{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return Share{}, err
		}
		return Share{}, ErrNotFound
	}
	return scanShare(rows, actor)
}

func scanShare(rows *sql.Rows, actor *policy.Actor) (Share, error) {
	var share Share
	var createdAt int64
	var expiresAt, revokedAt sql.NullInt64
	var passwordHash sql.NullString
	if err := rows.Scan(&share.ID, &share.NodeID, &share.CreatedBy, &createdAt, &expiresAt, &passwordHash,
		&share.DownloadCount, &revokedAt); err != nil {
		return Share{}, err
	}
	share.CreatedAt = timestamp.Millis(createdAt)
	if expiresAt.Valid {
		value := timestamp.Millis(expiresAt.Int64)
		share.ExpiresAt = &value
	}
	if revokedAt.Valid {
		value := timestamp.Millis(revokedAt.Int64)
		share.RevokedAt = &value
	}
	share.HasPassword = passwordHash.Valid
	// can_revoke_drive_share: the member who made it, or those who manage links.
	share.CanRevoke = (share.CreatedBy != nil && *share.CreatedBy == actor.UserID) || actor.Can(policy.DriveSharesManage)
	return share, nil
}

// SharePasses issues and checks the pass of a password link.
type SharePasses struct{ key [32]byte }

func NewSharePasses(appKey [32]byte) *SharePasses {
	var passes SharePasses
	reader := hkdf.New(sha256.New, appKey[:], nil, []byte("orbit drive share pass v1"))
	if _, err := io.ReadFull(reader, passes.key[:]); err != nil {
		panic(err)
	}
	return &passes
}

func (p *SharePasses) mac(payload []byte) []byte {
	mac := hmac.New(sha256.New, p.key[:])
	mac.Write(payload)
	return mac.Sum(nil)
}

func (p *SharePasses) Issue(shareID id.ID, expiresAt timestamp.Millis) string {
	pass := []byte(shareID.String())
	pass = binary.BigEndian.AppendUint64(pass, uint64(expiresAt))
	pass = append(pass, p.mac(pass)...)
	return base64.RawURLEncoding.EncodeToString(pass)
}

func (p *SharePasses) Verify(pass string, shareID id.ID, now timestamp.Millis) bool {
	raw, err := base64.RawURLEncoding.DecodeString(pass)
	if err != nil || len(raw) != 36+8+32 {
		return false
	}
	payload, signature := raw[:44], raw[44:]
	if !hmac.Equal(p.mac(payload), signature) {
		return false
	}
	expiresAt := int64(binary.BigEndian.Uint64(payload[36:]))
	return string(payload[:36]) == shareID.String() && int64(now) < expiresAt
}

// NewToken is a new link token (32 random bytes, base64url) and its stored hash.
func NewToken() (string, string) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	return token, tokenHash(token)
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

type shareRoutes struct {
	auth         *session.Authenticator
	drive        *Service
	shares       *ShareRepository
	passwords    *password.Executor
	throttler    *identity.Throttler
	passes       *SharePasses
	publicOrigin string
}

// RegisterShares adds the share routes; only with an app key (the tokens are signed with it).
func RegisterShares(r *httpx.Router, auth *session.Authenticator, drive *Service, appKey [32]byte, publicOrigin string) error {
	passwords, err := password.NewExecutor(password.NewService(), 2)
	if err != nil {
		return err
	}
	database := drive.Repository().Database()
	h := &shareRoutes{auth: auth, drive: drive, shares: NewShareRepository(database), passwords: passwords,
		throttler: identity.NewThrottler("drive_share", database), passes: NewSharePasses(appKey),
		publicOrigin: strings.TrimRight(publicOrigin, "/")}
	r.Handle("GET /api/v1/workspaces/{workspace_id}/drive/nodes/{node_id}/shares", h.list)
	r.Handle("POST /api/v1/workspaces/{workspace_id}/drive/nodes/{node_id}/shares", h.create)
	r.Handle("POST /api/v1/workspaces/{workspace_id}/drive/shares/{share_id}/revoke", h.revoke)
	r.Handle("GET /api/v1/public/drive/shares/{token}", h.open)
	r.Handle("POST /api/v1/public/drive/shares/{token}/unlock", h.unlock)
	r.Handle("GET /api/v1/public/drive/shares/{token}/folder", h.folder)
	r.Handle("GET /api/v1/public/drive/shares/{token}/download", h.download)
	return nil
}

func (h *shareRoutes) member(c *httpx.Ctx, name string) (Caller, id.ID, error) {
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return Caller{}, id.ID{}, err
	}
	value, err := pathID(c, name)
	return caller, value, err
}

func memberProblem(err error) error {
	if errors.Is(err, ErrForbidden) {
		return httpx.NewError(http.StatusForbidden, "drive_forbidden", "Not allowed",
			"Only the member who made the link, or workspace owners and admins, may turn it off.")
	}
	return Problem(err)
}

func (h *shareRoutes) create(c *httpx.Ctx) error {
	var body struct {
		ExpiresAt *timestamp.Millis `json:"expires_at"`
		Password  *string           `json:"password"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	caller, nodeID, err := h.member(c, "node_id")
	if err != nil {
		return err
	}
	now := timestamp.Now()
	if body.ExpiresAt != nil && *body.ExpiresAt <= now {
		return httpx.NewError(http.StatusUnprocessableEntity, "drive_share_expired", "Expiry in the past",
			"The link must expire in the future.")
	}
	var passwordHash *string
	if body.Password != nil && *body.Password != "" {
		hash, err := h.passwords.Hash(c.Context(), *body.Password)
		if err != nil {
			detail := "A link password has 12 to 128 characters."
			if errors.Is(err, password.ErrCommonPassword) {
				detail = "The password is too common. Pick another one."
			}
			return httpx.NewError(http.StatusUnprocessableEntity, "drive_share_invalid_password", "Invalid password", detail)
		}
		passwordHash = &hash
	}
	token, hash := NewToken()
	share, err := h.shares.Create(c.Context(), caller.WorkspaceID, caller.UserID, nodeID, hash, body.ExpiresAt,
		passwordHash, c.RequestID(), now)
	if err != nil {
		return memberProblem(err)
	}
	return c.Created(map[string]any{"share": share, "url": h.publicOrigin + "/s/" + token})
}

func (h *shareRoutes) list(c *httpx.Ctx) error {
	caller, nodeID, err := h.member(c, "node_id")
	if err != nil {
		return err
	}
	items, err := h.shares.List(c.Context(), caller.WorkspaceID, caller.UserID, nodeID)
	if err != nil {
		return memberProblem(err)
	}
	return c.OK(map[string]any{"items": items})
}

func (h *shareRoutes) revoke(c *httpx.Ctx) error {
	caller, shareID, err := h.member(c, "share_id")
	if err != nil {
		return err
	}
	share, err := h.shares.Revoke(c.Context(), caller.WorkspaceID, caller.UserID, shareID, c.RequestID(), timestamp.Now())
	if err != nil {
		return memberProblem(err)
	}
	return c.OK(share)
}

// publicNode is a node as a link shows it (PublicDriveNode).
type publicNode struct {
	ID           id.ID            `json:"id"`
	Kind         Kind             `json:"kind"`
	Name         string           `json:"name"`
	Size         *int64           `json:"size"`
	Mime         *string          `json:"mime"`
	UpdatedAt    timestamp.Millis `json:"updated_at"`
	Media        *Media           `json:"media"`
	ThumbnailURL *string          `json:"thumbnail_url,omitempty"`
	PosterURL    *string          `json:"poster_url,omitempty"`
}

func publicOf(node Node) publicNode {
	return publicNode{ID: node.ID, Kind: node.Kind, Name: node.Name, Size: node.Size, Mime: node.Mime,
		UpdatedAt: node.UpdatedAt, Media: node.Media, ThumbnailURL: node.ThumbnailURL, PosterURL: node.PosterURL}
}

func publicProblem(err error) error {
	var storage *StorageError
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrNoStorage) {
		if errors.As(err, &storage) || !isDriveError(err) {
			slog.Error("public Drive link failed", "error", err)
		}
	}
	return httpx.NewError(http.StatusNotFound, "drive_share_not_found", "Link not available",
		"This link does not exist, was turned off or has expired.").WithInstance("/api/v1/public/drive/shares")
}

func isDriveError(err error) bool {
	for _, known := range []error{ErrForbidden, ErrInvalidName, ErrNameTaken, ErrNotAFolder, ErrMoveCycle,
		ErrNotTrashed, ErrUploadIncomplete, ErrTooLarge, ErrInvalidPart, ErrTooManyItems, ErrNotMedia} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

func (h *shareRoutes) resolve(c *httpx.Ctx) (*ShareAccess, error) {
	token := c.Path("token")
	// A real token is 43 base64url characters; anything else is not looked up.
	if len(token) != 43 || strings.ContainsFunc(token, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) {
		return nil, publicProblem(ErrNotFound)
	}
	access, err := h.shares.Resolve(c.Context(), tokenHash(token), timestamp.Now())
	if err != nil {
		return nil, publicProblem(err)
	}
	if access == nil {
		return nil, publicProblem(ErrNotFound)
	}
	return access, nil
}

func (h *shareRoutes) unlocked(access *ShareAccess, pass *string, now timestamp.Millis) bool {
	return access.PasswordHash == nil || (pass != nil && h.passes.Verify(*pass, access.ShareID, now))
}

func headerPass(c *httpx.Ctx) *string {
	values := c.R.Header.Values(passHeader)
	if len(values) == 0 {
		return nil
	}
	return &values[0]
}

func (h *shareRoutes) unlockedAccess(c *httpx.Ctx, pass *string) (*ShareAccess, error) {
	access, err := h.resolve(c)
	if err != nil {
		return nil, err
	}
	if !h.unlocked(access, pass, timestamp.Now()) {
		return nil, httpx.NewError(http.StatusUnauthorized, "drive_share_locked", "Password needed",
			"This link needs its password.").WithInstance("/api/v1/public/drive/shares")
	}
	return access, nil
}

func (h *shareRoutes) open(c *httpx.Ctx) error {
	access, err := h.resolve(c)
	if err != nil {
		return err
	}
	if !h.unlocked(access, headerPass(c), timestamp.Now()) {
		return c.OK(map[string]any{"locked": true, "node": nil, "expires_at": nil})
	}
	node, err := h.shares.SharedNode(c.Context(), access)
	if err != nil {
		return publicProblem(err)
	}
	nodes := []Node{node}
	h.drive.SignMedia(access.WorkspaceID, nodes)
	return c.OK(map[string]any{"locked": false, "node": publicOf(nodes[0]), "expires_at": access.ExpiresAt})
}

func (h *shareRoutes) pass(access *ShareAccess) map[string]any {
	now := int64(timestamp.Now())
	// Never past the link's own expiry.
	expiresAt := now + passLifetimeMillis
	if access.ExpiresAt != nil {
		expiresAt = min(int64(*access.ExpiresAt), expiresAt)
	}
	return map[string]any{"pass": h.passes.Issue(access.ShareID, timestamp.Millis(expiresAt)),
		"expires_at": timestamp.Millis(expiresAt)}
}

func (h *shareRoutes) unlock(c *httpx.Ctx) error {
	var body struct {
		Password string `json:"password"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	access, err := h.resolve(c)
	if err != nil {
		return err
	}
	if access.PasswordHash == nil {
		return c.OK(h.pass(access))
	}
	now := timestamp.Now()
	reservation, retryAfter := h.throttler.Reserve(c.Context(), access.ShareID.String(), c.Info.ClientIP, now)
	if retryAfter > 0 {
		c.W.Header().Set("Retry-After", strconv.FormatInt(max(int64(retryAfter.Seconds()), 1), 10))
		return httpx.NewError(http.StatusTooManyRequests, "drive_share_throttled", "Too many attempts",
			"Too many wrong passwords. Try again later.").WithInstance("/api/v1/public/drive/shares")
	}
	verification, err := h.passwords.Verify(c.Context(), body.Password, *access.PasswordHash)
	if err != nil || !verification.Valid {
		h.throttler.Failure(c.Context(), reservation, now)
		return httpx.NewError(http.StatusForbidden, "drive_share_wrong_password", "Wrong password",
			"The password is not right.").WithInstance("/api/v1/public/drive/shares")
	}
	h.throttler.Success(c.Context(), reservation)
	return c.OK(h.pass(access))
}

func (h *shareRoutes) folder(c *httpx.Ctx) error {
	var query struct {
		FolderID *string `json:"folder_id"`
		Offset   *int64  `json:"offset"`
		Limit    *int64  `json:"limit"`
	}
	if err := c.DecodeQuery(&query); err != nil {
		return err
	}
	access, err := h.unlockedAccess(c, headerPass(c))
	if err != nil {
		return err
	}
	var folderID *id.ID
	if query.FolderID != nil {
		parsed, err := id.Parse(*query.FolderID)
		if err != nil {
			return publicProblem(ErrNotFound)
		}
		folderID = &parsed
	}
	path, page, err := h.shares.Folder(c.Context(), access, folderID, NewPaging(query.Offset, query.Limit))
	if err != nil {
		return publicProblem(err)
	}
	h.drive.SignMedia(access.WorkspaceID, page.Items)
	items := make([]publicNode, 0, len(page.Items))
	for _, node := range page.Items {
		items = append(items, publicOf(node))
	}
	return c.OK(map[string]any{"path": path, "items": items, "next_offset": page.NextOffset})
}

func (h *shareRoutes) download(c *httpx.Ctx) error {
	var query struct {
		NodeID *string `json:"node_id"`
		Inline bool    `json:"inline" default:""`
		Pass   *string `json:"pass"`
	}
	if err := c.DecodeQuery(&query); err != nil {
		return err
	}
	access, err := h.unlockedAccess(c, query.Pass)
	if err != nil {
		return err
	}
	nodeID := access.NodeID
	if query.NodeID != nil {
		if nodeID, err = id.Parse(*query.NodeID); err != nil {
			return publicProblem(ErrNotFound)
		}
	}
	object, err := h.shares.Object(c.Context(), access, nodeID)
	if err != nil {
		return publicProblem(err)
	}
	name := object.Name
	if query.Inline {
		name = ""
	}
	url, err := h.drive.ObjectURL(access.WorkspaceID, object.R2Key, name)
	if err != nil {
		return publicProblem(err)
	}
	if !query.Inline {
		if err := h.shares.CountDownload(c.Context(), access.ShareID); err != nil {
			slog.Warn("counting a Drive link download", "error", err)
		}
	}
	header := c.W.Header()
	header.Set("Location", url)
	header.Set("Cache-Control", "no-store")
	header.Set("Referrer-Policy", "no-referrer")
	return c.Status(http.StatusFound)
}
