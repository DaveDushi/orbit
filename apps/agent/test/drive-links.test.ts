import assert from "node:assert/strict";
import { test } from "node:test";

import { orbitExtension, ORBIT_TOOLS } from "../src/tools.ts";
import type { OrbitClient } from "../src/orbit.ts";

/** Runs a tool against a fake Orbit: the calls go through `asUser` as the driver. */
function harness(answer: (method: string, path: string, body: unknown) => unknown) {
	const calls: { userId: string; method: string; path: string; body: unknown }[] = [];
	const orbit = {
		asUser: async (userId: string, _workspaceId: string, method: string, path: string, body?: unknown) => {
			calls.push({ userId, method, path, body });
			return answer(method, path, body);
		},
	} as unknown as OrbitClient;
	orbitExtension({ orbit, publicUrl: "https://orbit.test", maxToolCalls: 10, botUserId: () => undefined });
	const api = {
		conversationId: "c1",
		callId: "call-1",
		snapshot: async () => ({ driverId: "ann", driverName: "Ann", workspaceId: "w1", conversationId: "c1", toolCalls: 0 }),
		commit: async () => undefined,
	};
	const run = (name: string, args: unknown) => {
		const tool = ORBIT_TOOLS.find((candidate) => candidate.name === name) as unknown as { execute(args: unknown, api: unknown, context: unknown): Promise<{ output: { text: string }[]; isError?: boolean }> };
		return tool.execute(args, api, {});
	};
	return { calls, run };
}

/** The JSON inside a tool's data block. */
const data = (text: string): any => JSON.parse(text.slice(text.indexOf("\n") + 1, text.lastIndexOf("\n")));

const pricing = { node_id: "n1", kind: "file", name: "Pricing.xlsx", accessible: true, folder_path: "Sales", linked_at: "2026-12-18T00:00:00Z", node: { id: "n1", parent_id: "f1", kind: "file", name: "Pricing.xlsx", size: 2048, mime: "application/vnd.ms-excel" } };
const hidden = { node_id: "n2", kind: "folder", name: "Uploads", accessible: false, folder_path: null, node: null, linked_at: "2026-12-18T00:00:00Z" };

test("the Drive link tools call Orbit as the driver and show no more than the driver may see", async () => {
	const { calls, run } = harness((method, path) => {
		if (method === "POST") return pricing;
		if (path === "/tasks/t1/drive-links") return [pricing, hidden];
		return undefined;
	});
	const linked = await run("link_drive_item_to_task", { task_id: "t1", node_id: "n1" });
	assert.equal(linked.isError, undefined);
	assert.deepEqual(data(linked.output[0].text), { task_id: "t1", id: "n1", kind: "file", name: "Pricing.xlsx", folder: "Sales", size: 2048, mime: "application/vnd.ms-excel", url: "https://orbit.test/drive/f1" });
	const listed = data((await run("list_task_drive_items", { task_id: "t1" })).output[0].text);
	assert.deepEqual(listed.items[1], { id: "n2", kind: "folder", name: "Uploads", accessible: false, note: "The driver has no Drive access to this item." });
	const unlinked = await run("unlink_drive_item_from_task", { task_id: "t1", node_id: "n1" });
	assert.equal(unlinked.isError, undefined);
	assert.deepEqual(
		calls.map((call) => [call.userId, call.method, call.path, call.body]),
		[
			["ann", "POST", "/tasks/t1/drive-links", { node_id: "n1" }],
			["ann", "GET", "/tasks/t1/drive-links", undefined],
			["ann", "DELETE", "/tasks/t1/drive-links/n1", undefined],
		],
	);
});
