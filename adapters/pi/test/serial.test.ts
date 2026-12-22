import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { Serial } from "../src/serial.ts";

describe("Serial", () => {
	it("garde l'ordre et continue après un échec", async () => {
		const done: string[] = [];
		const errors: string[] = [];
		const s = new Serial((err) => {
			errors.push(String(err));
			throw new Error("signalement en échec");
		});
		void s.run(async () => {
			await new Promise((r) => setTimeout(r, 10));
			done.push("a");
		});
		void s.run(async () => {
			throw new Error("b");
		});
		await s.run(async () => {
			done.push("c");
		});
		assert.deepEqual(done, ["a", "c"]);
		assert.deepEqual(errors, ["Error: b"]);
	});
});
