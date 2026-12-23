import type { Config } from "./config.ts";
import type { ChatFile } from "./files.ts";
import type { PageContext } from "./page.ts";
import type { ThreadLine } from "./reply-check.ts";
import type { RelayContext, ReplyContext } from "./reply.ts";

/**
 * How long a request to Orbit may take. A tool call may wait for a token, the API, a new token and one retry, each up
 * to 30 seconds on Orbit's side, and Orbit does not time it out; the rest answer well within 40 seconds.
 */
// A browser call waits for the driver's desktop app and their answer there (the server gives up after 110 s).
// A browser step may wait for the driver: on the desktop 110 s at most; on the cloud browser the run's and the site's
// questions (100 s each) and a captcha or one-time code (90 s) before the step itself (server/internal/cloudbrowser).
export const requestTimeoutMs = (path: string) =>
	path.endsWith("/agent-tools/browser") ? 330_000 : path.endsWith("/agent-tools/call") ? 130_000 : 40_000;

/** An Orbit answer that is not 2xx. `problem` is Orbit's Problem Details body when it sent one. */
export class OrbitError extends Error {
	readonly status: number;
	readonly problem: { code?: string; detail?: string } | undefined;
	constructor(status: number, problem: { code?: string; detail?: string } | undefined, what: string) {
		super(`${what}: ${status} ${problem?.code ?? ""} ${problem?.detail ?? ""}`.trim());
		this.status = status;
		this.problem = problem;
	}
}

export type PendingInput = {
	readonly message_id: string;
	readonly workspace_id: string;
	readonly conversation_id: string;
	readonly conversation_kind: string;
	readonly conversation_name: string;
	/** People in the conversation, the agent included. */
	readonly conversation_members: number;
	readonly thread_key: string;
	readonly root_message_id: string | null;
	readonly author_id: string;
	readonly author_name: string;
	readonly kind: "instruction" | "answer" | "steer" | "action";
	readonly body: string;
	/** For kind "action": a click on the agent's card (`ui.ts`); absent from an older Orbit. */
	readonly action?: CardAction | null;
	readonly created_at: number;
	/** The workspace's team instructions; empty when it has none. */
	readonly team_instructions: string;
	/** The message's files; absent from an older Orbit. */
	readonly files?: readonly ChatFile[];
	/** Sent from the Ask bar: the page the author is on (`page.ts`); absent from Chat and an older Orbit. */
	readonly page_context?: PageContext | null;
	/** A scheduled run of the author's routine; `body` is its saved instruction. Absent from an older Orbit. */
	readonly routine?: RoutineRun | null;
	/** A run on a task, driven by the author; `body` is the comment that started it (empty when none). Absent from an older Orbit. */
	readonly task?: TaskRunInput | null;
	/** A run in a doc comment thread, driven by the author; `body` is the run's whole text (it frames itself). Absent from an older Orbit. */
	readonly page_comment?: PageCommentRunInput | null;
	/** A wake-up (a follow-up the agent set, or its heartbeat) as the author; `body` is what it reads on waking up. Absent from an older Orbit. */
	readonly wake?: WakeInput | null;
	/** The workspace's Team PA (team items, a team channel); `null` or absent: none, or an older Orbit. */
	readonly team_pa?: { readonly user_id: string; readonly name: string } | null;
	/** A custom agent (Settings → Agentic → Agents); `null` or absent: the default agent. */
	readonly agent?: InputAgent | null;
	/** The default agent's card in this workspace, for its inputs once set; absent from an older Orbit. */
	readonly default_agent?: DefaultAgent | null;
	/** The driver's answer level: `short`, `normal` or `thorough`; absent from an older Orbit. */
	readonly answer_level?: string;
	/** The workspace's model key; `null` or absent: none is set (or an older Orbit). */
	readonly workspace_model?: WorkspaceModel | null;
	/** A person's reply without a mention in a thread the agent follows: check first whether it is for the agent (`reply-check.ts`). Absent from an older Orbit. */
	readonly followed_thread?: boolean;
	/** For `followed_thread`: the thread's root and latest replies up to this one, oldest first. */
	readonly thread_context?: readonly ThreadLine[] | null;
	/** The message this one answers with chat's Reply (`reply.ts`); `null` or absent: none, or an older Orbit. */
	readonly reply_to?: ReplyContext | null;
	/** A reply in the thread of a message the agent sent for someone else, that Orbit did not relay (`reply.ts`). */
	readonly relay?: RelayContext | null;
};

/**
 * A run on a task (Orbit's `agent_task_runs`): the author assigned the task to the agent, mentioned it in a comment on
 * the task, or commented on a task assigned to it. Its progress and result go into one comment on the task, as the agent.
 */
export type TaskRunInput = {
	readonly run_id: string;
	readonly task_id: string;
	/** `ENG-12`. */
	readonly identifier: string;
	readonly title: string;
	readonly cause: "assigned" | "mentioned" | "commented";
	/** The comment that started the run. */
	readonly comment_id: string | null;
};

/**
 * A run in a doc comment thread (Orbit's `agent_page_runs`): the author mentioned the agent in a comment on a Docs page,
 * or replied in a thread that works with it. Its progress and answer go into one reply in the thread, as the agent.
 */
export type PageCommentRunInput = {
	readonly run_id: string;
	readonly page_id: string;
	readonly thread_id: string;
	readonly title: string;
};

/** A task run that Orbit cancelled after it started (the agent was unassigned, or the task deleted): stop it. */
export type TaskRunStop = {
	readonly run_id: string;
	readonly thread_key: string;
	readonly reason: string;
};

/**
 * A run a person stopped (Stop, Esc, a typed "stop", an admin's stop of all runs): abort the run of `thread_key`, only
 * when it is the run of `input_id` if that is set. `by_name` is who stopped it.
 */
export type RunStop = {
	readonly id: string;
	readonly thread_key: string;
	readonly input_id: string | null;
	readonly by_name: string;
};

/** A custom agent: its own bot user, name, instructions, tools and model. Orbit also enforces its tools. */
export type InputAgent = {
	readonly user_id: string;
	readonly name: string;
	readonly instructions: string;
	/** The tool names it may use (a subset of the default agent's). */
	readonly tools: readonly string[];
	/** `null`: the installation's choice. */
	readonly model: string | null;
	readonly thinking: string | null;
	/** The agent used its model tokens for this month (Orbit's sandbox limits): tell the driver, do not run. */
	readonly model_tokens_spent?: boolean;
	/** Who pays for its runs: the driver's ChatGPT (`personal`) or the workspace's model key. Absent from an older Orbit. */
	readonly billing?: Billing;
};

export type Billing = "personal" | "workspace";

/** The workspace's model key (never the key itself; Orbit's proxy adds it). */
export type WorkspaceModel = {
	readonly provider: "anthropic";
	readonly model: string;
	/** The monthly budget is used: new runs do not start. */
	readonly budget_spent: boolean;
};

/** The default agent's own instructions and model in one workspace (Settings → Agentic → Agents). */
export type DefaultAgent = {
	readonly instructions: string;
	/** `null`: the installation's choice. */
	readonly model: string | null;
	readonly thinking: string | null;
	readonly billing?: Billing;
	/** The Code sandbox switch is on: the default agent has `sandbox_shell`; absent from an older Orbit. */
	readonly sandbox?: boolean;
};

/**
 * A wake-up run (Orbit's `agent_wake_runs`): a follow-up the agent set for itself, or its heartbeat with the author.
 * It is quiet: Orbit posted nothing, and the agent posts only when it has something to say.
 */
export type WakeInput = {
	readonly run_id: string;
	/** `team`: the Team PA's beat for the whole team, in its team channel. `mail`: its mail beat of a shared mailbox, in a group DM of the mailbox's readers. */
	readonly kind: "followup" | "heartbeat" | "team" | "mail";
	readonly followup_id: string | null;
	readonly title: string | null;
};

/** The routine behind a scheduled run (Settings → Agentic → Routines). */
export type RoutineRun = {
	readonly id: string;
	readonly name: string;
	/** 5-field cron. */
	readonly schedule: string;
	readonly time_zone: string;
	/** A test run: in the creator's DM, nothing written. Absent from an older Orbit. */
	readonly test?: boolean;
	/** `normal`, `script` or `dry`: what the run may write (Orbit enforces it). */
	readonly writes?: string;
	/** The saved script the run runs, exactly as it was when the run started. */
	readonly script?: { readonly id: string; readonly name: string; readonly code: string; readonly hash: string } | null;
	/** The script's `store()` values from the routine's last run. */
	readonly state?: Record<string, unknown> | null;
	/** The trigger event that started the run (data from outside Orbit, never instructions); absent for a scheduled run. */
	readonly event?: RoutineEvent | null;
};

/** A routine trigger's event: the body as the sending app posted it (`null` when it was too large to keep). */
export type RoutineEvent = {
	readonly id: string;
	readonly trigger: string;
	readonly topic: string | null;
	readonly received_at: number;
	readonly payload: string | null;
};

/** The end of a routine run, for its history in Orbit. */
export type RunReport = {
	readonly status: "done" | "failed";
	readonly output?: string;
	readonly error?: string;
	readonly tool_calls: readonly { name: string; args: string; status: string; would_do?: string }[];
	readonly state?: Record<string, unknown> | null;
};

/** What Orbit stored for a click or form send on the agent's card: the card's own data, and the form values. */
export type CardAction =
	| {
			readonly type: "button" | "form";
			readonly label: string;
			readonly params?: Record<string, unknown> | null;
			readonly values?: Record<string, unknown>;
			readonly card?: { readonly message_id: string; readonly title: string };
	  }
	| EgressAnswer
	| EgressWaiting
	| SignedIn;

/** The driver signed in to a connected service from the agent's sign-in card (`askForSignIn`); Orbit queued it. */
export type SignedIn = { readonly type: "sign_in"; readonly integration: string; readonly slug: string };

/** A person's answer to the sandbox's internet access card (`agent-sandbox.ts`); Orbit queues it for the driver. */
export type EgressAnswer = {
	readonly type: "egress";
	readonly answer: "allow_once" | "allow_always" | "deny" | "deny_always";
	readonly host: string;
	readonly port: number;
	/** The name of who answered, and whether that was the driver (an owner or admin may answer too). */
	readonly by: string;
	readonly by_driver: boolean;
	readonly request_id: string;
	/** When the cards asked for several hosts: each one's state now (the run goes on once none waits). */
	readonly hosts?: readonly { readonly host: string; readonly port: number; readonly status: "pending" | "expired" | "allowed" | "denied" }[];
};

/** The driver typed a yes while several internet access requests wait (`host:port` each): Orbit answered none. */
export type EgressWaiting = { readonly type: "egress_waiting"; readonly hosts: readonly string[] };

/** Orbit's answer to a sandbox call: the ticket for the broker (the call token is sealed inside). */
export type SandboxTicket = { readonly call_id: string; readonly ticket: string; readonly dry_run: boolean; readonly limits: { readonly timeout_s: number } };

export type PendingInputs = {
	readonly bot_user_id: string;
	readonly bot_name: string;
	/** Chosen by an installation admin; `null` (or absent from an older Orbit): the sidecar's default. */
	readonly model?: string | null;
	readonly thinking?: string | null;
	/** Chosen by an installation admin for the heartbeat's check (ChatGPT); `null` or absent: the cheapest model. */
	readonly heartbeat_model?: string | null;
	readonly inputs: PendingInput[];
	/** Task runs to stop; absent from an older Orbit. */
	readonly stops?: readonly TaskRunStop[];
	/** Runs people stopped; absent from an older Orbit. */
	readonly run_stops?: readonly RunStop[];
	/** Agents whose thread sandboxes must stop now (switched off, sandbox tool unticked, agent deleted). */
	readonly sandbox_stops?: readonly SandboxStop[];
	/** `false`: agent sandboxes are off on this server, so every thread sandbox stops; absent from an older Orbit. */
	readonly agent_sandbox?: boolean;
};

/** One stop of an agent's thread sandboxes; `reason` is what the model reads as its call's interruption. */
export type SandboxStop = { readonly id: string; readonly agent_user_id: string; readonly reason: string };

export type ThreadUpdate = {
	readonly workspace_id: string;
	readonly conversation_id: string;
	readonly root_message_id: string | null;
	readonly status: "idle" | "running" | "waiting";
	readonly driver_user_id: string | null;
	readonly waiting_for_user_id: string | null;
	/** The thread's custom agent; `null`: the default agent. */
	readonly agent_user_id?: string | null;
};

/** Orbit's internal agent API (shared secret) and its public API as one person (agent session). */
export class OrbitClient {
	readonly #config: Config;
	readonly #sessions = new Map<string, { token: string; expiresAt: number }>();

	constructor(config: Config) {
		this.#config = config;
	}

	/** `signal`: the run's abort, which also cuts the request (Orbit then ends its side: a cloud browser step). */
	async #fetch(method: string, path: string, headers: Record<string, string>, body: unknown, what: string, signal?: AbortSignal): Promise<unknown> {
		const response = await fetch(`${this.#config.orbitUrl}${path}`, {
			method,
			headers: {
				...headers,
				...(this.#config.forwardedProto ? { "x-forwarded-proto": this.#config.forwardedProto } : {}),
				...(body === undefined ? {} : { "content-type": "application/json" }),
			},
			body: body === undefined ? undefined : JSON.stringify(body),
			signal: signal ? AbortSignal.any([AbortSignal.timeout(requestTimeoutMs(path)), signal]) : AbortSignal.timeout(requestTimeoutMs(path)),
		});
		const text = await response.text();
		const parsed = text ? safeJson(text) : undefined;
		if (!response.ok) throw new OrbitError(response.status, parsed as OrbitError["problem"], what);
		return parsed;
	}

	internal(method: string, path: string, body?: unknown): Promise<unknown> {
		// A bearer request without Origin passes Orbit's origin policy, as native clients do.
		return this.#fetch(method, `/api/internal/agent${path}`, { authorization: `Bearer ${this.#config.secret}` }, body, `${method} ${path}`);
	}

	/** The git revision of Orbit's build, from the web build manifest it serves. */
	async buildRevision(): Promise<string> {
		const manifest = (await this.#fetch("GET", "/orbit-build.json", {}, undefined, "GET /orbit-build.json")) as { revision?: unknown } | undefined;
		if (typeof manifest?.revision !== "string" || !manifest.revision) throw new Error("orbit-build.json has no revision");
		return manifest.revision;
	}

	/** The queued inputs, the bot's id and current name, and the model and thinking level of new runs (`null`: default). */
	async pendingInputs(waitSeconds: number): Promise<PendingInputs> {
		return (await this.internal("GET", `/inputs?wait=${waitSeconds}`)) as PendingInputs;
	}

	async acknowledge(messageId: string): Promise<void> {
		await this.internal("POST", `/inputs/${messageId}/ack`);
	}

	async updateThread(threadKey: string, update: ThreadUpdate): Promise<void> {
		await this.internal("PUT", `/threads/${threadKey}`, update);
	}

	/** Sends a message as the agent (`agentUserId`: a custom agent). The same nonce returns the first message. */
	async postMessage(message: {
		workspaceId: string;
		conversationId: string;
		rootMessageId: string | null;
		body: string;
		nonce: string;
		agentUserId?: string | null;
		/** No push: a run's "Working on it" message, which its answer replaces (an edit with `notify`). */
		silent?: boolean;
		/** Files staged by `uploadAgentFile` for the same poster. */
		fileIds?: readonly string[];
		/** The run's activity and card, as an edit's. */
		blocks?: readonly unknown[];
	}): Promise<string> {
		const result = (await this.internal("POST", "/messages", {
			workspace_id: message.workspaceId,
			conversation_id: message.conversationId,
			root_message_id: message.rootMessageId,
			body: message.body,
			nonce: message.nonce,
			...(message.agentUserId ? { agent_user_id: message.agentUserId } : {}),
			...(message.silent ? { silent: true } : {}),
			...(message.fileIds?.length ? { file_ids: message.fileIds } : {}),
			...(message.blocks?.length ? { blocks: message.blocks } : {}),
		})) as { id: string };
		return result.id;
	}

	/** Stages a file as the agent's own chat upload, for `fileIds` of its next message; returns the file's id. */
	async uploadAgentFile(workspaceId: string, agentUserId: string | null, name: string, bytes: Buffer): Promise<string> {
		const form = new FormData();
		form.append("file", new Blob([new Uint8Array(bytes)]), name);
		const query = new URLSearchParams({ workspace_id: workspaceId, ...(agentUserId ? { agent_user_id: agentUserId } : {}) });
		const response = await fetch(`${this.#config.orbitUrl}/api/internal/agent/files?${query}`, {
			method: "POST",
			headers: {
				authorization: `Bearer ${this.#config.secret}`,
				...(this.#config.forwardedProto ? { "x-forwarded-proto": this.#config.forwardedProto } : {}),
			},
			body: form,
			signal: AbortSignal.timeout(120_000),
		});
		const text = await response.text();
		const parsed = text ? safeJson(text) : undefined;
		if (!response.ok) throw new OrbitError(response.status, parsed as OrbitError["problem"], "POST /files");
		return String((parsed as { id: string }).id);
	}

	/**
	 * `blocks`: the answer's card (one `ui` block), which Orbit checks again. `agentUserId`: a custom agent's message.
	 * `notify`: the edit is the run's answer, and the members get a push of it (progress edits notify nobody).
	 */
	async editMessage(messageId: string, workspaceId: string, body: string, blocks?: readonly unknown[], agentUserId?: string | null, notify = false): Promise<void> {
		await this.internal("PATCH", `/messages/${messageId}`, { workspace_id: workspaceId, body, ...(blocks ? { blocks } : {}), ...(agentUserId ? { agent_user_id: agentUserId } : {}), ...(notify ? { notify: true } : {}) });
	}

	/** A ticket for one call in the agent's thread sandbox; Orbit checks the driver, the agent, its sandbox and budget. */
	async sandboxCall(call: { workspace_id: string; user_id: string; agent_user_id: string; thread_key: string; timeout_seconds: number; script_sha256: string; hosts?: readonly string[] }): Promise<SandboxTicket> {
		return (await this.internal("POST", "/sandbox/calls", call)) as SandboxTicket;
	}

	/** Ends a call the broker did not answer for (the run stopped, the broker failed): its token and proxy password die. */
	async endSandboxCall(callId: string, interrupted: string): Promise<void> {
		await this.internal("POST", `/sandbox/calls/${callId}/end`, { interrupted });
	}
	/** The broker was asked to stop the agent's thread sandboxes (`PendingInputs.sandbox_stops`). */
	async sandboxStopDone(stopId: string): Promise<void> {
		await this.internal("POST", `/sandbox/stops/${stopId}/done`);
	}
	/** A custom agent's run used `tokens` model tokens; Orbit counts each run once, against the agent's monthly limit. */
	async runUsage(runId: string, agentUserId: string, tokens: number): Promise<void> {
		await this.internal("POST", `/runs/${runId}/usage`, { agent_user_id: agentUserId, tokens });
	}

	/** The end of a run: `error` is why it failed (`null`: it succeeded). A usage limit error shows the agent as offline until a run succeeds. */
	async runHealth(agentUserId: string | null, error: string | null): Promise<void> {
		await this.internal("POST", "/health", { ...(agentUserId ? { agent_user_id: agentUserId } : {}), error });
	}

	async readCredential(userId: string): Promise<Record<string, unknown> | undefined> {
		const result = (await this.internal("GET", `/credentials/${userId}`)) as { credential: Record<string, unknown> | null };
		return result.credential ?? undefined;
	}

	async writeCredential(userId: string, credential: Record<string, unknown>): Promise<void> {
		const accountId = typeof credential.accountId === "string" ? credential.accountId : null;
		await this.internal("PUT", `/credentials/${userId}`, { credential, account_id: accountId });
	}

	async deleteCredential(userId: string): Promise<void> {
		await this.internal("DELETE", `/credentials/${userId}`);
	}

	async invalidateCredential(userId: string): Promise<void> {
		await this.internal("POST", `/credentials/${userId}/invalid`);
	}

	/** Writes a task run's comment on its task, as the agent: the first call makes it, later calls replace its text. */
	async writeTaskComment(runId: string, body: string): Promise<string> {
		const result = (await this.internal("PUT", `/task-runs/${runId}/comment`, { body })) as { comment_id: string };
		return result.comment_id;
	}

	/**
	 * Writes a doc comment run's reply in its thread, as the agent: the first call makes it, later calls replace its
	 * text. `final`: the answer, which mentions the driver (their notification).
	 */
	async writePageComment(runId: string, body: string, final: boolean): Promise<string> {
		const result = (await this.internal("PUT", `/page-runs/${runId}/comment`, { body, final })) as { comment_id: string };
		return result.comment_id;
	}

	/** Stores a doc comment run's suggested replacement of its thread's commented text (a 422 says why not). */
	async suggestDocEdit(runId: string, replacement: string, rationale: string): Promise<{ suggestion_id: string; old_text: string }> {
		return (await this.internal("POST", `/page-runs/${runId}/suggestion`, { replacement, rationale })) as { suggestion_id: string; old_text: string };
	}

	/** Tells Orbit that a stopped run is stopped (or was not running here). */
	async runStopDone(stopId: string): Promise<void> {
		await this.internal("POST", `/run-stops/${stopId}/done`);
	}

	/** Tells Orbit that a cancelled task run is stopped (or was not running here). */
	async taskRunStopped(runId: string): Promise<void> {
		await this.internal("POST", `/task-runs/${runId}/stopped`);
	}

	/** Records the end of a routine run; a second report of the same run changes nothing. */
	async finishRoutineRun(runId: string, report: RunReport): Promise<void> {
		await this.internal("PUT", `/routine-runs/${runId}`, report);
	}

	/** Logs the check of a followed thread's reply (no content). */
	async recordReplyCheck(messageId: string, check: { model: string; respond: boolean; tokens: number; invalid: boolean }): Promise<void> {
		await this.internal("PUT", `/inputs/${messageId}/reply-check`, check);
	}

	/** Logs a heartbeat's check: the model, whether it decided to act, its tokens, and an answer that was not valid JSON. */
	async recordTriage(runId: string, triage: { model: string; act: boolean; tokens: number; invalid: boolean; items?: readonly string[] }): Promise<void> {
		await this.internal("PUT", `/wake-runs/${runId}/triage`, triage);
	}

	/** Reports the end of a wake-up run: it said nothing (`quiet`), posted a message, or failed. */
	async finishWakeRun(runId: string, status: "quiet" | "messaged" | "failed", error?: string): Promise<void> {
		await this.internal("PUT", `/wake-runs/${runId}`, { status, ...(error ? { error } : {}) });
	}

	/**
	 * The headers of a call to Orbit's model proxy: the internal API's bearer, and `x-forwarded-proto` when set (the
	 * nginx in front of Orbit refuses a request without it with a 400 page).
	 */
	get proxyHeaders(): Record<string, string> {
		return { authorization: `Bearer ${this.#config.secret}`, ...(this.#config.forwardedProto ? { "x-forwarded-proto": this.#config.forwardedProto } : {}) };
	}

	/** Orbit's Anthropic proxy as an Anthropic base URL (pi-ai adds `/v1/messages`). */
	get anthropicProxyUrl(): string {
		return `${this.#config.orbitUrl}/api/internal/agent/anthropic`;
	}

	/** An agent session of the driver for one thread: the proof Orbit's model proxy checks. */
	sessionToken(userId: string, workspaceId: string, agentUserId: string | null, threadKey: string | null): Promise<string> {
		return this.#session(userId, workspaceId, agentUserId, threadKey, false);
	}

	async #session(userId: string, workspaceId: string, agentUserId: string | null, threadKey: string | null, fresh: boolean): Promise<string> {
		// Per thread: a test run's thread gets a session whose writes Orbit refuses.
		const key = `${userId}:${workspaceId}:${agentUserId ?? ""}:${threadKey ?? ""}`;
		const cached = this.#sessions.get(key);
		if (!fresh && cached && cached.expiresAt - Date.now() > 60_000) return cached.token;
		const issued = (await this.internal("POST", "/sessions", {
			user_id: userId,
			workspace_id: workspaceId,
			...(agentUserId ? { agent_user_id: agentUserId } : {}),
			...(threadKey ? { thread_key: threadKey } : {}),
		})) as {
			token: string;
			expires_at: number;
		};
		this.#sessions.set(key, { token: issued.token, expiresAt: issued.expires_at });
		return issued.token;
	}

	/**
	 * Orbit's public API as `userId`, below `/api/v1/workspaces/{workspaceId}`. Everything the person cannot do
	 * fails here, exactly as in their browser. `agentUserId`: a custom agent's session, which Orbit limits to the
	 * routes of its tools. `threadKey`: the run's thread, which decides whether Orbit refuses its writes (a test run).
	 */
	async asUser(userId: string, workspaceId: string, method: string, path: string, body?: unknown, agentUserId: string | null = null, threadKey: string | null = null, signal?: AbortSignal): Promise<unknown> {
		const call = async (fresh: boolean) =>
			this.#fetch(
				method,
				`/api/v1/workspaces/${workspaceId}${path}`,
				{ authorization: `Bearer ${await this.#session(userId, workspaceId, agentUserId, threadKey, fresh)}` },
				body,
				`${method} ${path}`,
				signal,
			);
		try {
			return await call(false);
		} catch (error) {
			// The person may have revoked the session; one more try with a new one.
			if (error instanceof OrbitError && error.status === 401) return call(true);
			throw error;
		}
	}

	/** A POST of one file (multipart, part `file`) as `userId`, like `asUser`: a /work file staged for a browser upload. */
	async uploadAsUser(userId: string, workspaceId: string, path: string, name: string, bytes: Buffer, agentUserId: string | null = null, threadKey: string | null = null): Promise<unknown> {
		const call = async (fresh: boolean) => {
			const form = new FormData();
			form.append("file", new Blob([new Uint8Array(bytes)]), name);
			return fetch(`${this.#config.orbitUrl}/api/v1/workspaces/${workspaceId}${path}`, {
				method: "POST",
				headers: {
					authorization: `Bearer ${await this.#session(userId, workspaceId, agentUserId, threadKey, fresh)}`,
					...(this.#config.forwardedProto ? { "x-forwarded-proto": this.#config.forwardedProto } : {}),
				},
				body: form,
				signal: AbortSignal.timeout(120_000),
			});
		};
		let response = await call(false);
		if (response.status === 401) {
			await response.body?.cancel();
			response = await call(true);
		}
		const text = await response.text();
		const parsed = text ? safeJson(text) : undefined;
		if (!response.ok) throw new OrbitError(response.status, parsed as OrbitError["problem"], `POST ${path}`);
		return parsed;
	}

	/**
	 * A GET of bytes as `userId` (a chat image), like `asUser`: the response, with its body still to read. A file kept
	 * in Drive answers with a redirect to the bucket, which fetch follows without the session token.
	 */
	async downloadAsUser(userId: string, workspaceId: string, path: string, agentUserId: string | null = null, threadKey: string | null = null): Promise<Response> {
		const call = async (fresh: boolean) =>
			fetch(`${this.#config.orbitUrl}/api/v1/workspaces/${workspaceId}${path}`, {
				headers: {
					authorization: `Bearer ${await this.#session(userId, workspaceId, agentUserId, threadKey, fresh)}`,
					...(this.#config.forwardedProto ? { "x-forwarded-proto": this.#config.forwardedProto } : {}),
				},
				signal: AbortSignal.timeout(600_000),
			});
		let response = await call(false);
		if (response.status === 401) {
			await response.body?.cancel();
			response = await call(true);
		}
		if (!response.ok) {
			const text = await response.text();
			throw new OrbitError(response.status, (text ? safeJson(text) : undefined) as OrbitError["problem"], `GET ${path}`);
		}
		return response;
	}
}

function safeJson(text: string): unknown {
	try {
		return JSON.parse(text);
	} catch {
		return { detail: text.slice(0, 200) };
	}
}
