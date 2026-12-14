-- Rollback of migration 20261214193116_chat_read_receipts on Postgres, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: psql "$ORBIT_DATABASE_URL" -v ON_ERROR_STOP=1 -f this file.
-- Lost: the delivered and seen positions of chat members, and who turned read receipts off.
BEGIN;
ALTER TABLE chat_members DROP COLUMN delivered_message_id;
ALTER TABLE chat_members DROP COLUMN delivered_at;
ALTER TABLE chat_members DROP COLUMN seen_message_id;
ALTER TABLE chat_members DROP COLUMN seen_at;
ALTER TABLE users DROP COLUMN chat_read_receipts;
DELETE FROM schema_migrations WHERE version = 20261214193116;
COMMIT;
