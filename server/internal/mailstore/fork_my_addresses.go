package mailstore

// Fork: a member's other email addresses and the senders a viewer trusts.
//
// A member adds an address they own elsewhere (an old company address); Orbit mails a 6-digit code to it, and the
// address counts as theirs in the lookalike check only once the code is entered. Each address and code belongs to
// one account: every call takes the caller's own user id, so nobody adds, verifies or removes another member's
// address. A viewer can also mark one sender address as "not a lookalike": only that viewer's lookalike banner for
// that address goes away; the DMARC and outside-reply banners stay.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/mail"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// MyAddressesMax is the most other addresses one account keeps (verified or not).
	MyAddressesMax = 10
	// MyAddressCodeLifetime is how long a code works; MyAddressResendAfter the wait before a new code to the same
	// address; MyAddressAttempts the wrong codes before a new one is needed.
	MyAddressCodeLifetime = 30 * 60 * 1000
	MyAddressResendAfter  = 60 * 1000
	MyAddressAttempts     = 5
)

// MyAddress is one other address of the caller.
type MyAddress struct {
	ID        id.ID            `json:"id"`
	Address   string           `json:"address"`
	Verified  bool             `json:"verified"`
	CreatedAt timestamp.Millis `json:"created_at"`
}

// normalAddress is address in lower case, or Invalid(field).
func normalAddress(address, field string) (string, error) {
	address = mail.ToLowercase(strings.TrimSpace(address))
	local, domain, found := strings.Cut(address, "@")
	if len(address) < addressBytesMin || len(address) > addressBytesMax || !found || local == "" || domain == "" ||
		strings.Contains(domain, "@") || !strings.Contains(domain, ".") ||
		strings.ContainsFunc(address, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }) {
		return "", Invalid(field)
	}
	return address, nil
}

func codeHash(aliasID id.ID, code string) string {
	sum := sha256.Sum256([]byte(aliasID.String() + ":" + code))
	return hex.EncodeToString(sum[:])
}

func newCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// MyAddresses are the caller's other addresses, oldest first.
func (s *Store) MyAddresses(ctx context.Context, userID id.ID) ([]MyAddress, error) {
	rows, err := s.database.Pool().QueryContext(ctx, "SELECT id, address, verified_at, created_at FROM user_mail_aliases "+
		"WHERE user_id = $1 ORDER BY created_at, id", userID.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MyAddress{}
	for rows.Next() {
		var raw string
		var verified sql.NullInt64
		var a MyAddress
		var created int64
		if err := rows.Scan(&raw, &a.Address, &verified, &created); err != nil {
			return nil, err
		}
		if a.ID, err = id.Parse(raw); err != nil {
			return nil, err
		}
		a.Verified, a.CreatedAt = verified.Valid, timestamp.Millis(created)
		out = append(out, a)
	}
	return out, rows.Err()
}

// AddMyAddress starts (or restarts) the check of address for the caller and returns the code to mail to it. The
// caller's login email and the addresses of Orbit mailboxes are refused: they count already.
func (s *Store) AddMyAddress(ctx context.Context, userID id.ID, address string, now timestamp.Millis) (MyAddress,
	string, error) {
	address, err := normalAddress(address, "address")
	if err != nil {
		return MyAddress{}, "", err
	}
	tx, err := s.database.ImmediateTransaction(ctx)
	if err != nil {
		return MyAddress{}, "", err
	}
	defer tx.Rollback()
	var login string
	if err := tx.QueryRowContext(ctx, "SELECT email FROM users WHERE id = $1", userID.String()).Scan(&login); err != nil {
		return MyAddress{}, "", err
	}
	if mail.ToLowercase(login) == address {
		return MyAddress{}, "", Unprocessable("address_is_login")
	}
	var inOrbit int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM mail_addresses a JOIN mail_domains d ON d.id = a.domain_id "+
		"WHERE lower(a.local_part || '@' || d.name) = $1", address).Scan(&inOrbit); err != nil {
		return MyAddress{}, "", err
	}
	if inOrbit > 0 {
		return MyAddress{}, "", Unprocessable("address_in_orbit")
	}
	var taken int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM user_mail_aliases WHERE address = $1 AND user_id <> $2 "+
		"AND verified_at IS NOT NULL", address, userID.String()).Scan(&taken); err != nil {
		return MyAddress{}, "", err
	}
	if taken > 0 {
		return MyAddress{}, "", Conflict("alias_taken")
	}
	var existing struct {
		id       string
		verified sql.NullInt64
		sentAt   int64
		created  int64
	}
	err = tx.QueryRowContext(ctx, "SELECT id, verified_at, sent_at, created_at FROM user_mail_aliases "+
		"WHERE user_id = $1 AND address = $2", userID.String(), address).Scan(&existing.id, &existing.verified,
		&existing.sentAt, &existing.created)
	code, codeErr := newCode()
	if codeErr != nil {
		return MyAddress{}, "", codeErr
	}
	result := MyAddress{Address: address}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM user_mail_aliases WHERE user_id = $1",
			userID.String()).Scan(&count); err != nil {
			return MyAddress{}, "", err
		}
		if count >= MyAddressesMax {
			return MyAddress{}, "", Unprocessable("too_many_aliases")
		}
		result.ID, result.CreatedAt = id.New(), now
		if _, err := tx.ExecContext(ctx, "INSERT INTO user_mail_aliases (id, user_id, address, code_hash, "+
			"code_expires_at, attempts, sent_at, created_at) VALUES ($1, $2, $3, $4, $5, 0, $6, $6)",
			result.ID.String(), userID.String(), address, codeHash(result.ID, code), int64(now)+MyAddressCodeLifetime,
			int64(now)); err != nil {
			return MyAddress{}, "", err
		}
	case err != nil:
		return MyAddress{}, "", err
	case existing.verified.Valid:
		return MyAddress{}, "", Conflict("alias_verified")
	case int64(now)-existing.sentAt < MyAddressResendAfter:
		return MyAddress{}, "", Unprocessable("code_wait")
	default:
		if result.ID, err = id.Parse(existing.id); err != nil {
			return MyAddress{}, "", err
		}
		result.CreatedAt = timestamp.Millis(existing.created)
		if _, err := tx.ExecContext(ctx, "UPDATE user_mail_aliases SET code_hash = $1, code_expires_at = $2, "+
			"attempts = 0, sent_at = $3 WHERE id = $4", codeHash(result.ID, code), int64(now)+MyAddressCodeLifetime,
			int64(now), existing.id); err != nil {
			return MyAddress{}, "", err
		}
	}
	return result, code, tx.Commit()
}

// VerifyMyAddress checks code for the caller's address aliasID. Another account's alias is ErrNotFound.
func (s *Store) VerifyMyAddress(ctx context.Context, userID, aliasID id.ID, code string, now timestamp.Millis) (
	MyAddress, error) {
	tx, err := s.database.ImmediateTransaction(ctx)
	if err != nil {
		return MyAddress{}, err
	}
	defer tx.Rollback()
	var row struct {
		address  string
		verified sql.NullInt64
		hash     sql.NullString
		expires  sql.NullInt64
		attempts int64
		created  int64
	}
	err = tx.QueryRowContext(ctx, "SELECT address, verified_at, code_hash, code_expires_at, attempts, created_at "+
		"FROM user_mail_aliases WHERE id = $1 AND user_id = $2", aliasID.String(), userID.String()).Scan(&row.address,
		&row.verified, &row.hash, &row.expires, &row.attempts, &row.created)
	if errors.Is(err, sql.ErrNoRows) {
		return MyAddress{}, ErrNotFound
	}
	if err != nil {
		return MyAddress{}, err
	}
	result := MyAddress{ID: aliasID, Address: row.address, Verified: true, CreatedAt: timestamp.Millis(row.created)}
	if row.verified.Valid {
		return result, nil
	}
	if !row.hash.Valid || !row.expires.Valid || row.expires.Int64 < int64(now) {
		return MyAddress{}, Unprocessable("code_expired")
	}
	if row.attempts >= MyAddressAttempts {
		return MyAddress{}, Unprocessable("code_attempts")
	}
	code = strings.TrimSpace(code)
	if subtle.ConstantTimeCompare([]byte(codeHash(aliasID, code)), []byte(row.hash.String)) != 1 {
		// The wrong try counts, committed on its own.
		if _, err := tx.ExecContext(ctx, "UPDATE user_mail_aliases SET attempts = attempts + 1 WHERE id = $1",
			aliasID.String()); err != nil {
			return MyAddress{}, err
		}
		if err := tx.Commit(); err != nil {
			return MyAddress{}, err
		}
		return MyAddress{}, Unprocessable("code_wrong")
	}
	var taken int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM user_mail_aliases WHERE address = $1 AND id <> $2 AND "+
		"verified_at IS NOT NULL", row.address, aliasID.String()).Scan(&taken); err != nil {
		return MyAddress{}, err
	}
	if taken > 0 {
		return MyAddress{}, Conflict("alias_taken")
	}
	if _, err := tx.ExecContext(ctx, "UPDATE user_mail_aliases SET verified_at = $1, code_hash = NULL, "+
		"code_expires_at = NULL WHERE id = $2", int64(now), aliasID.String()); err != nil {
		return MyAddress{}, err
	}
	return result, tx.Commit()
}

// DeleteMyAddress removes the caller's address aliasID; another account's alias is ErrNotFound.
func (s *Store) DeleteMyAddress(ctx context.Context, userID, aliasID id.ID) error {
	result, err := s.database.Pool().ExecContext(ctx, "DELETE FROM user_mail_aliases WHERE id = $1 AND user_id = $2",
		aliasID.String(), userID.String())
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// TrustedSender is a sender address the caller marked as not a lookalike.
type TrustedSender struct {
	Address   string           `json:"address"`
	CreatedAt timestamp.Millis `json:"created_at"`
}

// TrustedSenders are the caller's trusted senders in this workspace, newest first.
func (s *Store) TrustedSenders(ctx context.Context, workspaceID, userID id.ID) ([]TrustedSender, error) {
	tx, err := s.database.Transaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	r, err := reader(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT address, created_at FROM mail_trusted_senders WHERE membership_id = $1 "+
		"ORDER BY created_at DESC, address", r.membershipID.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrustedSender{}
	for rows.Next() {
		var t TrustedSender
		var created int64
		if err := rows.Scan(&t.Address, &created); err != nil {
			return nil, err
		}
		t.CreatedAt = timestamp.Millis(created)
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetTrustedSender marks (trusted) or unmarks address for the caller in this workspace.
func (s *Store) SetTrustedSender(ctx context.Context, workspaceID, userID id.ID, address string, trusted bool,
	now timestamp.Millis) (string, error) {
	address, err := normalAddress(address, "address")
	if err != nil {
		return "", err
	}
	tx, err := s.database.ImmediateTransaction(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	r, err := reader(ctx, tx, workspaceID, userID)
	if err != nil {
		return "", err
	}
	if trusted {
		_, err = tx.ExecContext(ctx, "INSERT INTO mail_trusted_senders (membership_id, address, created_at) "+
			"VALUES ($1, $2, $3) ON CONFLICT (membership_id, address) DO NOTHING", r.membershipID.String(), address,
			int64(now))
	} else {
		_, err = tx.ExecContext(ctx, "DELETE FROM mail_trusted_senders WHERE membership_id = $1 AND address = $2",
			r.membershipID.String(), address)
	}
	if err != nil {
		return "", err
	}
	return address, tx.Commit()
}
