import assert from "node:assert/strict";
import { createServer, type IncomingMessage } from "node:http";
import type { AddressInfo } from "node:net";
import { test } from "node:test";

import { createModels } from "@earendil-works/pi-ai";
import { anthropicProvider } from "@earendil-works/pi-ai/providers/anthropic";

import { blockedRun, failureText, limitText, readableFailure, runLimitOf, workspaceRunModel } from "../src/agent.ts";
import { routedModels, WORKSPACE_PROVIDER, WorkspaceModels, type Payer } from "../src/models.ts";
import { loadConfig } from "../src/config.ts";
import { OrbitClient, type PendingInput } from "../src/orbit.ts";

/** An Anthropic Messages stream with one text block, as Orbit's proxy passes it on. */
export function anthropicStream(text: string, model: string): string {
	const events: [string, unknown][] = [
		["message_start", { type: "message_start", message: { id: "msg_1", type: "message", role: "assistant", model, content: [], stop_reason: null, stop_sequence: null, usage: { input_tokens: 12, output_tokens: 1 } } }],
		["content_block_start", { type: "content_block_start", index: 0, content_block: { type: "text", text: "" } }],
		["content_block_delta", { type: "content_block_delta", index: 0, delta: { type: "text_delta", text } }],
		["content_block_stop", { type: "content_block_stop", index: 0 }],
		["message_delta", { type: "message_delta", delta: { stop_reason: "end_turn", stop_sequence: null }, usage: { output_tokens: 7 } }],
		["message_stop", { type: "message_stop" }],
	];
	return events.map(([name, data]) => `event: ${name}\ndata: ${JSON.stringify(data)}\n\n`).join("");
}

const input = (fields: Partial<PendingInput>): PendingInput =>
	({ message_id: "m1", workspace_id: "w1", conversation_id: "c1", conversation_kind: "dm", conversation_name: "", conversation_members: 2, thread_key: "t1", root_message_id: null, author_id: "ann", author_name: "Ann", kind: "instruction", body: "hi", created_at: 0, team_instructions: "", ...fields }) as PendingInput;

const agent = { user_id: "bot2", name: "Writer", instructions: "", tools: [], model: null, thinking: null };

test("a workspace agent runs without the driver's ChatGPT, and only with the workspace's key and budget", () => {
	const workspaceAgent = { ...agent, billing: "workspace" as const };
	const key = { provider: "anthropic" as const, model: "claude-opus-5-5", budget_spent: false };
	assert.equal(blockedRun(input({ agent: workspaceAgent, workspace_model: key }), "ann", "instruction", false, "https://o"), null);
	assert.match(blockedRun(input({ agent: workspaceAgent, workspace_model: null }), "ann", "instruction", false, "https://o")?.error ?? "", /no model key/);
	assert.match(blockedRun(input({ agent: workspaceAgent, workspace_model: { ...key, budget_spent: true } }), "ann", "instruction", false, "https://o")?.error ?? "", /model budget/);
	// The default agent's card decides too.
	assert.equal(blockedRun(input({ default_agent: { instructions: "", model: null, thinking: null, billing: "workspace" }, workspace_model: key }), "ann", "instruction", false, "https://o"), null);
	// A personal agent still needs the driver's ChatGPT, even when the workspace has a key.
	assert.match(blockedRun(input({ agent: { ...agent, billing: "personal" }, workspace_model: key }), "ann", "instruction", false, "https://o")?.error ?? "", /ChatGPT/);
	assert.equal(blockedRun(input({ agent: { ...agent, billing: "personal" } }), "ann", "instruction", true, "https://o"), null);
	// The agent's own token limit stops both.
	assert.match(blockedRun(input({ agent: { ...workspaceAgent, model_tokens_spent: true }, workspace_model: key }), "ann", "instruction", true, "https://o")?.error ?? "", /model tokens/);
});

test("without the driver's ChatGPT, a personal agent answers with a Connect link: send again in a DM, mention in a channel", () => {
	const personal = { ...agent, billing: "personal" as const };
	const dm = blockedRun(input({ agent: personal }), "ann", "instruction", false, "https://o")?.body ?? "";
	assert.match(dm, /\[Connect ChatGPT\]\(https:\/\/o\/settings\/agentic\/models\)/);
	assert.match(dm, /send your message again/);
	const channel = blockedRun(input({ agent: personal, conversation_kind: "public" }), "ann", "instruction", false, "https://o")?.body ?? "";
	assert.match(channel, /mention me again/);
});

test("a workspace run takes the key's model on Anthropic", () => {
	const chosen = workspaceRunModel({ provider: "anthropic", model: "claude-sonnet-5-6", budget_spent: false }, { thinking: "high" }, "normal");
	assert.deepEqual(chosen.model, { provider: WORKSPACE_PROVIDER, modelId: "claude-sonnet-5-6" });
	assert.equal(chosen.thinkingLevel, "high");
});

test("a workspace payer's requests go to Orbit's proxy with the secret, x-forwarded-proto and the driver's agent session, never a key", async () => {
	const seen: { url: string; authorization?: string; forwardedProto?: string; apiKey?: string; model: string }[] = [];
	const server = createServer(async (request: IncomingMessage, response) => {
		let body = "";
		for await (const chunk of request) body += chunk;
		seen.push({ url: request.url ?? "", authorization: request.headers.authorization, forwardedProto: request.headers["x-forwarded-proto"] as string | undefined, apiKey: request.headers["x-api-key"] as string | undefined, model: JSON.parse(body).model });
		response.writeHead(200, { "content-type": "text/event-stream" });
		response.end(anthropicStream("Hello from the stand-in", "claude-opus-5-5"));
	});
	await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
	const port = (server.address() as AddressInfo).port;
	const sessions: string[] = [];
	const orbit = {
		proxyHeaders: new OrbitClient(loadConfig({ ORBIT_AGENT_SECRET: "s".repeat(32), ORBIT_URL: "http://127.0.0.1:8000", ORBIT_FORWARDED_PROTO: "https" })).proxyHeaders,
		anthropicProxyUrl: `http://127.0.0.1:${port}/api/internal/agent/anthropic`,
		sessionToken: async (userId: string, workspaceId: string, agentUserId: string | null, threadKey: string | null) => {
			sessions.push(`${userId}/${workspaceId}/${agentUserId}/${threadKey}`);
			return "orbit-agent.session-of-ann";
		},
	} as unknown as OrbitClient;
	try {
		const base = createModels();
		base.setProvider(anthropicProvider());
		const payer: Payer = { userId: "ann", workspace: { workspaceId: "w1", agentUserId: "bot2", threadKey: "t1" } };
		const workspaceModels = new WorkspaceModels(orbit);
		const models = routedModels(base, (sessionId) => (sessionId === "p1" ? payer : undefined), (who) => workspaceModels.of({ ...who, workspace: who.workspace! }));
		const model = models.getModel(WORKSPACE_PROVIDER, "claude-opus-5-5");
		assert.ok(model);
		const answer = await models.completeSimple(model, { messages: [{ role: "user", content: [{ type: "text", text: "Hi" }], timestamp: Date.now() }] }, { sessionId: "p1", maxTokens: 100 });
		assert.equal(answer.stopReason, "stop", JSON.stringify(answer));
		assert.equal(answer.content.find((part) => part.type === "text")?.text, "Hello from the stand-in");
		assert.equal(seen.length, 1);
		assert.equal(new URL(seen[0].url, "http://x").pathname, "/api/internal/agent/anthropic/v1/messages");
		assert.equal(seen[0].authorization, `Bearer ${"s".repeat(32)}`);
		// The nginx in front of Orbit answers a 400 page to a request without it.
		assert.equal(seen[0].forwardedProto, "https");
		assert.equal(seen[0].apiKey, "orbit-agent.session-of-ann");
		assert.equal(seen[0].model, "claude-opus-5-5");
		assert.deepEqual(sessions, ["ann/w1/bot2/t1"]);
	} finally {
		server.close();
	}
});

test("a failure with an HTML error page shows its title, not the page", () => {
	const page = "model_error: 400 <html>\r\n<head><title>400 Bad Request</title></head>\r\n<body><center><h1>400 Bad Request</h1></center><hr><center>nginx</center></body></html>";
	assert.equal(readableFailure(page), "model_error: 400 400 Bad Request from a web server, not from the model service");
	assert.equal(readableFailure("model_error: 529 Overloaded"), "model_error: 529 Overloaded");
});

test("a used budget or token limit gives one short note, without a mention or the provider's error", () => {
	const key = { provider: "anthropic" as const, model: "claude-opus-5-5", budget_spent: true };
	const december = new Date("2026-12-28T10:00:00Z");
	const budget = blockedRun(input({ agent: { ...agent, billing: "workspace" }, workspace_model: key }), "ann", "routine", false, "https://o", december);
	assert.equal(budget?.limit, "budget");
	assert.equal(budget?.body, "Agents are paused: the workspace's model budget for December is used. An admin can raise it in [Settings → Agents → Models](https://o/settings/agentic/models).");
	const tokens = blockedRun(input({ agent: { ...agent, billing: "workspace", model_tokens_spent: true }, workspace_model: key }), "ann", "instruction", false, "https://o", december);
	assert.equal(tokens?.limit, "tokens");
	assert.doesNotMatch(tokens?.body ?? "", /<@/);
	// The missing key and ChatGPT sign-in are no limits: they keep their own message.
	assert.equal(blockedRun(input({ agent: { ...agent, billing: "workspace" }, workspace_model: null }), "ann", "instruction", false, "https://o")?.limit, undefined);
});

test("a run's failure names its limit, and a provider's JSON error is never shown raw", () => {
	const budget = `model_error: 402 {"error":{"message":"The workspace's monthly model budget of $100.00 is used.","type":"billing_error"}}`;
	assert.equal(runLimitOf(budget), "budget");
	assert.equal(runLimitOf("model_error: You have hit your ChatGPT usage limit (plus plan). Try again in ~30 min."), "usage");
	assert.equal(runLimitOf('model_error: 429 {"error":{"type":"usage_limit_reached"}}'), "usage");
	assert.equal(runLimitOf('model_error: 429 {"error":{"type":"rate_limit_error","message":"Number of requests exceeded"}}'), "rate");
	assert.equal(runLimitOf("model_error: 529 Overloaded"), "rate");
	assert.equal(runLimitOf("tool_error: the file is gone"), null);
	assert.equal(failureText('model_error: 500 {"type":"error","error":{"type":"api_error","message":"Internal server error"}}'), "Internal server error (500)");
	assert.equal(failureText("model_error: 500 {not json"), "the model service returned an error (500)");
	assert.equal(failureText("tool_error: the file is gone"), "tool_error: the file is gone");
	assert.match(limitText("usage", "", "https://o", new Date()), /usage limit/);
});
