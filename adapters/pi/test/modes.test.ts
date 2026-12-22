import assert from "node:assert/strict";
import { test } from "node:test";
import { followed } from "../src/modes.ts";

test("seul un Pi ouvert dans un terminal est suivi par défaut", () => {
	assert.equal(followed("tui", {}), true);
	for (const mode of ["rpc", "json", "print", undefined]) assert.equal(followed(mode, {}), false, String(mode));
});

test("TESKATL_HEADLESS=1 suit aussi les autres modes", () => {
	for (const mode of ["tui", "rpc", "json", "print"]) assert.equal(followed(mode, { TESKATL_HEADLESS: "1" }), true, mode);
	assert.equal(followed("json", { TESKATL_HEADLESS: "0" }), false);
});
