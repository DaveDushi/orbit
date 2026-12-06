package agent

// Each person's ChatGPT sign-in, sealed with the app key (Rust agent/credentials.rs). Only the sidecar reads the
// open credential; the browser only learns whether it exists.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// ConnectionStatus is what a person sees about their own connection.
type ConnectionStatus struct {
	Connected bool `json:"connected"`
	// Invalid: a refresh failed, the person must sign in again.
	Invalid     bool    `json:"invalid"`
	AccountID   *string `json:"account_id"`
	ConnectedAt *int64  `json:"connected_at"`
}

// errUnreadable: the stored credential cannot be opened with this app key.
var errUnreadable = errors.New("the stored credential cannot be opened with this app key")

func sealCredential(key *[32]byte, credential json.RawMessage) ([]byte, error) {
	var compact bytes.Buffer
	if err := json.Compact(&compact, credential); err != nil {
		return nil, errUnreadable
	}
	return secretbox.EncryptSecret(key, compact.String())
}

func openCredential(key *[32]byte, sealed []byte) (json.RawMessage, error) {
	text, err := secretbox.DecryptSecret(key, sealed)
	if err != nil || !json.Valid([]byte(text)) {
		return nil, errUnreadable
	}
	return json.RawMessage(text), nil
}

func credentialStatus(ctx context.Context, q db.Querier, userID id.ID) (ConnectionStatus, error) {
	var (
		accountID sql.NullString
		invalidAt sql.NullInt64
		createdAt int64
	)
	err := q.QueryRowContext(ctx, "SELECT account_id, invalid_at, created_at FROM agent_credentials WHERE user_id = $1",
		userID).Scan(&accountID, &invalidAt, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ConnectionStatus{}, nil
	}
	if err != nil {
		return ConnectionStatus{}, err
	}
	status := ConnectionStatus{Connected: true, Invalid: invalidAt.Valid, ConnectedAt: &createdAt}
	if accountID.Valid {
		status.AccountID = &accountID.String
	}
	return status, nil
}

// readCredential is the open credential; nil when the person has not connected (or must connect again).
func readCredential(ctx context.Context, q db.Querier, key *[32]byte, userID id.ID) (json.RawMessage, error) {
	var sealed []byte
	err := q.QueryRowContext(ctx, "SELECT sealed FROM agent_credentials WHERE user_id = $1 AND invalid_at IS NULL",
		userID).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return openCredential(key, sealed)
}

// writeCredential saves a new or refreshed credential; a saved credential is valid again.
func writeCredential(ctx context.Context, q db.Querier, key *[32]byte, userID id.ID, credential json.RawMessage,
	accountID *string) error {
	sealed, err := sealCredential(key, credential)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, "INSERT INTO agent_credentials (user_id, sealed, account_id, invalid_at, created_at, "+
		"updated_at) VALUES ($1, $2, $3, NULL, $4, $4) ON CONFLICT (user_id) DO UPDATE SET sealed = excluded.sealed, "+
		"account_id = COALESCE(excluded.account_id, agent_credentials.account_id), invalid_at = NULL, "+
		"updated_at = excluded.updated_at", userID, sealed, accountID, timestamp.Now())
	return err
}

func markCredentialInvalid(ctx context.Context, q db.Querier, userID id.ID) error {
	_, err := q.ExecContext(ctx, "UPDATE agent_credentials SET invalid_at = $1 WHERE user_id = $2 AND invalid_at IS NULL",
		timestamp.Now(), userID)
	return err
}

func deleteCredential(ctx context.Context, q db.Querier, userID id.ID) error {
	_, err := q.ExecContext(ctx, "DELETE FROM agent_credentials WHERE user_id = $1", userID)
	return err
}
