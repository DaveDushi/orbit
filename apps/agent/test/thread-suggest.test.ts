import assert from "node:assert/strict";
import { test } from "node:test";

import { mockSuggest, parseSuggest, suggestContext } from "../src/thread-suggest.ts";

const candidates = [
	{ id: "a", author: "Eve", body: "I can fix the build after lunch" },
	{ id: "b", author: "Bob", body: "Who wants pizza?" },
];

test("parseSuggest keeps only candidate ids and refuses other answers", () => {
	assert.deepEqual(parseSuggest('{"ids": ["a", "root", "a"]}', candidates), ["a"]);
	assert.deepEqual(parseSuggest('```json\n{"ids": []}\n```', candidates), []);
	assert.equal(parseSuggest("a and b", candidates), null);
	assert.equal(parseSuggest('{"ids": "a"}', candidates), null);
});

test("suggestContext gives the thread and the candidates with their ids", () => {
	const text = suggestContext({ thread: [{ author: "Scott", body: "The build is broken" }], candidates });
	assert.match(text, /- Scott: The build is broken/);
	assert.match(text, /- \[a\] Eve: I can fix the build after lunch/);
});

test("the mock check suggests candidates that share a topic word", () => {
	assert.deepEqual(mockSuggest({ thread: [{ author: "Scott", body: "The build is broken" }], candidates }), ["a"]);
});
