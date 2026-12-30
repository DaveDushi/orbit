// Real model calls of a workspace agent, as the sidecar makes them: WorkspaceModels sends pi-ai's requests through
// Orbit's Anthropic proxy with the run's agent session. Started by server/internal/agent/sonnet56_eval_test.go
// (tag eval), which gives the proxy URL, the sidecar secret and the session; it prints one line per call.
import type { ThinkingLevel } from "@earendil-works/pi-ai";
import { WorkspaceModels } from "../../src/models.ts";
import type { OrbitClient } from "../../src/orbit.ts";

const env = (name: string): string => process.env[name] ?? (console.error(`${name} is missing`), process.exit(2));
const orbitUrl = env("EVAL_ORBIT_URL");
const secret = env("EVAL_SECRET");
const session = env("EVAL_SESSION");
const modelId = env("EVAL_MODEL");

const orbit = {
	sessionToken: async () => session,
	anthropicProxyUrl: `${orbitUrl}/api/internal/agent/anthropic`,
	proxyHeaders: { authorization: `Bearer ${secret}` },
} as unknown as OrbitClient;
const models = new WorkspaceModels(orbit).of({ userId: "eval", workspace: { workspaceId: "eval", agentUserId: null, threadKey: null } } as never);
const model = models.getModel("anthropic", modelId);
if (!model) throw new Error(`pi-ai has no model ${modelId}`);

const tool = {
	name: "get_weather",
	description: "The weather in a city.",
	parameters: { type: "object", properties: { city: { type: "string" } }, required: ["city"], additionalProperties: false },
};
let failed = 0;
// The levels an agent card can choose (config.ts THINKING; no "off"), and none (the model's default).
for (const reasoning of [undefined, "minimal", "low", "high"] as (ThinkingLevel | undefined)[]) {
	for (const withTool of [false, true]) {
		const now = Date.now();
		const message = await models.completeSimple(
			model,
			{
				systemPrompt: "You are a terse assistant.",
				messages: [{ role: "user", content: [{ type: "text", text: withTool ? "What is the weather in Paris? Use the tool." : "Say OK." }], timestamp: now }],
				...(withTool ? { tools: [tool as never] } : {}),
			},
			{ reasoning, maxTokens: 400, cacheRetention: "none" },
		);
		const parts = message.content.map((part) => part.type).join(",");
		const ok = message.stopReason !== "error" && message.stopReason !== "aborted" && (!withTool || parts.includes("toolCall"));
		if (!ok) failed++;
		console.log(`${ok ? "ok  " : "FAIL"} ${modelId} thinking=${reasoning ?? "default"} tool=${withTool} stop=${message.stopReason} parts=${parts} tokens=${message.usage?.input ?? 0}/${message.usage?.output ?? 0}${message.errorMessage ? ` error=${message.errorMessage.slice(0, 200)}` : ""}`);
	}
}
process.exit(failed ? 1 : 0);
