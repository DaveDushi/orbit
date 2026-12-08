-- Postgres: the same change as ../20261208123834_agent_work_days.sql.
CREATE TABLE agent_work_days (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    days TEXT NOT NULL CHECK (length(days) BETWEEN 1 AND 13),
    updated_at BIGINT NOT NULL
);

-- People who had weekends on keep every day.
INSERT INTO agent_work_days (user_id, days, updated_at)
SELECT DISTINCT user_id, '0,1,2,3,4,5,6', updated_at FROM agent_heartbeats WHERE weekends = 1
ON CONFLICT (user_id) DO NOTHING;
