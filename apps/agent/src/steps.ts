/**
 * The steps of a run. In chat they go with the run's message as its `agent_activity` block (Orbit checks it in
 * `chat/fork_activity.go`; the apps read it with `@orbit/api/agentActivity`): the apps show the answer alone, with one
 * line under it that opens the steps. A task comment cannot have blocks, so there they stay text (`groupSteps`).
 */

/** One tool call as people read it: `label` is from `TOOL_LABELS`, `detail` its arguments, `error` why it failed. */
export type Step = { tool: string; label: string; detail?: string; error?: string };

export type ActivityStep = { tool: string; label: string; count?: number; detail?: string; error?: string };

export type ActivityBlock = {
	type: "agent_activity";
	status: "working" | "done" | "failed";
	started_at: number;
	ended_at?: number;
	steps: ActivityStep[];
	omitted?: number;
	/** The run's driver while it works: the apps show Stop to them (and to owners and admins). */
	driver_id?: string;
};

/** The run's message before it wrote anything; the apps show their live line instead (`WORKING_TEXT`). */
export const WORKING = "⏳ Working on it…";

/** Orbit's limits of the block (`chat/fork_activity.go`). */
const MAX_STEPS = 100;
const MAX_TEXT = 300;
const MAX_TOOL = 64;

/** One line of at most `max` characters, or `undefined` when nothing is left. */
function cut(text: string | undefined, max: number): string | undefined {
	const line = text?.replaceAll(/\s+/g, " ").trim();
	if (!line) return undefined;
	return line.length > max ? `${line.slice(0, max - 1)}…` : line;
}

/**
 * The block of a run's steps: a call repeated right after itself (same tool, label and arguments, no error) is one
 * step with its count; over the limit the oldest steps are left out (`omitted`). Within `budget` bytes of JSON (the
 * message's blocks have 48 KiB with the card): the details go first, then more of the oldest steps.
 */
export function activityBlock(steps: readonly Step[], status: ActivityBlock["status"], startedAt: number, endedAt?: number, budget = 24_000, driverId?: string): ActivityBlock {
	const grouped: ActivityStep[] = [];
	for (const step of steps) {
		const shown: ActivityStep = { tool: cut(step.tool, MAX_TOOL) ?? "tool", label: cut(step.label, MAX_TEXT) ?? cut(step.tool, MAX_TEXT) ?? "tool" };
		const detail = step.detail === "{}" ? undefined : cut(step.detail, MAX_TEXT);
		if (detail) shown.detail = detail;
		const error = step.error === undefined ? undefined : (cut(step.error, MAX_TEXT) ?? "Failed");
		if (error) shown.error = error;
		const last = grouped.at(-1);
		if (last && !last.error && !shown.error && last.tool === shown.tool && last.label === shown.label && last.detail === shown.detail) last.count = (last.count ?? 1) + 1;
		else grouped.push(shown);
	}
	const block: ActivityBlock = { type: "agent_activity", status, started_at: startedAt, ...(endedAt === undefined ? {} : { ended_at: Math.max(startedAt, endedAt) }), steps: grouped, ...(status === "working" && driverId ? { driver_id: driverId } : {}) };
	const calls = (list: readonly ActivityStep[]) => list.reduce((sum, step) => sum + (step.count ?? 1), 0);
	const total = calls(grouped);
	const fits = () => JSON.stringify(block).length <= budget;
	block.steps = grouped.slice(-MAX_STEPS);
	if (!fits()) block.steps = block.steps.map(({ detail: _, ...step }) => step);
	while (!fits() && block.steps.length) block.steps = block.steps.slice(Math.ceil(block.steps.length / 4));
	const omitted = total - calls(block.steps);
	if (omitted > 0) block.omitted = omitted;
	return block;
}

/**
 * A task comment's steps, as text: a step repeated right after itself shows once, with its count
 * ("Using shopify → api request ×3"). The order stays; a step that comes back later starts a new line.
 */
export function groupSteps(steps: readonly string[]): string[] {
	const groups: { step: string; count: number }[] = [];
	for (const step of steps) {
		const last = groups.at(-1);
		if (last?.step === step) last.count += 1;
		else groups.push({ step, count: 1 });
	}
	return groups.map(({ step, count }) => (count > 1 ? `${step} ×${count}` : step));
}
