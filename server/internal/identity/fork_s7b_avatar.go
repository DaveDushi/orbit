package identity

// Fork (S7b): the agent cards change the avatar of an agent's bot user (Rust identity set_avatar_audited /
// remove_avatar_audited, called from agent/profiles.rs), with the same blob and audit rows as a person's own.

import (
	"context"
	"errors"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// SetUserAvatar replaces userID's picture (mimeType from AvatarMimeType).
func SetUserAvatar(ctx context.Context, database *db.Database, uploads *files.UploadService, userID id.ID,
	mimeType string, image []byte, requestID string, now timestamp.Millis) error {
	if uploads == nil {
		return errors.New("upload storage not configured")
	}
	h := &routes{store: NewStore(database)}
	h.Uploads = uploads
	return h.setAvatarAudited(ctx, userID, mimeType, image, requestID, now)
}

// RemoveUserAvatar removes userID's picture; the audit rows only when there was one.
func RemoveUserAvatar(ctx context.Context, database *db.Database, userID id.ID, requestID string, now timestamp.Millis) error {
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "DELETE FROM user_avatars WHERE user_id = $1", userID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n > 0 {
		if err := recordProfileUpdate(ctx, tx, userID, "avatar", requestID, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
