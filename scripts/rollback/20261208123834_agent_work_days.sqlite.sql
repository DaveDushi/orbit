.bail on
-- Rollback of migration 20261208123834_agent_work_days on SQLite, for an older binary (it refuses a newer schema).
-- Run it on a stopped server after a backup: sqlite3 -bail orbit.sqlite < this file.
-- Lost: the people's work days. People whose work days were all seven keep weekends on; everyone else gets the
-- older binary's weekdays (Mon–Fri).
PRAGMA foreign_keys = ON;
BEGIN;
UPDATE agent_heartbeats SET weekends = 1 WHERE user_id IN (SELECT user_id FROM agent_work_days WHERE days = '0,1,2,3,4,5,6');
DROP TABLE agent_work_days;
DELETE FROM schema_migrations WHERE version = 20261208123834;
COMMIT;
