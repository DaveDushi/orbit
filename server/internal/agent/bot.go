package agent

// The agent's chat identity (Rust agent/bot.rs): one bot user with a membership in every workspace. It has no
// password that any sign-in accepts and no sessions; Orbit writes its messages only for the sidecar. Its role does
// not matter: the agent's tools never act as the bot, only as the person who drives a run.

import (
	"context"
	"database/sql"
	"errors"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/password"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const botEmail = "agent@orbit.invalid"

// BotName is the name the bot starts with; an installation admin can change it on the default agent's card.
const BotName = "Orbit Agent"

// botName is the bot's name as people see it in chat; the default before the bot exists.
func botName(ctx context.Context, q db.Querier) (string, error) {
	var name string
	err := q.QueryRowContext(ctx, "SELECT users.display_name FROM agent_bot JOIN users ON users.id = agent_bot.user_id "+
		"WHERE agent_bot.id = 1").Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return BotName, nil
	}
	return name, err
}

// BotUserID is the default agent's bot user; nil before it exists.
func BotUserID(ctx context.Context, q db.Querier) (*id.ID, error) {
	var userID id.ID
	err := q.QueryRowContext(ctx, "SELECT user_id FROM agent_bot WHERE id = 1").Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &userID, nil
}

// EnsureBot is the bot user, made on first use.
func EnsureBot(ctx context.Context, database *db.Database) (id.ID, error) {
	if existing, err := BotUserID(ctx, database.Pool()); err != nil || existing != nil {
		if existing != nil {
			return *existing, nil
		}
		return id.ID{}, err
	}
	// The hash of a random secret that is thrown away (outside the transaction: Argon2 is slow).
	hash, err := password.NewService().Hash(identity.GenerateOpaqueToken())
	if err != nil {
		return id.ID{}, err
	}
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return id.ID{}, err
	}
	defer tx.Rollback()
	if existing, err := BotUserID(ctx, tx); err != nil || existing != nil {
		if existing != nil {
			return *existing, tx.Commit()
		}
		return id.ID{}, err
	}
	userID := id.New()
	now := timestamp.Now()
	if _, err := tx.ExecContext(ctx, "INSERT INTO users (id, email, normalized_email, display_name, password_hash, "+
		"created_at, updated_at) VALUES ($1, $2, $2, $3, $4, $5, $5)", userID, botEmail, BotName, hash, now); err != nil {
		return id.ID{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_bot (id, user_id) VALUES (1, $1)", userID); err != nil {
		return id.ID{}, err
	}
	return userID, tx.Commit()
}

// JoinWorkspaces adds the bot to every live workspace it is not in yet, and to their public channels. Removing the
// bot from a workspace keeps it out only until this runs again.
func JoinWorkspaces(ctx context.Context, database *db.Database, bot id.ID) (int, error) {
	missing, err := scanIDs(ctx, database.Pool(), "SELECT id FROM workspaces WHERE deleted_at IS NULL AND NOT EXISTS "+
		"(SELECT 1 FROM memberships WHERE memberships.workspace_id = workspaces.id AND memberships.user_id = $1)", bot)
	if err != nil {
		return 0, err
	}
	for _, workspaceID := range missing {
		if err := joinWorkspace(ctx, database, workspaceID, bot); err != nil {
			return 0, err
		}
	}
	return len(missing), nil
}

func joinWorkspace(ctx context.Context, database *db.Database, workspaceID, bot id.ID) error {
	now := timestamp.Now()
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "INSERT INTO memberships (id, workspace_id, user_id, role, version, created_at, "+
		"updated_at) VALUES ($1, $2, $3, 'member', 0, $4, $4) ON CONFLICT (workspace_id, user_id) DO NOTHING",
		id.New(), workspaceID, bot, now)
	if err != nil {
		return err
	}
	if inserted, _ := result.RowsAffected(); inserted > 0 {
		if err := chat.JoinPublicChannels(ctx, tx, workspaceID, bot, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
