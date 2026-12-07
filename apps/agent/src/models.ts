/**
 * Model access per payer. A personal agent's run is paid by its driver: every person's ChatGPT credential stays in
 * Orbit (sealed); each person gets a pi-ai `Models` whose credential store reads and writes it there, so token
 * refreshes are saved for them alone. A workspace agent's run is paid by the workspace: its Anthropic calls go to
 * Orbit's model proxy, which adds the workspace's key (the key never comes here) and counts the use for the driver.
 *
 * Pi's Harness takes one `Models`. `routedModels` sends each request to the `Models` of the payer of the
 * conversation's current run, found by the conversation's provider session id (Pi passes it as `sessionId`).
 */

import { createModels, type Credential, type CredentialInfo, type CredentialStore, type Models, type MutableModels } from "@earendil-works/pi-ai";
import { anthropicProvider } from "@earendil-works/pi-ai/providers/anthropic";
import { openaiCodexProvider } from "@earendil-works/pi-ai/providers/openai-codex";

import type { OrbitClient } from "./orbit.ts";

/** pi-ai's ChatGPT (Codex) provider; its OAuth flow has a device-code login. */
export const PROVIDER = "openai-codex";

/** pi-ai's Anthropic provider: the provider of workspace model keys. */
export const WORKSPACE_PROVIDER = "anthropic";

/**
 * Who pays for a run: its driver (personal agents), or the workspace (workspace agents). A workspace run carries what
 * Orbit's proxy checks: an agent session of the driver for this agent and thread.
 */
export type Payer = {
	readonly userId: string;
	readonly workspace?: { readonly workspaceId: string; readonly agentUserId: string | null; readonly threadKey: string };
};

/** The key of a payer's `Models`. */
export const payerKey = (payer: Payer) => (payer.workspace ? `ws:${payer.userId}:${payer.workspace.workspaceId}:${payer.workspace.agentUserId ?? ""}:${payer.workspace.threadKey}` : payer.userId);

/** The ChatGPT (Codex) models an installation admin can choose for runs (the Default model card in Agentic → Agents). */
export function codexModels(): { id: string; name: string }[] {
	return openaiCodexProvider()
		.getModels()
		.map((model) => ({ id: model.id, name: model.name }));
}

/** A person's credential, stored sealed in Orbit. `modify` calls are serialized per person. */
export class OrbitCredentialStore implements CredentialStore {
	readonly #orbit: OrbitClient;
	readonly #userId: string;
	#chain: Promise<unknown> = Promise.resolve();

	constructor(orbit: OrbitClient, userId: string) {
		this.#orbit = orbit;
		this.#userId = userId;
	}

	async read(providerId: string): Promise<Credential | undefined> {
		if (providerId !== PROVIDER) return undefined;
		return (await this.#orbit.readCredential(this.#userId)) as Credential | undefined;
	}

	async list(): Promise<readonly CredentialInfo[]> {
		const credential = await this.read(PROVIDER);
		return credential ? [{ providerId: PROVIDER, type: credential.type }] : [];
	}

	modify(providerId: string, fn: (current: Credential | undefined) => Promise<Credential | undefined>): Promise<Credential | undefined> {
		const next = this.#chain.then(async () => {
			const current = await this.read(providerId);
			const changed = await fn(current);
			if (providerId !== PROVIDER) return changed;
			if (changed) await this.#orbit.writeCredential(this.#userId, changed as unknown as Record<string, unknown>);
			else if (current) await this.#orbit.deleteCredential(this.#userId);
			return changed;
		});
		this.#chain = next.catch(() => undefined);
		return next;
	}

	async delete(providerId: string): Promise<void> {
		if (providerId === PROVIDER) await this.#orbit.deleteCredential(this.#userId);
	}
}

/** One `Models` per person, made on first use. */
export class PeopleModels {
	readonly #orbit: OrbitClient;
	readonly #models = new Map<string, MutableModels>();

	constructor(orbit: OrbitClient) {
		this.#orbit = orbit;
	}

	of(userId: string): MutableModels {
		let models = this.#models.get(userId);
		if (!models) {
			models = createModels({ credentials: new OrbitCredentialStore(this.#orbit, userId) });
			models.setProvider(openaiCodexProvider());
			this.#models.set(userId, models);
		}
		return models;
	}
}

/**
 * A workspace run's `Models`: Anthropic through Orbit's proxy. The "API key" pi-ai sends is the driver's agent
 * session, which Orbit swaps for the workspace's key; the shared secret is the bearer that the proxy route needs.
 */
export class WorkspaceModels {
	readonly #orbit: OrbitClient;
	readonly #models = new Map<string, MutableModels>();

	constructor(orbit: OrbitClient) {
		this.#orbit = orbit;
	}

	of(payer: Payer & { workspace: NonNullable<Payer["workspace"]> }): Models {
		const key = payerKey(payer);
		let models = this.#models.get(key);
		if (!models) {
			const { workspaceId, agentUserId, threadKey } = payer.workspace;
			const orbit = this.#orbit;
			const credentials: CredentialStore = {
				read: async (providerId) => (providerId === WORKSPACE_PROVIDER ? ({ type: "api_key", key: await orbit.sessionToken(payer.userId, workspaceId, agentUserId, threadKey) } as Credential) : undefined),
				list: async () => [{ providerId: WORKSPACE_PROVIDER, type: "api_key" }],
				modify: async (_providerId, fn) => fn(undefined),
				delete: async () => undefined,
			};
			models = createModels({ credentials });
			models.setProvider(anthropicProvider());
			this.#models.set(key, models);
		}
		return proxied(models, this.#orbit.anthropicProxyUrl, this.#orbit.secret);
	}
}

/** `models` with every request sent to `baseUrl` and the bearer `secret` (Orbit's model proxy). */
function proxied(models: Models, baseUrl: string, secret: string): Models {
	return new Proxy(models, {
		get(target, property, receiver) {
			if (typeof property === "string" && ROUTED.has(property)) {
				return (model: { baseUrl?: string }, context: unknown, options?: { headers?: Record<string, string> }) =>
					(target as unknown as Record<string, (...args: unknown[]) => unknown>)[property]({ ...model, baseUrl }, context, { ...options, headers: { ...options?.headers, authorization: `Bearer ${secret}` } });
			}
			const value = Reflect.get(target, property, receiver);
			return typeof value === "function" ? value.bind(target) : value;
		},
	});
}

const ROUTED = new Set(["stream", "complete", "streamSimple", "completeSimple", "streamDeferred", "fetchDeferred", "cancelDeferred"]);

/**
 * A `Models` that answers catalog questions from `base` and sends requests to `forPayer(payer)`, where the payer is
 * looked up from the request's `sessionId`. A request without a known payer goes to `base`, which has no credential
 * and fails with an auth error.
 */
export function routedModels(base: Models, payerOf: (sessionId: string | undefined) => Payer | undefined, forPayer: (payer: Payer) => Models): Models {
	return new Proxy(base, {
		get(target, property, receiver) {
			if (typeof property === "string" && ROUTED.has(property)) {
				return (model: unknown, context: unknown, options?: { sessionId?: string }) => {
					const payer = payerOf(options?.sessionId);
					const models = payer ? forPayer(payer) : target;
					return (models as unknown as Record<string, (...args: unknown[]) => unknown>)[property](model, context, options);
				};
			}
			const value = Reflect.get(target, property, receiver);
			return typeof value === "function" ? value.bind(target) : value;
		},
	});
}
