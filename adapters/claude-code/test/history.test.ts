import assert from "node:assert/strict";
import { test } from "node:test";
import { chunks, historyEvents, type Row } from "../hooks/history.ts";
import { MAX_ARGUMENTS, MAX_OUTPUT, args, output, pieces, textOf, typed } from "../hooks/text.ts";

const user = (uuid: string, text: string): Row => ({ role: "user", text, uuid });
const agent = (uuid: string, text: string, toolUses: Row["toolUses"] = []): Row => ({ role: "assistant", text, uuid, toolUses });

test("historique", () => {
	const events = historyEvents([
		user("1", "<command-name>/clear</command-name><command-args></command-args>"),
		user("2", "bonjour"),
		agent("3", "Je lance."),
		agent("4", "", [
			{ tool_use_id: "a", tool: "Bash", input: { command: "ls" }, text: "fichier" },
			{ tool_use_id: "b", tool: "Bash", input: {}, text: "non", isError: true },
			{ tool_use_id: "c", tool: "Bash" },
		]),
		user("5", ""),
		user("6", "[Request interrupted by user]"),
		user("7", "<command-name>/revue</command-name><command-args>main</command-args>"),
		agent("8", "Vu."),
	]);
	assert.ok(events.every((e) => e.key));
	assert.deepEqual(
		events.filter((e) => e.kind.endsWith("_ended")).map((e) => (e.tool_call ? `${e.tool_call.id} ${e.tool_call.status} ${e.tool_call.output ?? ""}` : `${e.role} ${(e.content?.[0] as { text: string } | undefined)?.text}`)),
		["user bonjour", "agent Je lance.", "a completed fichier", "b failed non", "c failed ", "user /revue main", "agent Vu."],
	);
});

test("découpage", () => {
	const events = historyEvents(Array.from({ length: 10 }, (_, i) => user(`u${i}`, "x".repeat(100))));
	const parts = chunks(events, 600);
	assert.deepEqual(parts.flat(), events);
	assert.ok(parts.length > 5 && parts.every((p) => p.length > 0));
	assert.equal(chunks(events, 10).length, events.length, "un événement trop grand part seul");
	assert.deepEqual(chunks([]), []);
});

test("morceaux", () => {
	assert.deepEqual(pieces("ab😀cd", 3), ["ab", "😀c", "d"]);
	assert.deepEqual(pieces("abc", 3), ["abc"]);
	assert.deepEqual(pieces("", 3), []);
});

test("textes", () => {
	assert.equal(textOf([{ type: "text", text: "a" }, { type: "image" }, { type: "autre" }]), "a\n[image]");
	assert.deepEqual(typed("<b>gras</b>"), { text: "<b>gras</b>", command: false });
	assert.equal(typed("<local-command-stdout>x</local-command-stdout>"), undefined);
	assert.deepEqual(typed("parle de <command-name>x</command-name>"), { text: "parle de <command-name>x</command-name>", command: false });
	assert.deepEqual(typed("<command-message>r</command-message>\n<command-name>/r</command-name>"), { text: "/r", command: true });
	assert.equal(output("x".repeat(MAX_OUTPUT + 1)).truncated, true);
	assert.deepEqual(args({ a: "x".repeat(MAX_ARGUMENTS) }), { truncated: true });
	assert.deepEqual(args(undefined), {});
});
