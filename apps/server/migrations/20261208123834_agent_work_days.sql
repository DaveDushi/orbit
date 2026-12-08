-- SQLite. Postgres: postgres/20261208123834_agent_work_days.sql.
--
-- A person's work days for the agents' heartbeat (Settings → Agentic → You → Heartbeat): the days of the week as
-- cron weekday numbers, comma-separated (0 = Sunday … 6 = Saturday). No row: the default of their time zone
-- (server/internal/scheduled/work_days.go: Sun–Thu in Israel and most Gulf states, else Mon–Fri). It replaces the
-- heartbeat's weekends flag (agent_heartbeats.weekends stays, unused, for an older binary).
CREATE TABLE agent_work_days (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    days TEXT NOT NULL CHECK (length(days) BETWEEN 1 AND 13),
    updated_at INTEGER NOT NULL
);

-- People who had weekends on keep every day.
INSERT INTO agent_work_days (user_id, days, updated_at)
SELECT DISTINCT user_id, '0,1,2,3,4,5,6', updated_at FROM agent_heartbeats WHERE weekends = 1
ON CONFLICT (user_id) DO NOTHING;
