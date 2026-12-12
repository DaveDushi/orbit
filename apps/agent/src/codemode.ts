/**
 * Code mode for every agent (`@earendil-works/pi-durable/codemode`): the model writes JavaScript that calls the agent's
 * own tools as `await tools.<name>(args)` in a QuickJS sandbox (`@earendil-works/pi-codemode`), which has no network,
 * no files, no timers and no modules. Each call is a nested tool call: it goes through the same hooks as a call of the
 * model (a custom agent's tool list, the run's tool-call limit) and the same Orbit checks (the driver's permissions,
 * the agent's connected services, the driver's yes to a write). Scripts never reach `codemode` or `run_saved_script`
 * themselves (`callers: ["model"]`), nor `ask_teammate`.
 *
 * `run_saved_script` runs a routine's saved script: the exact code Orbit stored with the run (`ThreadDoc.routineRun`),
 * never code from the model, so the creator's yes to that code (its hash) is what Orbit checks. In such a run it is the
 * only tool offered to the model (`Agent.#startRun`), with `repair_routine_script` in a scheduled run: when the script
 * fails, the model may save a fixed version through Orbit (at most `MAX_SCRIPT_REPAIRS` times), which then stores the
 * new code with the run and makes the rest of the run write nothing until the creator approves that version. A
 * script's `store()`/`load()` values are kept per routine: the run starts with the routine's saved values and reports
 * the new ones at the end.
 */

import type { Context } from "@earendil-works/chord/context";
import { Type } from "typebox";
import { CodemodeSandbox } from "@earendil-works/pi-codemode";
import { defineTool } from "@earendil-works/pi-durable";
import type { JsonValue } from "@earendil-works/chord/json";
import type { PromptSection, ToolExecutionApi } from "@earendil-works/pi-durable";
import { createCodemodeExtension, createCodemodeTool, type CodemodeGlobal, type CodemodeToolOptions } from "@earendil-works/pi-durable/codemode";

import { ThreadDoc, type RoutineRunState } from "./docs.ts";

export const CODEMODE_TOOL = "codemode";
export const RUN_SCRIPT_TOOL = "run_saved_script";
export const REPAIR_SCRIPT_TOOL = "repair_routine_script";
/** Repairs of a routine's failed script in one run; then the run answers with the error. */
export const MAX_SCRIPT_REPAIRS = 2;

/**
 * A script's heap; allocations beyond it fail inside the script. Whole-file reads (./files.ts) need it: a 50,000-row,
 * 12-column CSV ran out of 64 MB, and 170,000 such rows (31 MB, near the run's 32 MB cap) parse in 256 MB.
 */
const MEMORY_LIMIT_BYTES = 256 * 1024 * 1024;
/** A script's deadline, its tool calls included. */
const TIMEOUT_MS = 5 * 60 * 1000;

let sandbox: CodemodeSandbox | undefined;
let catalogSandbox: CodemodeSandbox | undefined;

/**
 * The sandbox of `find_tools` scripts (./find-tools.ts): the same limits as code mode, and no tools and no globals, so
 * such a script can only read the catalog it is given. Its `store()` writes are dropped.
 */
export function readOnlySandbox(): CodemodeSandbox {
	catalogSandbox ??= new CodemodeSandbox({ memoryLimitBytes: MEMORY_LIMIT_BYTES, timeoutMs: TIMEOUT_MS, tools: [], globals: [] });
	return catalogSandbox;
}

/** One sandbox (a worker) for the process, made on first use. */
function options(): CodemodeToolOptions {
	sandbox ??= new CodemodeSandbox({ memoryLimitBytes: MEMORY_LIMIT_BYTES, timeoutMs: TIMEOUT_MS });
	// No `models.*`: a script makes no model calls of its own. `inlineBudget`: Pi 1.9 made the default 0 (names only,
	// for hosts with `api()`); our section declares `DECLARED_TOOLS` and the model finds the others with find_tools.
	return { sandbox, models: false, inlineBudget: 3000 };
}

/** Lazy, so importing the tools (tests, the catalog) starts no worker: only a script run reads the sandbox. */
const lazyOptions = new Proxy({} as CodemodeToolOptions, { get: (_target, key) => (key === "models" ? false : options()[key as keyof CodemodeToolOptions]) });

const codemode = createCodemodeTool(lazyOptions);

/**
 * `event()` in a routine's saved script: the trigger event that started the run (`{ trigger, topic, received_at,
 * payload }`, the payload parsed when it is JSON), or `null` in a scheduled or test run.
 */
const EVENT_GLOBAL: CodemodeGlobal = {
	name: "event",
	execute: async (_args, api, context) => {
		const event = (await api.snapshot(ThreadDoc, api.conversationId, context))?.routineRun?.event;
		return event ? (eventValue(event) as JsonValue) : null;
	},
};

/** The event as a script reads it. */
export function eventValue(event: NonNullable<RoutineRunState["event"]>): Record<string, unknown> {
	let payload: unknown = event.payload;
	if (event.payload !== null) {
		try {
			payload = JSON.parse(event.payload);
		} catch {
			// Not JSON: the text as sent.
		}
	}
	return { trigger: event.trigger, topic: event.topic, received_at: new Date(event.receivedAt).toISOString(), payload };
}

const scriptCodemode = createCodemodeTool(new Proxy({} as CodemodeToolOptions, { get: (_target, key) => (key === "globals" ? [EVENT_GLOBAL] : lazyOptions[key as keyof CodemodeToolOptions]) }));

const runSavedScript = defineTool({
	...codemode,
	name: RUN_SCRIPT_TOOL,
	description:
		"Run this routine's saved script (the exact code Orbit gave this run), then answer with its result. It calls the agent's tools; in a test run, writes are not done and come back as \"would do\". In an event run, the script reads the event with `await event()`. When it fails, the result says whether you may repair it.",
	parameters: Type.Object({}),
	constrainedSampling: undefined,
	execute: async (_args: Record<string, never>, api: ToolExecutionApi, context: Context) => {
		const state = await api.snapshot(ThreadDoc, api.conversationId, context);
		const script = state?.routineRun?.script;
		if (!script) return { output: [{ type: "text", text: "This run has no saved script." }], isError: true };
		const result = await scriptCodemode.execute({ code: script.code }, api, context);
		if (!result.isError || !state?.routineRun) return result;
		return { ...result, output: [...(result.output ?? []), { type: "text", text: repairHint(state.routineRun) }] };
	},
});

/** What the model may do after the routine's script failed: repair it (not in a test run, at most twice), or report. */
export function repairHint(run: Pick<RoutineRunState, "test" | "repairs">): string {
	if (run.test) return "The saved script failed. This is a test run, so you cannot change the script: answer with the error and say how the script could be fixed.";
	const done = run.repairs?.length ?? 0;
	if (done >= MAX_SCRIPT_REPAIRS) return `The saved script failed again, and this run has no repairs left (${MAX_SCRIPT_REPAIRS} per run). Answer with the error and stop.`;
	return `The saved script failed. If you can see the cause, fix it: call ${REPAIR_SCRIPT_TOOL} with the whole corrected script and one line on what you changed, then call ${RUN_SCRIPT_TOOL} again (repair ${done + 1} of ${MAX_SCRIPT_REPAIRS}). The fixed version makes no writes until the driver approves it; reads and your answer in this thread still work. If you cannot fix it, answer with the error.`;
}

/** `run_saved_script`: the only tool a script run offers the model, and one no other run offers. */
export const RUN_SCRIPT = runSavedScript;

/** The code mode tools: `codemode` for the model, `run_saved_script` for a routine's script runs. */
export const CODE_TOOLS = [codemode, runSavedScript];

/**
 * The tools whose declarations the `codemode` section shows, when the run has them: the ones most requests need. A
 * script reaches every other callable tool too; the model finds its arguments with `find_tools`.
 */
export const DECLARED_TOOLS = ["search_tasks", "get_task", "create_task", "update_task", "comment_on_task", "search_pages", "read_page", "read_messages", "memory_note", "memory_recall"];

/**
 * The `codemode` prompt section: how scripts call tools, Pi's declarations of `DECLARED_TOOLS`, the names of the other
 * callable tools (their arguments come from `find_tools`), and the offered tools scripts cannot call. It depends only
 * on the agent's tools, so it stays the same from run to run.
 */
export const CODEMODE_SECTIONS: PromptSection[] = (createCodemodeExtension(lazyOptions).sections ?? []).map((pi) => ({
	...pi,
	render: async (input, context) => {
		const { tools, callable } = input.agent;
		const scriptable = new Set(callable.map((tool) => tool.name));
		const offered = new Set(tools.map((tool) => tool.name));
		const modelOnly = tools.filter((tool) => !scriptable.has(tool.name)).map((tool) => tool.name);
		const declared = callable.filter((tool) => DECLARED_TOOLS.includes(tool.name));
		const others = callable.filter((tool) => !offered.has(tool.name) && !DECLARED_TOOLS.includes(tool.name) && tool.name !== REPAIR_SCRIPT_TOOL).map((tool) => tool.name);
		const rest = await pi.render({ ...input, agent: { ...input.agent, callable: declared } }, context);
		const lines = [
			"Scripts call your tools as `await tools.<name>(args)`; each call resolves to the tool's text output. Before a script calls a tool whose declaration is not below, look up its arguments with find_tools.",
			...(others.length ? [`Your other tools (arguments with find_tools): ${others.join(", ")}.`] : []),
			...(modelOnly.length ? [`Not from a script: ${modelOnly.join(", ")}.`] : []),
		];
		return rest ? `${lines.join("\n")}\n\n${rest}` : lines.join("\n");
	},
}));

/** A code mode tool whose scripts also get `globals` (a job's `records()` and `progress()`, ./jobs.ts). */
export function codemodeWith(globals: readonly CodemodeGlobal[]) {
	return createCodemodeTool(new Proxy({} as CodemodeToolOptions, { get: (_target, key) => (key === "globals" ? globals : lazyOptions[key as keyof CodemodeToolOptions]) }));
}

/** Closes the sandbox's worker, when one was made. */
export async function closeCodemode(): Promise<void> {
	await Promise.all([sandbox?.close(), catalogSandbox?.close()]);
	sandbox = undefined;
	catalogSandbox = undefined;
}
