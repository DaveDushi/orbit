/**
 * Routines, reminders, send later, saved scripts and test runs (`server/internal/scheduled`). The tools list and create, as the driver,
 * change, pause, resume and delete a routine, attach or detach its saved script, and repair a routine's failed script in
 * its own run; people also do all that in Settings → Agents → Routines and in the chat composer (`server/internal/agent/scope.go` refuses
 * the direct routes from an agent session). Every write goes to `/agent-tools/scheduled`: a routine, a change of one or
 * a message posted as the driver happens only after the driver's "yes" in the thread to exactly that action (Orbit
 * keeps and checks the approval); a reminder, a DM to the driver only, needs none. A routine runs later as its creator, with the creator's
 * permissions only, and without a new approval.
 */

import { Type } from "typebox";
import { defineTool } from "@earendil-works/pi-durable";
import type { ToolExecutionApi, ToolExecutionResult } from "@earendil-works/pi-durable";
import type { Context } from "@earendil-works/chord/context";

import { MAX_SCRIPT_REPAIRS, REPAIR_SCRIPT_TOOL, RUN_SCRIPT_TOOL } from "./codemode.ts";
import { untrusted } from "./files.ts";
import { askForApproval, type ApprovalOffer, type Driver } from "./integrations.ts";
import { ThreadDoc, type ScriptRepair, type ThreadState } from "./docs.ts";
import type { OrbitClient } from "./orbit.ts";

type Json = Record<string, unknown>;
type As = (method: string, path: string, body?: unknown) => Promise<any>;

function ok(label: string, value: unknown): ToolExecutionResult {
	return { output: [{ type: "text", text: untrusted(label, value) }] };
}

function refused(text: string): ToolExecutionResult {
	return { output: [{ type: "text", text }], isError: true };
}

const where = Type.Optional(
	Type.String({
		description: 'Where to post: "here" (this conversation, the default), a conversation id (a channel in a message reads #channel(<id>)), or a channel name such as "#marketing".',
	}),
);
const at = Type.String({
	description: "When, as a local time in the driver's time zone (2026-11-11T17:00), or with an offset (2026-11-11T15:00:00Z).",
});
const timeZone = Type.Optional(Type.String({ description: "IANA time zone, e.g. Europe/Berlin. Default: the driver's profile time zone." }));

/** A conversation id for `post_in`: this one, an id, or a channel the driver is in, by name. */
async function conversationFor(as: As, state: ThreadState, value: string | undefined): Promise<string | null> {
	const wanted = value?.trim() ?? "";
	if (!wanted || wanted.toLowerCase() === "here") return state.conversationId;
	const id = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i.exec(wanted);
	if (id) return id[0];
	const name = wanted.replace(/^#/, "").toLowerCase();
	const conversations = (await as("GET", "/chat/conversations")) as Json[];
	const found = conversations.find((conversation) => conversation.kind !== "dm" && String(conversation.name).toLowerCase() === name);
	return found ? String(found.id) : null;
}

function routineView(routine: Json): Json {
	const { id, name, prompt, schedule, time_zone, status, paused_reason, next_run_at, last_run_at, last_run_status, last_error, conversation_name, conversation_kind, creator_name, script_name, script_approved } = routine;
	const post_in = conversation_kind === "dm" ? "a DM" : conversation_name ? `#${conversation_name}` : "nowhere (deleted)";
	const script = script_name ? `${script_name}${script_approved ? "" : " (not approved: its runs make no writes until the driver approves this version)"}` : null;
	return { id, name, instruction: prompt, schedule, time_zone, status, paused_reason, next_run_at: iso(next_run_at), last_run_at: iso(last_run_at), last_run_status, last_error, post_in, creator: creator_name, script };
}

export function triggerView(trigger: Json): Json {
	const { id, routine_id, name, verify, integration_name, signature_header, mailbox_name, topics, from_addresses, enabled, last_event_at, events } = trigger;
	const checked =
		verify === "orbit-mail"
			? `New mail in the mailbox ${mailbox_name ?? "(deleted)"}`
			: verify === "shopify"
				? `Shopify signature${integration_name ? ` (${integration_name} app secret)` : ""}`
				: verify === "hmac-sha256"
					? `HMAC-SHA256 in ${signature_header}`
					: "URL token only";
	return {
		id,
		routine_id,
		name,
		checked,
		...(verify === "orbit-mail"
			? { only_mail_from: (from_addresses as string[] | undefined)?.length ? from_addresses : "every sender" }
			: { topics: (topics as string[] | undefined)?.length ? topics : "every topic" }),
		enabled,
		last_event_at: iso(last_event_at),
		last_events: ((events as Json[]) ?? []).slice(0, 5).map((event) => ({ at: iso(event.received_at), topic: event.topic, status: event.status, detail: event.detail ?? undefined })),
		manage: "Settings → Agents → Routines → the routine → Triggers",
	};
}

function scriptView(script: Json, withCode = false): Json {
	const { id, name, description, code_hash, routines, owner_name, code } = script;
	return {
		id,
		name,
		description,
		version: String(code_hash).slice(0, 12),
		owner: owner_name,
		routines: ((routines as Json[]) ?? []).map((routine) => `${routine.name}${routine.approved ? "" : " (writes off until the driver approves this version)"}`),
		...(withCode ? { code: String(code).length > 1_500 ? `${String(code).slice(0, 1_500)}…` : code } : {}),
	};
}

function followupView(followup: Json): Json {
	const { id, title, note, schedule, time_zone, next_run_at, last_run_at, last_error, place, agent_name } = followup;
	return { id, title, note, when: schedule ? `cron ${schedule} (${time_zone})` : "once", next_run_at: iso(next_run_at), last_run_at: iso(last_run_at), last_error, where: place, agent: agent_name, manage: "Settings → Agents → Routines → Set by the agent" };
}

function heartbeatView(heartbeat: Json): Json {
	const { enabled, every_hours, start_hour, end_hour, work_days_text, time_zone, beats_per_day, next_beat_at, last_outcome } = heartbeat;
	return { enabled, every_hours, hours: `${start_hour}:00–${end_hour}:00`, days: work_days_text, time_zone, beats_per_day, next_beat_at: iso(next_beat_at), last_outcome, manage: "Settings → Agents → Routines → Heartbeat" };
}

/** Your open follow-up for the driver by id or title. */
async function followupFor(as: As, state: ThreadState, value: string): Promise<Json | undefined> {
	const answer = (await as("POST", "/agent-tools/scheduled", { tool: "list_followups", arguments: {}, conversation_id: state.conversationId, root_message_id: state.rootMessageId })) as Answer;
	if (answer.status !== "ok") return undefined;
	const followups = ((answer.result as Json).followups as Json[]) ?? [];
	const wanted = value.trim().toLowerCase();
	return followups.find((followup) => followup.id === value.trim()) ?? followups.find((followup) => String(followup.title).toLowerCase() === wanted);
}

/** The driver's routine by id or name. */
async function routineFor(as: As, value: string): Promise<Json | undefined> {
	const { routines } = (await as("GET", "/routines")) as { routines: Json[] };
	const wanted = value.trim().toLowerCase();
	return routines.find((routine) => routine.id === value.trim()) ?? routines.find((routine) => String(routine.name).toLowerCase() === wanted);
}

/** The driver's saved script by id or name. */
async function scriptFor(as: As, value: string): Promise<Json | undefined> {
	const { scripts } = (await as("GET", "/scripts")) as { scripts: Json[] };
	const wanted = value.trim().toLowerCase();
	return scripts.find((script) => script.id === value.trim()) ?? scripts.find((script) => String(script.name).toLowerCase() === wanted);
}

/** Lines of `after` that `before` does not have, and the reverse: a short size of a script change. */
function lineChanges(before: string, after: string): { added: number; removed: number } {
	const count = (text: string) => {
		const lines = new Map<string, number>();
		for (const line of text.split("\n")) lines.set(line, (lines.get(line) ?? 0) + 1);
		return lines;
	};
	const [old, next] = [count(before), count(after)];
	const missing = (from: Map<string, number>, other: Map<string, number>) => [...from].reduce((sum, [line, n]) => sum + Math.max(0, n - (other.get(line) ?? 0)), 0);
	return { added: missing(next, old), removed: missing(old, next) };
}

function iso(value: unknown): string | null {
	return typeof value === "number" ? new Date(value).toISOString() : null;
}

/** What `/agent-tools/scheduled` answers. */
type Answer =
	| { status: "ok"; label: string; result: Json }
	| ({ status: "approval_required"; approval_id: string; action: string; expires_at: number } & ApprovalOffer)
	| { status: "refused" | "failed"; detail: string };

/** What the driver's yes is for, in the approval question. */
const APPROVAL_PURPOSE: Record<string, string> = {
	create_routine_trigger: "to make this routine's event trigger",
	update_routine_trigger: "to change this routine trigger",
	approve_routine_script: "to let this routine's script write",
	set_routine_script: "to change this routine's script",
	update_routine: "to change this routine",
};

/** The tools; `asDriver` and the client come from the Orbit tools. */
export function scheduledTools(asDriver: Driver, orbit: () => OrbitClient) {
	/**
	 * Creates through Orbit, which asks the driver first for `schedule_routine`, `send_later` and `approve_routine_script`.
	 * `args` may look things up first; a string is a refusal.
	 */
	const create =
		(tool: string, args: Json | ((as: As, state: ThreadState) => Promise<Json | string>), view: (result: Json) => unknown, postIn?: string) =>
		(api: ToolExecutionApi, context: Context): Promise<ToolExecutionResult> =>
			asDriver(api, context, async (as, state) => {
				const conversation = postIn === undefined ? undefined : await conversationFor(as, state, postIn);
				if (conversation === null) return refused(`I found no channel named ${postIn} that ${state.driverName ?? "the driver"} is in.`);
				const found = typeof args === "function" ? await args(as, state) : args;
				if (typeof found === "string") return refused(found);
				const answer = (await as("POST", "/agent-tools/scheduled", {
					tool,
					arguments: Object.fromEntries(Object.entries({ ...found, conversation_id: conversation }).filter(([, value]) => value !== undefined)),
					conversation_id: state.conversationId,
					root_message_id: state.rootMessageId,
				})) as Answer;
				switch (answer.status) {
					case "ok":
						return ok(answer.label, view(answer.result));
					case "approval_required":
						return askForApproval(api, context, orbit(), state, answer, APPROVAL_PURPOSE[tool] ?? "to schedule this", `call ${tool} again with exactly the same arguments`);
					default:
						return refused(`${answer.status === "refused" ? "Refused" : "Failed"}: ${answer.detail}`);
				}
			});

	const scheduleRoutine = defineTool({
		name: "schedule_routine",
		description:
			"Create a routine: a recurring job that you do as the driver on a schedule, posting the result in a channel or DM. Use it only when the driver asks for something recurring. It needs the driver's approval each time: then stop, and after their yes call it again with exactly the same arguments. Turn plain words into a 5-field cron expression (minute hour day month weekday): \"every weekday at 9\" is `0 9 * * 1-5`, \"every Monday at 8:30\" is `30 8 * * 1`, \"every 2 hours\" is `0 */2 * * *`. At most every 15 minutes. The instruction must be complete on its own: it runs later without this conversation.",
		parameters: Type.Object({
			name: Type.String({ minLength: 1, maxLength: 80, description: "A short name, e.g. Daily standup summary" }),
			instruction: Type.String({ minLength: 1, maxLength: 4000, description: "What to do each time, in the driver's words, complete on its own" }),
			cron: Type.String({ description: "5-field cron expression in the time zone" }),
			time_zone: timeZone,
			post_in: where,
			script: Type.Optional(Type.String({ description: "A saved script (name or id) to run on each run; the approval then covers its exact code" })),
		}),
		execute: (args, api, context) =>
			create(
				"schedule_routine",
				async (as) => {
					const script = args.script ? await scriptFor(as, args.script) : undefined;
					if (args.script && !script) return `I found no saved script named ${args.script}.`;
					return { name: args.name, prompt: args.instruction, schedule: args.cron, time_zone: args.time_zone, script_id: script?.id };
				},
				(routine) => ({ ...routineView(routine), manage: "Settings → Agents → Routines" }),
				args.post_in ?? "",
			)(api, context),
	});

	const routineArg = Type.String({ description: "The routine's name or id (list_routines)" });

	const saveScript = defineTool({
		name: "save_script",
		description:
			"Save a script for the driver to use later, for example in a routine: JavaScript as for codemode (calls await tools.<name>(args); store(key, value) and load(key) keep small values from one routine run to the next). Saving under an existing name replaces its code: routines that run it then make no writes until the driver approves the new version. Saving runs nothing.",
		parameters: Type.Object({
			name: Type.String({ minLength: 1, maxLength: 80 }),
			code: Type.String({ minLength: 1, maxLength: 20_000, description: "The script, as you would pass it to codemode" }),
			description: Type.Optional(Type.String({ maxLength: 500, description: "What it does, in one or two sentences" })),
		}),
		execute: (args, api, context) => create("save_script", { name: args.name, code: args.code, description: args.description }, (script) => ({ ...scriptView(script), manage: "Settings → Agents → Routines" }))(api, context),
	});

	const listScripts = defineTool({
		name: "list_scripts",
		description: "List the driver's saved scripts (for an owner or admin: every script of the workspace), with their version, the routines that run them, and the start of their code.",
		parameters: Type.Object({}),
		execute: (_args, api, context) =>
			asDriver(api, context, async (as) => {
				const { scripts } = (await as("GET", "/scripts")) as { scripts: Json[] };
				return ok("scripts", scripts.map((script) => scriptView(script, true)));
			}),
	});

	const testRoutine = defineTool({
		name: "test_routine",
		description:
			"Test one of the driver's routines now: it runs as a normal run (its script or instruction), as the driver, but posts the result only in the driver's DM with you, marked \"Test run\", and makes no writes (each comes back as \"would do\"). Use it when the driver asks to test or try a routine.",
		parameters: Type.Object({ routine: routineArg }),
		execute: (args, api, context) =>
			create(
				"test_routine",
				async (as) => {
					const routine = await routineFor(as, args.routine);
					return routine ? { routine_id: routine.id } : `I found no routine named ${args.routine}.`;
				},
				(run) => ({ test_run: run.id, status: run.status, where: "the driver's DM with you, marked Test run" }),
			)(api, context),
	});

	const approveRoutineScript = defineTool({
		name: "approve_routine_script",
		description:
			"Ask the driver to approve the current version of the saved script that one of their routines runs, so its runs may write again. It needs the driver's yes: then stop, and after their yes call it again with exactly the same arguments.",
		parameters: Type.Object({ routine: routineArg }),
		execute: (args, api, context) =>
			create(
				"approve_routine_script",
				async (as) => {
					const routine = await routineFor(as, args.routine);
					return routine ? { routine_id: routine.id } : `I found no routine named ${args.routine}.`;
				},
				(routine) => routineView(routine),
			)(api, context),
	});

	const setRoutineScript = defineTool({
		name: "set_routine_script",
		description:
			"Make one of the driver's existing routines run a saved script on each run, or run none again (script \"none\"). It changes the same routine (no new one, same schedule and place). Use it when the driver asks to attach, use or change a routine's script; do it yourself, do not send them to Settings. It needs the driver's yes, which shows the script's code and approves exactly that version: then stop, and after their yes call it again with exactly the same arguments.",
		parameters: Type.Object({
			routine: routineArg,
			script: Type.String({ description: 'The saved script\'s name or id (list_scripts), or "none" to stop running a script' }),
		}),
		execute: (args, api, context) =>
			create(
				"set_routine_script",
				async (as) => {
					const routine = await routineFor(as, args.routine);
					if (!routine) return `I found no routine named ${args.routine}.`;
					if (args.script.trim().toLowerCase() === "none") return { routine_id: routine.id, script_id: null };
					const script = await scriptFor(as, args.script);
					return script ? { routine_id: routine.id, script_id: script.id } : `I found no saved script named ${args.script}.`;
				},
				(routine) => ({ ...routineView(routine), manage: "Settings → Agents → Routines" }),
			)(api, context),
	});

	const updateRoutine = defineTool({
		name: "update_routine",
		description:
			"Change one of the driver's existing routines (edit, pause, resume or delete it): its instruction, schedule, time zone, where it posts or name, or pause or resume it, or delete it. Give only what changes. Use it when the driver asks to edit, change, rename, move, pause, resume, stop or delete a routine; do it yourself, do not send them to Settings. Only the routine's creator changes or resumes it; an owner or admin may also pause or delete anyone's. It needs the driver's yes, which shows each change as old → new: then stop, and after their yes call it again with exactly the same arguments. The new instruction must be complete on its own.",
		parameters: Type.Object({
			routine: routineArg,
			name: Type.Optional(Type.String({ minLength: 1, maxLength: 80, description: "A new name" })),
			instruction: Type.Optional(Type.String({ minLength: 1, maxLength: 4000, description: "The whole new instruction (it replaces the old one), complete on its own" })),
			cron: Type.Optional(Type.String({ description: "A new 5-field cron expression, at most every 15 minutes" })),
			time_zone: Type.Optional(Type.String({ description: "A new IANA time zone, e.g. Europe/Berlin" })),
			post_in: Type.Optional(Type.String({ description: 'Where it posts from now on: "here", a conversation id, or a channel name such as "#marketing"' })),
			status: Type.Optional(Type.Union([Type.Literal("paused"), Type.Literal("active")], { description: '"paused" to pause it, "active" to resume it' })),
			delete: Type.Optional(Type.Boolean({ description: "true to delete the routine (nothing else with it)" })),
		}),
		execute: (args, api, context) =>
			create(
				"update_routine",
				async (as) => {
					const routine = await routineFor(as, args.routine);
					if (!routine) return `I found no routine named ${args.routine}.`;
					return { routine_id: routine.id, name: args.name, prompt: args.instruction, schedule: args.cron, time_zone: args.time_zone, status: args.status, delete: args.delete || undefined };
				},
				(result) => (result.deleted ? { deleted: result.id } : { ...routineView(result), manage: "Settings → Agents → Routines" }),
				args.post_in,
			)(api, context),
	});

	const repairRoutineScript = defineTool({
		name: REPAIR_SCRIPT_TOOL,
		description: `Only in a scheduled routine run whose saved script failed: save the fixed script as its new version, then call ${RUN_SCRIPT_TOOL} again. Give the whole script. At most ${MAX_SCRIPT_REPAIRS} repairs per run. The new version makes no writes until the driver approves it; reads and your answer in the routine's thread still work.`,
		parameters: Type.Object({
			code: Type.String({ minLength: 1, maxLength: 20_000, description: "The whole fixed script" }),
			change: Type.String({ minLength: 1, maxLength: 300, description: "What you changed and why, in one line, for the note in the routine's thread" }),
		}),
		execute: (args, api, context) =>
			asDriver(api, context, async (as, state) => {
				const run = state.routineRun;
				if (!run?.script || run.test) return refused("Only a scheduled routine run of a saved script can repair it.");
				if ((run.repairs?.length ?? 0) >= MAX_SCRIPT_REPAIRS) return refused(`This run has no repairs left (${MAX_SCRIPT_REPAIRS} per run): answer with the error and stop.`);
				const answer = (await as("POST", "/agent-tools/scheduled", {
					tool: REPAIR_SCRIPT_TOOL,
					arguments: { code: args.code },
					conversation_id: state.conversationId,
					root_message_id: state.rootMessageId,
				})) as Answer;
				if (answer.status !== "ok") return refused(answer.status === "approval_required" ? "Orbit asked for an approval, which a repair does not take." : `Refused: ${answer.detail}`);
				const script = (answer.result as Json).script as Json;
				const repair: ScriptRepair = { from: String((answer.result as Json).previous_hash).slice(0, 12), to: String(script.code_hash).slice(0, 12), change: args.change.replaceAll("\n", " "), ...lineChanges(run.script.code, String(script.code)) };
				// The rest of the run runs the new code, and Orbit refuses its writes.
				await api.commit(async (tx) => {
					const doc = await tx.doc(ThreadDoc, api.conversationId);
					if (!doc.routineRun) return;
					doc.routineRun.script = { name: String(script.name), code: String(script.code), hash: String(script.code_hash) };
					doc.routineRun.writes = "dry";
					doc.routineRun.repairs = [...(doc.routineRun.repairs ?? []), repair];
				}, context);
				return ok("script repaired", { version: repair.to, repair: `${(run.repairs?.length ?? 0) + 1} of ${MAX_SCRIPT_REPAIRS}`, next: `Call ${RUN_SCRIPT_TOOL} again. This version makes no writes until the driver approves it.` });
			}),
	});

	const listRoutines = defineTool({
		name: "list_routines",
		description: "List the driver's routines (for an owner or admin: every routine of the workspace), with their schedule, status, last and next run.",
		parameters: Type.Object({}),
		execute: (_args, api, context) =>
			asDriver(api, context, async (as) => {
				const { routines } = (await as("GET", "/routines")) as { routines: Json[] };
				return ok("routines", routines.map(routineView));
			}),
	});

	const remindMe = defineTool({
		name: "remind_me",
		description: "Remind the driver once at a time: you send them a direct message then (with a notification). Only for the driver; not for other people.",
		parameters: Type.Object({ text: Type.String({ minLength: 1, maxLength: 4000, description: "What to remind them of, e.g. Call Ana" }), at, time_zone: timeZone }),
		execute: (args, api, context) =>
			create("remind_me", { body: args.text, send_at: args.at, time_zone: args.time_zone }, (reminder) => ({ id: reminder.id, text: reminder.body, at: iso(reminder.send_at) }))(api, context),
	});

	const sendLater = defineTool({
		name: "send_later",
		description:
			"Schedule a chat message from the driver, posted as them at a time. Use it only when the driver asked to send this exact message later; write the text they asked for. It needs the driver's approval each time: then stop, and after their yes call it again with exactly the same arguments. They can edit or cancel it in the composer's scheduled list.",
		parameters: Type.Object({ text: Type.String({ minLength: 1, maxLength: 4000 }), at, time_zone: timeZone, post_in: where }),
		execute: (args, api, context) =>
			create(
				"send_later",
				{ body: args.text, send_at: args.at, time_zone: args.time_zone },
				(message) => ({ id: message.id, at: iso(message.send_at), post_in: message.conversation_kind === "dm" ? "a DM" : `#${message.conversation_name}` }),
				args.post_in ?? "",
			)(api, context),
	});

	const followupWhen = {
		at: Type.Optional(Type.String({ description: "Once: a local time in the driver's time zone (2026-11-13T10:00), or with an offset. At least 15 minutes from now." })),
		cron: Type.Optional(Type.String({ description: 'Recurring instead: a 5-field cron expression in the time zone, e.g. "0 9 * * 1" (every Monday at 9). At most every 15 minutes.' })),
		time_zone: timeZone,
	};

	const setFollowup = defineTool({
		name: "set_followup",
		description:
			"Set a follow-up for yourself, like a teammate who says \"I'll check back Friday\": at that time you wake up in this thread as the driver (their permissions) and read your note, then do the work, write to them, or stay quiet. Use it on your own whenever something needs a later look (an answer someone owes, a deadline, a deploy, a weekly review); no approval. Tell the driver in your answer what you set and when. The note must say why and what to check, complete on its own. Up to 50 open follow-ups per person.",
		parameters: Type.Object({
			title: Type.String({ minLength: 1, maxLength: 120, description: "Short, e.g. Quote to Rachel" }),
			note: Type.String({ minLength: 1, maxLength: 4000, description: "Why you set it and what to check or do then, with the names, ids and links you will need" }),
			...followupWhen,
			in_dm: Type.Optional(Type.Boolean({ description: "true: wake up in the driver's DM with you instead of this thread" })),
		}),
		execute: (args, api, context) =>
			create("set_followup", { title: args.title, note: args.note, at: args.at, schedule: args.cron, time_zone: args.time_zone, in_dm: args.in_dm || undefined }, followupView)(api, context),
	});

	const listFollowups = defineTool({
		name: "list_followups",
		description: "List your open follow-ups for the driver (soonest first) and your heartbeat with them.",
		parameters: Type.Object({}),
		execute: (_args, api, context) =>
			create("list_followups", {}, (result) => ({ followups: ((result.followups as Json[]) ?? []).map(followupView), heartbeat: result.heartbeat ? heartbeatView(result.heartbeat as Json) : null }))(api, context),
	});

	const updateFollowup = defineTool({
		name: "update_followup",
		description: "Change one of your follow-ups for the driver (a new time, title or note; give only what changes) or cancel it (cancel: true), for example when the thing you waited for happened. No approval.",
		parameters: Type.Object({
			followup: Type.String({ description: "The follow-up's id or title (list_followups)" }),
			title: Type.Optional(Type.String({ minLength: 1, maxLength: 120 })),
			note: Type.Optional(Type.String({ minLength: 1, maxLength: 4000, description: "The whole new note" })),
			...followupWhen,
			cancel: Type.Optional(Type.Boolean({ description: "true to cancel it" })),
		}),
		execute: (args, api, context) =>
			create(
				"update_followup",
				async (as, state) => {
					const followup = await followupFor(as, state, args.followup);
					if (!followup) return `I found no open follow-up named ${args.followup}.`;
					return { followup_id: followup.id, title: args.title, note: args.note, at: args.at, schedule: args.cron, time_zone: args.time_zone, cancel: args.cancel || undefined };
				},
				followupView,
			)(api, context),
	});

	const setHeartbeat = defineTool({
		name: "set_heartbeat",
		description:
			"Switch your heartbeat with the driver on or off, or change it: you then wake up on your own every few hours in their working hours (their time zone, on their work days: Sun–Thu in Israel and most Gulf states, else Mon–Fri, unless they chose others), look at what changed for them, and write to them only when it is worth it. Use it when the driver asks (\"check in on me every morning\": every_hours 1, start_hour 9, end_hour 9). At most 12 beats a day. When they say which days they work (\"I work Sunday to Thursday\"), set work_days: it is theirs for every heartbeat. No approval; say what you set.",
		parameters: Type.Object({
			enabled: Type.Optional(Type.Boolean()),
			every_hours: Type.Optional(Type.Integer({ minimum: 1, maximum: 12 })),
			start_hour: Type.Optional(Type.Integer({ minimum: 0, maximum: 23, description: "First beat, hour of the day" })),
			end_hour: Type.Optional(Type.Integer({ minimum: 0, maximum: 23, description: "Last possible beat, hour of the day" })),
			work_days: Type.Optional(Type.Array(Type.Integer({ minimum: 0, maximum: 6 }), { minItems: 1, maxItems: 7, description: "The driver's work days, 0 = Sunday … 6 = Saturday, e.g. [0, 1, 2, 3, 4] for Sunday to Thursday" })),
			time_zone: timeZone,
		}),
		execute: (args, api, context) => create("set_heartbeat", { ...args }, heartbeatView)(api, context),
	});

	const handover = defineTool({
		name: "handover",
		description:
			"Hand a job over to another Orbit agent of this workspace: it takes it as its own follow-up at once, for the driver, with its own memory, and answers the driver in this thread when this is a channel thread, else in the driver's DM with it (never the team channel). to names the agent (list_members marks the agents); without to, the other PA (the personal PA ↔ the Team PA, see Roles). Use it when the driver asks you to get another agent to do something, when you truly lack the access or connector a job needs and that agent has it, or in a check-in or team beat for an item of the other PA's role; never for a job a person asked you for that you can do yourself. Then tell the driver in one line who takes it. A job handed over to you cannot be handed back or on. No approval.",
		parameters: Type.Object({
			to: Type.Optional(Type.String({ description: "The agent: name, @name or user id. Default: the other PA" })),
			title: Type.String({ minLength: 1, maxLength: 80, description: "Short, e.g. Deploy checklist" }),
			note: Type.String({ minLength: 1, maxLength: 3500, description: "What to do and why, complete on its own, with the names, ids and links needed" }),
			item: Type.Optional(Type.String({ description: "The task or thread it is about: task:<id> or thread:<root message id>" })),
		}),
		execute: (args, api, context) => create("handover", { to: args.to, title: args.title, note: args.note, item: args.item }, (followup) => ({ ...followupView(followup), taken_by: followup.agent_name }))(api, context),
	});

	const listRoutineTriggers = defineTool({
		name: "list_routine_triggers",
		description: "List the event triggers of the driver's routines (or of one routine): name, how deliveries are checked, topic filter, on or off, and the last events with their status. Never their URL or secret: those are shown once, when made or rotated.",
		parameters: Type.Object({ routine: Type.Optional(routineArg) }),
		execute: (args, api, context) =>
			create(
				"list_routine_triggers",
				async (as) => {
					if (!args.routine) return {};
					const routine = await routineFor(as, args.routine);
					return routine ? { routine_id: routine.id } : `I found no routine named ${args.routine}.`;
				},
				(result) => ((result.triggers as Json[]) ?? []).map(triggerView),
			)(api, context),
	});

	const createRoutineTrigger = defineTool({
		name: "create_routine_trigger",
		description:
			'Give one of the driver\'s routines an event trigger, for instant alerts: a public webhook URL that starts a run of the routine (as the driver, posted where the routine posts) each time an app sends an event, with the event as data. Use it when the driver wants to know AT ONCE when something happens in another app (a Shopify fulfillment request rejected, an order cancelled, a return requested), instead of waiting for the routine\'s schedule. verify "shopify" with integration (the Shopify integration\'s slug) checks Shopify\'s signature with that app\'s client secret; "hmac-sha256" gets a new secret from Orbit for the sending app; "token-only" trusts the URL alone. verify "orbit-mail" with mailbox (an address such as shipments@example.com, of a mailbox the driver reads) has no URL: each new mail in that Orbit Mail mailbox starts a run with the mail as data (use it for "when a mail comes to X, do Y"); from_addresses limits it to mail from those exact senders (use it for "when X sends a mail"). It needs the driver\'s yes: then stop, and after their yes call it again with exactly the same arguments. The answer has the URL (and a hmac secret) ONCE: use it at once to connect the app (for Shopify: use_integration with the Admin GraphQL mutation webhookSubscriptionCreate, topic and callbackUrl = the URL, after the driver\'s yes), and never repeat the URL or secret in chat; tell the driver it is set up and where it posts.',
		parameters: Type.Object({
			routine: routineArg,
			name: Type.String({ minLength: 1, maxLength: 80, description: "A short name, e.g. Shopify fulfillment exceptions" }),
			verify: Type.Union([Type.Literal("shopify"), Type.Literal("hmac-sha256"), Type.Literal("token-only"), Type.Literal("orbit-mail")]),
			mailbox: Type.Optional(Type.String({ description: "verify orbit-mail: the address of the Orbit Mail mailbox whose new mail starts a run, e.g. shipments@example.com" })),
			from_addresses: Type.Optional(
				Type.Array(Type.String({ maxLength: 254 }), {
					maxItems: 20,
					description:
						"verify orbit-mail: only mail from these exact sender addresses starts a run, e.g. ship-confirm@amazon.com (no names, no wildcards; case does not matter). Orbit compares the From address and needs its domain proven by DMARC, DKIM or SPF, so a forged From does not run. Empty: every sender",
				}),
			),
			integration: Type.Optional(Type.String({ description: "verify shopify: the slug of the Shopify HTTP integration whose app sends the webhooks, e.g. shopify" })),
			signature_header: Type.Optional(Type.String({ description: "verify hmac-sha256: X-Hub-Signature-256 (default), X-Signature-256, X-Signature or X-Webhook-Signature" })),
			topics: Type.Optional(Type.Array(Type.String({ maxLength: 120 }), { maxItems: 30, description: "Only these topics start a run (Shopify: FULFILLMENT_ORDERS_FULFILLMENT_REQUEST_REJECTED or fulfillment_orders/fulfillment_request_rejected); empty: every topic" })),
		}),
		execute: (args, api, context) =>
			create(
				"create_routine_trigger",
				async (as) => {
					const routine = await routineFor(as, args.routine);
					if (!routine) return `I found no routine named ${args.routine}.`;
					return { routine_id: routine.id, name: args.name, verify: args.verify, integration: args.integration, signature_header: args.signature_header, mailbox: args.mailbox, from_addresses: args.from_addresses, topics: args.topics };
				},
				(result) =>
					result.url
						? { trigger: triggerView(result.trigger as Json), url: result.url, ...(result.secret ? { secret: result.secret } : {}), note: "Shown once: connect the app now, and do not post the URL or secret in chat." }
						: { trigger: triggerView(result.trigger as Json), note: "A mail trigger: each new mail in the mailbox starts a run. Nothing to connect." },
			)(api, context),
	});

	const updateRoutineTrigger = defineTool({
		name: "update_routine_trigger",
		description:
			"Change an event trigger of the driver's routine: rename it, set its topic filter (or a mail trigger's from_addresses), turn it on or off, rotate it (a new URL, the old one stops at once; new_secret also renews a hmac-sha256 secret) or delete it. One of these per call. It needs the driver's yes: then stop, and after their yes call it again with exactly the same arguments. A rotation's answer has the new URL once.",
		parameters: Type.Object({
			trigger: Type.String({ description: "The trigger's id (list_routine_triggers)" }),
			name: Type.Optional(Type.String({ minLength: 1, maxLength: 80 })),
			topics: Type.Optional(Type.Array(Type.String({ maxLength: 120 }), { maxItems: 30, description: "The whole new topic filter; [] for every topic" })),
			from_addresses: Type.Optional(Type.Array(Type.String({ maxLength: 254 }), { maxItems: 20, description: "A mail trigger's whole new list of exact sender addresses; [] for every sender" })),
			enabled: Type.Optional(Type.Boolean({ description: "false turns it off (deliveries are logged, nothing runs), true on" })),
			rotate: Type.Optional(Type.Boolean()),
			new_secret: Type.Optional(Type.Boolean({ description: "With rotate, for a hmac-sha256 trigger: a new secret too" })),
			delete: Type.Optional(Type.Boolean()),
		}),
		execute: (args, api, context) =>
			create(
				"update_routine_trigger",
				{ trigger_id: args.trigger, name: args.name, topics: args.topics, from_addresses: args.from_addresses, enabled: args.enabled, rotate: args.rotate || undefined, new_secret: args.new_secret || undefined, delete: args.delete || undefined },
				(result) => (result.deleted ? { deleted: result.id } : result.url ? { trigger: triggerView(result.trigger as Json), url: result.url, ...(result.secret ? { secret: result.secret } : {}), note: "Shown once: give it to the sending app now." } : triggerView(result)),
			)(api, context),
	});

	return [scheduleRoutine, listRoutines, remindMe, sendLater, listScripts, saveScript, testRoutine, approveRoutineScript, setRoutineScript, updateRoutine, repairRoutineScript, setFollowup, listFollowups, updateFollowup, setHeartbeat, handover, listRoutineTriggers, createRoutineTrigger, updateRoutineTrigger];
}
