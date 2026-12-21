import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { DeltaCoalescer } from "../src/coalesce.ts";
import type { Event } from "../src/protocol.ts";

const delta = (text: string, message_id = "m1", part: "text" | "thought" = "text"): Event => ({ kind: "message_delta", message_id, part, text });

describe("DeltaCoalescer", () => {
	it("regroupe les fragments d'un même message sans changer l'ordre", () => {
		const out: Event[] = [];
		const c = new DeltaCoalescer((ev) => out.push(ev), 10_000);
		c.push(delta("Bon"));
		c.push(delta("jour"));
		c.push(delta(" pensée", "m1", "thought"));
		c.push(delta("x", "m2"));
		c.push({ kind: "message_ended", message_id: "m2" });
		c.push(delta("y", "m2"));
		c.flush();
		assert.deepEqual(
			out.map((e) => `${e.kind}:${e.message_id ?? ""}:${e.text ?? ""}`),
			["message_delta:m1:Bonjour", "message_delta:m1: pensée", "message_delta:m2:x", "message_ended:m2:", "message_delta:m2:y"],
		);
	});

	it("fait partir le fragment en attente après la fenêtre", async () => {
		const out: Event[] = [];
		const c = new DeltaCoalescer((ev) => out.push(ev), 10);
		c.push(delta("a"));
		assert.equal(out.length, 0);
		await new Promise((r) => setTimeout(r, 40));
		assert.deepEqual(out, [delta("a")]);
	});

	it("ne garde rien avec une fenêtre nulle", () => {
		const out: Event[] = [];
		const c = new DeltaCoalescer((ev) => out.push(ev), 0);
		c.push(delta("a"));
		assert.equal(out.length, 1);
	});
});
