/**
 * Orbit's agent sidecar. Listens on loopback for Orbit (ChatGPT sign-in), reads Orbit's queue of chat messages for
 * the agent, and runs them on Pi Durable. Configuration: docs/agent.md.
 */

import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { timingSafeEqual } from "node:crypto";

import { Agent } from "./agent.ts";
import { loadConfig } from "./config.ts";
import { Logins } from "./login.ts";
import { codexModels } from "./models.ts";
import { OrbitClient } from "./orbit.ts";
import type { SuggestInput } from "./thread-suggest.ts";

const config = loadConfig();
const orbit = new OrbitClient(config);
const agent = new Agent(config, orbit);
await agent.open();
const logins = new Logins((userId) => agent.people.of(userId), orbit, config.mock);

function authorized(request: IncomingMessage): boolean {
	const given = Buffer.from(String(request.headers["x-orbit-agent-secret"] ?? ""));
	const expected = Buffer.from(config.secret);
	return given.length === expected.length && timingSafeEqual(given, expected);
}

/** A JSON request body of at most 1 MB. */
function readJson(request: IncomingMessage): Promise<unknown> {
	return new Promise((resolve, reject) => {
		const chunks: Buffer[] = [];
		let size = 0;
		request.on("data", (chunk: Buffer) => {
			size += chunk.length;
			if (size > 1 << 20) {
				request.destroy();
				reject(new Error("too large"));
			} else chunks.push(chunk);
		});
		request.on("end", () => {
			try {
				resolve(JSON.parse(Buffer.concat(chunks).toString("utf8")));
			} catch (error) {
				reject(error);
			}
		});
		request.on("error", reject);
	});
}

function send(response: ServerResponse, status: number, body: unknown): void {
	response.writeHead(status, { "content-type": "application/json" });
	response.end(JSON.stringify(body));
}

const server = createServer((request, response) => {
	const url = new URL(request.url ?? "/", "http://agent");
	// Orbit (with the secret) also learns whether skill scripts can run: they need the media sandbox.
	if (url.pathname === "/health") return send(response, 200, { ok: true, mock: config.mock, ...(authorized(request) ? { sandbox: Boolean(config.sandboxSocket) } : {}) });
	if (!authorized(request)) return send(response, 401, { error: "unauthorized" });
	// The Default model card (Agents → Models & billing): what an installation admin can choose; Orbit refuses any other model.
	if (url.pathname === "/models" && request.method === "GET") return send(response, 200, { default_model: config.model, models: codexModels() });
	// Move into thread's related-messages check: 409 when the person has no ChatGPT sign-in that works.
	if (url.pathname === "/thread-suggest" && request.method === "POST") {
		readJson(request).then(
			(body) => {
				const { user_id: userId, thread, candidates } = body as { user_id?: unknown; thread?: unknown; candidates?: unknown };
				if (typeof userId !== "string" || !Array.isArray(thread) || !Array.isArray(candidates)) return send(response, 400, { error: "bad request" });
				agent.suggestThread(userId, { thread, candidates } as SuggestInput).then(
					(ids) => send(response, 200, { ids }),
					(error: unknown) => {
						console.warn("agent: the thread suggestion check failed", error instanceof Error ? error.message : String(error));
						send(response, 409, { error: "unavailable" });
					},
				);
			},
			() => send(response, 400, { error: "bad request" }),
		);
		return;
	}
	const login = /^\/login\/([0-9a-f-]{36})$/.exec(url.pathname);
	if (!login) return send(response, 404, { error: "not found" });
	const userId = login[1];
	if (request.method === "GET") return send(response, 200, { login: logins.view(userId) });
	if (request.method === "DELETE") {
		logins.cancel(userId);
		return send(response, 200, { login: null });
	}
	if (request.method === "POST") {
		logins.start(userId).then(
			(view) => send(response, 200, { login: view }),
			(error: unknown) => send(response, 500, { error: String(error) }),
		);
		return;
	}
	send(response, 405, { error: "method not allowed" });
});

server.listen(config.port, config.host, () => {
	console.log(`orbit agent listening on http://${config.host}:${config.port}${config.mock ? " (mock model)" : ""}`);
});
await agent.start();

for (const signal of ["SIGINT", "SIGTERM"] as const) {
	process.once(signal, () => {
		server.close();
		void agent.stop().finally(() => process.exit(0));
	});
}
