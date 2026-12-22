import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { MAX_TIMEOUT_MS, isDestructive, loadPolicy, needsApproval, SEND_TOOL } from "../src/policy.ts";

describe("politique d'approbation", () => {
	it("vaut destructive par défaut, sans échéance", () => {
		const p = loadPolicy({});
		assert.equal(p.mode, "destructive");
		assert.equal(p.timeoutMs, undefined);
	});

	it("lit la politique et l'échéance", () => {
		const p = loadPolicy({ TESKATL_APPROVALS: "Always", TESKATL_APPROVAL_TIMEOUT: "1.5", TESKATL_SAFE_TOOLS: "bash, x" });
		assert.equal(p.mode, "always");
		assert.equal(p.timeoutMs, 1500);
		assert.deepEqual([...p.safe], ["bash", "x"]);
	});

	it("ne devient jamais plus permissive sur une valeur invalide", () => {
		const warnings: string[] = [];
		const p = loadPolicy({ TESKATL_APPROVALS: "jamais", TESKATL_APPROVAL_TIMEOUT: "-3" }, (w) => warnings.push(w));
		assert.equal(p.mode, "destructive");
		assert.equal(p.timeoutMs, undefined);
		assert.equal(warnings.length, 2);
	});

	it("plafonne une échéance trop longue pour un minuteur", () => {
		const warnings: string[] = [];
		const p = loadPolicy({ TESKATL_APPROVAL_TIMEOUT: "3000000" }, (w) => warnings.push(w));
		assert.equal(p.timeoutMs, MAX_TIMEOUT_MS);
		assert.ok(MAX_TIMEOUT_MS <= 2 ** 31 - 1);
		assert.equal(warnings.length, 1);
		assert.equal(loadPolicy({ TESKATL_APPROVAL_TIMEOUT: "1e400" }).timeoutMs, undefined);
	});

	it("applique la règle des outils destructeurs dans l'ordre documenté", () => {
		const p = loadPolicy({ TESKATL_SAFE_TOOLS: "bash", TESKATL_DESTRUCTIVE_TOOLS: "read" });
		// 1 et 2 : listes configurées.
		assert.equal(isDestructive(p, "bash"), false);
		assert.equal(isDestructive(p, "read", { readOnlyHint: true }), true);
		const d = loadPolicy({});
		// 3 : annotations.
		assert.equal(isDestructive(d, "mcp_q", { readOnlyHint: true }), false);
		assert.equal(isDestructive(d, "mcp_add", { readOnlyHint: false, destructiveHint: false }), false);
		assert.equal(isDestructive(d, "mcp_del", { destructiveHint: true }), true);
		assert.equal(isDestructive(d, "mcp_x", { readOnlyHint: false }), true);
		assert.equal(isDestructive(d, "ls", { readOnlyHint: false }), true);
		// 4 : outils de Pi en lecture seule.
		for (const t of ["read", "grep", "find", "ls"]) assert.equal(isDestructive(d, t), false, t);
		// 5 : le reste, inconnu compris.
		for (const t of ["bash", "powershell", "edit", "write", "outil_inconnu"]) assert.equal(isDestructive(d, t), true, t);
		assert.equal(isDestructive(d, "read", {}), false);
	});

	it("suit le mode", () => {
		assert.equal(needsApproval(loadPolicy({ TESKATL_APPROVALS: "never" }), "bash"), false);
		assert.equal(needsApproval(loadPolicy({ TESKATL_APPROVALS: "always" }), "read"), true);
		assert.equal(needsApproval(loadPolicy({}), "read"), false);
		assert.equal(needsApproval(loadPolicy({}), "bash"), true);
	});

	it("tient l'envoi au téléphone pour sûr dans le répertoire de travail seulement", () => {
		const d = loadPolicy({});
		// Sans annotation : la liste par défaut le classe sûr.
		assert.equal(isDestructive(d, SEND_TOOL), false);
		assert.equal(needsApproval(d, SEND_TOOL, { destructiveHint: undefined }), false);
		assert.equal(needsApproval(d, SEND_TOOL, undefined, { escapesCwd: false }), false);
		// Hors du répertoire de travail (TESKATL_SEND_ANYWHERE=1) : toujours
		// une décision, sauf politique never.
		assert.equal(needsApproval(d, SEND_TOOL, undefined, { escapesCwd: true }), true);
		assert.equal(needsApproval(loadPolicy({ TESKATL_SAFE_TOOLS: SEND_TOOL }), SEND_TOOL, undefined, { escapesCwd: true }), true);
		assert.equal(needsApproval(loadPolicy({ TESKATL_APPROVALS: "always" }), SEND_TOOL, undefined, { escapesCwd: false }), true);
		assert.equal(needsApproval(loadPolicy({ TESKATL_APPROVALS: "never" }), SEND_TOOL, undefined, { escapesCwd: true }), false);
		// Réglable comme les autres.
		assert.equal(isDestructive(loadPolicy({ TESKATL_DESTRUCTIVE_TOOLS: SEND_TOOL }), SEND_TOOL), true);
	});
});
