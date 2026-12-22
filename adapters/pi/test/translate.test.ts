import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { describe, it } from "node:test";
import type { Event } from "../src/protocol.ts";
import { MAX_OUTPUT, Translator, historyEvents, toContent, toolOutput, type PiEntry } from "../src/translate.ts";

// La même conversation, telle que Pi l'enregistre (voir sa documentation
// « Session Format ») et que getBranch() la rend.
export const scriptedEntries: PiEntry[] = [
	{ type: "session_info", id: "e0" },
	{ type: "message", id: "e1", message: { role: "system", content: "", timestamp: 500 } },
	{ type: "message", id: "e2", timestamp: "1970-01-01T00:00:01.100Z", message: { role: "user", content: [{ type: "text", text: "Liste les fichiers" }], timestamp: 1000 } },
	{
		type: "message",
		id: "e3",
		timestamp: "1970-01-01T00:00:02.200Z",
		message: {
			role: "assistant",
			stopReason: "toolUse",
			timestamp: 2000,
			content: [
				{ type: "thinking", thinking: "Je regarde." },
				{ type: "toolCall", id: "call-1", name: "bash", arguments: { command: "ls" } } as never,
			],
		},
	},
	{ type: "message", id: "e4", timestamp: "1970-01-01T00:00:02.510Z", message: { role: "toolResult", toolCallId: "call-1", toolName: "bash", isError: false, content: [{ type: "text", text: "a\nb" }], timestamp: 2500 } },
	{ type: "model_change", id: "e5" },
	{ type: "message", id: "e6", message: { role: "assistant", stopReason: "stop", timestamp: 3000, content: [{ type: "text", text: "Deux fichiers." }] } },
];

// Une séquence d'événements de Pi pour un tour : instruction injectée,
// réflexion, appel d'outil, réponse en flux, fin de tour.
export function scriptedTurn(tr: Translator): Event[] {
	const out: Event[] = [];
	tr.expect("cmd-1", "Liste les fichiers");
	const user = { role: "user", content: [{ type: "text", text: "Liste les fichiers" }], timestamp: 1000 };
	out.push(...tr.agentStart());
	out.push(...tr.messageStart(user));
	out.push(...tr.messageEnd(user));
	const a1 = { role: "assistant", content: [] as unknown[], timestamp: 2000 };
	out.push(...tr.messageStart(a1 as never));
	// Pi peut passer un objet différent à chaque mise à jour.
	out.push(...tr.messageUpdate({ role: "assistant" }, { type: "thinking_delta", delta: "Je regarde." }));
	out.push(...tr.messageUpdate({ role: "assistant" }, { type: "toolcall_delta", delta: "{" }));
	out.push(
		...tr.messageEnd({
			role: "assistant",
			stopReason: "toolUse",
			timestamp: 2000,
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
	const a2 = { role: "assistant", content: [] as unknown[], timestamp: 3000 };
	out.push(...tr.messageStart(a2 as never));
	out.push(...tr.messageUpdate(a2 as never, { type: "text_delta", delta: "Deux " }));
	out.push(...tr.messageUpdate(a2 as never, { type: "text_delta", delta: "fichiers." }));
	out.push(...tr.messageEnd({ role: "assistant", stopReason: "stop", timestamp: 3000, content: [{ type: "text", text: "Deux fichiers." }] }));
	out.push(...tr.agentSettled(false));
	return out;
}

describe("historyEvents", () => {
	it("traduit la branche en historique, avec des clés", () => {
		const events = historyEvents(scriptedEntries);
		const fixture = new URL("./testdata/history.events.json", import.meta.url);
		if (process.env.UPDATE_GOLDEN === "1") writeFileSync(fixture, JSON.stringify(events, null, 2) + "\n");
		assert.deepEqual(events, JSON.parse(readFileSync(fixture, "utf8")));
		for (const ev of events) assert.ok(ev.key, `${ev.kind} sans clé`);
		assert.ok(!events.some((e) => e.kind === "turn_started" || e.kind === "turn_ended"));
	});

	it("date chaque entrée de son origine, et se tait quand elle est inconnue", () => {
		const at = (evs: Event[], kind: string) => evs.filter((e) => e.kind === kind).map((e) => e.at);
		const events = historyEvents(scriptedEntries);
		assert.deepEqual(at(events, "tool_call_started"), ["1970-01-01T00:00:02.200Z"]);
		assert.deepEqual(at(events, "tool_call_ended"), ["1970-01-01T00:00:02.500Z"]);
		assert.equal(at(events, "message_started")[0], "1970-01-01T00:00:01.000Z");
		// Dernier message sans date d'enregistrement : sa fin est inconnue.
		assert.equal(at(events, "message_ended").at(-1), undefined);
		const undated = historyEvents([{ type: "message", id: "x", timestamp: "illisible", message: { role: "user", content: "a" } }]);
		assert.ok(undated.every((e) => !("at" in e)));
	});

	it("donne aux entrées les clés des événements relayés en direct", () => {
		// Un rechargement renvoie l'historique d'une conversation déjà relayée
		// en direct : chaque entrée doit être reconnue par sa clé (F12-06).
		const pairs = (evs: Event[]) =>
			new Set(
				evs
					.filter((e) => ["message_started", "message_ended", "tool_call_started", "tool_call_ended"].includes(e.kind))
					.map((e) => `${e.kind}/${e.key}`),
			);
		const live = pairs(scriptedTurn(new Translator("x.")));
		const hist = pairs(historyEvents(scriptedEntries));
		assert.deepEqual([...hist].sort(), [...live].sort());
	});
});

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

	it("oublie à la fin du tour le contenu montré d'un message resté sans fin", () => {
		const tr = new Translator();
		tr.expect("c1", "bonjour [fichier]", [{ type: "text", text: "bonjour" }]);
		tr.messageStart({ role: "user", content: "bonjour [fichier]" });
		tr.agentSettled(true);
		assert.equal((tr as unknown as { shown: Map<string, unknown> }).shown.size, 0);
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

describe("Translator, appels soumis à approbation", () => {
	it("annonce l'appel en attente, puis en cours", async () => {
		const tr = new Translator();
		const start = tr.toolStart({ toolCallId: "c1", toolName: "bash", args: { command: "ls" } }, true);
		assert.equal(start.at(-1)?.tool_call?.status, "pending");
		assert.deepEqual(tr.toolApproved("c1").map((e) => e.tool_call?.status), ["in_progress"]);
		assert.equal(tr.toolEnd({ toolCallId: "c1", result: "ok" })[0].tool_call?.status, "completed");
		assert.deepEqual(tr.toolApproved("c1"), []);
	});

	it("termine un appel refusé à l'état refused dès le blocage, une seule fois", async () => {
		const tr = new Translator();
		tr.toolStart({ toolCallId: "c2", toolName: "write" }, true);
		const end = tr.toolRefused("c2", "Appel refusé");
		assert.equal(end.length, 1);
		assert.equal(end[0].kind, "tool_call_ended");
		assert.equal(end[0].tool_call?.status, "refused");
		assert.equal(end[0].tool_call?.output, "Appel refusé");
		// La fin que Pi émet ensuite pour l'appel bloqué ne produit rien.
		assert.deepEqual(tr.toolEnd({ toolCallId: "c2", isError: true, result: { content: [{ type: "text", text: "Appel refusé" }] } }), []);
		assert.deepEqual(tr.toolRefused("c2", "encore"), []);
	});

	it("termine à l'état refused un appel abandonné avant la décision", async () => {
		const tr = new Translator();
		tr.toolStart({ toolCallId: "c3", toolName: "write" }, true);
		assert.equal(tr.toolEnd({ toolCallId: "c3", isError: true, result: "aborted" })[0].tool_call?.status, "refused");
	});
});
