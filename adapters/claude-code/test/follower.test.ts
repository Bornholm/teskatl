import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { test } from "node:test";
import { Follower, isDialog, type AppendedRow } from "../hooks/follower.ts";
import { listModels } from "../hooks/models.ts";
import { answersOf, inputOf, questionsOf } from "../hooks/questions.ts";
import type { Outgoing, Resolution } from "../hooks/protocol.ts";
import type { Block } from "../hooks/text.ts";

const GOLDEN = new URL("./testdata/messages.json", import.meta.url);

function follow() {
	const out: Outgoing[] = [];
	const f = new Follower("i", (m) => out.push(m), "modele-a");
	let n = 0;
	const row = (door: string, type: string, content: Block[], more: Partial<AppendedRow> = {}, meta?: true) =>
		f.row({ door, uuid: `u${++n}`, message: { type, content, ...(meta ? { isMeta: meta } : {}) }, ...more });
	return {
		f,
		out,
		row,
		say: (s: string, door = "prompt", kind = "composer") => row(door, "user", [{ type: "text", text: s }], { origin: { kind } }),
		answer: (s: string) => row("response", "assistant", [{ type: "text", text: s }]),
		call: (id: string, name = "Bash", input: unknown = { command: "ls" }) => row("response", "assistant", [{ type: "tool_use", id, name, input }]),
		result: (id: string, s: string, is_error = false) => row("tool-result", "user", [{ type: "tool_result", tool_use_id: id, content: s, is_error }]),
	};
}

/** Résumé d'une suite de messages, un par ligne. */
const brief = (out: Outgoing[]): string[] =>
	out.map((m) => {
		if (m.type === "approval_request") return `demande ${m.approval.tool_call.id}`;
		if (m.type === "approval_result") return `issue ${m.resolution.outcome} ${m.resolution.decided_by.kind}`;
		if (m.type !== "event") return m.type;
		const e = m.event;
		if (e.tool_call) return `${e.kind} ${e.tool_call.id} ${e.tool_call.status}`;
		if (e.kind === "message_ended") return `${e.role} ${e.status} ${e.content?.map((c) => `${c.type}:${"text" in c ? c.text : c.file.name}`).join("+")}${e.origin ? ` ${e.origin.kind}` : ""}`;
		if (e.kind === "turn_ended") return `turn_ended ${e.stop_reason}${e.error ? ` ${e.error}` : ""}`;
		return e.kind;
	});
const has = (out: Outgoing[], line: string) => assert.ok(brief(out).includes(line), `${line} absent de\n${brief(out).join("\n")}`);
const lacks = (out: Outgoing[], word: string) => assert.ok(!brief(out).some((l) => l.includes(word)), `${word} dans\n${brief(out).join("\n")}`);

// Un tour complet, comparé à sa référence, que contract_test.go relit en types
// du contrat. TESKATL_UPDATE_GOLDEN=1 la réécrit.
test("tour avec raisonnement, outil et approbation", () => {
	const { f, out, say, answer, call, result, row } = follow();
	f.expect("liste", { kind: "client", command_id: "c1", client: "téléphone" });
	say("liste", "prompt", "plugin");
	assert.equal(out.length, 0, "le message attend son tour");
	f.turnStart("t1");
	f.step("t1", "modele-b", "medium");
	f.chunk("thought", "Je ");
	f.chunk("thought", "regarde.");
	f.chunk("text", "Voici");
	row("response", "assistant", [{ type: "thinking", thinking: "Je regarde." }]);
	answer("Voici.");
	call("a");
	f.checked("a", "Bash", { command: "ls" }, "ask");
	let got: Resolution | undefined;
	const id = f.request("Bash", { command: "ls" }, (r) => (got = r));
	assert.ok(f.settle(id, { outcome: "accepted", decided_by: { kind: "client", client: "téléphone", command_id: "c2" } }));
	assert.equal(got?.outcome, "accepted");
	assert.ok(!f.settle(id, { outcome: "denied", decided_by: { kind: "client" } }), "une seule issue");
	f.ran("a");
	f.returned("a");
	result("a", "fichier");
	f.dialogOpened("ExitPlanMode", {});
	f.dialogClosed();
	const input = { questions: [{ question: "Laquelle ?", header: "Choix", multiSelect: true, options: [{ label: "Un", description: "1" }, { label: "Deux", preview: "<p>" }] }] };
	call("b", "AskUserQuestion", input);
	f.checked("b", "AskUserQuestion", input, "ask");
	f.ask("AskUserQuestion", input, questionsOf(input) ?? [], () => {});
	f.answered("b", { answers: { "Laquelle ?": "Deux, et trois" }, annotations: { "Laquelle ?": { notes: "vite" } } });
	f.returned("b");
	result("b", "réponse");
	f.turnEnd("t1", "answer");
	const json = `${JSON.stringify(out, null, "\t")}\n`;
	if (process.env.TESKATL_UPDATE_GOLDEN === "1") writeFileSync(GOLDEN, json);
	assert.equal(json, readFileSync(GOLDEN, "utf8"));
	assert.deepEqual(brief(out), [
		"turn_started",
		"message_started",
		"user complete text:liste client",
		"session_updated",
		"message_started",
		"message_delta",
		"message_delta",
		"message_delta",
		"agent complete thought:Je regarde.+text:Voici.",
		"tool_call_started a pending",
		"demande a",
		"issue accepted client",
		"tool_call_updated a in_progress",
		"tool_call_ended a completed",
		"local_prompt_opened",
		"local_prompt_closed",
		"tool_call_started b pending",
		"question_asked",
		"question_closed",
		"tool_call_ended b completed",
		"turn_ended end_turn",
	]);
});

test("le terminal tranche une demande", () => {
	for (const [ran, issue, end] of [
		[true, "accepted", "completed"],
		[false, "denied", "refused"],
	] as const) {
		const { f, out, call, result } = follow();
		f.turnStart("t");
		call("a");
		f.checked("a", "Bash", { command: "ls" }, "ask");
		f.request("Bash", { command: "ls" }, () => {});
		if (ran) f.ran("a");
		f.returned("a");
		result("a", "", !ran);
		assert.deepEqual(
			brief(out).filter((l) => l.startsWith("issue") || l.includes("ended")),
			[`issue ${issue} local_ui`, `tool_call_ended a ${end}`],
		);
	}
});

test("deux appels identiques gardent chacun leur demande", () => {
	const { f, out, call } = follow();
	f.turnStart("t");
	for (const id of ["a", "b"]) {
		call(id);
		f.checked(id, "Bash", { command: "ls" }, "ask");
	}
	f.request("Bash", { command: "ls" }, () => {});
	f.request("Bash", { command: "ls" }, () => {});
	has(out, "demande a");
	has(out, "demande b");
	f.returned("b");
	assert.equal(brief(out).filter((l) => l.startsWith("issue")).length, 1);
});

test("une demande permise en silence ne sert pas à la suivante", () => {
	const { f, out, call } = follow();
	f.turnStart("t");
	call("a");
	f.checked("a", "Bash", { command: "ls" }, "ask");
	f.ran("a");
	call("b");
	f.checked("b", "Bash", { command: "rm" }, "ask");
	f.request("Bash", { command: "rm" }, () => {});
	has(out, "demande b");
});

test("une interruption annule les demandes et clôt les appels", () => {
	const { f, out, call } = follow();
	f.turnStart("t");
	f.chunk("text", "à moit");
	f.stepEnd();
	call("a");
	f.checked("a", "Bash", { command: "ls" }, "ask");
	f.request("Bash", { command: "ls" }, () => {});
	call("b");
	f.ran("b");
	f.stop();
	f.turnEnd("t", "aborted");
	assert.deepEqual(brief(out).slice(-4), ["issue cancelled cancellation", "tool_call_ended a refused", "tool_call_ended b failed", "turn_ended cancelled"]);
	assert.equal(f.turn, undefined);
});

test("un texte coupé finit annulé", () => {
	const { f, out } = follow();
	f.turnStart("t");
	f.chunk("text", "à moit");
	f.stop();
	f.stepEnd();
	has(out, "agent cancelled text:à moit");
});

test("Échap dans un dialogue interrompt le tour", () => {
	const { f, out, say } = follow();
	f.turnStart("t");
	say("[Request interrupted by user for tool use]", "note", "engine");
	f.turnEnd("t", "answer");
	assert.deepEqual(brief(out), ["turn_started", "turn_ended cancelled"]);
});

test("un tour en erreur dit pourquoi", () => {
	const { f, out, answer } = follow();
	f.turnStart("t");
	answer("API Error: panne");
	f.turnEnd("t", "error");
	has(out, "turn_ended error API Error: panne");
});

test("une consigne tapée pendant un tour paraît quand l'agent la lit", () => {
	const { f, out, say } = follow();
	f.turnStart("t");
	say("plutôt ça", "queue", "engine");
	lacks(out, "plutôt");
	say("plutôt ça", "queue", "engine");
	has(out, "user complete text:plutôt ça local_ui");
});

test("une consigne non lue ouvre le tour suivant", () => {
	const { f, out, say } = follow();
	f.turnStart("t");
	say("plutôt ça", "queue", "engine");
	f.turnEnd("t", "aborted");
	say("plutôt ça");
	f.turnStart("t2");
	assert.equal(brief(out).filter((l) => l.includes("plutôt")).length, 1);
	say("plutôt ça", "queue", "engine");
	assert.equal(brief(out).filter((l) => l.includes("plutôt")).length, 1);
});

test("une consigne d'un client lue pendant le tour garde son origine", () => {
	const { f, out, row } = follow();
	f.turnStart("t");
	f.expect("stop", { kind: "client", command_id: "c" });
	row("delivery", "attachment", [{ type: "text", text: "<system-reminder>\nnew message:\nstop\n</system-reminder>" }], { origin: { kind: "plugin" } });
	has(out, "user complete text:stop client");
});

test("commandes et lignes de Claude Code", () => {
	const { f, out, say, row } = follow();
	const name = (n: string, a = "") => `<command-name>/${n}</command-name>\n<command-message>${n}</command-message>\n<command-args>${a}</command-args>`;
	say(name("clear"), "command", "unclassified");
	say("bonjour");
	f.turnStart("t");
	lacks(out, "/clear");
	f.turnEnd("t", "answer");
	say(name("revue", "main"), "command", "unclassified");
	f.turnStart("t2");
	has(out, "user complete text:/revue main local_ui");
	f.turnEnd("t2", "answer");
	say("<bash-input>ls</bash-input>", "command", "unclassified");
	say("<bash-stdout>a</bash-stdout><bash-stderr></bash-stderr>", "command", "unclassified");
	f.turnStart("t3");
	has(out, "user complete text:!ls local_ui");
	const n = out.length;
	say("<task-notification>fini</task-notification>", "prompt", "task-notification");
	row("note", "user", [{ type: "text", text: "rappel" }], {}, true);
	row("attachment", "attachment", [{ type: "text", text: "rappel" }]);
	assert.equal(out.length, n);
	f.turnEnd("t3", "answer");
	say(name("cost"), "command", "unclassified");
	f.commandDone("3 centimes");
	assert.deepEqual(brief(out).slice(-3), ["user complete text:/cost local_ui", "message_started", "agent complete text:3 centimes"]);
});

test("un refus des règles n'est pas un échec de l'outil", () => {
	const { f, out, call, result } = follow();
	f.turnStart("t");
	call("a");
	f.checked("a", "Bash", { command: "ls" }, "deny");
	result("a", "interdit", true);
	call("b");
	f.ran("b");
	result("b", "erreur", true);
	result("inconnu", "x");
	has(out, "tool_call_ended a refused");
	has(out, "tool_call_ended b failed");
	lacks(out, "inconnu");
});

test("un tour déjà commencé est adopté", () => {
	const { f, out, answer } = follow();
	f.step("t", "modele-a");
	answer("ok");
	f.turnEnd("autre", "answer");
	assert.equal(f.turn, "t");
	assert.deepEqual(brief(out), ["turn_started", "message_started", "agent complete text:ok"]);
});

test("les dialogues à choix ne sont pas des approbations", () => {
	assert.ok(isDialog("AskUserQuestion") && isDialog("ExitPlanMode"));
	assert.ok(!isDialog("Bash") && !isDialog("toString"));
});

const QUESTIONS = questionsOf({
	questions: [
		{ question: "Couleur ?", options: [{ label: "Rouge" }, { label: "Rouge, foncé" }] },
		{ question: "Quoi ?", multiSelect: true, options: [{ label: "Tests" }, { label: "Docs, en ligne" }, { label: "Docs" }] },
	],
}) as NonNullable<ReturnType<typeof questionsOf>>;

test("questions : aller et retour", () => {
	for (const [answers, said] of [
		[[{ question: 0, options: [1] }, { question: 1, options: [0, 1] }], ["Rouge, foncé", "Tests, Docs, en ligne"]],
		[[{ question: 0, text: "Rouge, clair" }, { question: 1, options: [2], text: "et du café" }], ["Rouge, clair", "Docs, et du café"]],
	] as const) {
		const input = inputOf(QUESTIONS, { answers: answers as any });
		assert.deepEqual(input, { answers: { "Couleur ?": said[0], "Quoi ?": said[1] } });
		assert.deepEqual(answersOf(QUESTIONS, input), answers);
	}
	const noted = inputOf(QUESTIONS, { answers: [{ question: 1, options: [0], note: "vite" }], note: "merci" });
	assert.deepEqual(noted.annotations, { "Quoi ?": { notes: "vite\nPour l'ensemble : merci" } });
	assert.deepEqual(answersOf(QUESTIONS, { answers: { "Quoi ?": "Tests" } }), [{ question: 1, options: [0] }]);
	for (const r of [undefined, "Error", { answers: {} }, { answers: { "Autre ?": "x" } }]) assert.equal(answersOf(QUESTIONS, r), undefined);
	for (const i of [undefined, {}, { questions: [] }, { questions: [{ question: " " }] }, { questions: [{ question: "a", options: [{}] }] }]) assert.equal(questionsOf(i), undefined);
});

test("modèle et raisonnement", () => {
	const { f, out } = follow();
	const updates = () => out.splice(0).flatMap((m) => (m.type === "event" && m.event.kind === "session_updated" ? [[m.event.model, m.event.reasoning?.level, m.event.origin?.kind]] : []));
	f.step("t", "modele-a", "high");
	f.step("t", "modele-a", "high");
	assert.deepEqual(updates(), [["modele-a", "high", undefined]], "découvert, pas changé");
	f.step("t", "modele-a", "low");
	assert.deepEqual(updates(), [["modele-a", "low", "local_ui"]]);
	f.step("t", "modele-b", undefined);
	assert.deepEqual(updates(), [["modele-b", "", "local_ui"]], "ce modèle n'a pas de niveau");
	f.step("t", "modele-b", 12);
	assert.deepEqual(updates(), []);

	const rows = [{ key: "theme" }, { key: "model", options: ["default", "sonnet"] }];
	assert.deepEqual(listModels(rows, "modele-a", true).map((m) => [m.id, m.current, m.reasoning]), [["modele-a", true, true], ["default", undefined, true], ["sonnet", undefined, true]]);
	assert.deepEqual(listModels([{ key: "model", options: ["sonnet"], isLocked: true }], "a", false), [{ id: "a", images: true, current: true }]);
	assert.equal(listModels([], "a", false).length, 1);
});

test("question sans réponse", () => {
	for (const [end, want] of [
		[(f: Follower) => f.returned("q"), "declined"],
		[(f: Follower) => f.stop(), "closed"],
		[(f: Follower) => f.turnEnd("t", "answer"), "closed"],
	] as const) {
		const { f, out, call } = follow();
		f.turnStart("t");
		const input = { questions: [{ question: "Laquelle ?", options: [] }] };
		call("q", "AskUserQuestion", input);
		f.checked("q", "AskUserQuestion", input, "ask");
		const issues: string[] = [];
		f.ask("AskUserQuestion", input, questionsOf(input) ?? [], (r) => issues.push(r.outcome));
		end(f);
		f.answered("q", { answers: { "Laquelle ?": "tard" } });
		f.returned("q");
		assert.deepEqual(issues, [want]);
		assert.equal(out.filter((m) => m.type === "event" && m.event.kind === "question_closed").length, 1);
	}
});
