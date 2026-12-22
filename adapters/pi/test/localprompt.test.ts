import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { localPrompt } from "../src/localprompt.ts";
import { obsoleteWarning } from "../src/obsolete.ts";

describe("dialogues du terminal", () => {
	it("garde la première ligne du titre, sans séquences de terminal", () => {
		assert.deepEqual(localPrompt("select", "\u001b[1mLequel ?\u001b[0m\nsuite"), { kind: "select", title: "Lequel ?" });
		assert.deepEqual(localPrompt("editor", " \n "), { kind: "input" });
		assert.deepEqual(localPrompt("custom"), { kind: "other" });
	});

	it("borne le titre", () => {
		assert.equal(localPrompt("confirm", "x".repeat(5000)).title?.length, 201);
	});
});

describe("réglages d'approbation retirés", () => {
	it("prévient quand l'un d'eux est encore posé", () => {
		assert.equal(obsoleteWarning({ TESKATL_SOCKET: "/x", TESKATL_APPROVALS: "" }), undefined);
		assert.match(obsoleteWarning({ TESKATL_APPROVALS: "always", TESKATL_SAFE_TOOLS: "bash" }) ?? "", /TESKATL_APPROVALS, TESKATL_SAFE_TOOLS sans effet/);
		assert.match(obsoleteWarning({ TESKATL_SEND_ANYWHERE: "1" }) ?? "", /TESKATL_SEND_CWD_ONLY/);
	});
});
