/**
 * AGENT_MOCK=1: a scripted model for tests and demos without a ChatGPT account. It reads the newest instruction,
 * calls one real Orbit tool for it, and then reports the tool's result. Like a real model in code mode, it calls the
 * tools it is not offered from a codemode script with that one call. Everything else (Pi Durable, the tools,
 * Orbit's permissions, chat) is the real code path.
 *
 * Understood instructions (quotes required around titles and text):
 *   create task "Title"            rename task <id|it> to "Title"       move task <id|it> to <Status>
 *   create page "Title" with "Text"   append "Text" to page <id|it>       read page <id|it>
 *   link page <id|it> to task <id|it>     unlink page <id|it> from task <id|it>
 *   search tasks "words"            list projects     list members        read messages
 *   message @Name "Text" / tell @Name "Text"   send_direct_message (message waits for the reply)
 *   post in #channel "Text"        post_in_channel (as the agent)
 *   pin message <id>   unpin message <id>   list pins [in #channel]   (pin_message, unpin_message, list_pins)
 *   api search "words" (orbit_api_search)   api <operation_id> [with {"path_params": {…}, "query": {…}, "body": {…}}] (orbit_api)
 *   ask @Name "Question"           show prompt (answers with the system prompt, to check names and team instructions)
 *   show model (answers with the run's model and thinking level)
 *   hit usage limit (the model call fails with ChatGPT's usage limit error: the agent shows as offline until a run succeeds)
 *   what's new (answers with the version section of the system prompt)
 *   <huddle-transcript> (huddle notes: answers with notes made of the transcript's lines)
 *   <huddle-voice-transcript> (the agent in a huddle: repeats the last line said to it; an unasked comment is "Nothing to add.")
 *   suggest "New text" [because "Why"] (suggest_doc_edit, in a doc comment run; there only the driver's comment counts)
 *   remember "Fact"                 remember privately "Fact"             recall "words"
 *   recall privately "words"        what do you remember about "word"
 *   use <integration>__<tool> with {"json": "arguments"}
 *   browser open <url>   browser open app "Name"   browser navigate <url>   browser snapshot   browser click <ref>   browser type <ref> "Text" [submit]
 *   browser screenshot   browser extract   browser back   browser close   browser <tool> with {"json": "arguments"}
 *   plan job {"json": "arguments of plan_job"} (a yes to its question calls run_job with the job's id)
 *   send drive image <id|it> to shopify <integration> [as image|body of article <id>] [alt "Text"]
 *   read the files (reads every file sent with the message, one read_chat_file call each, then reports them all)
 *   add label rule "Label" for @Name in project "Project" (create_label_rule)
 *   look at the images (one view_image call with the chat_file_ids of the images sent with the message, then reports
 *     what reached the model: the image inputs and the originals' sizes)
 *   find drive file "words"        read drive file <id|it>              create folder "Name"
 *   read my mail (mail_list)       search mail "words"                  read mail thread <id>
 *   send mail to <a,b> [cc <c>] [bcc <d>] subject "S" text "T" [attach <source>:<id>,…] (mail_send; \n starts a paragraph)
 *   send mail draft <id>           attach <source>:<id>,… to mail draft <id> (mail_attach)
 *   trash drive file <id|it> [and folder <id> …] (drive_trash, one call)       share drive file <id|it>
 *   move to trash page <id|it> [and task <id|it>]     move to trash task <id|it>     (move_to_trash, one call)
 *   insert drive file <id|it> into page <id|it|this> [at <n>]     list drive files of page <id|it|this>
 *   which pages show drive file <id|it>     replace drive file block <block> on page <id|it> with <id|it>
 *   remove drive file block <block> from page <id|it>
 *   show my open tasks as a table (searches tasks, then answers with text and a ```spec card: table row by row, bar
 *     chart by status, buttons and a "New task" form; sending that form creates the task)
 *   schedule routine "Name" at "cron" to "Instruction" [with script "Script"] [in #channel]     list routines
 *   run code: <JavaScript>          save script "Name" with code: <JavaScript>          list scripts
 *   test routine "Name"            approve script of routine "Name"
 *   change routine "Name" instruction to "Text"     pause routine "Name"     resume routine "Name"     delete routine "Name"
 *   (a routine run of a saved script calls run_saved_script; when the script fails and the run may repair it, a
 *     routine instruction that ends with "fix it with: <JavaScript>" saves that code with repair_routine_script and
 *     runs the script again)
 *   remind me at <2026-11-11T17:00> "Text"     send later at <2026-11-11T17:00> "Text" [in #channel]
 *   hand over [to @Name] "Title" note "Text" (handover)     follow up at <2026-11-11T17:00> "Title" note "Text" (set_followup)     list follow-ups     check in on me every <n> hours (set_heartbeat)
 *   (the heartbeat's check answers act: true when its context lists something, and no JSON for "triage garbage"; a
 *     heartbeat run answers [quiet] unless its context lists something; a follow-up posts "Following up on …" with its
 *     note, or stays quiet when the note says "stay quiet")
 *   (a routine's scheduled run carries its saved instruction, which these same rules read)
 *   use skill <name>                read skill file <name> <path>
 *   show a broken card (answers with a card that is not in the catalog)
 *   what is this (from the Ask bar: reads the task, page or Drive folder of the page context; "it" and "this" in the
 *     other instructions also mean that item when the run has no newer one)
 *   edit video "clip.mp4" and image "photo.jpg" (media tools: finds both in Drive, copies the video to the sandbox,
 *     makes a contact sheet, looks at it and at the Drive image, trims and scales the video, halves the image, saves
 *     both as new Drive files, then reports what reached it, image blocks included)
 *   sandbox [for <host,host>]: <bash command> [then send <file>] (sandbox_shell, a custom agent's own sandbox, `hosts`,
 *     `send_files` with the file;
 *     when the answer to its internet access card allows a host, the newest command that names the host runs again)
 * AGENT_MOCK_TOKENS_PER_SECOND slows the streamed text (default 400), to watch a card build. AGENT_MOCK_DEBUG logs what
 * the model sees at each turn.
 *
 * A "yes" to an approval question (an answer, or the driver's next message in a DM) calls the last integration,
 * drive_image_to_shopify, drive_trash, drive_share, move_to_trash, schedule_routine, update_routine, send_later, mail_draft, mail_attach or mail_send tool again with the same arguments.
 * When a memory tool result asks for a summary, the mock writes one from the halves it was shown. A compaction gets a
 * short placeholder summary.
 */

import { createModels, type AssistantMessage, type JsonObject, type Models } from "@earendil-works/pi-ai";
import { fauxAssistantMessage, fauxProvider, fauxText, fauxToolCall } from "@earendil-works/pi-ai/providers/faux";
import { anthropicProvider } from "@earendil-works/pi-ai/providers/anthropic";

import { MODEL_TOOLS } from "./find-tools.ts";
import { codexModels, PROVIDER, WORKSPACE_PROVIDER } from "./models.ts";
import { MEMORY_CHECK } from "./prompt.ts";

type Message = { role: string; content?: unknown; toolName?: string; toolCallId?: string; isError?: boolean; sections?: Record<string, string | null> };

/** The tools the model calls itself; it calls every other tool from a one-call script (`toolCall`), as code mode asks. */
const DIRECT = [...MODEL_TOOLS, "run_saved_script", "repair_routine_script"];
const SCRIPT_CALL = /^\/\/ mock: (\w+)\nreturn await tools\.\w+\(([\s\S]*)\);$/;

/** The model's call of `name`: direct for the model's own tools, else a script with that one call. */
function toolCall(name: string, args: JsonObject | Record<string, unknown>): AssistantMessage {
	const call = DIRECT.includes(name) ? fauxToolCall(name, args as JsonObject) : fauxToolCall("codemode", { code: `// mock: ${name}\nreturn await tools.${name}(${JSON.stringify(args)});` });
	return fauxAssistantMessage(call, { stopReason: "toolUse" });
}

/**
 * The transcript with each one-call script of `toolCall` as the call it makes, and its result as that tool's: the rules
 * below read tool names, arguments and results as if the model had called the tool itself.
 */
function unwrapScripts(messages: readonly Message[]): Message[] {
	const inner = new Map<string, string>();
	return messages.map((message) => {
		if (message.role === "assistant" && Array.isArray(message.content)) {
			const content = (message.content as { type?: string; id?: string; name?: string; arguments?: { code?: string } }[]).map((part) => {
				const match = part.type === "toolCall" && part.name === "codemode" ? SCRIPT_CALL.exec(part.arguments?.code ?? "") : null;
				if (!match) return part;
				if (part.id) inner.set(part.id, match[1]);
				return { ...part, name: match[1], arguments: JSON.parse(match[2]) };
			});
			return { ...message, content };
		}
		const name = message.role === "toolResult" && message.toolCallId ? inner.get(message.toolCallId) : undefined;
		return name ? { ...message, toolName: name } : message;
	});
}

/** The lines of every memory block in the system prompt, newest section last. */
function memoryLines(messages: readonly Message[]): string[] {
	// Pi sends prompt sections as system entries; only the changed ones each time.
	const system = messages.filter((message) => message.role === "system").flatMap((message) => Object.values(message.sections ?? {}).map(String));
	const blocks = system.join("\n").match(/<orbit-data source="(?:team|private) memory">\n[\s\S]*?\n<\/orbit-data>/g) ?? [];
	return blocks.flatMap((block) => block.split("\n").slice(1, -1));
}

function textOf(content: unknown): string {
	if (typeof content === "string") return content;
	if (!Array.isArray(content)) return "";
	return content.map((part: { type?: string; text?: string }) => (part.type === "text" ? (part.text ?? "") : "")).join("");
}

/** The current system prompt: the system messages replayed in order (later ones replace sections by name). */
function systemPrompt(messages: readonly Message[]): string {
	const base: string[] = [];
	const sections = new Map<string, string>();
	for (const message of messages) {
		if (message.role !== "system") continue;
		const text = textOf(message.content);
		if (text) base.push(text);
		for (const [key, value] of Object.entries(message.sections ?? {})) {
			if (value === null) sections.delete(key);
			else sections.set(key, value);
		}
	}
	return [...base, ...sections.values()].join("\n\n");
}

/** The newest id of a created or read task, page or Drive item in the tool results, for "it". */
function lastId(messages: readonly Message[], kind: "task" | "page" | "drive"): string | undefined {
	for (let index = messages.length - 1; index >= 0; index--) {
		const message = messages[index];
		if (message.role !== "toolResult" || !message.toolName?.includes(kind)) continue;
		const match = /"id":\s*"([0-9a-f-]{36})"/.exec(textOf(message.content));
		if (match) return match[1];
	}
	return undefined;
}

/** The newest call of one of `names` that the model made, for "yes" to an approval. */
function lastCall(messages: readonly Message[], names: readonly string[], matches: (args: Record<string, unknown>) => boolean = () => true): { name: string; args: Record<string, unknown> } | undefined {
	for (let index = messages.length - 1; index >= 0; index--) {
		const message = messages[index];
		if (message.role !== "assistant" || !Array.isArray(message.content)) continue;
		const call = (message.content as { type?: string; name?: string; arguments?: Record<string, unknown> }[]).find((part) => part.type === "toolCall" && names.includes(part.name ?? "") && matches(part.arguments ?? {}));
		if (call?.name && call.arguments) return { name: call.name, args: call.arguments };
	}
	return undefined;
}

/** The newest message from a person, without the sender's time that starts it (`clockLine`). */
function newestInstruction(messages: readonly Message[]): string {
	// The memory check is Orbit's, not the driver's words: the rules read only what the driver wrote.
	return textOf(messages[lastUser(messages)]?.content).replace(/^\[[^\]\n]*\]\n/, "").replace(`\n\n${MEMORY_CHECK}`, "");
}

/** The newest user message's index. */
function lastUser(messages: readonly Message[]): number {
	return messages.findLastIndex((message) => message.role === "user");
}

/** The ids of the files sent with the newest message that this run has not read yet. */
function unreadFiles(instruction: string, messages: readonly Message[]): string[] {
	const ids = [...instruction.matchAll(/file_id ([0-9a-f-]{36})/g)].map((match) => match[1]);
	const read = new Set(
		messages
			.slice(lastUser(messages))
			.flatMap((message) => (message.role === "assistant" && Array.isArray(message.content) ? (message.content as { type?: string; name?: string; arguments?: { file_id?: string } }[]) : []))
			.filter((part) => part.type === "toolCall" && part.name === "read_chat_file")
			.map((part) => part.arguments?.file_id),
	);
	return ids.filter((id) => !read.has(id));
}

const MEDIA_REQUEST = /edit video "([^"]+)" and image "([^"]+)"/i;

/** The tool results of this run, oldest first. */
function runResults(messages: readonly Message[]): Message[] {
	return messages.slice(lastUser(messages)).filter((message) => message.role === "toolResult");
}

/** The next step of the media demo (MEDIA_REQUEST), or its final answer. */
function mediaStep(instruction: string, messages: readonly Message[]): { name: string; args: { [key: string]: unknown } } | { text: string } | undefined {
	const match = MEDIA_REQUEST.exec(instruction);
	if (!match) return undefined;
	const [, video, image] = match;
	const results = runResults(messages);
	const failed = results.find((result) => result.isError);
	if (failed) return { text: `I could not finish (${failed.toolName}): ${textOf(failed.content).slice(0, 600)}` };
	const idIn = (result: Message | undefined) => /"id":\s*"([0-9a-f-]{36})"/.exec(textOf(result?.content))?.[1];
	const stem = (name: string) => name.replace(/\.[^.]+$/, "");
	const quoted = (name: string) => `'${name.replaceAll("'", "'\\''")}'`;
	switch (results.length) {
		case 0:
			return { name: "drive_search", args: { query: video } };
		case 1:
			return { name: "drive_search", args: { query: image } };
		case 2:
			return { name: "work_from_drive", args: { node_id: idIn(results[0]) } };
		case 3:
			return {
				name: "media_shell",
				args: { command: `ffprobe -v error -show_entries format=duration:stream=codec_type,width,height -of compact ${quoted(video)}; ffmpeg -v error -i ${quoted(video)} -vf "fps=1,scale=320:-2,tile=3x2" -frames:v 1 -y sheet.jpg` },
			};
		case 4:
			return { name: "view_image", args: { paths: ["sheet.jpg"], node_ids: [idIn(results[1])] } };
		case 5:
			return { name: "work_from_drive", args: { node_id: idIn(results[1]) } };
		case 6:
			return {
				name: "media_shell",
				args: {
					command: `ffmpeg -v error -ss 1 -t 3 -i ${quoted(video)} -vf scale=640:-2 -c:v libx264 -preset veryfast -an -y trimmed.mp4 && convert ${quoted(image)} -resize 50% small.jpg && identify -format "%f %wx%h\\n" small.jpg && ffprobe -v error -show_entries format=duration -of csv=p=0 trimmed.mp4`,
				},
			};
		case 7:
			return { name: "work_to_drive", args: { path: "trimmed.mp4", name: `${stem(video)} (trimmed, 640px).mp4`, on_conflict: "rename" } };
		case 8:
			return { name: "work_to_drive", args: { path: "small.jpg", name: `${stem(image)} (half size).jpg`, on_conflict: "rename" } };
		default: {
			const seen = (results[4]?.content as { type?: string; mimeType?: string; data?: string }[] | undefined)?.filter((part) => part.type === "image") ?? [];
			const sizes = [...textOf(results[4]?.content).matchAll(/"width": (\d+),\s*"height": (\d+)/g)].map((size) => `${size[1]}×${size[2]}`);
			const saved = [results[7], results[8]].map((result) => /"name":\s*"([^"]+)"/.exec(textOf(result?.content))?.[1] ?? "?");
			const probe = textOf(results[3]?.content).match(/duration=([\d.]+)/)?.[1];
			return {
				text: `(mock model) I received ${seen.length} images (${seen.map((part) => `${part.mimeType}, ${Math.round(((part.data?.length ?? 0) * 3) / 4 / 1024)} KiB`).join("; ")}): a contact sheet of the ${probe ? `${Number(probe).toFixed(1)} s ` : ""}video and the photo (originals ${sizes.join(" and ")}).\n\nSaved as new Drive files: **${saved[0]}** (seconds 1 to 4, 640 px wide, no sound) and **${saved[1]}**.`,
			};
		}
	}
}

const CARD_REQUEST = /show (?:me )?(?:my )?(?:open )?tasks as a (?:table|card|chart)/i;

/**
 * The demo answer for CARD_REQUEST, from a search_tasks result: a short text, then a ```spec fence that builds a card of
 * the open tasks (a table filled row by row, a bar chart by status, buttons, a form), as json-render's inline mode does.
 */
function taskCard(result: string): string {
	const json = /<orbit-data[^>]*>\n([\s\S]*)\n<\/orbit-data>/.exec(result)?.[1] ?? "[]";
	const tasks = (JSON.parse(json) as { ref: string; title: string; status: string; assignees: string[] }[]).filter((task) => !/^(done|cancell?ed|duplicate)$/i.test(task.status));
	const counts = new Map<string, number>();
	for (const task of tasks) counts.set(task.status, (counts.get(task.status) ?? 0) + 1);
	const first = tasks[0]?.ref;
	const add = (path: string, value: unknown) => JSON.stringify({ op: "add", path, value });
	const patches = [
		add("/root", "card"),
		add("/elements/card", { type: "Card", props: { title: "Open tasks", description: `${tasks.length} open tasks` }, children: ["table", "chart", "buttons", "form"] }),
		add("/elements/table", {
			type: "Table",
			props: { columns: [{ key: "ref", label: "ID" }, { key: "title", label: "Title" }, { key: "status", label: "Status" }, { key: "assignees", label: "Assignees" }], rows: [] },
			children: [],
		}),
		...tasks.map((task) => add("/elements/table/props/rows/-", { ref: task.ref, title: task.title, status: task.status, assignees: task.assignees.join(", ") })),
		add("/elements/chart", {
			type: "Chart",
			props: { kind: "bar", title: "Open tasks by status", x_label: "Status", y_label: "Tasks", series: [{ name: "Tasks", points: [...counts].map(([x, y]) => ({ x, y })) }] },
			children: [],
		}),
		add("/elements/buttons", { type: "Stack", props: { direction: "row" }, children: first ? ["plan", "open"] : ["plan"] }),
		add("/elements/plan", { type: "Button", props: { label: "Plan my week", style: "primary", action: "reply", params: { plan: "week", tasks: tasks.length } }, children: [] }),
		...(first ? [add("/elements/open", { type: "Button", props: { label: `Open ${first}`, action: "open_task", params: { task: first } }, children: [] })] : []),
		add("/elements/form", {
			type: "Form",
			props: {
				fields: [
					{ name: "title", label: "New task", kind: "text", required: true },
					{ name: "priority", label: "Priority", kind: "select", options: ["low", "medium", "high", "urgent"] },
					{ name: "due", label: "Due", kind: "date" },
					{ name: "notify", label: "Tell the team", kind: "checkbox" },
				],
				submit_label: "Create task",
			},
			children: [],
		}),
	];
	const summary = `${tasks.length} open tasks: ${[...counts].map(([status, count]) => `${status} ${count}`).join(", ")}.`;
	return `${summary}\n\n\`\`\`spec\n${patches.join("\n")}\n\`\`\``;
}

/** The item of the Ask bar's page context in a message (`page.ts`), if any. */
export function pageItem(message: string): { kind: string; id: string } | undefined {
	const json = /<orbit-data source="page context">\n([\s\S]*?)\n<\/orbit-data>/.exec(message)?.[1];
	if (!json) return undefined;
	try {
		const item = JSON.parse(json) as { kind?: unknown; id?: unknown };
		return typeof item.kind === "string" && typeof item.id === "string" ? { kind: item.kind, id: item.id } : undefined;
	} catch {
		return undefined;
	}
}

const PAGE_KINDS = { task: "task", page: "doc", drive: "drive_folder" } as const;

/** The tool call that the newest instruction asks for, or `undefined` when it asks for none. */
export function plan(message: string, messages: readonly Message[]): { name: string; args: { [key: string]: unknown } } | undefined {
	const open = pageItem(message);
	let code0: RegExpExecArray | null;
	// The page context is data: only the person's own words are the command.
	// A doc comment run's text holds the page and the thread as data: only the driver's comment is the command.
	const instruction = /\(their comment\):\n([\s\S]*)$/.exec(message)?.[1] ?? message.replace(/\n\nSent from the Ask bar[\s\S]*$/, "");
	if ((code0 = /\bsuggest "([^"]+)"(?: because "([^"]+)")?/i.exec(instruction))) return { name: "suggest_doc_edit", args: { replacement: code0[1], ...(code0[2] ? { rationale: code0[2] } : {}) } };
	const fromPage = (kind: "task" | "page" | "drive") => (open?.kind === PAGE_KINDS[kind] ? open.id : undefined);
	// Code first: a script's text may contain the words of other rules.
	if (/call run_saved_script\b/.test(instruction)) return { name: "run_saved_script", args: {} };
	let code: RegExpExecArray | null;
	if ((code = /\bsave script "([^"]+)" with code:\s*([\s\S]+)$/i.exec(instruction))) return { name: "save_script", args: { name: code[1], code: code[2].trim() } };
	if ((code = /\brun code:\s*([\s\S]+)$/i.exec(instruction))) return { name: "codemode", args: { code: code[1].trim() } };
	if ((code = /\bplan job:?\s*(\{[\s\S]*\})\s*$/i.exec(instruction))) {
		try {
			return { name: "plan_job", args: JSON.parse(code[1]) as Record<string, unknown> };
		} catch {
			return undefined;
		}
	}
	// The sandbox: an allowed host runs the same command again; the command itself, like code, may contain other rules' words.
	const allowedHost = /^Internet access answer for ([^:\s]+):\d+: .* allowed it/m.exec(instruction)?.[1];
	if (allowedHost) {
		const again = lastCall(messages, ["sandbox_shell"], (args) => String(args.command).includes(allowedHost));
		if (again) return again;
	}
	// A sign-in from the card: the same call of that service again.
	const signedIn = /connected .*\. If a call of a ([\w-]+)__ tool/.exec(instruction)?.[1];
	if (signedIn) {
		const again = lastCall(messages, ["use_integration"], (args) => String(args.tool).startsWith(`${signedIn}__`));
		if (again) return again;
	}
	if ((code = /\bsandbox(?: for ([\w.,-]+))?:\s*([\s\S]+?)(?:\s+then send ([^\s]+))?$/i.exec(instruction)))
		return { name: "sandbox_shell", args: { command: code[2].trim(), purpose: "the driver's command", ...(code[1] ? { hosts: code[1].split(",") } : {}), ...(code[3] ? { send_files: [code[3]] } : {}) } };
	const target = (value: string, kind: "task" | "page" | "drive"): string => (/^(it|that|this)$/i.test(value) ? (lastId(messages, kind) ?? fromPage(kind)) : value) ?? value;
	let match: RegExpExecArray | null;
	if (/what is (?:this|open|here)/i.test(instruction) && open) {
		if (open.kind === "task") return { name: "get_task", args: { task_id: open.id } };
		if (open.kind === "doc") return { name: "read_page", args: { page_id: open.id } };
		if (open.kind === "drive_folder") return { name: "drive_list", args: { folder_id: open.id } };
	}
	if ((match = /\buse (?:the )?skill ([a-z0-9-]+)/i.exec(instruction))) return { name: "load_skill", args: { name: match[1] } };
	if ((match = /\bread skill file ([a-z0-9-]+) (\S+?)\.?$/i.exec(instruction))) return { name: "read_skill_file", args: { name: match[1], path: match[2] } };
	if (CARD_REQUEST.test(instruction)) return { name: "search_tasks", args: { limit: 50 } };
	if ((match = /sent the form “Create task”[\s\S]*"title": "([^"]+)"/.exec(instruction))) return { name: "create_task", args: { title: match[1] } };
	if ((match = /create (?:a )?task "([^"]+)"/i.exec(instruction))) return { name: "create_task", args: { title: match[1] } };
	if ((match = /rename task (\S+) to "([^"]+)"/i.exec(instruction))) return { name: "update_task", args: { task_id: target(match[1], "task"), title: match[2] } };
	if ((match = /move task (\S+) to ([\w ]+?)\.?$/i.exec(instruction))) return { name: "update_task", args: { task_id: target(match[1], "task"), status: match[2].trim() } };
	if ((match = /create (?:a )?(?:page|doc|file) "([^"]+)"(?: with "([^"]*)")?/i.exec(instruction)))
		return { name: "create_page", args: { title: match[1], markdown: match[2] ?? "" } };
	if ((match = /append "([^"]+)" to (?:page|doc|file) (\S+)/i.exec(instruction)))
		return { name: "update_page", args: { page_id: target(match[2], "page"), markdown: match[1], mode: "append" } };
	if ((match = /insert drive file (\S+) into (?:page|doc) (\S+?)(?: at (\d+))?\.?$/i.exec(instruction)))
		return { name: "insert_drive_file", args: { node_id: target(match[1], "drive"), page_id: target(match[2], "page"), ...(match[3] ? { position: Number(match[3]) } : {}) } };
	if ((match = /list (?:the )?drive files (?:of|on) (?:page|doc) (\S+?)\.?$/i.exec(instruction))) return { name: "list_page_drive_files", args: { page_id: target(match[1], "page") } };
	if ((match = /which pages show drive file (\S+?)\??$/i.exec(instruction))) return { name: "find_drive_file_pages", args: { node_id: target(match[1], "drive") } };
	if ((match = /replace drive file block (\S+) on (?:page|doc) (\S+) with (\S+?)\.?$/i.exec(instruction)))
		return { name: "replace_drive_file", args: { block_id: match[1], page_id: target(match[2], "page"), node_id: target(match[3], "drive") } };
	if ((match = /remove drive file block (\S+) from (?:page|doc) (\S+?)\.?$/i.exec(instruction)))
		return { name: "remove_drive_file", args: { block_id: match[1], page_id: target(match[2], "page") } };
	if ((match = /send (?:the )?mail draft (\S+?)\.?$/i.exec(instruction))) return { name: "mail_send", args: { draft_id: match[1] } };
	const files = (list: string) => list.split(",").map((file) => ({ source: file.split(":")[0], id: file.split(":").slice(1).join(":") }));
	if ((match = /attach (\S+) to (?:the )?mail draft (\S+?)\.?$/i.exec(instruction))) return { name: "mail_attach", args: { draft_id: match[2], attachments: files(match[1]) } };
	if ((match = /send (?:a )?mail to (\S+)(?: cc (\S+))?(?: bcc (\S+))? subject "([^"]+)" (?:text|body) "([^"]+)"(?: attach (\S+))?/i.exec(instruction)))
		return {
			name: "mail_send",
			args: {
				to: match[1].split(","),
				...(match[2] ? { cc: match[2].split(",") } : {}),
				...(match[3] ? { bcc: match[3].split(",") } : {}),
				subject: match[4],
				body_html: match[5].split("\\n").map((line) => `<p>${line}</p>`).join(""),
				...(match[6] ? { attachments: files(match[6]) } : {}),
			},
		};
	if ((match = /search (?:my )?mail "([^"]+)"/i.exec(instruction))) return { name: "mail_search", args: { query: match[1] } };
	if ((match = /read (?:my )?mail thread (\S+?)\.?$/i.exec(instruction))) return { name: "mail_read", args: { thread_id: match[1] } };
	if (/(?:list|read) (?:my )?mail\b/i.test(instruction)) return { name: "mail_list", args: {} };
	if ((match = /find drive (?:file|folder)s? "([^"]+)"/i.exec(instruction))) return { name: "drive_search", args: { query: match[1] } };
	if ((match = /read drive file (\S+)/i.exec(instruction))) return { name: "drive_read", args: { node_id: target(match[1], "drive") } };
	if ((match = /create (?:a )?(?:drive )?folder "([^"]+)"/i.exec(instruction))) return { name: "drive_create_folder", args: { name: match[1] } };
	if ((match = /move to (?:the )?trash(?: (?:page|doc) ([\w-]+))?(?:,? and)?(?: task ([\w-]+))?/i.exec(instruction)) && (match[1] || match[2]))
		return { name: "move_to_trash", args: { ...(match[1] ? { page_ids: [target(match[1], "page")] } : {}), ...(match[2] ? { task_ids: [target(match[2], "task")] } : {}) } };
	if ((match = /trash drive (?:file|folder|item)s? (\S+(?:(?:,? and |, )(?:(?:file|folder) )?\S+)*)/i.exec(instruction)))
		return {
			name: "drive_trash",
			args: { node_ids: match[1].split(/,? and |, /).map((part) => target(part.replace(/^(?:file|folder) /i, "").replace(/[.,]$/, ""), "drive")) },
		};
	if ((match = /share drive (?:file|folder) (\S+)/i.exec(instruction))) return { name: "drive_share", args: { node_id: target(match[1], "drive") } };
	if ((match = /\bunlink (?:page|doc) (\S+) from task (\S+?)\.?$/i.exec(instruction)))
		return { name: "unlink_doc_from_task", args: { page_id: target(match[1], "page"), task_id: target(match[2], "task") } };
	if ((match = /\blink (?:page|doc) (\S+) to task (\S+?)\.?$/i.exec(instruction)))
		return { name: "link_doc_to_task", args: { page_id: target(match[1], "page"), task_id: target(match[2], "task") } };
	if ((match = /read (?:page|doc|file) (\S+)/i.exec(instruction))) return { name: "read_page", args: { page_id: target(match[1], "page") } };
	if ((match = /search tasks "([^"]+)"/i.exec(instruction))) return { name: "search_tasks", args: { query: match[1] } };
	if ((match = /schedule (?:a )?routine "([^"]+)" at "([^"]+)" to "([^"]+)"(?: with script "([^"]+)")?(?: in (#[\w-]+(?:\([0-9a-f-]+\))?))?/i.exec(instruction)))
		return { name: "schedule_routine", args: { name: match[1], cron: match[2], instruction: match[3], ...(match[4] ? { script: match[4] } : {}), ...(match[5] ? { post_in: match[5] } : {}) } };
	if (/list (?:my )?routines/i.test(instruction)) return { name: "list_routines", args: {} };
	if (/list (?:my )?(?:saved )?scripts/i.test(instruction)) return { name: "list_scripts", args: {} };
	if ((match = /test (?:my )?routine "([^"]+)"/i.exec(instruction))) return { name: "test_routine", args: { routine: match[1] } };
	if ((match = /change (?:my )?routine "([^"]+)" instruction to "([^"]+)"/i.exec(instruction))) return { name: "update_routine", args: { routine: match[1], instruction: match[2] } };
	if ((match = /(pause|resume|delete) (?:my )?routine "([^"]+)"/i.exec(instruction)))
		return { name: "update_routine", args: { routine: match[2], ...(match[1].toLowerCase() === "delete" ? { delete: true } : { status: match[1].toLowerCase() === "pause" ? "paused" : "active" }) } };
	if ((match = /approve (?:the )?script of (?:my )?routine "([^"]+)"/i.exec(instruction))) return { name: "approve_routine_script", args: { routine: match[1] } };
	if ((match = /remind me at (\S+) "([^"]+)"/i.exec(instruction))) return { name: "remind_me", args: { at: match[1], text: match[2] } };
	if ((match = /follow up at (\S+) "([^"]+)" note "([^"]+)"/i.exec(instruction))) return { name: "set_followup", args: { at: match[1], title: match[2], note: match[3] } };
	if (/list (?:my )?follow-ups/i.test(instruction)) return { name: "list_followups", args: {} };
	if ((match = /hand over (?:to @([\w .-]+?) )?"([^"]+)" note "([^"]+)"/i.exec(instruction))) return { name: "handover", args: { ...(match[1] ? { to: match[1] } : {}), title: match[2], note: match[3] } };
	if ((match = /check in on me every (\d+) hours?/i.exec(instruction))) return { name: "set_heartbeat", args: { enabled: true, every_hours: Number(match[1]) } };
	if ((match = /send later at (\S+) "([^"]+)"(?: in (#[\w-]+(?:\([0-9a-f-]+\))?))?/i.exec(instruction)))
		return { name: "send_later", args: { at: match[1], text: match[2], ...(match[3] ? { post_in: match[3] } : {}) } };
	if (/list projects/i.test(instruction)) return { name: "list_projects", args: {} };
	if (/list members/i.test(instruction)) return { name: "list_members", args: {} };
	if (/read messages/i.test(instruction)) return { name: "read_messages", args: {} };
	if ((match = /add label rule "([^"]+)" for @([\w .-]+?) in project "([^"]+)"/i.exec(instruction)))
		return { name: "create_label_rule", args: { project_id: match[3], label: match[1], person: match[2] } };
	if (/look at (?:the |this |my )?(?:images?|screenshots?|pictures?)/i.test(instruction)) {
		const images = [...instruction.matchAll(/file_id ([0-9a-f-]{36}), image\)/g)].map((found) => found[1]);
		return images.length ? { name: "view_image", args: { chat_file_ids: images } } : undefined;
	}
	if (/read (?:the )?(?:chat )?files/i.test(instruction)) {
		const [next] = unreadFiles(instruction, messages);
		return next ? { name: "read_chat_file", args: { file_id: next } } : undefined;
	}
	if ((match = /post in #([\w.-]+) "([^"]+)"/i.exec(instruction))) return { name: "post_in_channel", args: { channel: match[1], text: match[2] } };
	if ((match = /\bapi search "([^"]+)"/i.exec(instruction))) return { name: "orbit_api_search", args: { query: match[1] } };
	if ((match = /\bapi (\w+)(?: with (\{[\s\S]*\}))?\s*$/i.exec(instruction))) {
		let parsed: Record<string, unknown> = {};
		try {
			parsed = JSON.parse(match[2] ?? "{}");
		} catch {
			return undefined;
		}
		return { name: "orbit_api", args: { operation_id: match[1], ...parsed } };
	}
	if ((match = /\b(un)?pin message ([0-9a-f-]{36})/i.exec(instruction))) return { name: match[1] ? "unpin_message" : "pin_message", args: { message_id: match[2] } };
	if ((match = /list pins(?: in #([\w.-]+))?/i.exec(instruction))) return { name: "list_pins", args: match[1] ? { conversation: match[1] } : {} };
	if ((match = /(message|tell) @([\w .-]+?) "([^"]+)"/i.exec(instruction))) return { name: "send_direct_message", args: { to: match[2], text: match[3], wait_for_reply: match[1].toLowerCase() === "message" } };
	if ((match = /ask @([\w .-]+?) "([^"]+)"/i.exec(instruction))) return { name: "ask_teammate", args: { person: match[1], question: match[2] } };
	if ((match = /remember (privately )?"([^"]+)"/i.exec(instruction))) return { name: "memory_note", args: { scope: match[1] ? "private" : "team", text: match[2] } };
	if ((match = /recall (privately )?"([^"]+)"/i.exec(instruction))) return { name: "memory_recall", args: { scope: match[1] ? "private" : "team", query: match[2] } };
	if ((match = /send drive image (\S+) to shopify (\S+?)(?: as (image|body) of article (\S+?))?(?: alt "([^"]+)")?\.?$/i.exec(instruction)))
		return {
			name: "drive_image_to_shopify",
			args: { integration: match[2], node_id: target(match[1], "drive"), ...(match[3] ? { article_id: match[4], place: match[3].toLowerCase() } : {}), ...(match[5] ? { alt: match[5] } : {}) },
		};
	// browser open example.com   browser snapshot   browser click e3   browser type e2 "text" [submit]   browser <tool> with {…}
	if ((match = /\bbrowser open app "([^"]+)"\s*$/i.exec(instruction))) return { name: "browser_open", args: { app: match[1] } };
	if ((match = /\bbrowser (open|navigate) (\S+)\s*$/i.exec(instruction))) return { name: `browser_${match[1].toLowerCase()}`, args: { url: match[2] } };
	if ((match = /\bbrowser (click) (e\d+)\s*$/i.exec(instruction))) return { name: "browser_click", args: { ref: match[2] } };
	if ((match = /\bbrowser type (e\d+) "([^"]*)"( submit)?\s*$/i.exec(instruction))) return { name: "browser_type", args: { ref: match[1], text: match[2], ...(match[3] ? { submit: true } : {}) } };
	if ((match = /\bbrowser (snapshot|screenshot|extract|back|close)\s*$/i.exec(instruction))) return { name: `browser_${match[1].toLowerCase()}`, args: {} };
	if ((match = /\bbrowser (\w+) with (\{[\s\S]*\})\s*$/i.exec(instruction))) {
		try {
			return { name: `browser_${match[1].toLowerCase()}`, args: JSON.parse(match[2]) };
		} catch {
			return undefined;
		}
	}
	if ((match = /use (\w+__[\w.-]+)(?: with (\{[\s\S]*\}))?\s*$/i.exec(instruction))) {
		let parsed: unknown = {};
		try {
			parsed = JSON.parse(match[2] ?? "{}");
		} catch {
			return undefined;
		}
		return { name: "use_integration", args: { tool: match[1], arguments: parsed } };
	}
	if (/^(?:Answer|Instruction) from [^\n]*\n\s*(yes|approved?)\b/i.test(instruction)) {
		// The newest question was a job's: the yes runs it.
		const asked = messages.findLast((message) => message.role === "toolResult" && textOf(message.content).startsWith("I asked the driver to approve this."));
		const job = /call run_job with job_id ([\w-]+)/.exec(textOf(asked?.content))?.[1];
		if (job) return { name: "run_job", args: { job_id: job } };
		const again = lastCall(messages, ["use_integration", "drive_image_to_shopify", "drive_trash", "drive_share", "move_to_trash", "schedule_routine", "update_routine", "send_later", "approve_routine_script", "send_direct_message", "post_in_channel", "pin_message", "unpin_message", "mail_draft", "mail_attach", "mail_send", "orbit_api"]);
		if (again) return again;
	}
	return undefined;
}

/** One scripted answer for the transcript so far. */
function respond(transcript: readonly Message[], modelId = "mock", thinking?: string): AssistantMessage {
	const messages = unwrapScripts(transcript);
	if (process.env.AGENT_MOCK_DEBUG) console.log("mock model sees", JSON.stringify(messages.map((m) => ({ role: m.role, tool: m.toolName, text: textOf(m.content).slice(0, 120), raw: JSON.stringify(m).slice(0, 700) }))));
	// Pi's compaction asks for a summary of the older conversation: never act on what that conversation said.
	if (messages[0]?.role === "system" && textOf(messages[0].content).startsWith("You are a context summarization assistant")) {
		return fauxAssistantMessage(fauxText(`## Goal\n(mock summary by ${modelId} of ${textOf(messages.at(-1)?.content).length} characters)`));
	}
	// The heartbeat's check (./triage.ts): act when the context lists something; "triage garbage" answers no JSON.
	if (messages[0]?.role === "system" && textOf(messages[0].content).startsWith("You are the first check of an AI teammate's heartbeat")) {
		const context = textOf(messages.at(-1)?.content);
		if (/triage garbage/i.test(context)) return fauxAssistantMessage(fauxText("Sure! I think the agent should probably act."));
		const lists = /\n(?:Messages since|Open tasks of|Their open tasks|Threads where|Blocked team tasks|Open team tasks|Overdue team tasks|Questions in public channels)[^\n]*:\n- ([^\n]+)/.exec(context);
		const items = lists ? [...lists[1].matchAll(/\[((?:task|thread):[0-9a-f-]{36})\]/g)].map((found) => found[1]) : [];
		return fauxAssistantMessage(fauxText(JSON.stringify(lists ? { act: true, reason: `Something changed (check by ${modelId}).`, plan: `Tell them about: ${lists[1].slice(0, 160)}`, items } : { act: false, reason: "Nothing new.", plan: "", items: [] })));
	}
	// A followed thread's check (./reply-check.ts): answer when the new message (the last line) asks something.
	if (messages[0]?.role === "system" && textOf(messages[0].content).startsWith("You decide whether an AI teammate should answer")) {
		const newest = textOf(messages.at(-1)?.content).split("\n").at(-1) ?? "";
		return fauxAssistantMessage(fauxText(JSON.stringify(newest.includes("?") ? { respond: true, reason: `A question (check by ${modelId}).` } : { respond: false, reason: "Not for the agent." })));
	}
	const last = messages[messages.length - 1];
	if (last?.role === "toolResult") {
		const due = /Call memory_summarize with scope "(\w+)" and block "(\d+-\d+)"\.\n<orbit-data[^>]*>\n([\s\S]*?)\n<\/orbit-data>/.exec(textOf(last.content));
		if (due) {
			const summary = `Summary: ${due[3].split("\n").map((line) => line.replace(/^#\S+ (\([^)]*\) )?/, "")).join("; ")}`;
			return toolCall("memory_summarize", { scope: due[1], block: due[2], text: Buffer.from(summary).subarray(0, 270).toString() });
		}
		if (last.toolName === "read_chat_file") {
			const instruction = newestInstruction(messages);
			const next = plan(instruction, messages);
			if (next) return toolCall(next.name, next.args as JsonObject);
			const reads = messages.slice(lastUser(messages)).filter((message) => message.role === "toolResult" && message.toolName === "read_chat_file");
			const parts = reads.map((message) => {
				const text = textOf(message.content).replace(/<\/?orbit-data[^>]*>/g, "").trim();
				return `\`\`\`\n${text.length > 600 ? `${text.slice(0, 600)}…` : text}\n\`\`\``;
			});
			return fauxAssistantMessage(fauxText(`Done (\`read_chat_file\` ×${reads.length}).\n\n${parts.join("\n\n")}`));
		}
		const instruction = newestInstruction(messages);
		// A routine's failed script: the fix its instruction names, then the script again.
		const fix = /fix it with:\s*([\s\S]+)$/i.exec(instruction);
		if (fix && last.toolName === "run_saved_script" && last.isError && /call repair_routine_script/.test(textOf(last.content))) {
			return toolCall("repair_routine_script", { code: fix[1].trim(), change: "Replaced the step that failed (mock fix)." });
		}
		if (last.toolName === "repair_routine_script" && !last.isError) return toolCall("run_saved_script", {});
		const media = mediaStep(instruction, messages);
		if (media) return "text" in media ? fauxAssistantMessage(fauxText(media.text)) : toolCall(media.name, media.args as JsonObject);
		if (last.toolName === "view_image" && !last.isError) {
			const parts = (last.content as { type?: string; mimeType?: string; data?: string }[]).filter((part) => part.type === "image");
			const sizes = [...textOf(last.content).matchAll(/"format": "(\w+)",\s*"width": (\d+),\s*"height": (\d+)/g)].map((size) => `${size[1]} ${size[2]}×${size[3]}`);
			const kib = parts.map((part) => `${part.mimeType}, ${Math.round(((part.data?.length ?? 0) * 3) / 4 / 1024)} KiB`);
			return fauxAssistantMessage(fauxText(`(mock model) I received ${parts.length} image input(s) (${kib.join("; ")}) from the chat: originals ${sizes.join(", ")}.`));
		}
		if (CARD_REQUEST.test(instruction) && last.toolName === "search_tasks" && !last.isError) {
			return fauxAssistantMessage(fauxText(taskCard(textOf(last.content))));
		}
		const result = textOf(last.content).replace(/<\/?orbit-data[^>]*>/g, "").trim();
		// A saved script with nothing to report: the run answers [quiet] too.
		if (last.toolName === "run_saved_script" && !last.isError && result.endsWith("[quiet]")) return fauxAssistantMessage(fauxText("[quiet]"));
		const short = result.length > 900 ? `${result.slice(0, 900)}…` : result;
		// A doc comment run's suggestion: a short note, as a model would write it in the comment thread.
		if (last.toolName === "suggest_doc_edit" && !last.isError) return fauxAssistantMessage(fauxText("Here is a shorter, friendlier version. Accept or reject it here."));
		return fauxAssistantMessage(fauxText(last.isError ? `I could not do that. ${short}` : `Done (${last.toolName}).\n\n\`\`\`\n${short}\n\`\`\``));
	}
	const instruction = newestInstruction(messages);
	// A wake-up: nobody wrote. A heartbeat stays quiet unless its context lists something; a follow-up reports its note.
	const wake = /^(Team heartbeat|Heartbeat|Follow-up): nobody wrote to you/m.exec(instruction);
	if (wake?.[1] === "Team heartbeat") {
		const lists = instruction.match(/\n(?:Blocked team tasks|Open team tasks|Overdue team tasks|Questions in public channels)[^\n]*:\n- [^\n]+/);
		return fauxAssistantMessage(fauxText(lists ? `Team check-in, because something needs the team:${lists[0].replace(/^\n/, "\n\n")}` : "[quiet]"));
	}
	if (wake?.[1] === "Heartbeat") {
		const lists = instruction.match(/\n(?:Messages since|Open tasks of|Their open tasks|Threads where)[^\n]*:\n- [^\n]+/);
		const plan = /\nPlan: ([^\n]+)/.exec(instruction)?.[1];
		return fauxAssistantMessage(fauxText(lists ? `Checking in because something changed since my last beat:${lists[0].replace(/^\n/, "\n\n")}${plan ? `\n\n_(mock ${modelId}, plan: ${plan})_` : ""}` : "[quiet]"));
	}
	if (wake) {
		const note = /Your note \(why you set it, what to do now\):\n([^\n]+)/.exec(instruction)?.[1] ?? "";
		const title = /follow-up “([^”]+)”/.exec(instruction)?.[1] ?? "";
		return fauxAssistantMessage(fauxText(/stay quiet/i.test(note) ? "[quiet]" : /say nothing new/i.test(note) ? "_Nothing to report today._" : `Following up on “${title}”: ${note}`));
	}
	// Huddle notes (.ai/huddle-notes.md): notes from the transcript's lines, in the sections the instruction asks for.
	const huddle = /<huddle-transcript>\n([\s\S]*?)<\/huddle-transcript>/.exec(instruction);
	if (huddle) {
		const lines = huddle[1].split("\n").filter((line) => /^\[\d+:\d+\] /.test(line)).map((line) => line.replace(/^\[\d+:\d+\] /, ""));
		const said = (line: string) => line.slice(line.indexOf(": ") + 2);
		return fauxAssistantMessage(fauxText([`**Summary**: (mock ${modelId}) ${lines.length} things were said.`, "**Decisions**", ...lines.slice(0, 3).map((line) => `- ${said(line)}`), "**Action items**", ...lines.slice(0, 2).map((line) => `- [ ] ${said(line)} — ${line.slice(0, line.indexOf(": "))}`)].join("\n")));
	}
	// The agent in a huddle (.ai/huddle-voice.md): an answer to the last line that speaks to it; a comment it was not
	// asked for is "Nothing to add." unless the line says "remind".
	const voice = /<huddle-voice-transcript>\n([\s\S]*?)<\/huddle-voice-transcript>/.exec(instruction);
	if (voice) {
		const lines = voice[1].split("\n").filter((line) => line.startsWith("[") && !line.includes(" (you): "));
		const last = lines.at(-1)?.replace(/^\[[^\]]*\] /, "") ?? "";
		const words = last.slice(last.indexOf(": ") + 2);
		if (instruction.includes("Nobody asked you") && !/remind/i.test(words)) return fauxAssistantMessage(fauxText("Nothing to add."));
		return fauxAssistantMessage(fauxText(`(mock ${modelId}) You said: ${words}`));
	}
	if (/show a broken card/i.test(instruction)) {
		return fauxAssistantMessage(fauxText(`Here is a card.\n\n\`\`\`spec\n{"op":"add","path":"/root","value":"x"}\n{"op":"add","path":"/elements/x","value":{"type":"Iframe","props":{}}}\n\`\`\``));
	}
	if (/hit (?:the )?usage limit/i.test(instruction)) {
		return fauxAssistantMessage([], { stopReason: "error", errorMessage: "You have hit your ChatGPT usage limit (plus plan). Try again in ~30 min." });
	}
	if (/show (?:the )?model/i.test(instruction)) {
		return fauxAssistantMessage(fauxText(`Model: ${modelId}, thinking: ${thinking ?? "default"}`));
	}
	if (/what(?:'|’)?s new/i.test(instruction)) {
		const section = systemPrompt(messages).split("\n\n").find((part) => part.startsWith("Version and what's new ("));
		return fauxAssistantMessage(fauxText(section ?? "I have no version section."));
	}
	if (/show (?:the )?(?:system )?prompt/i.test(instruction)) {
		return fauxAssistantMessage(fauxText(systemPrompt(messages)));
	}
	const asked = /what do you remember about "([^"]+)"/i.exec(instruction);
	if (asked) {
		const found = memoryLines(messages).filter((line) => line.toLowerCase().includes(asked[1].toLowerCase()));
		return fauxAssistantMessage(fauxText(found.length ? `From memory:\n${found.join("\n")}` : `I remember nothing about “${asked[1]}”.`));
	}
	const media = mediaStep(instruction, messages);
	if (media && "name" in media) return toolCall(media.name, media.args as JsonObject);
	const call = plan(instruction, messages);
	if (!call) return fauxAssistantMessage(fauxText(`(mock model) I read: ${instruction.slice(0, 300)}`));
	return toolCall(call.name, call.args as JsonObject);
}

/** A `Models` with scripted models under the ChatGPT provider's id: the conversation's and the compaction model. */
export function mockModels(modelId: string, compactModelId?: string): Models {
	// Every ChatGPT model too, so a model chosen in the Default model card runs.
	const ids = [...new Set([modelId, compactModelId ?? modelId, ...codexModels().map((model) => model.id)])];
	const faux = fauxProvider({ provider: PROVIDER, models: ids.map((id) => ({ id, contextWindow: 200_000, maxTokens: 8_000, reasoning: true })), tokensPerSecond: Number(process.env.AGENT_MOCK_TOKENS_PER_SECOND) || 400 });
	const factory = (context: { messages: readonly unknown[] }, options: { reasoning?: string } | undefined, _state: unknown, model: { id: string }) =>
		respond(context.messages as Message[], model.id, options?.reasoning);
	faux.setResponses(Array.from({ length: 1_000 }, () => factory));
	const models = createModels();
	models.setProvider(faux.provider);
	// Workspace agents' models (Anthropic, through Orbit's proxy in real runs).
	const workspaceFaux = fauxProvider({ provider: WORKSPACE_PROVIDER, models: anthropicProvider().getModels().map((model) => ({ id: model.id, contextWindow: 200_000, maxTokens: 8_000, reasoning: true })), tokensPerSecond: Number(process.env.AGENT_MOCK_TOKENS_PER_SECOND) || 400 });
	workspaceFaux.setResponses(Array.from({ length: 1_000 }, () => factory));
	models.setProvider(workspaceFaux.provider);
	// The queue is long but finite: top it up.
	setInterval(() => {
		if (faux.getPendingResponseCount() < 500) faux.appendResponses(Array.from({ length: 500 }, () => factory));
		if (workspaceFaux.getPendingResponseCount() < 500) workspaceFaux.appendResponses(Array.from({ length: 500 }, () => factory));
	}, 10_000).unref();
	return models;
}
