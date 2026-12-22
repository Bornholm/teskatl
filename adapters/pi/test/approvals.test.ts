import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { ApprovalManager, type ConfirmFn } from "../src/approvals.ts";
import type { ApprovalRequest, ApprovalResult, CommandAck } from "../src/protocol.ts";

function setup(connected = true) {
	const sent: (ApprovalRequest | ApprovalResult)[] = [];
	const acks: CommandAck[] = [];
	let n = 0;
	const m = new ApprovalManager({
		send: (msg) => sent.push(msg),
		sendAck: (a) => acks.push(a),
		connected: () => connected,
		newId: () => `${++n}`,
	});
	return { m, sent, acks };
}

/** Dialogue local piloté par le test ; se ferme (faux) quand le signal tombe. */
function dialog() {
	const d: { answer?: (ok: boolean) => void; closed: boolean; confirm: ConfirmFn } = {
		closed: false,
		confirm: (_t, _m, signal) =>
			new Promise<boolean>((resolve) => {
				d.answer = resolve;
				signal.addEventListener("abort", () => {
					d.closed = true;
					resolve(false);
				});
			}),
	};
	return d;
}

const call = { toolCall: { id: "call-1", name: "bash", arguments: { command: "rm -r x" } }, turnId: "t1" };
const results = (sent: (ApprovalRequest | ApprovalResult)[]) => sent.filter((s) => s.type === "approval_result") as ApprovalResult[];

describe("ApprovalManager", () => {
	it("envoie la demande et applique une décision du clavier", async () => {
		const { m, sent } = setup();
		const d = dialog();
		const p = m.request(call, { confirm: d.confirm });
		const req = sent[0] as ApprovalRequest;
		assert.equal(req.type, "approval_request");
		assert.equal(req.approval.id, "ap-1");
		assert.equal(req.approval.source, "policy");
		assert.equal(req.approval.turn_id, "t1");
		assert.equal(req.approval.deadline, undefined);
		d.answer?.(false);
		const res = await p;
		assert.deepEqual(res, { outcome: "denied", decided_by: { kind: "local_ui" } });
		assert.deepEqual(results(sent).map((r) => r.resolution), [res]);
		assert.equal(m.size, 0);
	});

	it("ferme le dialogue après une décision d'un client, sans la prendre pour une décision", async () => {
		const { m, sent, acks } = setup();
		const d = dialog();
		const p = m.request(call, { confirm: d.confirm });
		m.onReply({ type: "approval_reply", command_id: "c1", approval_id: "ap-1", decision: "accept", origin: { kind: "client", client: "tel" } });
		const res = await p;
		assert.equal(res.outcome, "accepted");
		assert.deepEqual(res.decided_by, { kind: "client", client: "tel", command_id: "c1" });
		assert.equal(d.closed, true);
		await new Promise((r) => setImmediate(r));
		assert.equal(results(sent).length, 1, "une seule issue");
		assert.equal(acks.length, 0);
		// Décision tardive : rejetée avec l'issue.
		m.onReply({ type: "approval_reply", command_id: "c2", approval_id: "ap-1", decision: "deny" });
		assert.equal(acks[0].code, "approval_resolved");
		assert.deepEqual(acks[0].resolution, res);
	});

	it("n'applique qu'une décision, quel que soit l'ordre des courses", async () => {
		for (let i = 0; i < 50; i++) {
			const { m, sent, acks } = setup();
			const d = dialog();
			const p = m.request(call, { confirm: d.confirm, timeoutMs: 1 + (i % 3) });
			const reply = () => m.onReply({ type: "approval_reply", command_id: "c", approval_id: "ap-1", decision: "accept" });
			if (i % 2) {
				d.answer?.(false);
				reply();
			} else {
				reply();
				d.answer?.(false);
			}
			const res = await p;
			await new Promise((r) => setTimeout(r, 5));
			assert.equal(results(sent).length, 1);
			assert.deepEqual(results(sent)[0].resolution, res);
			// La décision du client n'est accusée en rejet que si elle a perdu.
			assert.equal(acks.length, res.decided_by.kind === "client" ? 0 : 1);
		}
	});

	it("expire en refus à l'échéance", async () => {
		const { m, sent } = setup();
		const d = dialog();
		const res = await m.request(call, { confirm: d.confirm, timeoutMs: 10 });
		assert.deepEqual(res, { outcome: "expired", decided_by: { kind: "expiry" } });
		assert.ok((sent[0] as ApprovalRequest).approval.deadline);
		assert.equal(d.closed, true);
	});

	it("s'annule à l'interruption du tour", async () => {
		const { m } = setup();
		const ac = new AbortController();
		const p = m.request(call, { confirm: dialog().confirm, signal: ac.signal });
		ac.abort();
		const res = await p;
		assert.equal(res.outcome, "cancelled");
		assert.equal(res.decided_by.kind, "cancellation");
	});

	it("sans interface locale, attend un client si le démon est là", async () => {
		const { m } = setup(true);
		const p = m.request(call);
		await new Promise((r) => setTimeout(r, 5));
		assert.equal(m.size, 1);
		m.onReply({ type: "approval_reply", command_id: "c", approval_id: "ap-1", decision: "deny" });
		assert.equal((await p).outcome, "denied");
	});

	it("sans interface locale ni démon, refuse aussitôt", async () => {
		const { m } = setup(false);
		const res = await m.request(call);
		assert.equal(res.outcome, "cancelled");
	});

	it("démon absent, le dialogue local décide seul", async () => {
		const { m } = setup(false);
		const d = dialog();
		const p = m.request(call, { confirm: d.confirm });
		d.answer?.(true);
		assert.equal((await p).outcome, "accepted");
	});

	it("rejette une décision invalide ou inconnue", () => {
		const { m, acks } = setup();
		m.request(call, { confirm: dialog().confirm });
		m.onReply({ type: "approval_reply", command_id: "c1", approval_id: "ap-1", decision: "oui" as "accept" });
		m.onReply({ type: "approval_reply", command_id: "c2", approval_id: "ap-9", decision: "accept" });
		assert.deepEqual(acks.map((a) => a.code), ["bad_request", "unknown_approval"]);
		assert.equal(m.size, 1);
		m.cancelAll("fin");
		assert.equal(m.size, 0);
	});
});

describe("messages d'approbation", () => {
	it("suivent le contrat (relu côté Go par contract_test.go)", async () => {
		const { readFileSync, writeFileSync } = await import("node:fs");
		const { m, sent, acks } = setup();
		const d = dialog();
		const p = m.request(call, { confirm: d.confirm, timeoutMs: 60_000 });
		m.onReply({ type: "approval_reply", command_id: "c1", approval_id: "ap-1", decision: "deny", origin: { kind: "client", client: "tel" } });
		await p;
		m.onReply({ type: "approval_reply", command_id: "c2", approval_id: "ap-1", decision: "accept" });
		const req = sent[0] as ApprovalRequest;
		req.approval.deadline = "2026-12-21T10:05:00.000Z"; // stable
		const messages = [...sent, ...acks];
		const fixture = new URL("./testdata/approvals.messages.json", import.meta.url);
		if (process.env.UPDATE_GOLDEN === "1") writeFileSync(fixture, JSON.stringify(messages, null, 2) + "\n");
		assert.deepEqual(messages, JSON.parse(readFileSync(fixture, "utf8")));
	});
});
