package github

// Fork (S6b): user_tokens.rs Revocation, workspace_tokens, member_token, github_person and
// GithubClient::revoke_user_token.

import (
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
)

// RevokeUserToken is revoke_user_token: DELETE applications/{client_id}/token with the app's client (Basic
// authentication). A token GitHub no longer knows (404) is gone already.
func (c *Client) RevokeUserToken(ctx context.Context, clientID, clientSecret, token string) error {
	if clientID == "" {
		return githubError(NotFound)
	}
	for i := 0; i < len(clientID); i++ {
		if ch := clientID[i]; !(isAlnum(ch) || ch == '.' || ch == '_' || ch == '-') {
			return githubError(NotFound)
		}
	}
	target, ok := c.apiURL("applications/" + clientID + "/token")
	if !ok {
		return githubError(NotFound)
	}
	body, err := marshal(map[string]any{"access_token": token})
	if err != nil {
		return githubError(Network)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete, target, strings.NewReader(string(body)))
	if err != nil {
		return githubError(Network)
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", apiVersion)
	request.Header.Set("User-Agent", "Orbit")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(clientID+":"+clientSecret)))
	if _, err := c.do(request); err != nil {
		if e, ok := err.(*Error); ok && e.Kind == NotFound {
			return nil
		}
		return err
	}
	return nil
}

// Revocation is the tokens of member connections and the OAuth client they belong to, to revoke on GitHub.
type Revocation struct {
	client AppClient
	tokens []string
}

// RevokeAll revokes each token on GitHub; best effort (a token GitHub no longer knows is gone already).
func (r *Revocation) RevokeAll(ctx context.Context, client *Client) {
	if r == nil || client == nil {
		return
	}
	for _, token := range r.tokens {
		if err := client.RevokeUserToken(ctx, r.client.ClientID, r.client.ClientSecret, token); err != nil {
			slog.Warn("GitHub user token not revoked", "error", err.Error())
		}
	}
}

// WorkspaceTokens is workspace_tokens: the access tokens of every member connection of workspace; nil without
// an OAuth client.
func (s *Service) WorkspaceTokens(ctx context.Context, workspace id.ID) (*Revocation, error) {
	client, err := s.AppClient(ctx, workspace)
	if err != nil {
		return nil, nil
	}
	rows, err := s.DB.Pool().QueryContext(ctx, "SELECT access_token_encrypted FROM github_user_connections WHERE workspace_id = $1",
		workspace.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	revocation := &Revocation{client: *client}
	for rows.Next() {
		var stored []byte
		if err := rows.Scan(&stored); err != nil {
			return nil, err
		}
		if token, err := secretbox.DecryptSecret(s.Key, stored); err == nil {
			revocation.tokens = append(revocation.tokens, token)
		}
	}
	return revocation, rows.Err()
}

// MemberToken is member_token: the member's own access token, to revoke on GitHub at disconnect; nil when not
// connected or unreadable.
func (s *Service) MemberToken(ctx context.Context, workspace, user id.ID) *Revocation {
	client, err := s.AppClient(ctx, workspace)
	if err != nil {
		return nil
	}
	current, err := s.load(ctx, workspace, user)
	if err != nil || current == nil {
		return nil
	}
	return &Revocation{client: *client, tokens: []string{current.token.Token}}
}

// githubPerson is github_person: whether user may use GitHub in workspace (GithubPersonSQL).
func (s *Service) githubPerson(ctx context.Context, workspace, user id.ID) (bool, error) {
	var allowed db.Flag
	err := s.DB.Pool().QueryRowContext(ctx, "SELECT "+GithubPersonSQL("$1", "$2"), workspace.String(), user.String()).
		Scan(&allowed)
	return bool(allowed), err
}
