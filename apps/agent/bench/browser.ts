/**
 * Browser benchmark: 3 tasks on a local test site (pages/gen.ts), run with the sidecar's real browser tools against
 * a headless Chromium that stands in for the desktop app (its page script assets/agent.js, its settle after a step,
 * its wait_for loop). A scripted agent does each task the way the tools' descriptions teach: `before` as agents did
 * with the old tools (an outline after each action, wait_for after a submit), `after` with outlines in the action
 * results and browser_steps. It counts the run's tool calls and the tokens of their results (characters / 4), and
 * the tokens a model reads again (each result stays in the context for every later turn).
 *
 *   node bench/browser.ts after                                # this checkout
 *   node bench/browser.ts before <apps/agent dir> <agent.js>   # an older copy, e.g. from `git archive main`
 */
import { readFileSync, readdirSync } from "node:fs";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { homedir } from "node:os";

import { page as sitePage } from "./pages/gen.ts";

const [mode = "after", agentDir = new URL("..", import.meta.url).pathname, scriptPath = new URL("../../desktop/crates/orbit-desktop/assets/agent.js", import.meta.url).pathname] = process.argv.slice(2);
const { chromium } = createRequire(new URL("../../../package.json", import.meta.url))("playwright-core");
const { orbitExtension, ORBIT_TOOLS } = await import(`${agentDir}/src/tools.ts`);
const AGENT_JS = readFileSync(scriptPath, "utf8");

const server = createServer((req, res) => {
	const url = new URL(req.url ?? "/", "http://x");
	res.writeHead(200, { "content-type": "text/html; charset=utf-8" }).end(sitePage(url.pathname, url.searchParams));
}).listen(0, "127.0.0.1");
await new Promise((resolve) => server.once("listening", resolve));
const base = `http://127.0.0.1:${(server.address() as { port: number }).port}`;

const shell = readdirSync(`${homedir()}/.cache/ms-playwright`).find((d) => d.startsWith("chromium_headless_shell"));
const browser = await chromium.launch({ executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE ?? `${homedir()}/.cache/ms-playwright/${shell}/chrome-headless-shell-linux64/chrome-headless-shell` });
const tab = await browser.newPage();

const op = async (name: string, args: object = {}) => JSON.parse(await tab.evaluate(([source, o, a]: [string, string, object]) => new Function("op", "args", `return (${source})(op, args)`)(o, a), [AGENT_JS, name, args] as [string, string, object]));
const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
/** The desktop's settle after a step: 500 ms, then the page's load. */
const settle = async () => {
	await sleep(500);
	await tab.waitForLoadState("load").catch(() => undefined);
};
const ok = (answer: Record<string, unknown>) => ({ status: "ok", label: "x", result: { url: tab.url(), title: answer.title ?? "", text: answer.text } });

/** The desktop app, as far as the benchmark needs it. */
async function desktop(tool: string, args: Record<string, any>): Promise<unknown> {
	try {
		if (tool === "browser_open" || tool === "browser_navigate") {
			await tab.goto(new URL(args.url, base).href);
			return ok(await op("info"));
		}
		if (tool === "browser_back") {
			await tab.goBack();
			return ok(await op("info"));
		}
		if (tool === "browser_wait_for") {
			const end = Date.now() + (args.timeout_ms ?? 10_000);
			const started = Date.now();
			while (Date.now() < end) {
				const answer = await op("wait", args).catch(() => ({ met: false }));
				if (answer.met) return ok({ ...answer, text: `Done after ${((Date.now() - started) / 1000).toFixed(1)} s.` });
				await sleep(300);
			}
			return { status: "failed", detail: "Waited, still missing." };
		}
		if (tool === "browser_extract_table") {
			await op("table", { reset: true, ref: args.ref, index: args.index });
			return ok(await op("table", { finish: true, csv: args.format === "csv", max_rows: args.max_rows }));
		}
		const ops: Record<string, string> = { browser_snapshot: "snapshot", browser_extract: "extract", browser_click: "click", browser_type: "type", browser_select: "select", browser_press: "press", browser_scroll: "scroll", browser_hover: "hover" };
		const answer = await op(ops[tool], args);
		if (answer.error) return { status: "failed", detail: answer.error };
		if (["browser_click", "browser_type", "browser_select", "browser_press"].includes(tool)) await settle();
		return ok(tool === "browser_snapshot" || tool === "browser_extract" ? answer : await op("info"));
	} catch (error) {
		return { status: "failed", detail: String(error) };
	}
}

let calls = 0;
let resultTokens = 0;
let argTokens = 0;
let reread = 0;
let context = 0;
const orbit = {
	asUser: async (_u: string, _w: string, _m: string, _p: string, body: any) => desktop(body.tool, body.arguments),
	postMessage: async () => "m1",
	editMessage: async () => undefined,
};
orbitExtension({ orbit, publicUrl: "https://orbit.test", maxToolCalls: 1000, botUserId: () => undefined });
const api = {
	conversationId: `bench-${mode}`,
	callId: "c",
	snapshot: async () => ({ driverId: "u", driverName: "Ann", workspaceId: "w", conversationId: `bench-${mode}`, rootMessageId: "r", toolCalls: 0 }),
	commit: async () => undefined,
};
/** One tool call of the model: counted, its result's tokens counted, and read again on every later turn. */
async function tool(name: string, args: Record<string, unknown> = {}): Promise<string> {
	const found = ORBIT_TOOLS.find((t: { name: string }) => t.name === name);
	if (!found) throw new Error(`no tool ${name}`);
	const result = await found.execute(args, api, {});
	const text = result.output.map((p: { type: string; text?: string }) => p.text ?? "").join("");
	if (result.isError) throw new Error(`${name} failed: ${text}`);
	calls++;
	const tokens = Math.ceil(text.length / 4);
	argTokens += Math.ceil(JSON.stringify(args).length / 4);
	reread += context;
	context += tokens;
	resultTokens += tokens;
	return text;
}
/** The ref of the outline line that matches. */
const ref = (text: string, line: RegExp) => {
	const found = text.split("\n").find((l) => line.test(l) && /\[ref=e\d+\]/.test(l));
	if (!found) throw new Error(`no line ${line} in:\n${text.slice(0, 3000)}`);
	return /\[ref=(e\d+)\]/.exec(found)![1];
};

const before = mode === "before";
const tasks: Record<string, () => Promise<void>> = {
	// search the shop's orders and read the table
	async "search + table"() {
		let page = await tool("browser_open", { url: `${base}/` });
		if (before) page = await tool("browser_snapshot");
		page = await tool("browser_type", { ref: ref(page, /Search orders/), text: "mug", submit: true });
		if (before) {
			await tool("browser_wait_for", { text: "ORD-1000" });
			page = await tool("browser_snapshot");
		}
		const table = await tool("browser_extract_table", { ref: ref(page, /table "Orders"/) });
		if (!table.includes("ORD-1039")) throw new Error("the table is incomplete");
	},
	// fill a 10-field contact form and send it
	async "form (10 fields)"() {
		let page = await tool("browser_open", { url: `${base}/contact` });
		if (before) page = await tool("browser_snapshot");
		const fields: [string, Record<string, unknown>][] = [
			["type", { ref: ref(page, /textbox "First name/), text: "Ann" }],
			["type", { ref: ref(page, /textbox "Last name/), text: "Lee" }],
			["type", { ref: ref(page, /textbox "Email/), text: "ann@example.com" }],
			["type", { ref: ref(page, /textbox "Company/), text: "Wellrox" }],
			["type", { ref: ref(page, /textbox "Phone/), text: "555-0100" }],
			["select", { ref: ref(page, /combobox "Country/), value: "Canada" }],
			["click", { ref: ref(page, /radio "\s*Pro/) }],
			["select", { ref: ref(page, /combobox "Topic/), value: "Support" }],
			["type", { ref: ref(page, /textbox "Message/), text: "Please call me about my order." }],
			["click", { ref: ref(page, /checkbox/) }],
			["click", { ref: ref(page, /button "Send"/) }],
		];
		if (before) {
			// the old flow: an outline after each action, a wait after the submit
			for (const [action, args] of fields) {
				await tool(`browser_${action}`, args);
				page = await tool("browser_snapshot");
			}
			// the old outline has no plain text: the agent reads the page to check
			await tool("browser_wait_for", { text: "Thanks" });
			page = await tool("browser_extract");
		} else {
			page = await tool("browser_steps", { steps: fields.map(([action, args]) => ({ action, ...args })) });
		}
		if (!/Thanks, Ann!/.test(page) || !/Support \(pro plan, Canada\)/.test(page)) throw new Error(`the form did not arrive:\n${page.slice(0, 2000)}`);
	},
	// open 3 articles of a blog and read them for a summary
	async "3 pages + summary"() {
		let page = await tool("browser_open", { url: `${base}/blog` });
		if (before) page = await tool("browser_snapshot");
		for (const n of [1, 2, 3]) {
			const article = await tool("browser_click", { ref: ref(page, new RegExp(`link "Article ${n}:`)) });
			let text: string;
			if (before) {
				await tool("browser_snapshot");
				text = await tool("browser_extract");
			} else {
				text = await tool("browser_extract", { ref: ref(article, /^- article/) });
			}
			if (!text.includes(`Paragraph 12 of article ${n}`)) throw new Error(`article ${n} not read`);
			if (n < 3) {
				page = await tool("browser_back");
				if (before) page = await tool("browser_snapshot");
			}
		}
	},
};

const rows: string[] = [];
for (const [name, task] of Object.entries(tasks)) {
	calls = resultTokens = argTokens = reread = context = 0;
	const started = Date.now();
	await task();
	rows.push(`| ${mode} | ${name} | ${calls} | ${resultTokens} | ${reread + resultTokens} | ${argTokens} | ${((Date.now() - started) / 1000).toFixed(1)} s |`);
}
console.log("| run | task | tool calls | result tokens | tokens read (results + again later) | argument tokens | time |\n|---|---|---|---|---|---|---|");
console.log(rows.join("\n"));
await browser.close();
server.close();
