-- Postgres: the same change as apps/server/migrations/20261210190915_mail_my_addresses.sql
-- Mail (fork): a member's other email addresses (user_mail_aliases), confirmed with a code sent to the address; a
-- verified one counts as theirs in the lookalike check. And the senders a viewer marked as not a lookalike
-- (mail_trusted_senders): that viewer's lookalike banner stays off for that address; other banners stay.
-- Rollback: scripts/rollback/20261210190915_mail_my_addresses.postgres.sql.
CREATE TABLE user_mail_aliases (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- The address in lower case.
    address TEXT NOT NULL CHECK (length(address) BETWEEN 3 AND 320),
    verified_at BIGINT,
    -- SHA-256 (hex) of the alias id and the code; NULL once verified.
    code_hash TEXT CHECK (code_hash IS NULL OR length(code_hash) = 64),
    code_expires_at BIGINT,
    attempts BIGINT NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    sent_at BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    UNIQUE (user_id, address)
);
-- One account owns a verified address.
CREATE UNIQUE INDEX user_mail_aliases_verified ON user_mail_aliases (address) WHERE verified_at IS NOT NULL;

CREATE TABLE mail_trusted_senders (
    membership_id TEXT NOT NULL REFERENCES memberships(id) ON DELETE CASCADE,
    -- The sender address in lower case.
    address TEXT NOT NULL CHECK (length(address) BETWEEN 3 AND 320),
    created_at BIGINT NOT NULL,
    PRIMARY KEY (membership_id, address)
);
