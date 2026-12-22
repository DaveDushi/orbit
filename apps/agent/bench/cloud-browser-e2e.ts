/**
 * Cloud browser end to end on a test instance (.ai/cloud-browser.md): the sidecar's real browser tools → Orbit's
 * /agent-tools/browser with an agent session of the driver (no desktop app: the cloud browser takes the step) → the
 * browser host → Chromium in its sandbox, on a local test page the host allows (--test-allow). Also the owner's live
 * socket (frames, a click and typing), the run's approval card answered by the owner, the password refusal, and an idle
 * stop + resume that keeps the cookies. It prints the memory and CPU of the browser.
 *
 *   ORBIT_AGENT_SECRET=… node bench/cloud-browser-e2e.ts http://127.0.0.1:18930 http://127.0.0.1:18931
 * The test page (`/`: a form and cookies, `/sent`, `/cookies`) and the instance setup: .ai/cloud-browser.md, "E2E".
 */
const [base = "http://127.0.0.1:18930", site = "http://127.0.0.1:18931"] = process.argv.slice(2);
const secret = process.env.ORBIT_AGENT_SECRET ?? "";
const { orbitExtension, ORBIT_TOOLS } = await import("../src/tools.ts");

const check = (ok: unknown, what: string) => {
	if (!ok) throw new Error(`FAILED: ${what}`);
	console.log(`ok - ${what}`);
};
async function http(method: string, path: string, token: string, body?: unknown): Promise<any> {
	const response = await fetch(base + path, {
		method,
		headers: { authorization: `Bearer ${token}`, ...(body === undefined ? {} : { "content-type": "application/json" }) },
		body: body === undefined ? undefined : JSON.stringify(body),
	});
	const text = await response.text();
	if (!response.ok) throw new Error(`${method} ${path}: ${response.status} ${text}`);
	return text ? JSON.parse(text) : null;
}

// the owner, signed in like a native app (the session token comes in the body)
const login = await fetch(`${base}/api/v1/auth/login`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ email: "test@example.com", password: "password" }) });
const owner = ((await login.json()) as { session_token: string }).session_token;
const me = await http("GET", "/api/v1/auth/me", owner);
const workspace = (await http("GET", "/api/v1/workspaces", owner)).items?.[0]?.id ?? (await http("GET", "/api/v1/workspaces", owner))[0]?.id;
check(owner && me.id && workspace, "the owner signed in");
await http("PUT", "/api/v1/admin/settings/cloud-browser", owner, { enabled: true, access: "everyone", allowed_user_ids: [], max_concurrent: 3, idle_minutes: 2, memory_mb: 1024 });
await http("DELETE", "/api/v1/cloud-browser/data", owner).catch(() => undefined);
const view = await http("GET", "/api/v1/cloud-browser", owner);
check(view.available && view.installed && view.preference === "desktop_first", "the owner may use the cloud browser; desktop first");

// a run of the default agent in a channel thread, and its agent session
const ws = `/api/v1/workspaces/${workspace}`;
await http("GET", "/api/internal/agent/inputs?wait=0", secret);
const channel = (await http("POST", `${ws}/chat/conversations`, owner, { name: `cloud-e2e-${Date.now()}`, kind: "public" })).result.id;
const root = (await http("POST", `${ws}/chat/conversations/${channel}/messages`, owner, { body: "fill the test form", nonce: crypto.randomUUID() })).result.id;
await http("PUT", `/api/internal/agent/threads/${root}`, secret, { workspace_id: workspace, conversation_id: channel, root_message_id: root, status: "running", driver_user_id: me.id, waiting_for_user_id: null });
const agentToken = (await http("POST", "/api/internal/agent/sessions", secret, { user_id: me.id, workspace_id: workspace, thread_key: root })).token;

// the sidecar's own tools, with Orbit's real route behind asUser; its questions are posted as the agent's cards
const cards: string[] = [];
const orbit = {
	asUser: async (_u: string, w: string, method: string, path: string, body: unknown) => http(method, `/api/v1/workspaces/${w}${path}`, agentToken, body),
	postMessage: async (m: { body: string; nonce: string }) => {
		cards.push(m.nonce);
		return (await http("POST", "/api/internal/agent/messages", secret, { workspace_id: workspace, conversation_id: channel, root_message_id: root, nonce: m.nonce, body: m.body })).id;
	},
	editMessage: async () => undefined,
};
orbitExtension({ orbit, publicUrl: base, maxToolCalls: 1000, botUserId: () => undefined });
const api = {
	conversationId: channel,
	callId: "c",
	snapshot: async () => ({ driverId: me.id, driverName: "Dev", workspaceId: workspace, conversationId: channel, rootMessageId: root, toolCalls: 0 }),
	commit: async () => undefined,
};
async function tool(name: string, args: Record<string, unknown> = {}) {
	const found = ORBIT_TOOLS.find((t: { name: string }) => t.name === name);
	const result = await found.execute(args, api, {});
	return { error: result.isError === true, text: result.output.map((p: { text?: string }) => p.text ?? "").join("") };
}
const refOf = (text: string, pattern: RegExp) => /\[ref=(e\d+)\]/.exec(text.split("\n").find((line) => pattern.test(line) && line.includes("[ref=")) ?? "")?.[1];

// the owner watches: frames arrive over the live socket
const frames: number[] = [];
const states: any[] = [];
const live = new WebSocket(`${base.replace(/^http/, "ws")}/api/v1/cloud-browser/live`, { headers: { authorization: `Bearer ${owner}` } } as any);
live.binaryType = "arraybuffer";
live.onmessage = (event) => {
	if (event.data instanceof ArrayBuffer) frames.push(event.data.byteLength);
	else states.push(JSON.parse(String(event.data)));
};
await new Promise((resolve, reject) => {
	live.onopen = resolve;
	live.onerror = reject;
});

// a new site: one approval card for the run and the site; the owner allows it once, and the same call runs
const asked = await tool("browser_open", { url: `${site}/` });
check(/asked the driver to approve/.test(asked.text) && cards.length === 1, "the agent asked with an approval card");
const approval = /^approve:([^:]+)/.exec(cards[0])![1];
await http("POST", `${ws}/agent/approvals/${approval}/answer`, owner, { answer: "allow" });
const started = Date.now();
const opened = await tool("browser_open", { url: `${site}/` });
check(!opened.error && opened.text.includes("Test shop"), `after the owner's Allow the agent opened the test page on the cloud browser (${((Date.now() - started) / 1000).toFixed(1)} s)`);
const nameRef = refOf(opened.text, /textbox "Name/);
const passwordRef = refOf(opened.text, /Password/);
const refused = await tool("browser_type", { ref: passwordRef, text: "hunter2" });
check(refused.error && /agents never type there/.test(refused.text), "typing into the password field is refused");
const steps = await tool("browser_steps", { steps: [{ action: "type", ref: nameRef, text: "Ann" }, { action: "type", ref: refOf(opened.text, /textbox "Note/), text: "from steps", submit: true }] });
check(!steps.error && /Thanks, Ann! Note: from steps/.test(steps.text), "browser_steps filled the form and submitted it");
await new Promise((resolve) => setTimeout(resolve, 1500));
check(frames.length > 0, `live frames arrived (${frames.length}, ${Math.round(frames.reduce((a, b) => a + b, 0) / frames.length / 1024)} KB on average)`);
check(states.some((s) => s.type === "control" && s.agent), "the live view showed the agent working");

// the owner clicks and types in the live view (after the agent's banner ends, or by taking over)
live.send(JSON.stringify({ t: "control", action: "take" }));
live.send(JSON.stringify({ t: "nav", url: `${site}/` }));
await new Promise((resolve) => setTimeout(resolve, 1500));
const outline = await http("GET", "/api/v1/cloud-browser", owner);
check(outline.state?.url?.startsWith(site), "the owner's address bar opened the page");
// the Note field sits under Name: click it by its place on the page, then type
const held = await tool("browser_snapshot");
check(held.error && /taken over/.test(held.text), "agent steps are refused while the owner has control");
live.send(JSON.stringify({ t: "control", action: "give" }));
await new Promise((resolve) => setTimeout(resolve, 300));
const snap = await tool("browser_snapshot");
const inspected = await tool("browser_inspect", { ref: refOf(snap.text, /textbox "Note/) });
const rect = JSON.parse(/\{[\s\S]*\}/.exec(inspected.text)![0]).box;
live.send(JSON.stringify({ t: "control", action: "take" }));
const at = { x: rect.x + rect.width / 2, y: rect.y + rect.height / 2 };
live.send(JSON.stringify({ t: "mouse", type: "down", ...at, button: "left", buttons: 1, clickCount: 1 }));
live.send(JSON.stringify({ t: "mouse", type: "up", ...at, button: "left", buttons: 0, clickCount: 1 }));
live.send(JSON.stringify({ t: "text", text: "typed live" }));
live.send(JSON.stringify({ t: "key", type: "down", key: "Enter", code: "Enter", keyCode: 13, text: "\r", modifiers: 0 }));
live.send(JSON.stringify({ t: "key", type: "up", key: "Enter", code: "Enter", keyCode: 13, text: "", modifiers: 0 }));
await new Promise((resolve) => setTimeout(resolve, 1500));
live.send(JSON.stringify({ t: "control", action: "give" }));
await new Promise((resolve) => setTimeout(resolve, 300));
const after = await tool("browser_extract");
check(/Note: typed live/.test(after.text), "the owner's click, typing and Enter reached the page");

// memory and CPU of this browser (Admin → Cloud browser)
for (const address of ["https://en.wikipedia.org/wiki/Web_browser", "https://news.ycombinator.com/", "https://github.com/"]) await tool("browser_navigate", { url: address });
const admin = await http("GET", "/api/v1/admin/settings/cloud-browser", owner);
const mine = admin.browsers.find((b: { user_id: string }) => b.user_id === me.id);
console.log(`measure: ${Math.round(mine.memory_bytes / 1048576)} MB memory now, ${(mine.cpu_usec / 1e6).toFixed(1)} s CPU so far, ${frames.length} frames`);

// idle stop (2 minutes, checked every 15 s) and resume: the cookies are back, the session cookie too
await tool("browser_navigate", { url: `${site}/` });
live.close();
const idleFrom = Date.now();
while ((await http("GET", "/api/v1/cloud-browser", owner)).running) {
	if (Date.now() - idleFrom > 200_000) throw new Error("FAILED: the idle browser did not stop");
	await new Promise((resolve) => setTimeout(resolve, 5000));
}
check(true, `the idle browser stopped after ${Math.round((Date.now() - idleFrom) / 1000)} s`);
const resumed = await tool("browser_navigate", { url: `${site}/cookies` });
const cookies = await tool("browser_extract");
check(!resumed.error && /remember=me42/.test(cookies.text) && /sess=live7/.test(cookies.text), "after the restart the cookies (also the session cookie) are back");
await http("POST", "/api/v1/cloud-browser/stop", owner);
console.log("all passed");
process.exit(0);
