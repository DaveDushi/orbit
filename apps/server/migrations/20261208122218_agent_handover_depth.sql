-- Agents ask each other (docs/agent.md, "Agents ask each other"): a handover follow-up's place in a chain of handovers.
-- 0: not a handover; 1: handed over from a normal run; 2: handed over from a run that worked on a handover. Orbit
-- refuses a handover from a run at the cap (2), so agents never hand a job round in a loop.
ALTER TABLE agent_followups ADD COLUMN handover_depth BIGINT NOT NULL DEFAULT 0;
