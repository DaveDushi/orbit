package agent

// Fork (S8b): the external agent card routes (Rust agent/external.rs router, external_push.rs router): create and
// update an external agent, its tokens, its OAuth connections and its push signing secret. Owners and admins only
// (agents.manage). The card's data rules are in agent/external (card.go).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/coollabsio/orbit/server/internal/agent/external"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/password"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		const base = "/api/v1/workspaces/{workspace_id}/agents"
		r.HandleUndocumented("POST "+base+"/external", s.createExternal)
		r.HandleUndocumented("PATCH "+base+"/{agent_id}/external", s.updateExternal)
		r.HandleUndocumented("POST "+base+"/{agent_id}/tokens", s.createAgentToken)
		r.HandleUndocumented("DELETE "+base+"/{agent_id}/tokens/{token_id}", s.revokeAgentToken)
		r.HandleUndocumented("DELETE "+base+"/{agent_id}/connections/{grant_id}", s.disconnectAgent)
		r.HandleUndocumented("GET "+base+"/{agent_id}/push-secret", s.revealPushSecret)
		r.HandleUndocumented("POST "+base+"/{agent_id}/push-secret/rotate", s.rotatePushSecret)
	})
}

// externalBody is ExternalBody (deny_unknown_fields, every field optional).
type externalBody struct {
	Name       *string   `json:"name"`
	ChannelIDs *[]id.ID  `json:"channel_ids"`
	ProjectIDs *[]id.ID  `json:"project_ids"`
	Scopes     *[]string `json:"scopes"`
	AllowDMs   *bool     `json:"allow_dms"`
	// PushURL is where Orbit pushes the agent's inputs (https, public host); empty turns push off.
	PushURL *string `json:"push_url"`
	// PushFormat is orbit or logicpair.
	PushFormat *string `json:"push_format"`
	// PushSecret is a signing secret the receiver made, replacing the stored one; empty leaves it.
	PushSecret        *string  `json:"push_secret"`
	SelectedUsersOnly *bool    `json:"selected_users_only"`
	UserIDs           *[]id.ID `json:"user_ids"`
}

// externalChecks are the checks of a card body that need no database.
type externalChecks struct {
	scopes     *string
	push       external.PushURL
	pushFormat *string
	pushSecret *string
}

func (s *Service) checkExternal(body externalBody) (externalChecks, error) {
	var checks externalChecks
	if body.Scopes != nil {
		scopes, err := external.CheckedScopes(*body.Scopes)
		if err != nil {
			return checks, invalid(err.Error())
		}
		checks.scopes = &scopes
	}
	push, err := external.CheckedPushURL(body.PushURL, s.appKey)
	if err != nil {
		return checks, invalid(err.Error())
	}
	checks.push = push
	checks.pushFormat, checks.pushSecret, err = external.CheckedPushSigning(body.PushFormat, body.PushSecret, s.appKey)
	if err != nil {
		return checks, invalid(err.Error())
	}
	return checks, nil
}

// saveCardRest writes channels, projects, push and access of a card, in its write transaction (shared by create and
// update). Create passes every list (empty when absent).
func (s *Service) saveCardRest(ctx context.Context, tx *sql.Tx, workspaceID, actor id.ID, agent *LiveAgent,
	body externalBody, checks externalChecks, users *[]id.ID, now timestamp.Millis) error {
	if body.ChannelIDs != nil {
		if err := SetChannels(ctx, tx, workspaceID, actor, agent, *body.ChannelIDs, now); err != nil {
			return err
		}
	}
	if body.ProjectIDs != nil {
		if err := external.SetProjects(ctx, tx, workspaceID, actor, agent.ProfileID, *body.ProjectIDs); err != nil {
			return err
		}
	}
	if checks.push.Set {
		if err := external.SetPushURL(ctx, tx, s.appKey, agent.ProfileID, checks.push.URL, now); err != nil {
			return err
		}
	}
	if err := external.SetPushSigning(ctx, tx, s.appKey, agent.ProfileID, checks.pushFormat, checks.pushSecret); err != nil {
		return err
	}
	var list []id.ID
	if users != nil {
		list = *users
	}
	return SetAccess(ctx, tx, workspaceID, agent.ProfileID, body.SelectedUsersOnly, list, users != nil)
}

func (s *Service) createExternal(c *httpx.Ctx) error {
	var body externalBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	rawName := ""
	if body.Name != nil {
		rawName = *body.Name
	}
	name, err := CheckedName(rawName)
	if err != nil {
		return invalid(err.Error())
	}
	checks, err := s.checkExternal(body)
	if err != nil {
		return err
	}
	scopes := external.DefaultScopes
	if checks.scopes != nil {
		scopes = *checks.scopes
	}
	// The hash of a random secret that is thrown away: no password signs in as the agent.
	passwordHash, err := password.NewService().Hash(identity.GenerateOpaqueToken())
	if err != nil {
		return unavailable(err)
	}
	empty := []id.ID{}
	if body.ChannelIDs == nil {
		body.ChannelIDs = &empty
	}
	if body.ProjectIDs == nil {
		body.ProjectIDs = &empty
	}
	users := []id.ID{actor.UserID}
	if body.UserIDs != nil {
		users = *body.UserIDs
	}
	allowDMs := true
	if body.AllowDMs != nil {
		allowDMs = *body.AllowDMs
	}
	ctx := c.Context()
	profileID := id.New()
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor.UserID); err != nil {
			return err
		}
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_profiles WHERE workspace_id = $1 AND deleted_at IS NULL",
			workspaceID).Scan(&count); err != nil {
			return err
		}
		if count >= MaxAgents {
			return errAgentLimit
		}
		if taken, err := NameTaken(ctx, tx, nil, name); err != nil || taken {
			if err != nil {
				return err
			}
			return errNameTaken
		}
		now := timestamp.Now()
		userID := id.New()
		email, err := HandleEmail(ctx, tx, workspaceID, userID, name)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO users (id, email, normalized_email, display_name, password_hash, "+
			"created_at, updated_at) VALUES ($1, $2, $2, $3, $4, $5, $5)", userID, email, name, passwordHash, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO memberships (id, workspace_id, user_id, role, version, created_at, "+
			"updated_at) VALUES ($1, $2, $3, 'member', 0, $4, $4)", id.New(), workspaceID, userID, now); err != nil {
			return err
		}
		// Never every channel: an external agent works only in the channels on its card.
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_profiles (id, workspace_id, user_id, all_channels, created_by, "+
			"created_at, updated_at, kind, scopes, allow_dms) VALUES ($1, $2, $3, 0, $4, $5, $5, 'external', $6, $7)",
			profileID, workspaceID, userID, actor.UserID, now, scopes, boolInt(allowDMs)); err != nil {
			return err
		}
		agent := &LiveAgent{ProfileID: profileID, UserID: userID}
		if err := s.saveCardRest(ctx, tx, workspaceID, actor.UserID, agent, body, checks, &users, now); err != nil {
			return err
		}
		actorID := actor.UserID
		selectedOnly := body.SelectedUsersOnly != nil && *body.SelectedUsersOnly
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "agent_profile.create",
			Outcome: audit.Success, ResourceType: "agent_profile", ResourceID: &profileID, RequestID: c.RequestID(),
			Metadata: map[string]any{"name": name, "kind": "external", "scopes": scopes,
				"channels": len(*body.ChannelIDs), "projects": len(*body.ProjectIDs), "push": checks.push.URL != nil,
				"push_format": checks.pushFormat, "push_secret_set": checks.pushSecret != nil,
				"selected_users_only": selectedOnly, "users": len(users)}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return externalSaveFailure(err)
	}
	return s.oneAgent(c, workspaceID, actor.UserID, profileID)
}

// loadExternal is load_external: the live external agent agentID of the workspace, in a write transaction.
func loadExternal(ctx context.Context, q db.Querier, workspaceID, agentID id.ID) (*LiveAgent, error) {
	agent, err := LoadLive(ctx, q, workspaceID, agentID)
	if err != nil {
		return nil, err
	}
	isExternal, err := external.IsExternal(ctx, q, agentID)
	if err != nil {
		return nil, err
	}
	if !isExternal {
		return nil, errSaveNotFound
	}
	return agent, nil
}

func (s *Service) updateExternal(c *httpx.Ctx) error {
	var body externalBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	agentID, err := pathID(c, "agent_id")
	if err != nil {
		return err
	}
	var name *string
	if body.Name != nil {
		checked, err := CheckedName(*body.Name)
		if err != nil {
			return invalid(err.Error())
		}
		name = &checked
	}
	checks, err := s.checkExternal(body)
	if err != nil {
		return err
	}
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor.UserID); err != nil {
			return err
		}
		agent, err := loadExternal(ctx, tx, workspaceID, agentID)
		if err != nil {
			return err
		}
		now := timestamp.Now()
		if name != nil {
			if taken, err := NameTaken(ctx, tx, &agent.UserID, *name); err != nil || taken {
				if err != nil {
					return err
				}
				return errNameTaken
			}
			if _, err := tx.ExecContext(ctx, "UPDATE users SET display_name = $1, updated_at = $2, version = version + 1 "+
				"WHERE id = $3", *name, now, agent.UserID); err != nil {
				return err
			}
			if err := SyncHandle(ctx, tx, workspaceID, agent.UserID, *name, now); err != nil {
				return err
			}
		}
		var allowDMs any
		if body.AllowDMs != nil {
			allowDMs = boolInt(*body.AllowDMs)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE agent_profiles SET updated_at = $1, scopes = COALESCE($2, scopes), "+
			"allow_dms = COALESCE($3, allow_dms) WHERE id = $4", now, checks.scopes, allowDMs, agentID); err != nil {
			return err
		}
		if err := s.saveCardRest(ctx, tx, workspaceID, actor.UserID, agent, body, checks, body.UserIDs, now); err != nil {
			return err
		}
		var push any
		if checks.push.Set {
			push = checks.push.URL != nil
		}
		actorID := actor.UserID
		// Never the URL itself: its path can be a credential.
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "agent_profile.update",
			Outcome: audit.Success, ResourceType: "agent_profile", ResourceID: &agentID, RequestID: c.RequestID(),
			Metadata: map[string]any{"name": name, "kind": "external", "scopes": checks.scopes,
				"allow_dms": body.AllowDMs, "channels": lenOf(body.ChannelIDs), "projects": lenOf(body.ProjectIDs),
				"push": push, "push_format": checks.pushFormat, "push_secret_set": checks.pushSecret != nil,
				"selected_users_only": body.SelectedUsersOnly, "users": lenOf(body.UserIDs)}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return externalSaveFailure(err)
	}
	return s.oneAgent(c, workspaceID, actor.UserID, agentID)
}

type tokenBody struct {
	// ExpiresInDays is 30, 90 or 365.
	ExpiresInDays int64 `json:"expires_in_days"`
}

// createAgentToken is create_token: a new agent token, shown once.
func (s *Service) createAgentToken(c *httpx.Ctx) error {
	var body tokenBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	agentID, err := pathID(c, "agent_id")
	if err != nil {
		return err
	}
	known := false
	for _, days := range external.TokenDays {
		known = known || days == body.ExpiresInDays
	}
	if !known {
		return invalid("An agent token expires after 30, 90 or 365 days.")
	}
	token, prefix := external.NewToken()
	now := timestamp.Now()
	expiresAt := external.ExpiresAt(now, body.ExpiresInDays)
	tokenID := id.New()
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := loadExternal(ctx, tx, workspaceID, agentID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_tokens (id, agent_id, token_hash, token_prefix, created_by, "+
			"created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7)", tokenID, agentID, external.TokenHash(token),
			prefix, actor.UserID, now, expiresAt); err != nil {
			return err
		}
		actorID := actor.UserID
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "agent_token.create",
			Outcome: audit.Success, ResourceType: "agent_profile", ResourceID: &agentID, RequestID: c.RequestID(),
			Metadata: map[string]any{"token_id": tokenID, "expires_in_days": body.ExpiresInDays}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return externalSaveFailure(err)
	}
	external.AnnounceProfile(ctx, s.db, agentID)
	return c.OK(map[string]any{"id": tokenID.String(), "token": token, "prefix": prefix, "created_at": now,
		"expires_at": expiresAt})
}

func (s *Service) revokeAgentToken(c *httpx.Ctx) error { return s.revokeOne(c, "token_id", true) }

// disconnectAgent disconnects one OAuth connection of the agent (its whole grant group).
func (s *Service) disconnectAgent(c *httpx.Ctx) error { return s.revokeOne(c, "grant_id", false) }

// revokeOne is revoke_one: one token, or one OAuth connection.
func (s *Service) revokeOne(c *httpx.Ctx, param string, token bool) error {
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	agentID, err := pathID(c, "agent_id")
	if err != nil {
		return err
	}
	credentialID, err := pathID(c, param)
	if err != nil {
		return err
	}
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := loadExternal(ctx, tx, workspaceID, agentID); err != nil {
			return err
		}
		now := timestamp.Now()
		statement := "UPDATE oauth_grants SET revoked_at = $1 WHERE group_id = (SELECT group_id FROM oauth_grants " +
			"WHERE id = $2 AND agent_profile_id = $3) AND agent_profile_id = $3 AND revoked_at IS NULL"
		action := "oauth.grant.revoked"
		if token {
			statement = "UPDATE agent_tokens SET revoked_at = $1 WHERE id = $2 AND agent_id = $3 AND revoked_at IS NULL"
			action = "agent_token.revoke"
		}
		result, err := tx.ExecContext(ctx, statement, now, credentialID, agentID)
		if err != nil {
			return err
		}
		if rows, err := result.RowsAffected(); err != nil || rows == 0 {
			if err != nil {
				return err
			}
			return errSaveNotFound
		}
		actorID := actor.UserID
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: action,
			Outcome: audit.Success, ResourceType: "agent_profile", ResourceID: &agentID, RequestID: c.RequestID(),
			Metadata: map[string]any{"credential_id": credentialID}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return externalSaveFailure(err)
	}
	external.AnnounceProfile(ctx, s.db, agentID)
	return c.NoContent()
}

func (s *Service) revealPushSecret(c *httpx.Ctx) error { return s.signingSecret(c, false) }

func (s *Service) rotatePushSecret(c *httpx.Ctx) error { return s.signingSecret(c, true) }

// signingSecret is signing_secret: the signing secret of an external agent's pushes. rotate (or no secret yet)
// makes a new one; pushes are signed with it at once.
func (s *Service) signingSecret(c *httpx.Ctx, rotate bool) error {
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	agentID, err := pathID(c, "agent_id")
	if err != nil {
		return err
	}
	key := s.appKey
	if key == nil {
		return invalid("Push needs the server's app key (ORBIT_APP_KEY).")
	}
	ctx := c.Context()
	var secret string
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor.UserID); err != nil {
			return err
		}
		// Another workspace's agent is not found.
		if _, err := loadExternal(ctx, tx, workspaceID, agentID); err != nil {
			return err
		}
		var stored []byte
		if err := tx.QueryRowContext(ctx, "SELECT push_secret FROM agent_profiles WHERE id = $1", agentID).
			Scan(&stored); err != nil {
			return err
		}
		if stored != nil && !rotate {
			opened, err := external.Open(key, stored)
			if err != nil {
				return errInvalid("The signing secret cannot be read with this server's app key. Rotate it.")
			}
			secret = opened
			return tx.Commit()
		}
		secret = identity.GenerateOpaqueToken()
		sealed, err := external.Seal(key, secret)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE agent_profiles SET push_secret = $1 WHERE id = $2", sealed,
			agentID); err != nil {
			return err
		}
		now := timestamp.Now()
		actorID := actor.UserID
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID,
			Action: "agent_profile.push_secret_rotate", Outcome: audit.Success, ResourceType: "agent_profile",
			ResourceID: &agentID, RequestID: c.RequestID(), Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return externalSaveFailure(err)
	}
	return c.JSON(http.StatusOK, map[string]any{"signing_secret": secret})
}

// externalSaveFailure is save_failure for the card routes: S7b's SaveFailure, plus the card's own errors
// (external.Invalid, external.ErrNotFound). Merge round 2 kept S7b's profile helpers (profiles.go, handle.go) and
// removed S8b's copies (fork_s8b_profiles.go).
func externalSaveFailure(err error) error {
	var invalidCard external.Invalid
	switch {
	case errors.As(err, &invalidCard):
		return invalid(string(invalidCard))
	case errors.Is(err, external.ErrNotFound):
		return notFound()
	}
	return SaveFailure(err)
}

// boolInt is a 0/1 flag to bind.
func boolInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// ExternalCardOf is the external part of a card in the agents list and in one card (Rust external::view): the
// value of S7b's hook ExternalCardView, which app/mount_mcp.go sets.
func ExternalCardOf(ctx context.Context, q db.Querier, profileID string) (*ExternalCard, error) {
	view, err := external.View(ctx, q, profileID)
	if err != nil || view == nil {
		return nil, err
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		return nil, err
	}
	var card ExternalCard
	if err := json.Unmarshal(encoded, &card); err != nil {
		return nil, err
	}
	return &card, nil
}
