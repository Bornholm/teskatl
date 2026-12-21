import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { PromptHandler, deliverAs, toPiContent, type PiDeliverAs, type PiUserContent } from "../src/prompts.ts";
import type { CommandAck, Prompt } from "../src/protocol.ts";
import { Translator } from "../src/translate.ts";

function setup(opts: { throws?: boolean; timeoutMs?: number } = {}) {
	const acks: CommandAck[] = [];
	const sent: { content: PiUserContent; deliverAs: PiDeliverAs }[] = [];
	const tr = new Translator();
	const h = new PromptHandler({
		sendAck: (a) => acks.push(a),
		agent: {
			sendUserMessage(content, options) {
				if (opts.throws) throw new Error("agent occupé");
				sent.push({ content, deliverAs: options.deliverAs });
			},
		},
		translator: tr,
		timeoutMs: opts.timeoutMs ?? 1000,
	});
	return { h, acks, sent, tr };
}

const prompt = (text: string, delivery?: Prompt["delivery"]): Prompt => ({
	type: "prompt",
	command_id: "c1",
	content: [{ type: "text", text }],
	delivery,
});

describe("PromptHandler", () => {
	it("injecte puis accepte à la prise en compte par l'agent", () => {
		const { h, acks, sent } = setup();
		h.handle(prompt("bonjour\nsur deux lignes"));
		assert.deepEqual(sent, [{ content: "bonjour\nsur deux lignes", deliverAs: "followUp" }]);
		assert.equal(acks.length, 0);
		h.onInput("autre chose", "extension");
		h.onInput("bonjour\nsur deux lignes", "interactive");
		assert.equal(acks.length, 0);
		h.onInput("bonjour\nsur deux lignes", "extension");
		assert.deepEqual(acks, [{ type: "command_ack", command_id: "c1", status: "accepted" }]);
		h.dispose();
	});

	it("rejette une instruction vide sans l'injecter", () => {
		const { h, acks, sent } = setup();
		h.handle(prompt("   "));
		assert.equal(sent.length, 0);
		assert.equal(acks[0].status, "rejected");
		assert.equal(acks[0].code, "bad_request");
	});

	it("rejette si l'agent refuse", () => {
		const { h, acks } = setup({ throws: true });
		h.handle(prompt("x"));
		assert.equal(acks[0].status, "rejected");
		assert.equal(acks[0].code, "agent_rejected");
		assert.match(acks[0].message ?? "", /occupé/);
	});

	it("rejette faute de confirmation", async () => {
		const { h, acks, tr } = setup({ timeoutMs: 20 });
		h.handle(prompt("x"));
		await new Promise((r) => setTimeout(r, 60));
		assert.equal(acks[0].code, "not_confirmed");
		// La commande oubliée n'est plus reliée à un message.
		const [, ev] = tr.messageStart({ role: "user", content: "x" });
		assert.deepEqual(ev.origin, { kind: "local_ui" });
	});

	it("relie au message une confirmation arrivée après l'expiration", async () => {
		const { h, acks, tr } = setup({ timeoutMs: 20 });
		h.handle(prompt("tardive"));
		await new Promise((r) => setTimeout(r, 60));
		assert.equal(acks.length, 1);
		assert.equal(acks[0].code, "not_confirmed");
		assert.match(acks[0].message ?? "", /résultat inconnu/);
		// Pi confirme enfin : pas de second accusé, le démon a déjà tranché,
		// mais le message est relié à sa commande pour que le client
		// réconcilie le résultat inconnu.
		h.onInput("tardive", "extension");
		assert.equal(acks.length, 1);
		const [, ev] = tr.messageStart({ role: "user", content: "tardive" });
		assert.deepEqual(ev.origin, { kind: "client", command_id: "c1" });
		// Une seule fois.
		h.onInput("tardive", "extension");
		const again = tr.messageStart({ role: "user", content: "tardive" }).find((e) => e.kind === "message_started");
		assert.deepEqual(again?.origin, { kind: "local_ui" });
	});

	it("passe les images à l'agent", () => {
		const { h, sent } = setup();
		h.handle({
			type: "prompt",
			command_id: "c2",
			content: [
				{ type: "text", text: "regarde" },
				{ type: "image", data: "AA==", mime_type: "image/png" },
			],
			delivery: "steer",
		});
		assert.deepEqual(sent[0], {
			content: [
				{ type: "text", text: "regarde" },
				{ type: "image", data: "AA==", mimeType: "image/png" },
			],
			deliverAs: "steer",
		});
		h.dispose();
	});

	it("choisit le mode de livraison", () => {
		assert.equal(deliverAs("steer"), "steer");
		assert.equal(deliverAs("follow_up"), "followUp");
		assert.equal(deliverAs("standard"), "followUp");
		assert.equal(deliverAs(undefined), "followUp");
		assert.equal(toPiContent({ type: "prompt", command_id: "x", content: [{ type: "video" }] }), undefined);
	});
});
