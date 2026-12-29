-- SQLite
-- Huddles: the caller sees "Ringing" only after a device of the person took the ring (.ai/huddles.md, "The caller's
-- side of a ring"). rung_at: when a device of the person first took the ring (a client that shows it, an iPhone that
-- took the VoIP push); NULL: not yet.
-- Rollback (an older binary refuses this schema): scripts/rollback/20261229142540_huddle_ring_seen.sqlite.sql.
ALTER TABLE huddle_invites ADD COLUMN rung_at INTEGER;
