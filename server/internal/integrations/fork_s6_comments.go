package integrations

// Fork (S6): GitHub comment sync (Rust github_comments.rs). Inbound: an issue_comment webhook delivery becomes a
// note of the synced task (tasks.ApplyGithubComment). Outbound: the github.comment job posts, edits or deletes a
// member's note on GitHub with an installation token of the workspace's GitHub App.

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

const maxNoteChars = 100_000

// githubCommentWebhook files an issue_comment delivery; true when a note changed.
func githubCommentWebhook(ctx context.Context, database *db.Database, workspaceID id.ID, appID int64,
	payload map[string]any, requestID string) (bool, error) {
	action, _ := payload["action"].(string)
	if action != "created" && action != "edited" && action != "deleted" {
		return false, nil
	}
	var slug *string
	if err := database.Pool().QueryRowContext(ctx, "SELECT slug FROM github_apps WHERE workspace_id = $1 AND app_id = $2",
		workspaceID, appID).Scan(&slug); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	comment, _ := payload["comment"].(map[string]any)
	issue, _ := payload["issue"].(map[string]any)
	if comment == nil || issue == nil || writtenByApp(comment, appID, slug) {
		return false, nil
	}
	parsed, ok := parseGithubComment(comment)
	if !ok {
		return false, nil
	}
	number, ok := jsonInt(issue["number"])
	if !ok || number <= 0 {
		return false, nil
	}
	kind := "issue"
	if _, isPull := issue["pull_request"]; isPull {
		kind = "pull_request"
	}
	repository, _ := pointer(payload, "repository", "full_name").(string)
	installation, _ := jsonInt(pointer(payload, "installation", "id"))
	var owner string
	if err := database.Pool().QueryRowContext(ctx, "SELECT user_id FROM memberships WHERE workspace_id = $1 "+
		"AND role = 'owner' LIMIT 1", workspaceID).Scan(&owner); err != nil {
		return false, err
	}
	actorID, err := id.Parse(owner)
	if err != nil {
		return false, err
	}
	return tasks.NewStore(database).ApplyGithubComment(ctx, workspaceID, actorID, tasks.GithubThread{
		Repository: repository, Number: number, Kind: kind, InstallationID: installation}, action, parsed, requestID,
		timestamp.Now())
}

func pointer(value any, path ...string) any {
	for _, key := range path {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}
	return value
}

func jsonInt(value any) (int64, bool) {
	switch v := value.(type) {
	case float64:
		if v == float64(int64(v)) {
			return int64(v), true
		}
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case int64:
		return v, true
	}
	return 0, false
}

// writtenByApp: the comment is Orbit's own copy (posted with the App), so it is not filed again.
func writtenByApp(comment map[string]any, appID int64, slug *string) bool {
	if via, ok := jsonInt(pointer(comment, "performed_via_github_app", "id")); ok && via == appID {
		return true
	}
	login, _ := pointer(comment, "user", "login").(string)
	return slug != nil && login == *slug+"[bot]"
}

func parseGithubComment(comment map[string]any) (tasks.GithubComment, bool) {
	commentID, ok := jsonInt(comment["id"])
	if !ok || commentID <= 0 {
		return tasks.GithubComment{}, false
	}
	body, _ := comment["body"].(string)
	if len([]rune(body)) > maxNoteChars {
		slog.Warn("GitHub comment too long for a note; skipped", "id", commentID)
		return tasks.GithubComment{}, false
	}
	login := "ghost"
	if value, ok := pointer(comment, "user", "login").(string); ok && len(value) >= 1 && len(value) <= 100 &&
		strings.IndexFunc(value, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_[]", r))
		}) < 0 {
		login = value
	}
	var avatar *string
	if value, ok := pointer(comment, "user", "avatar_url").(string); ok &&
		strings.HasPrefix(value, "https://avatars.githubusercontent.com/") && len(value) <= 500 {
		avatar = &value
	}
	return tasks.GithubComment{ID: commentID, Body: body, Login: login, AvatarURL: avatar}, true
}

// CommentSyncer runs the github.comment job.
type CommentSyncer struct {
	database *db.Database
	appKey   *[32]byte
	base     string
	client   *http.Client
}

// NewCommentSyncer: development may point the API at ORBIT_DEV_GITHUB_API_URL.
func NewCommentSyncer(database *db.Database, appKey *[32]byte, development bool) *CommentSyncer {
	base := "https://api.github.com"
	if development {
		if value := os.Getenv("ORBIT_DEV_GITHUB_API_URL"); value != "" {
			base = value
		}
	}
	return &CommentSyncer{database: database, appKey: appKey, base: strings.TrimRight(base, "/"),
		client: &http.Client{Timeout: 30 * time.Second}}
}

type apiFailure struct {
	status int
	retry  bool
}

func (f *apiFailure) Error() string { return fmt.Sprintf("status %d", f.status) }

func (s *CommentSyncer) call(ctx context.Context, method, path, token string, body any) (map[string]any, *apiFailure) {
	var reader io.Reader
	if body != nil {
		encoded, _ := json.Marshal(body)
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, s.base+path, reader)
	if err != nil {
		return nil, &apiFailure{retry: true}
	}
	request.Header.Set("User-Agent", "Orbit")
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	request.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := s.client.Do(request)
	if err != nil {
		return nil, &apiFailure{retry: true}
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, &apiFailure{status: response.StatusCode,
			retry: response.StatusCode >= 500 || response.StatusCode == 403 || response.StatusCode == 429}
	}
	var value map[string]any
	_ = json.Unmarshal(data, &value)
	return value, nil
}

func jobFailure(what string, f *apiFailure) error {
	status := "None"
	if f.status != 0 {
		status = "Some(" + strconv.Itoa(f.status) + ")"
	}
	message := "GitHub " + what + " failed (status " + status + ")"
	slog.Warn(message)
	if f.retry {
		return jobs.Retryable(message)
	}
	return jobs.Permanent(message)
}

// appJWT is the GitHub App's JWT (RS256, 9 minutes, issued a minute back).
func appJWT(appID int64, privateKey string) (string, bool) {
	block, _ := pem.Decode([]byte(privateKey))
	var der []byte
	if block != nil {
		der = block.Bytes
	} else {
		var lines []string
		for _, line := range strings.Split(privateKey, "\n") {
			if !strings.HasPrefix(line, "-----") {
				lines = append(lines, strings.TrimSpace(line))
			}
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.Join(lines, ""))
		if err != nil {
			return "", false
		}
		der = decoded
	}
	var key *rsa.PrivateKey
	if parsed, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		key = parsed
	} else if parsed, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		key, _ = parsed.(*rsa.PrivateKey)
	}
	if key == nil {
		return "", false
	}
	now := time.Now().Unix()
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iat": now - 60, "exp": now + 540, "iss": strconv.FormatInt(appID, 10)})
	message := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(message))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", false
	}
	return message + "." + base64.RawURLEncoding.EncodeToString(signature), true
}

func (s *CommentSyncer) installationToken(ctx context.Context, appID int64, privateKey string, installationID int64) (string, error) {
	jwt, ok := appJWT(appID, privateKey)
	if !ok {
		return "", jobs.Permanent("the GitHub App key is invalid")
	}
	value, f := s.call(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", installationID), jwt, nil)
	if f != nil {
		return "", jobFailure("installation token", f)
	}
	token, _ := value["token"].(string)
	if token == "" {
		return "", jobs.Retryable("GitHub sent no installation token")
	}
	return token, nil
}

// Run is the github.comment job handler (Rust sync_note).
func (s *CommentSyncer) Run(ctx context.Context, job jobs.JobContext) error {
	var payload map[string]any
	_ = json.Unmarshal(job.Job.Payload, &payload)
	field := func(name string) string { value, _ := payload[name].(string); return value }
	workspaceID, taskID, commentID := field("workspace_id"), field("task_id"), field("comment_id")
	unavailable := func(err error) error { return jobs.Retryable(err.Error()) }
	var repository string
	var number, installation, appID int64
	var paused int64
	var sealedKey []byte
	err := s.database.Pool().QueryRowContext(ctx, "SELECT github_issue_links.repository, github_issue_links.issue_number, "+
		"github_issue_links.sync_paused, github_project_connections.installation_id, github_apps.app_id, "+
		"github_apps.private_key_encrypted FROM github_issue_links JOIN tasks ON tasks.id = github_issue_links.task_id "+
		"JOIN github_project_connections ON github_project_connections.project_id = tasks.project_id "+
		"AND github_project_connections.workspace_id = github_issue_links.workspace_id "+
		"AND github_project_connections.repository = github_issue_links.repository "+
		"JOIN github_apps ON github_apps.workspace_id = github_issue_links.workspace_id "+
		"WHERE github_issue_links.task_id = $1 AND github_issue_links.workspace_id = $2", taskID, workspaceID).Scan(
		&repository, &number, &paused, &installation, &appID, &sealedKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return unavailable(err)
	}
	if paused != 0 {
		return nil
	}
	var body, displayName string
	var bodyJSON, login, serviceAccount *string
	var githubID *int64
	noteErr := s.database.Pool().QueryRowContext(ctx, "SELECT task_comments.body, task_comments.body_json, "+
		"task_comments.github_comment_id, task_comments.github_author_login, users.display_name, "+
		"service_accounts.name AS service_account_name FROM task_comments JOIN users ON users.id = task_comments.author_id "+
		"LEFT JOIN service_accounts ON service_accounts.id = task_comments.author_service_account_id "+
		"WHERE task_comments.id = $1 AND task_comments.workspace_id = $2", commentID, workspaceID).Scan(&body, &bodyJSON,
		&githubID, &login, &displayName, &serviceAccount)
	if noteErr != nil && !errors.Is(noteErr, sql.ErrNoRows) {
		return unavailable(noteErr)
	}
	found := noteErr == nil
	if found && login != nil {
		return nil
	}
	queued, hasQueued := jsonInt(payload["github_comment_id"])
	if !found && !hasQueued {
		return nil
	}
	if s.appKey == nil {
		return jobs.Permanent("Orbit has no app key")
	}
	privateKey, err := secretbox.DecryptSecret(s.appKey, sealedKey)
	if err != nil {
		return jobs.Permanent("the GitHub App key cannot be decrypted")
	}
	token, err := s.installationToken(ctx, appID, privateKey, installation)
	if err != nil {
		return err
	}
	commentPath := func(githubID int64) string {
		return fmt.Sprintf("/repos/%s/issues/comments/%d", repository, githubID)
	}
	remove := func(githubID int64) error {
		if _, f := s.call(ctx, http.MethodDelete, commentPath(githubID), token, nil); f != nil && f.status != 404 {
			return jobFailure("comment delete", f)
		}
		return nil
	}
	if !found {
		return remove(queued)
	}
	author := displayName
	if serviceAccount != nil {
		author = *serviceAccount
	}
	text := tasks.GithubNoteBody(body, bodyJSON, author)
	if githubID != nil {
		// The GitHub copy was deleted on GitHub: the note stays as it is.
		if _, f := s.call(ctx, http.MethodPatch, commentPath(*githubID), token, map[string]any{"body": text}); f != nil &&
			f.status != 404 {
			return jobFailure("comment edit", f)
		}
		return nil
	}
	created, f := s.call(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/comments", repository, number), token,
		map[string]any{"body": text})
	if f != nil {
		return jobFailure("comment create", f)
	}
	newID, ok := jsonInt(created["id"])
	if !ok {
		return jobs.Permanent("GitHub sent no comment id")
	}
	stored, err := s.database.Pool().ExecContext(ctx, "UPDATE task_comments SET github_comment_id = $1 WHERE id = $2 "+
		"AND github_comment_id IS NULL", newID, commentID)
	if err != nil {
		return unavailable(err)
	}
	if n, _ := stored.RowsAffected(); n == 0 {
		// The note was deleted while it was posted.
		return remove(newID)
	}
	return nil
}

// githubTaskLabels is the item's GitHub labels without the sync label (case-insensitive): a name of 1 to 100
// characters, the color as #rrggbb (GitHub's gray without a valid one).
func githubTaskLabels(labels []any, syncLabel string) []tasks.GithubLabel {
	sync := strings.ToLower(syncLabel)
	result := []tasks.GithubLabel{}
	for _, label := range labels {
		object, _ := label.(map[string]any)
		name, ok := object["name"].(string)
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" || len([]rune(name)) > 100 || strings.ToLower(name) == sync {
			continue
		}
		color := "#6e7681"
		if value, ok := object["color"].(string); ok && len(value) == 6 && strings.IndexFunc(value, func(r rune) bool {
			return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F')
		}) < 0 {
			color = "#" + strings.ToLower(value)
		}
		result = append(result, tasks.GithubLabel{Name: name, Color: color})
	}
	return result
}

// callbackOriginFor is the origin of the OAuth callback URL of a connect flow (Fork S6): from configuration only;
// the phone app returns on ORBIT_PUBLIC_APP_URL when it is set.
func (h *routes) callbackOriginFor(client string) string {
	if client == "mobile" && h.AppOrigin != "" {
		return strings.TrimRight(h.AppOrigin, "/")
	}
	return strings.TrimRight(h.Github.PublicOrigin, "/")
}

// callbackURLs is every OAuth callback URL the GitHub App must list.
func (h *routes) callbackURLs() []string {
	urls := []string{callbackURL(h.Github.PublicOrigin)}
	if h.AppOrigin != "" {
		if other := callbackURL(h.AppOrigin); other != urls[0] {
			urls = append(urls, other)
		}
	}
	return urls
}

// ownerOrAdmin: a custom role's integrations.manage is not enough for the GitHub App's OAuth client.
func (h *routes) ownerOrAdmin(c *httpx.Ctx, workspace string, user id.ID) (bool, error) {
	var role string
	err := h.db.Pool().QueryRowContext(c.Context(), "SELECT role FROM memberships WHERE workspace_id = $1 AND user_id = $2",
		workspace, user).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, internal(err)
	}
	return role == "owner" || role == "admin", nil
}
