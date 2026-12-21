import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { describe, it } from "node:test";
import type { Event } from "../src/protocol.ts";
import { MAX_OUTPUT, Translator, toContent, toolOutput } from "../src/translate.ts";

// Une séquence d'événements de Pi pour un tour : instruction injectée,
// réflexion, appel d'outil, réponse en flux, fin de tour.
export function scriptedTurn(tr: Translator): Event[] {
	const out: Event[] = [];
	tr.expect("cmd-1", "Liste les fichiers");
	const user = { role: "user", content: [{ type: "text", text: "Liste les fichiers" }] };
	out.push(...tr.agentStart());
	out.push(...tr.messageStart(user));
	out.push(...tr.messageEnd(user));
	const a1 = { role: "assistant", content: [] as unknown[] };
	out.push(...tr.messageStart(a1 as never));
	// Pi peut passer un objet différent à chaque mise à jour.
	out.push(...tr.messageUpdate({ role: "assistant" }, { type: "thinking_delta", delta: "Je regarde." }));
	out.push(...tr.messageUpdate({ role: "assistant" }, { type: "toolcall_delta", delta: "{" }));
	out.push(
		...tr.messageEnd({
			role: "assistant",
			stopReason: "toolUse",
			content: [
				{ type: "thinking", thinking: "Je regarde." },
				{ type: "toolCall", id: "call-1", name: "bash", arguments: { command: "ls" } } as never,
			],
		}),
	);
	out.push(...tr.toolStart({ toolCallId: "call-1", toolName: "bash", args: { command: "ls" } }));
	out.push(...tr.toolUpdate({ toolCallId: "call-1", toolName: "bash", partialResult: { content: [{ type: "text", text: "a" }] } }));
	out.push(...tr.toolEnd({ toolCallId: "call-1", toolName: "bash", result: { content: [{ type: "text", text: "a\nb" }] }, isError: false }));
	out.push(...tr.messageStart({ role: "toolResult", content: [] }));
	out.push(...tr.messageEnd({ role: "toolResult", content: [] }));
	const a2 = { role: "assistant", content: [] as unknown[] };
	out.push(...tr.messageStart(a2 as never));
	out.push(...tr.messageUpdate(a2 as never, { type: "text_delta", delta: "Deux " }));
	out.push(...tr.messageUpdate(a2 as never, { type: "text_delta", delta: "fichiers." }));
	out.push(...tr.messageEnd({ role: "assistant", stopReason: "stop", content: [{ type: "text", text: "Deux fichiers." }] }));
	out.push(...tr.agentSettled(false));
	return out;
}

describe("Translator", () => {
	it("traduit un tour complet", () => {
		const events = scriptedTurn(new Translator("x."));
		const fixture = new URL("./testdata/turn.events.json", import.meta.url);
		if (process.env.UPDATE_GOLDEN === "1") writeFileSync(fixture, JSON.stringify(events, null, 2) + "\n");
		assert.deepEqual(events, JSON.parse(readFileSync(fixture, "utf8")));
	});

	it("n'émet que le vocabulaire du modèle commun", () => {
		const known = new Set([
			"turn_started",
			"turn_ended",
			"message_started",
			"message_delta",
			"message_ended",
			"tool_call_started",
			"tool_call_updated",
			"tool_call_ended",
		]);
		for (const ev of scriptedTurn(new Translator())) assert.ok(known.has(ev.kind), ev.kind);
	});

	it("relie le message utilisateur à sa commande, sinon à l'interface locale", () => {
		const tr = new Translator();
		tr.expect("c1", "bonjour");
		const [, injected] = tr.messageStart({ role: "user", content: "bonjour" });
		assert.deepEqual(injected.origin, { kind: "client", command_id: "c1" });
		tr.messageEnd({ role: "user", content: "bonjour" });
		const [typed] = tr.messageStart({ role: "user", content: "bonjour" });
		assert.deepEqual(typed.origin, { kind: "local_ui" });
	});

	it("termine un tour interrompu ou en erreur", () => {
		let tr = new Translator();
		tr.agentStart();
		assert.equal(tr.agentSettled(true)[0].stop_reason, "cancelled");
		tr = new Translator();
		tr.agentStart();
		const a = { role: "assistant" };
		tr.messageStart(a);
		const [end] = tr.messageEnd({ role: "assistant", stopReason: "error", errorMessage: "quota" });
		assert.equal(end.status, "error");
		const [turn] = tr.agentSettled(false);
		assert.equal(turn.stop_reason, "error");
		assert.equal(turn.error, "quota");
		// Pas de tour en cours : rien à terminer.
		assert.deepEqual(tr.agentSettled(false), []);
	});

	it("ne démarre qu'un tour pour plusieurs exécutions", () => {
		const tr = new Translator();
		const first = tr.agentStart();
		const again = tr.agentStart();
		assert.equal(first.length, 1);
		assert.equal(again.length, 0);
		assert.ok(tr.busy);
	});

	it("tronque les sorties d'outils", () => {
		const big = "x".repeat(MAX_OUTPUT + 10);
		const out = toolOutput({ content: [{ type: "text", text: big }] });
		assert.equal(out.truncated, true);
		assert.equal(out.output?.length, MAX_OUTPUT);
		assert.deepEqual(toolOutput(undefined), {});
		assert.deepEqual(toolOutput({ a: 1 }), { output: '{"a":1}' });
	});

	it("convertit le contenu", () => {
		assert.deepEqual(toContent([{ type: "image", data: "AA==", mimeType: "image/png" }]), [
			{ type: "image", data: "AA==", mime_type: "image/png" },
		]);
		assert.deepEqual(toContent([{ type: "thinking", thinking: "secret", redacted: true }]), []);
	});
});
