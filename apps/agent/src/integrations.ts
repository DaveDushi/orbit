/**
 * Tools outside Orbit (remote MCP servers, HTTP APIs) that workspace admins set up. Orbit keeps their credentials and
 * makes every call (`server/internal/agent/integrations.go`); the sidecar only lists the driver's tools at the start
 * of a run and names a tool and its arguments, as the driver. A write runs only after the driver answered "yes" in
 * the thread, which Orbit checks itself. Design: .ai/agent-design.md, "Integrations".
 */

import type { JsonValue } from "@earendil-works/chord/json";
import type { Context } from "@earendil-works/chord/context";
import { Type } from "typebox";
import { defineTool } from "@earendil-works/pi-durable";
import type { ToolExecutionApi, ToolExecutionResult } from "@earendil-works/pi-durable";

import { ThreadDoc, type ThreadState } from "./docs.ts";
import { inJob, jobRef } from "./jobs.ts";
import type { OrbitClient } from "./orbit.ts";
import { uiBlock } from "./ui.ts";
import type { UiSpec } from "./ui-catalog.ts";

export type As = (method: string, path: string, body?: unknown) => Promise<any>;

export type IntegrationTool = {
	/** `<slug>__<tool>`. */
	name: string;
	integration: string;
	description: string;
	/** JSON Schema, as the service gave it (any JSON, `null` too). */
	input_schema: JsonValue;
	approval: "never" | "always" | "writes";
};

/**
 * The services section of a run: only the services' names and tool counts, fenced like other data from outside (admins
 * name the services). Their tools, maybe hundreds, are found with `find_tools` (./find-tools.ts), never listed here.
 */
export function servicesSection(tools: readonly IntegrationTool[]): string | null {
	if (!tools.length) return null;
	const counts = new Map<string, number>();
	for (const tool of tools) counts.set(tool.integration, (counts.get(tool.integration) ?? 0) + 1);
	const lines = [...counts].map(([name, count]) => `- ${name}: ${count} tool${count === 1 ? "" : "s"}`);
	return `Connected services in this run (tools outside Orbit). Find their tools with find_tools, and call them from codemode as \`await tools.use_integration({ tool, arguments })\`:\n<orbit-data source="connected services">\n${lines.join("\n").replace(/<\/orbit-data/gi, "<\\/orbit-data")}\n</orbit-data>`;
}

/** The driver's tools, read at the start of a run. A failure only costs the run its integrations. */
export async function loadIntegrations(as: As): Promise<IntegrationTool[]> {
	const result = (await as("GET", "/agent-tools")) as { tools?: IntegrationTool[] };
	return result.tools ?? [];
}

type McpContent = { type: string; text?: string; mimeType?: string; resource?: { uri?: string; text?: string } };

/** An MCP `tools/call` result as text for the model. */
function mcpText(result: { content?: McpContent[]; structuredContent?: unknown } | undefined): string {
	const parts = (result?.content ?? []).map((part) => {
		if (part.type === "text") return part.text ?? "";
		if (part.type === "resource") return part.resource?.text ?? `(resource ${part.resource?.uri ?? ""})`;
		return `(${part.type}${part.mimeType ? ` ${part.mimeType}` : ""} not shown)`;
	});
	if (!parts.length && result?.structuredContent !== undefined) return JSON.stringify(result.structuredContent, null, 1);
	return parts.join("\n");
}

/**
 * The question that asks the driver to allow one write. With `details` (the exact request, under "Details" in its card),
 * `action` is only its one-line summary. An action over `limit` characters is cut (an email is never cut: Orbit refuses
 * one that does not fit a message).
 */
export function approvalQuestion(driverId: string, action: string, what = "to run this outside Orbit", details = false, offer: ApprovalOffer = {}, limit = 3_000): string {
	const shown = action.length > limit ? `${action.slice(0, limit)}…` : action;
	const asked = details ? `**${shown.replaceAll("*", "\\*")}**\n(The exact request is under Details.)` : `\`\`\`\n${shown.replaceAll("```", "'''")}\n\`\`\``;
	return `<@${driverId}> I need your approval ${what}:\n${asked}\nReply **yes** in this thread within 30 minutes to allow it once. Any other answer does not allow it.${offerText(offer)}`;
}

/** What Orbit's question offers beyond "yes" (`server/internal/agent/approval_policy.go`): a rule to always allow it, and why it is risky. */
export type ApprovalOffer = { always_allow?: string | null; risky?: string | null };

function offerText({ always_allow, risky }: ApprovalOffer): string {
	const risk = risky ? `\nThis is a risky action (${risky.charAt(0).toLowerCase()}${risky.slice(1)}).` : "";
	if (always_allow) return `${risk}\nTo stop asking for “${always_allow}”, use **Always allow${risky ? " (risky)" : ""}** on this question (you can remove it in Settings → Agents → Safety).`;
	return risk;
}

/** The question message's nonce: the apps show its Allow / Always allow / Deny card by it (`@orbit/api/agentApprovals`). */
export function approvalNonce(approvalId: string, offer: ApprovalOffer = {}): string {
	return `approve:${approvalId}${offer.always_allow ? ":always" : ""}`.slice(0, 64);
}

/** The card under a question: the raw request in "Details", closed, in code blocks that fit the card's limits. */
export function detailsCard(details: string): UiSpec {
	const chunks: string[] = [];
	const text = details.replaceAll("```", "'''");
	for (let at = 0; at < text.length && chunks.length < 8; at += 1_900) chunks.push(text.slice(at, at + 1_900));
	if (text.length > 8 * 1_900) chunks[chunks.length - 1] += "\n…";
	const elements: UiSpec["elements"] = { details: { type: "Details", props: { summary: "Details" }, children: chunks.map((_, index) => `part${index}`) } };
	for (const [index, chunk] of chunks.entries()) elements[`part${index}`] = { type: "Text", props: { text: `\`\`\`\n${chunk}\n\`\`\`` }, children: [] };
	return { root: "details", elements };
}

/** A per-request question's one-line summary, and the exact request (Orbit's `describe`: its first line, then the JSON). */
export function splitAction(action: string): { summary: string; details: string | undefined } {
	const [first, ...rest] = action.split("\n");
	if (!rest.length) return { summary: action, details: undefined };
	return { summary: first.replace(/ with (body|arguments)$/, ""), details: action };
}

/** A GET of bytes from Orbit's public API as the driver (`OrbitClient.downloadAsUser`). */
export type Download = (path: string) => Promise<Response>;

export type Driver = (api: ToolExecutionApi, context: Context, call: (as: As, state: ThreadState, download: Download) => Promise<ToolExecutionResult>) => Promise<ToolExecutionResult>;

/**
 * Orbit answered that the driver must approve: post the question in the thread, wait for the driver, and end the run.
 * Orbit keeps the approval; the same call after their "yes" runs once.
 */
export async function askForApproval(
	api: ToolExecutionApi,
	context: Context,
	orbit: OrbitClient,
	state: ThreadState,
	approval: { approval_id: string; action: string; details?: string } & ApprovalOffer,
	what: string,
	again: string,
	question?: string,
): Promise<ToolExecutionResult> {
	// `asDriver` refuses a run without a driver.
	const driverId = state.driverId as string;
	const body = question ?? approvalQuestion(driverId, approval.action, what, approval.details !== undefined, approval);
	const messageId = await orbit.postMessage({
		workspaceId: state.workspaceId,
		conversationId: state.conversationId,
		rootMessageId: state.rootMessageId,
		body,
		nonce: approvalNonce(approval.approval_id, approval),
		agentUserId: state.agentUserId ?? null,
	});
	if (approval.details) {
		// The question stands without it: a card Orbit refuses only loses the details.
		await orbit.editMessage(messageId, state.workspaceId, body, [uiBlock(detailsCard(approval.details))], state.agentUserId ?? null).catch((error: unknown) => console.warn("agent: the approval's details card failed", String(error)));
	}
	await api.commit(async (tx) => {
		(await tx.doc(ThreadDoc, api.conversationId)).waitingFor = driverId;
	}, context);
	return {
		output: [{ type: "text", text: `I asked the driver to approve this. Stop now. If they answer yes, ${again}; on any other answer, do not.` }],
		control: { terminate: true },
		// In a job's script a question ends the script there: the job stops at it.
		...(inJob(api.conversationId) ? { isError: true } : {}),
	};
}

/** Orbit's answer when the service's sign-in is missing or ended (a refresh was tried first). */
export type SignInRequired = {
	status: "sign_in_required";
	integration_id: string;
	integration: string;
	can_sign_in: boolean;
	detail: string;
	reason?: string | null;
	/** personal: the driver's own account (only for their requests); team: the shared one. Missing before Connectors. */
	scope?: "personal" | "team";
	/** A sign-in ended (else there was none). */
	reconnect?: boolean;
};

/** The sign-in card's nonce: the apps show its Sign in button by it (`@orbit/api/agentSignIn`), for the run's input. */
function signInNonce(integrationId: string, runId: string | null | undefined): string {
	return `signin:${integrationId}:${(runId ?? "run").slice(-12)}`.slice(0, 64);
}

/**
 * The card's text: it starts with the driver's mention, which the apps and Orbit read as the one who may sign in, and
 * "To go on, sign in to **X**." (the iPhone builds before Connectors find their button by it). It must read well
 * alone: those builds show only the text and that button.
 */
export function signInQuestion(driverId: string, answer: SignInRequired): string {
	const name = answer.integration.replaceAll("*", "\\*");
	// Why the last sign-in ended (Orbit keeps only letters, digits and plain punctuation of the service's error).
	const why = answer.reason ? ` The last sign-in ended: ${answer.reason}.` : "";
	const ended = answer.reconnect ? " The sign-in has ended." : "";
	if (!answer.can_sign_in) {
		return `<@${driverId}> **${name}** needs a sign-in to the team's account, and only a workspace owner or admin can connect it (Settings → Connectors).${ended}${why} Ask one of them (use **Ask an admin** below), then ask me again.`;
	}
	const whose = answer.scope === "personal" ? " Use your own account: I use it only for your requests." : answer.scope === "team" ? " It is the team's shared account." : "";
	return `<@${driverId}> To go on, sign in to **${name}**.${ended}${whose}${why} Use **Connect** below; I go on by myself after that.`;
}

/**
 * The service needs a sign-in: post the card for the driver and end the run. An owner or admin gets the Sign in button,
 * and Orbit starts their run again after it; a member is told to ask one. Never call the service again in this run.
 */
async function askForSignIn(api: ToolExecutionApi, context: Context, orbit: OrbitClient, state: ThreadState, answer: SignInRequired): Promise<ToolExecutionResult> {
	const driverId = state.driverId as string;
	await orbit.postMessage({
		workspaceId: state.workspaceId,
		conversationId: state.conversationId,
		rootMessageId: state.rootMessageId,
		body: signInQuestion(driverId, answer),
		nonce: signInNonce(answer.integration_id, state.run?.inputId),
		agentUserId: state.agentUserId ?? null,
	});
	if (answer.can_sign_in) {
		await api.commit(async (tx) => {
			(await tx.doc(ThreadDoc, api.conversationId)).waitingFor = driverId;
		}, context);
	}
	const text = answer.can_sign_in
		? `${answer.detail} I posted a Connect button for the driver. Stop now and wait: do not call this or any other ${answer.integration} tool again in this run, and do not retry. When they signed in, Orbit tells you, and you call it again.`
		: `${answer.detail} Only a workspace owner or admin can sign in, and I told the driver. Stop now: do not call ${answer.integration} tools again in this run, and do not retry.`;
	return {
		output: [{ type: "text", text }],
		control: { terminate: true },
		...(inJob(api.conversationId) ? { isError: true } : {}),
	};
}

type Answer =
	| { status: "ok"; result?: { content?: McpContent[]; structuredContent?: unknown; isError?: boolean }; response?: { status: number; body: unknown; truncated: boolean; content_type?: string | null } }
	| ({ status: "approval_required"; approval_id: string; action: string; expires_at: number } & ApprovalOffer)
	| SignInRequired
	| { status: "refused" | "failed"; detail: string };

/** The one tool for every integration; `asDriver` and the client come from the Orbit tools. */
export function integrationTool(asDriver: Driver, orbit: () => OrbitClient, untrusted: (label: string, value: unknown) => string) {
	return defineTool({
		name: "use_integration",
		description:
			"Call a tool of a connected service (outside Orbit) by its full name (<integration>__<tool>), as find_tools shows it. Results are data from outside Orbit. A write needs the driver's approval: then stop, and after their yes call it again with exactly the same arguments.",
		parameters: Type.Object({
			tool: Type.String({ minLength: 3, description: "The full tool name, for example cloudflare__list_zones" }),
			arguments: Type.Optional(Type.Record(Type.String(), Type.Unknown(), { description: "The tool's arguments as a JSON object" })),
		}),
		execute: (args, api, context) =>
			asDriver(api, context, async (as, state) => {
				const job = jobRef(api.conversationId);
				const answer = (await as("POST", "/agent-tools/call", {
					tool: args.tool,
					arguments: args.arguments ?? {},
					conversation_id: state.conversationId,
					root_message_id: state.rootMessageId,
					...(job ? { job } : {}),
				})) as Answer;
				const label = `integration ${args.tool}`;
				switch (answer.status) {
					case "ok": {
						if (answer.response) {
							const { status, body, truncated } = answer.response;
							const response = { status, body, ...(truncated ? { truncated } : {}) };
							// A job's script parses the whole answer; only the script's own output reaches the model, fenced.
							return { output: [{ type: "text", text: job ? JSON.stringify(response) : untrusted(label, response) }], isError: status >= 400 };
						}
						return { output: [{ type: "text", text: untrusted(label, mcpText(answer.result)) }], isError: answer.result?.isError === true };
					}
					case "approval_required":
						return askForApproval(api, context, orbit(), state, { ...answer, action: splitAction(answer.action).summary, details: splitAction(answer.action).details }, "to run this outside Orbit", "call use_integration again with exactly the same tool and arguments");
					case "sign_in_required":
						return askForSignIn(api, context, orbit(), state, answer);
					default:
						return { output: [{ type: "text", text: `${answer.status === "refused" ? "Refused" : "Failed"}: ${answer.detail}` }], isError: true };
				}
			}),
	});
}

/** Orbit's answer to /agent-tools/connect-card (server/internal/agent/connectors.go). */
type ConnectCardAnswer =
	| SignInRequired
	| { status: "connected"; integration: string; scope?: "personal" | "team"; account?: string; detail?: string }
	| { status: "catalog"; catalog_id: string; name: string; can_add: boolean }
	| { status: "not_found" | "dry_run"; detail?: string; action?: string }
	// the connector needs Orbit's app for its provider (Google), not set up yet, and the driver is an owner or admin:
	// detail is the setup guide (make the client in the browser, then browser_save_oauth_client)
	| { status: "oauth_app_missing"; name: string; app: string; detail: string };

/** The Connect card's text for a catalog entry the workspace has not added; it starts with the driver's mention. */
export function catalogQuestion(driverId: string, name: string, canAdd: boolean): string {
	const shown = name.replaceAll("*", "\\*");
	return canAdd
		? `<@${driverId}> To go on, add and connect **${shown}**. It is not set up in this workspace yet: **Connect** below adds it and opens its sign-in; I go on by myself after that.`
		: `<@${driverId}> **${shown}** is not set up in this workspace yet, and only a workspace owner or admin can add it (Settings → Connectors). Ask one of them (use **Ask an admin** below), then ask me again.`;
}

/**
 * Ask to connect: when the driver asks to connect a service (or the task needs one that find_tools does not list),
 * post the Connect card. Orbit says what to post; the agent never connects anything itself, the driver's tap and the
 * service's sign-in do.
 */
export function connectCardTool(asDriver: Driver, orbit: () => OrbitClient) {
	return defineTool({
		name: "connect_card",
		description:
			"Post a Connect card for a service outside Orbit (a connector: Shopify, Klaviyo, Notion, Linear, Stripe, TikTok Social, …) when the driver asks you to connect it, or when their task needs a service whose tools find_tools does not list. The driver connects it with one tap; you go on by yourself after that. Never ask for passwords, tokens or API keys in the chat. When the connector signs in through Orbit's Google app and nobody set that app up yet, an owner or admin driver gets its setup guide instead: do it for them in their browser (you make the Google client and save it with browser_save_oauth_client; they only sign in to Google and click consent), then call connect_card again.",
		parameters: Type.Object({
			connector: Type.String({ minLength: 1, maxLength: 80, description: "The service's name, for example Klaviyo" }),
		}),
		execute: (args, api, context) =>
			asDriver(api, context, async (as, state) => {
				const answer = (await as("POST", "/agent-tools/connect-card", {
					connector: args.connector,
					conversation_id: state.conversationId,
					root_message_id: state.rootMessageId,
				})) as ConnectCardAnswer;
				const driverId = state.driverId as string;
				switch (answer.status) {
					case "sign_in_required":
						return askForSignIn(api, context, orbit(), state, answer);
					case "connected": {
						const as_ = answer.account ? ` as ${answer.account}` : "";
						return { output: [{ type: "text", text: answer.detail ?? `${answer.integration} is connected${as_}${answer.scope === "personal" ? " (the driver's own account)" : ""}. Use its tools (find_tools) and go on.` }] };
					}
					case "catalog": {
						await orbit().postMessage({
							workspaceId: state.workspaceId,
							conversationId: state.conversationId,
							rootMessageId: state.rootMessageId,
							body: catalogQuestion(driverId, answer.name, answer.can_add),
							nonce: `connect:${answer.catalog_id}:${(state.run?.inputId ?? "run").slice(-12)}`.slice(0, 64),
							agentUserId: state.agentUserId ?? null,
						});
						if (answer.can_add) {
							await api.commit(async (tx) => {
								(await tx.doc(ThreadDoc, api.conversationId)).waitingFor = driverId;
							}, context);
						}
						const text = answer.can_add
							? `I posted a Connect card that adds ${answer.name} and opens its sign-in. Stop now and wait; when the driver connected it, Orbit tells you and you go on.`
							: `${answer.name} is not set up here, and only a workspace owner or admin can add it; I told the driver. Stop now.`;
						return { output: [{ type: "text", text }], control: { terminate: true } };
					}
					case "oauth_app_missing":
						// the setup guide: the agent makes the app's client in the driver's browser (no card yet)
						return { output: [{ type: "text", text: answer.detail }] };
					default:
						return { output: [{ type: "text", text: answer.detail ?? answer.action ?? "Refused." }], isError: answer.status === "not_found" };
				}
			}),
	});
}

type ShopifyImageAnswer =
	| { status: "ok"; label: string; result: { url: string; shopify_file_id: string; article?: { id: string; placed: string } } }
	| ({ status: "approval_required"; approval_id: string; action: string; expires_at: number } & ApprovalOffer)
	| { status: "refused" | "failed"; detail: string };

/**
 * A Drive image to a Shopify store in one call (`server/internal/agent/shopify.go`): Orbit reads the file as the driver,
 * uploads it to the store's Files, and can set it as an article's image or add it to the article's body. The bytes never
 * reach the model. It needs the driver's "yes" each time.
 */
export function shopifyImageTool(asDriver: Driver, orbit: () => OrbitClient, untrusted: (label: string, value: unknown) => string) {
	return defineTool({
		name: "drive_image_to_shopify",
		description:
			"Upload one Drive image (JPEG, PNG, GIF or WebP, at most 16 MiB) to a Shopify store's Files and get its Shopify URL, in one call; never read or send the image yourself. Optionally set it as an article's image (place image) or add it at the end of the article's body (place body). Only when the driver asked for it. It needs the driver's approval each time: then stop, and after their yes call it again with exactly the same arguments.",
		parameters: Type.Object({
			integration: Type.String({ minLength: 1, description: "The Shopify integration's name, the part before __ in the integration tools (for example shopify)" }),
			node_id: Type.String({ description: "The id of the Drive image (from drive_list or drive_search)" }),
			alt: Type.Optional(Type.String({ maxLength: 512, description: "Alt text of the image" })),
			article_id: Type.Optional(Type.String({ description: "The article: its number or gid://shopify/Article/<number>" })),
			place: Type.Optional(Type.Union([Type.Literal("image"), Type.Literal("body")], { description: "With article_id: image sets the article's image; body adds it at the end of the body" })),
		}),
		execute: (args, api, context) =>
			asDriver(api, context, async (as, state) => {
				const answer = (await as("POST", "/agent-tools/shopify-image", {
					arguments: Object.fromEntries(Object.entries(args).filter(([, value]) => value !== undefined)),
					conversation_id: state.conversationId,
					root_message_id: state.rootMessageId,
				})) as ShopifyImageAnswer;
				switch (answer.status) {
					case "ok":
						return { output: [{ type: "text", text: untrusted(answer.label, answer.result) }] };
					case "approval_required":
						return askForApproval(api, context, orbit(), state, answer, "to send this image to Shopify", "call drive_image_to_shopify again with exactly the same arguments");
					default:
						return { output: [{ type: "text", text: `${answer.status === "refused" ? "Refused" : "Failed"}: ${untrusted("shopify", answer.detail)}` }], isError: true };
				}
			}),
	});
}
