import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { describe, it } from "node:test";
import { noteEvents, NoteTracker } from "../src/notes.ts";
import type { CommandAck, Event, QuestionReply } from "../src/protocol.ts";
import { Channels, parseQuestions, QuestionManager } from "../src/questions.ts";
import { parseTasks, tasksOf } from "../src/tasks.ts";
import { historyEvents } from "../src/translate.ts";

const PROMPT = {
	toolCallId: "call-1",
	questions: [
		{ question: "Quelle base ?", header: "Base", multiSelect: false, options: [{ label: "SQLite", description: "un fichier", hasPreview: false }, { label: "bbolt", description: "", hasPreview: true }] },
		{ question: "Quoi d'autre ?", header: "Options", multiSelect: true, options: [{ label: "Tests", description: "", hasPreview: false }, { label: "Docs", description: "", hasPreview: false }] },
	],
	futur: true,
};

const reply = (over: Partial<QuestionReply> = {}): QuestionReply => ({
	type: "question_reply",
	command_id: "c1",
	questionnaire_id: "q-1",
	answers: [{ question: 0, options: [1] }, { question: 1, options: [0], text: "et la CI", note: "vite" }],
	origin: { kind: "client", client: "Pixel" },
	...over,
});

/** Gestionnaire relié à une extension simulée qui rend verdict. */
function setup(verdict?: (payload: Record<string, unknown>) => Record<string, unknown>) {
	const events: Event[] = [];
	const acks: CommandAck[] = [];
	const bus: Record<string, unknown>[] = [];
	let n = 0;
	const m: QuestionManager = new QuestionManager({
		emit: (channel, data) => {
			assert.equal(channel, Channels.answer);
			const p = data as Record<string, unknown>;
			bus.push(p);
			if (verdict) m.onAnswerResult({ requestId: p.requestId, toolCallId: p.toolCallId, ...verdict(p) });
		},
		publish: (e) => events.push(e),
		sendAck: (a) => acks.push(a),
		currentTurn: () => "t1",
		newId: () => String(++n),
		verdictMs: 20,
		resultMs: 20,
	});
	return { m, events, acks, bus };
}

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

describe("questions de l'agent", () => {
	it("transmet la réponse d'un client et la clôt au verdict", () => {
		const { m, events, acks, bus } = setup(() => ({ ok: true }));
		m.onPrompt(PROMPT);
		assert.equal(m.pending.length, 1);
		m.onReply(reply());
		assert.deepEqual(bus[0], {
			toolCallId: "call-1",
			requestId: "c1",
			answers: [{ questionIndex: 0, optionIndexes: [1] }, { questionIndex: 1, optionIndexes: [0], text: "et la CI", notes: "vite" }],
		});
		assert.deepEqual(acks, [{ type: "command_ack", command_id: "c1", status: "accepted" }]);
		assert.deepEqual(events.map((e) => e.kind), ["question_asked", "question_closed"]);
		assert.deepEqual(events[1].questionnaire?.resolution?.decided_by, { kind: "client", client: "Pixel", command_id: "c1" });
		// La fin de l'attente et le résultat de l'appel n'ajoutent rien.
		m.onBlocked({ active: false, toolCallId: "call-1" });
		m.onToolEnd("call-1", { answers: [], cancelled: true });
		assert.equal(events.length, 2);
		m.onReply(reply({ command_id: "c2", answers: undefined, decline: true }));
		assert.equal(acks[1].code, "question_closed");
		m.onReply(reply({ command_id: "c3", questionnaire_id: "q-x" }));
		assert.equal(acks[2].code, "unknown_question");
		// Relu par contract_test.go, qui le décode strictement en types proto.
		const tasks = parseTasks({ nextId: 2, tasks: [{ id: 1, subject: "Lire", status: "in_progress", activeForm: "lit" }] });
		const all: Event[] = [...events, { kind: "tasks_updated", tasks }, ...noteEvents({ customType: "sous-agent", display: true }, "x1", [{ type: "text", text: "fini" }])];
		const fixture = new URL("./testdata/extensions.events.json", import.meta.url);
		const json = `${JSON.stringify(all, null, 2)}\n`;
		if (process.env.UPDATE_GOLDEN === "1") writeFileSync(fixture, json);
		assert.equal(readFileSync(fixture, "utf8"), json);
	});

	it("garde les questions ouvertes après un refus de l'extension", () => {
		const { m, events, acks } = setup(() => ({ ok: false, code: "invalid_answer", reason: "non" }));
		m.onPrompt(PROMPT);
		m.onReply(reply());
		assert.equal(acks[0].code, "bad_request");
		assert.equal(m.pending.length, 1);
		assert.equal(events.length, 1);
	});

	it("dit que le résultat est inconnu sans verdict", async () => {
		const { m, acks } = setup();
		m.onPrompt(PROMPT);
		m.onReply(reply());
		// Un verdict d'un autre appel ne compte pas.
		m.onAnswerResult({ requestId: "c1", toolCallId: "autre", ok: true });
		assert.equal(acks.length, 0);
		await wait(40);
		assert.equal(acks[0].code, "not_confirmed");
		assert.equal(m.pending.length, 1);
	});

	const verdict = (over: Record<string, unknown> = {}) => ({ requestId: "c1", toolCallId: "call-1", ok: true, ...over });
	const terminal = { cancelled: false, answers: [{ questionIndex: 0, kind: "option", answer: "SQLite" }, { questionIndex: 1, kind: "multi", selected: ["Docs"], answer: null }] };
	const closedBy = (events: Event[]) => events.filter((e) => e.kind === "question_closed").map((e) => [e.questionnaire?.resolution?.outcome, e.questionnaire?.resolution?.decided_by.kind]);

	it("garde notre réponse quand l'appel finit avant le verdict", async () => {
		const { m, events, acks } = setup();
		m.onPrompt(PROMPT);
		m.onReply(reply());
		// L'extension a pris notre réponse : l'attente et l'appel finissent,
		// puis le verdict arrive.
		m.onBlocked({ active: false, toolCallId: "call-1" });
		m.onToolEnd("call-1", { cancelled: false, answers: [{ questionIndex: 0, kind: "option", answer: "bbolt" }, { questionIndex: 1, kind: "multi", selected: ["Tests"], answer: "et la CI" }] });
		assert.deepEqual(closedBy(events), []);
		m.onAnswerResult(verdict());
		assert.deepEqual(closedBy(events), [["answered", "client"]]);
		assert.equal(events[1].questionnaire?.resolution?.decided_by.client, "Pixel");
		assert.deepEqual(acks.map((a) => a.status), ["accepted"]);
		await wait(40);
		assert.equal(events.length, 2);
	});

	it("rejette notre réponse quand le terminal l'a emporté", () => {
		const { m, events, acks } = setup();
		m.onPrompt(PROMPT);
		m.onReply(reply());
		m.onToolEnd("call-1", terminal);
		m.onAnswerResult(verdict({ ok: false, code: "not_found" }));
		assert.deepEqual(closedBy(events), [["answered", "local_ui"]]);
		assert.deepEqual(acks.map((a) => a.code), ["question_closed"]);
	});

	it("n'accepte qu'une réponse, même sur deux verdicts favorables", () => {
		const { m, events, acks } = setup();
		m.onPrompt(PROMPT);
		m.onReply(reply());
		m.onReply(reply({ command_id: "c2" }));
		m.onAnswerResult(verdict());
		m.onAnswerResult(verdict({ requestId: "c2" }));
		assert.equal(closedBy(events).length, 1);
		assert.deepEqual(acks.map((a) => a.code ?? a.status), ["accepted", "question_closed"]);
	});

	it("n'accuse jamais une réponse que la clôture a devancée", async () => {
		// Fin de tour : le verdict garde sa chance, le temps de son délai.
		const a = setup();
		a.m.onPrompt(PROMPT);
		a.m.onReply(reply());
		a.m.onToolEnd("call-1", terminal);
		a.m.closeAll();
		assert.deepEqual(closedBy(a.events), []);
		await wait(40);
		assert.deepEqual(closedBy(a.events), [["answered", "local_ui"]]);
		assert.deepEqual(a.acks.map((x) => x.code), ["not_confirmed"]);
		a.m.onAnswerResult(verdict());
		assert.equal(a.acks.length, 1);
		// Fin de session : tout se clôt, le sort de la réponse est inconnu.
		const b = setup();
		b.m.onPrompt(PROMPT);
		b.m.onReply(reply());
		b.m.shutdown();
		b.m.onAnswerResult(verdict());
		assert.deepEqual(closedBy(b.events), [["closed", "cancellation"]]);
		assert.deepEqual(b.acks.map((x) => x.code), ["not_confirmed"]);
	});

	it("ferme sans l'attribuer à la personne un questionnaire interrompu, et libère son appel", () => {
		const { m, events, acks } = setup();
		m.onPrompt(PROMPT);
		m.dismiss();
		assert.deepEqual(closedBy(events), [["closed", "cancellation"]]);
		assert.equal(m.pending.length, 0);
		m.onPrompt(PROMPT);
		assert.equal(m.pending.length, 1);
		// De même quand une réponse attendait son verdict.
		m.onReply(reply({ questionnaire_id: m.pending[0].id }));
		m.dismiss();
		m.onToolEnd("call-1", { answers: [], cancelled: true });
		m.onAnswerResult(verdict({ ok: false, code: "not_found" }));
		assert.deepEqual(closedBy(events), [["closed", "cancellation"], ["closed", "cancellation"]]);
		assert.equal(acks[0].code, "question_closed");
	});

	it("lit la réponse du terminal dans le résultat de l'appel", () => {
		const { m, events } = setup();
		m.onPrompt(PROMPT);
		m.onBlocked({ active: false, toolCallId: "call-1" });
		m.onToolEnd("call-1", {
			cancelled: false,
			globalNote: "merci",
			answers: [{ questionIndex: 0, kind: "option", answer: "bbolt", question: "" }, { questionIndex: 1, kind: "multi", selected: ["Docs"], answer: "plus", question: "" }],
		});
		assert.deepEqual(events[1].questionnaire?.resolution, {
			outcome: "answered",
			answers: [{ question: 0, options: [1] }, { question: 1, options: [1], text: "plus" }],
			note: "merci",
			decided_by: { kind: "local_ui" },
		});
	});

	it("clôt sans réponse connue si le résultat manque ou change de forme", async () => {
		const { m, events } = setup();
		m.onPrompt(PROMPT);
		m.onToolEnd("call-1", { autre: 1 });
		m.onPrompt({ ...PROMPT, toolCallId: "call-2" });
		m.onBlocked({ active: false, toolCallId: "call-2" });
		await wait(40);
		m.onPrompt({ ...PROMPT, toolCallId: "call-3" });
		m.dismiss();
		m.onToolEnd("call-3", { answers: [], cancelled: true });
		const closed = events.filter((e) => e.kind === "question_closed");
		assert.deepEqual(closed.map((e) => e.questionnaire?.resolution?.outcome), ["closed", "closed", "closed"]);
		assert.equal(m.pending.length, 0);
	});

	it("ignore ce qui ne ressemble pas à des questions", () => {
		const { m, events } = setup();
		for (const bad of [
			undefined,
			"x",
			{},
			{ questions: PROMPT.questions },
			{ toolCallId: "a", questions: [] },
			{ toolCallId: "a", questions: [null] },
			{ toolCallId: "a", questions: [{ question: " ", options: [] }] },
			{ toolCallId: "a", questions: [{ question: "?", options: "x" }] },
			{ toolCallId: "a", questions: [{ question: "?", options: [{ label: 3 }] }] },
			{ toolCallId: "a", questions: Array(17).fill(PROMPT.questions[0]) },
		]) {
			m.onPrompt(bad);
			m.onBlocked(bad);
			m.onAnswerResult(bad);
		}
		assert.equal(events.length, 0);
		assert.equal(parseQuestions({ toolCallId: "a", questions: [{ question: "x".repeat(9000), options: [] }] })?.questions[0].text.length, 8000);
	});
});

describe("liste de tâches", () => {
	const state = (tasks: unknown[]) => ({ action: "list", params: {}, nextId: 9, tasks });

	it("lit l'état, sans les tâches effacées", () => {
		assert.deepEqual(
			parseTasks(state([
				{ id: 1, subject: "Lire", status: "completed", activeForm: "lit" },
				{ id: 2, subject: "Écrire", status: "in_progress", activeForm: "écrit", blockedBy: [1] },
				{ id: 3, subject: "Oublier", status: "deleted" },
			])),
			{ items: [{ id: "1", title: "Lire", status: "completed" }, { id: "2", title: "Écrire", status: "in_progress", activity: "écrit", depends_on: ["1"] }] },
		);
	});

	it("ignore une autre forme", () => {
		for (const bad of [undefined, null, "x", { todos: [] }, { tasks: [] }, state([{ id: "1", subject: "a", status: "pending" }]), state([{ id: 1, subject: "a", status: "bizarre" }])]) {
			assert.equal(parseTasks(bad), undefined);
		}
	});

	it("préfère les entrées d'état de la branche", () => {
		const t = (subject: string) => state([{ id: 1, subject, status: "pending" }]);
		const result = { type: "message", message: { role: "toolResult", toolName: "todo", details: t("résultat") } };
		assert.equal(tasksOf([result])?.items[0].title, "résultat");
		assert.equal(tasksOf([{ type: "custom", customType: "rpiv-todo-state", data: t("état") }, result, { type: "custom", customType: "rpiv-todo-state", data: 3 }])?.items[0].title, "état");
		assert.equal(tasksOf([{ type: "message", message: { role: "user" } }]), undefined);
	});
});

describe("messages d'extension", () => {
	it("montre ceux que Pi affiche, avec la même clé en direct et dans l'historique", () => {
		const live = noteEvents({ customType: "subagent", display: true }, "x1", [{ type: "text", text: "fini" }], "t1");
		const past = historyEvents([
			{ type: "custom_message", id: "e1", timestamp: "2026-12-20T08:00:00.000Z", customType: "subagent", display: true, content: "fini" },
			{ type: "custom_message", id: "e2", customType: "subagent", display: false, content: "caché" },
			{ type: "custom_message", id: "e3", customType: "subagent", display: true, content: "" },
		]);
		assert.deepEqual(past.map((e) => e.kind), ["message_started", "message_ended", "message_started", "message_ended"].slice(0, 2));
		assert.equal(past[1].key, live[1].key);
		assert.deepEqual(past[1].origin, { kind: "extension", name: "subagent" });
		assert.deepEqual(past.map((e) => e.at), ["2026-12-20T08:00:00.000Z", "2026-12-20T08:00:00.000Z"]);
	});

	it("retrouve ceux que Pi n'a pas annoncés, une seule fois", () => {
		const t = new NoteTracker();
		const e = (id: string, content: string, display = true) => ({ type: "custom_message", id, customType: "x", display, content });
		assert.equal(t.missed([e("1", "ancien")]).length, 1);
		t.sent({ customType: "x", display: true, content: "direct" });
		const branch = [e("1", "ancien"), e("2", "direct"), e("3", "muet"), e("4", "caché", false), e("5", "direct")];
		assert.deepEqual(t.missed(branch).map((n) => n.id), ["3", "5"]);
		assert.deepEqual(t.missed(branch), []);
	});
});
