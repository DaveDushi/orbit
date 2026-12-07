package drive

// Fork (S7b): what the team agent's Drive route (agent/drive_tools.go, Rust agent/drive.rs) needs of Drive.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
)

// FailureText is drive_failure: the agent's words for a Drive error.
func FailureText(err error) string {
	outcome, _ := toolFailure(err)
	return outcome.Failed
}

// IsRefusal: a Drive error that is an answer (not found, invalid, taken, …), not a broken database.
func IsRefusal(err error) bool {
	for _, known := range []error{ErrNotFound, ErrInvalidName, ErrNameTaken, ErrNotAFolder, ErrMoveCycle, ErrTooLarge,
		ErrNoStorage} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

// NewShareToken is a public link's token and its hash (Rust drive_share_routes::new_token).
func NewShareToken() (token, hash string) {
	var bytes [32]byte
	_, _ = rand.Read(bytes[:])
	token = base64.RawURLEncoding.EncodeToString(bytes[:])
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:])
}
