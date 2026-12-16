/**
 * Orbit Drive tools. Every call goes to `/agent-tools/drive` as the driver (`server/internal/agent/drive_tools.go`), which runs
 * the Drive tools of MCP clients with the driver's permissions. Moving to the trash and making a public link run only
 * after the driver's "yes" in the thread: Orbit keeps that approval and checks it, as for integration writes.
 */

import type { Context } from "@earendil-works/chord/context";
import { Type } from "typebox";
import { defineTool } from "@earendil-works/pi-durable";
import type { ToolExecutionApi, ToolExecutionResult } from "@earendil-works/pi-durable";

import { fileReadText, READ_CHARS, untrusted, WHOLE_FILE, WHOLE_OUTPUT_LIMITS, wholeFileResult, type FileContent } from "./files.ts";
import { askForApproval, type ApprovalOffer, type As, type Driver } from "./integrations.ts";
import { jobRef } from "./jobs.ts";
import { workPath } from "./media.ts";
import { OrbitError, type OrbitClient } from "./orbit.ts";
import { type Sandbox, workId } from "./sandbox.ts";

/** What `/agent-tools/drive` answers. */
export type DriveAnswer =
	| { status: "ok"; label: string; result: Record<string, unknown> }
	| ({ status: "approval_required"; approval_id: string; action: string; expires_at: number } & ApprovalOffer)
	| { status: "refused" | "failed"; detail: string };

/** A drive_read result as the chat and page file readers show it; an SVG as its source, an image as where to see it. */
export function driveReadText(result: Record<string, any>, offset: number, canView = false): string {
	if (result.image) return driveImageText(result, canView);
	const text = fileReadText(driveContent(result), offset);
	return result.format === "svg" ? `SVG source (XML text), not rendered:\n${text}` : text;
}

/**
 * Orbit found an image by its bytes. Code mode passes only text to the model, so the model looks at it with
 * view_image (the media sandbox), never through drive_read.
 */
function driveImageText(result: Record<string, any>, canView: boolean): string {
	const id = String(result.file?.id);
	const about = JSON.stringify({ node_id: id, name: result.file?.name, mime: result.file?.mime, size: result.file?.size });
	return canView
		? `${about}\nThis is an image: look at it with view_image (node_ids: ["${id}"]), called directly, not from a script.`
		: `${about}\nThis is an image, and you cannot look at images on this server (it has no media sandbox). Tell the driver.`;
}

/** A drive_read result as a file content route answers. */
function driveContent(result: Record<string, any>): FileContent {
	return {
		file: { id: String(result.file?.id), file_name: String(result.file?.name), kind: "file", size_bytes: Number(result.file?.size ?? 0) },
		sheets: result.sheets ?? [],
		sheet: result.sheet ?? null,
		rows: result.rows ?? null,
		row_numbers: null,
		text: result.text ?? null,
		next_offset: result.next_offset ?? null,
		no_text: result.no_text === true,
	};
}

const nodeId = Type.String({ description: "The id of a Drive file or folder (from drive_list or drive_search)" });
const offset = Type.Optional(Type.Number({ minimum: 0 }));

/** Files of one `send_chat_files` call, and the largest one: it is held in memory on its way to chat. */
const MAX_SEND_FILES = 4;
const MAX_SEND_BYTES = 20 * 1024 * 1024;

/** The bytes and name of a Drive file the driver can see (`drive_fetch` checks it as them), or why not. */
async function driveFile(as: As, conversationId: string, rootMessageId: string | null, nodeId: string): Promise<{ name: string; bytes: Buffer } | string> {
	const answer = (await as("POST", "/agent-tools/drive", { tool: "drive_fetch", arguments: { node_id: nodeId }, conversation_id: conversationId, root_message_id: rootMessageId })) as DriveAnswer;
	if (answer.status !== "ok") return "detail" in answer ? answer.detail : "Drive answered unexpectedly.";
	const file = answer.result.file as { name: string; size: number | null };
	if (Number(file.size ?? 0) > MAX_SEND_BYTES) return `${file.name} is larger than ${MAX_SEND_BYTES / 1024 / 1024} MB: give its /drive/${nodeId} link instead.`;
	const response = await fetch(String(answer.result.url), { signal: AbortSignal.timeout(120_000) });
	if (!response.ok) return `${file.name} could not be downloaded (storage answered ${response.status}).`;
	const bytes = Buffer.from(await response.arrayBuffer());
	if (bytes.length > MAX_SEND_BYTES) return `${file.name} is larger than ${MAX_SEND_BYTES / 1024 / 1024} MB.`;
	return { name: file.name, bytes };
}

/** The Drive tools; `asDriver` and the client come from the Orbit tools, `sandbox` is the media sandbox when there is one. */
export function driveTools(asDriver: Driver, orbit: () => OrbitClient, sandbox: () => Sandbox | undefined = () => undefined) {
	/** `tool` is the server's name; `again` names the agent's tool for a second call after a "yes". */
	const run =
		(tool: string, again: string, args: Record<string, unknown>, format?: (result: Record<string, any>) => string) =>
		(api: ToolExecutionApi, context: Context): Promise<ToolExecutionResult> =>
			asDriver(api, context, async (as, state) => {
				const job = jobRef(api.conversationId);
				const answer = (await as("POST", "/agent-tools/drive", {
					tool,
					arguments: Object.fromEntries(Object.entries(args).filter(([, value]) => value !== undefined)),
					conversation_id: state.conversationId,
					root_message_id: state.rootMessageId,
					// A write of a job's script: Orbit runs it without a new yes inside the job (./jobs.ts).
					...(job ? { job } : {}),
				})) as DriveAnswer;
				switch (answer.status) {
					case "ok":
						return { output: [{ type: "text", text: untrusted(answer.label, format ? format(answer.result) : answer.result) }] };
					case "approval_required":
						return askForApproval(api, context, orbit(), state, answer, "for this in Orbit Drive", `call ${again} again with exactly the same arguments`);
					default:
						return { output: [{ type: "text", text: `${answer.status === "refused" ? "Refused" : "Failed"}: ${answer.detail}` }], isError: true };
				}
			});

	return [
		defineTool({
			name: "drive_list",
			description: "List the files and folders in a folder of the workspace's Drive (folders first); without folder_id, the top level. A result with a next_offset has more.",
			parameters: Type.Object({ folder_id: Type.Optional(Type.String()), offset }),
			execute: (args, api, context) => run("drive_list", "drive_list", args)(api, context),
		}),
		defineTool({
			name: "drive_search",
			description: "Find Drive files and folders by part of their name (any case), with the path of their folder.",
			parameters: Type.Object({
				query: Type.Optional(Type.String()),
				kind: Type.Optional(Type.Union([Type.Literal("file"), Type.Literal("folder")])),
				offset,
			}),
			execute: (args, api, context) => run("drive_search", "drive_search", args)(api, context),
		}),
		defineTool({
			name: "drive_info",
			description: "Describe one Drive file or folder and the folders above it.",
			parameters: Type.Object({ node_id: nodeId }),
			execute: (args, api, context) => run("drive_info", "drive_info", args)(api, context),
		}),
		defineTool({
			name: "drive_read",
			outputLimits: WHOLE_OUTPUT_LIMITS,
			description:
				"Read one part of a Drive file: text, csv, tsv, spreadsheets, Word, PDF and the XML source of an SVG (at most 16 MiB). For an image it says so: look at images with view_image (node_ids). A result with a next_offset has more: call again with that offset. Offsets count rows for spreadsheets, csv and tsv, and characters otherwise. For a workbook, name the sheet.",
			parameters: Type.Object({ node_id: nodeId, sheet: Type.Optional(Type.String()), offset, all: WHOLE_FILE }),
			execute: (args, api, context) => {
				if (!args.all) return run("drive_read", "drive_read", { ...args, limit: READ_CHARS }, (result) => driveReadText(result, args.offset ?? 0, sandbox() !== undefined))(api, context);
				return asDriver(api, context, async (as, state) =>
					wholeFileResult(api, context, async (offset, limit) => {
						const answer = (await as("POST", "/agent-tools/drive", {
							tool: "drive_read",
							arguments: { node_id: args.node_id, offset, limit, ...(args.sheet ? { sheet: args.sheet } : {}) },
							conversation_id: state.conversationId,
							root_message_id: state.rootMessageId,
						})) as DriveAnswer;
						if (answer.status !== "ok") throw new Error(`The Drive file cannot be read: ${"detail" in answer ? answer.detail : answer.status}`);
						if (answer.result.image) throw new Error(driveImageText(answer.result, sandbox() !== undefined));
						return driveContent(answer.result);
					}),
				);
			},
		}),
		defineTool({
			name: "drive_create_folder",
			description: "Create a folder in the Drive (without parent_id: at the top level). Only when the driver asked for it.",
			parameters: Type.Object({ name: Type.String({ minLength: 1 }), parent_id: Type.Optional(Type.String()) }),
			execute: (args, api, context) => run("drive_create_folder", "drive_create_folder", args)(api, context),
		}),
		defineTool({
			name: "drive_save_text",
			description:
				"Save a new text file (at most 48 KiB) into a Drive folder. Only when the driver asked for it. If the name is used, nothing is saved, unless on_conflict is `rename` (name (2).txt). It never replaces a file.",
			parameters: Type.Object({
				name: Type.String({ minLength: 1, description: "The file name, with its extension" }),
				text: Type.String(),
				parent_id: Type.Optional(Type.String()),
				type: Type.Optional(Type.Union([Type.Literal("plain"), Type.Literal("markdown"), Type.Literal("csv"), Type.Literal("json")])),
				on_conflict: Type.Optional(Type.Union([Type.Literal("fail"), Type.Literal("rename")])),
			}),
			execute: (args, api, context) => run("drive_upload_text", "drive_save_text", args)(api, context),
		}),
		defineTool({
			name: "drive_move",
			description: "Move a Drive file or folder into another folder (without parent_id: to the top level). Only when the driver asked for it.",
			parameters: Type.Object({ node_id: nodeId, parent_id: Type.Optional(Type.String()) }),
			execute: (args, api, context) => run("drive_move", "drive_move", args)(api, context),
		}),
		defineTool({
			name: "drive_rename",
			description: "Rename a Drive file or folder. Only when the driver asked for it.",
			parameters: Type.Object({ node_id: nodeId, name: Type.String({ minLength: 1 }) }),
			execute: (args, api, context) => run("drive_rename", "drive_rename", args)(api, context),
		}),
		defineTool({
			name: "drive_trash",
			description:
				"Move Drive files and folders (a folder with everything in it, as in the web app) to the Drive trash, where members can restore them for 30 days. Give all of them in one call (at most 50): the driver approves the whole list at once, and the question says how many files each folder holds. Only when the driver asked for it. It needs the driver's approval each time: then stop, and after their yes call it again with exactly the same arguments. It never deletes forever.",
			parameters: Type.Object({ node_ids: Type.Array(nodeId, { minItems: 1, maxItems: 50 }) }),
			execute: (args, api, context) => run("drive_trash", "drive_trash", args)(api, context),
		}),
		defineTool({
			name: "drive_share",
			description:
				"Make a public link to a Drive file or folder: anyone with the link can open it without signing in. Only when the driver asked for it. It needs the driver's approval each time: then stop, and after their yes call it again with exactly the same arguments.",
			parameters: Type.Object({
				node_id: nodeId,
				expires_in_days: Type.Optional(Type.Integer({ minimum: 1, maximum: 365, description: "Without it, the link works until someone turns it off" })),
			}),
			execute: (args, api, context) => run("drive_share", "drive_share", args)(api, context),
		}),
		defineTool({
			name: "send_chat_files",
			description: `Post files in this thread as your message, attached like a person's upload (images show in the chat, other files open or download): Drive files the driver can see (node_ids), or files you made in /work of your media sandbox (work_paths, for example a chart PNG). At most ${MAX_SEND_FILES} files, ${MAX_SEND_BYTES / 1024 / 1024} MB each, with an optional short text. Use it when the driver wants the file itself in chat; for a larger file give its /drive/<id> link. Never paste file bytes or base64 into your answer.`,
			parameters: Type.Object({
				node_ids: Type.Optional(Type.Array(nodeId, { maxItems: MAX_SEND_FILES })),
				work_paths: Type.Optional(Type.Array(Type.String({ minLength: 1, maxLength: 500 }), { maxItems: MAX_SEND_FILES, description: "Files in /work of your media sandbox" })),
				text: Type.Optional(Type.String({ maxLength: 4_000, description: "Markdown shown above the files" })),
			}),
			execute: (args, api, context) =>
				asDriver(api, context, async (as, state) => {
					const nodes = args.node_ids ?? [];
					const paths = args.work_paths ?? [];
					const fail = (text: string): ToolExecutionResult => ({ output: [{ type: "text", text }], isError: true });
					if (!nodes.length && !paths.length) return fail("Give node_ids (Drive files) or work_paths (files in /work).");
					if (nodes.length + paths.length > MAX_SEND_FILES) return fail(`At most ${MAX_SEND_FILES} files per message.`);
					// A routine's test run posts nothing (Orbit refuses its writes); `asDriver` makes this a "would do".
					if (state.routineRun?.writes === "dry") throw new OrbitError(409, { code: "agent_dry_run" }, "send_chat_files");
					const files: { name: string; bytes: Buffer }[] = [];
					for (const nodeId of nodes) {
						const file = await driveFile(as, state.conversationId, state.rootMessageId, nodeId);
						if (typeof file === "string") return fail(`Nothing was posted: ${file}`);
						files.push(file);
					}
					const box = sandbox();
					if (paths.length && !box) return fail("The media sandbox is not set up on this server: there is no /work.");
					for (const raw of paths) {
						const path = workPath(raw);
						if (!path || !box) return fail(`Nothing was posted: ${raw} is not a path in /work.`);
						// A sandbox run reads the file, so a link planted in /work cannot point this process at its own files.
						const read = await box.run(workId(String(api.conversationId)), '[ -f "$1" ] && [ ! -L "$1" ] && [ "$(stat -c %s -- "$1")" -le "$2" ] && cat -- "$1"', { args: [path, String(MAX_SEND_BYTES)], stdoutMax: MAX_SEND_BYTES, timeoutSeconds: 120 });
						if (read.exit !== 0 || read.stdoutTruncated) return fail(`Nothing was posted: /work/${path} is not a file, or it is larger than ${MAX_SEND_BYTES / 1024 / 1024} MB.`);
						files.push({ name: path.split("/").pop() || "file", bytes: read.stdout });
					}
					const ids: string[] = [];
					try {
						for (const file of files) ids.push(await orbit().uploadAgentFile(state.workspaceId, state.agentUserId ?? null, file.name, file.bytes));
					} catch (error) {
						if (!(error instanceof OrbitError)) throw error;
						return fail(`Nothing was posted: Orbit refused ${files[ids.length]?.name ?? "a file"} (${error.problem?.detail ?? error.status}).`);
					}
					await orbit().postMessage({
						workspaceId: state.workspaceId,
						conversationId: state.conversationId,
						rootMessageId: state.rootMessageId,
						body: args.text ?? "",
						nonce: `files:${ids.join(",")}`,
						agentUserId: state.agentUserId ?? null,
						fileIds: ids,
					});
					const names = files.map((file) => file.name).join(", ");
					return { output: [{ type: "text", text: `Posted in the thread: ${names}. The driver sees the file${files.length > 1 ? "s" : ""}; do not post them again or paste their content.` }] };
				}),
		}),
	];
}
