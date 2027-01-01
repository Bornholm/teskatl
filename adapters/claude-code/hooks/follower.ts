// Suivi d'une conversation : ce que Claude Code annonce, traduit en messages
// du contrat local. Ce module ne dépend pas de Claude Code à l'exécution ; les
// noms et les états de l'agent s'arrêtent ici.
//
// Les sous-agents ne sont pas suivis : on voit l'appel qui les lance et son
// résultat. Leurs demandes d'approbation, elles, sont relayées : le terminal
// les pose à la personne comme les autres.

import type { Content, Event, Origin, Outgoing, Question, Questionnaire, QuestionResolution, Reasoning, Resolution, ToolCall } from "./protocol.ts";
import { reasoningOf } from "./models.ts";
import { answersOf } from "./questions.ts";
import { args, output, text, textOf, typed, type Block } from "./text.ts";

/** Ligne ajoutée à la conversation (session.append). */
export interface AppendedRow {
	door: string;
	uuid: string;
	origin?: { kind: string };
	message: { type: string; isMeta?: boolean; content: Block[] };
}

/** Outils dont le dialogue attend autre chose qu'un oui ou un non, quand Teskatl ne sait pas y répondre. */
const DIALOGS: Record<string, (input: any) => NonNullable<Event["local_prompt"]>> = {
	AskUserQuestion: (i) => ({ kind: "select", title: i?.questions?.[0]?.question }),
	ExitPlanMode: () => ({ kind: "confirm", title: "Plan à valider" }),
};

export const isDialog = (tool: string): boolean => Object.hasOwn(DIALOGS, tool);

/** Lignes d'utilisateur que personne n'a écrites. */
const AUTOMATIC = new Set(["task-notification", "peer", "peer-send-message", "projects-relay", "coordinator", "observer", "observer-activity", "engine"]);

type Ending = "answer" | "aborted" | "refusal" | "error";

interface Call {
	/** L'outil a été lancé. */
	ran?: boolean;
	/** L'appel n'a pas été permis. */
	refused?: boolean;
	ended?: boolean;
}

export interface Pending {
	id: string;
	call: string;
	done: (r: Resolution) => void;
}

interface Asked {
	q: Questionnaire;
	call: string;
	done: (r: QuestionResolution) => void;
}

export class Follower {
	/** Le tour en cours. */
	turn: string | undefined;
	/** Ce tour n'est que celui de commandes de shell : l'agent est libre. */
	private shellTurn: string | undefined;
	/** Commandes de shell en cours, et le tour où chacune a commencé. */
	private shells = new Map<string, string | undefined>();
	private readonly out: (m: Outgoing) => void;
	private readonly prefix: string;
	private n = 0;
	private stopped = false;
	private lastText = "";
	model: string | undefined;
	reasoning: Reasoning | undefined;
	/** Message de l'agent en cours d'écriture. */
	private message: { id: string; content: { type: "text" | "thought"; text: string }[] } | undefined;
	/** Ce que la personne a tapé et qui attend son tour. */
	private held: { uuid: string; text: string; command: boolean }[] = [];
	/** Consignes tapées pendant un tour, pas encore lues par l'agent. */
	private queued: string[] = [];
	/** Instructions de clients, pour relier leur message à leur commande. */
	private expected: { text: string; origin: Origin; shown: Content[] }[] = [];
	private calls = new Map<string, Call>();
	/** Appels que Claude Code va soumettre à la personne. */
	private asked: { id: string; name: string; input: string }[] = [];
	private pending = new Map<string, Pending>();
	private questions = new Map<string, Asked>();
	/** Un dialogue du terminal est annoncé. */
	private dialog = false;

	/** prefix distingue les identifiants de deux instances pour une même conversation. */
	constructor(prefix: string, out: (m: Outgoing) => void, model?: string, reasoning?: Reasoning) {
		this.prefix = prefix;
		this.out = out;
		this.model = model;
		this.reasoning = reasoning;
	}

	/** L'agent travaille. */
	get busy(): boolean {
		return this.turn !== undefined && this.turn !== this.shellTurn;
	}

	private emit(event: Event): void {
		this.out({ type: "event", event });
	}

	private id(kind: string): string {
		return `${this.prefix}.${kind}${++this.n}`;
	}

	// --- Instructions des clients ---

	/** Annonce une instruction envoyée par un client ; shown est ce que les clients en voient. */
	expect(said: string, origin: Origin, shown: Content[] = text(said)): void {
		this.expected.push({ text: said, origin, shown });
		if (this.expected.length > 100) this.expected.shift();
	}

	/** Oublie une instruction refusée. */
	forget(commandId: string): void {
		this.expected = this.expected.filter((e) => e.origin.command_id !== commandId);
	}

	private user(uuid: string, s: string): void {
		const i = this.expected.findIndex((e) => e.text.trim() === s.trim());
		const { origin, shown } = i >= 0 ? (this.expected.splice(i, 1)[0] as Follower["expected"][number]) : { origin: { kind: "local_ui" as const }, shown: text(s) };
		const m = { turn_id: this.turn, message_id: uuid, role: "user" as const, content: shown, key: uuid, origin };
		this.emit({ kind: "message_started", ...m });
		this.emit({ kind: "message_ended", ...m, status: "complete" });
	}

	private flushHeld(): void {
		for (const h of this.held.splice(0)) this.user(h.uuid, h.text);
	}

	/** Une commande locale a fini : elle n'ouvre pas de tour, sa sortie est tout ce qu'on en voit. */
	commandDone(result: string | undefined): void {
		if (this.busy) return;
		this.flushHeld();
		if (!result?.trim()) return;
		const m = { message_id: this.id("m"), role: "agent" as const };
		this.emit({ kind: "message_started", ...m });
		this.emit({ kind: "message_ended", ...m, content: text(result), status: "complete" });
	}

	// --- Tour ---

	turnStart(turnId: string): void {
		if (this.turn === turnId) return;
		if (this.turn) this.closeTurn(this.busy ? "aborted" : "answer");
		this.turn = turnId;
		this.stopped = false;
		this.lastText = "";
		this.emit({ kind: "turn_started", turn_id: turnId });
		this.flushHeld();
	}

	/** Une requête part vers le modèle. */
	step(turnId: string, model: string | undefined, effort?: unknown): void {
		// Tour commencé avant le chargement du mod.
		this.turnStart(turnId);
		const reasoning = reasoningOf(effort);
		const moved = model !== undefined && model !== this.model;
		// Le premier niveau lu n'est pas un changement : sans origine, les
		// clients ne le montrent pas comme tel.
		if (moved || reasoning?.level !== this.reasoning?.level) this.configured(model ?? this.model, reasoning, moved || this.reasoning ? { kind: "local_ui" } : undefined);
	}

	/** Le modèle ou le niveau de raisonnement change. */
	configured(model: string | undefined, reasoning: Reasoning | undefined, origin: Origin | undefined): void {
		// Un réglage sans niveau dit que le modèle n'en a plus.
		const said = reasoning ?? (this.reasoning ? { level: "", levels: [] } : undefined);
		this.model = model;
		this.reasoning = reasoning;
		this.emit({ kind: "session_updated", model, ...(said ? { reasoning: said } : {}), ...(origin ? { origin } : {}) });
	}

	/** La conversation change de nom. */
	named(title: string, origin: Origin): void {
		this.emit({ kind: "session_updated", title, origin });
	}

	/** La personne, ou un client, interrompt le tour. */
	stop(): void {
		this.stopped = true;
		this.cancelWaits();
	}

	turnEnd(turnId: string, reason: Ending): void {
		if (this.turn !== turnId) return;
		this.closeTurn(reason);
		// Une commande de shell encore en cours reste interruptible.
		if (this.shells.size > 0) this.openShellTurn();
	}

	private closeTurn(reason: Ending): void {
		this.stepEnd();
		this.cancelWaits();
		for (const [id, c] of this.calls) {
			if (!c.ended) this.emit({ kind: "tool_call_ended", turn_id: this.turn, key: `tool:${id}`, tool_call: { id, status: c.ran ? "failed" : "refused" } });
		}
		this.calls.clear();
		this.asked = [];
		const stop = this.stopped ? "cancelled" : ({ answer: "end_turn", aborted: "cancelled", refusal: "refusal", error: "error" } as const)[reason];
		const ev: Event = { kind: "turn_ended", turn_id: this.turn, stop_reason: stop };
		if (stop === "error" && this.lastText) ev.error = this.lastText;
		this.emit(ev);
		this.turn = undefined;
		this.shellTurn = undefined;
	}

	// --- Commandes de shell d'un client ---

	/**
	 * Une commande démarre. Hors d'un tour, elle en ouvre un : les clients la
	 * voient en cours et peuvent l'interrompre.
	 */
	shellStart(command: string, origin: Origin, shown: Content[]): string {
		const id = this.id("sh");
		if (!this.turn) this.openShellTurn();
		this.shells.set(id, this.turn);
		const m = { turn_id: this.turn, message_id: this.id("m"), role: "user" as const, content: shown, origin };
		this.emit({ kind: "message_started", ...m });
		this.emit({ kind: "message_ended", ...m, status: "complete" });
		this.emit({ kind: "tool_call_started", turn_id: this.turn, key: `tool:${id}`, tool_call: { id, name: "shell", status: "in_progress", ...args({ command }) } });
		return id;
	}

	private openShellTurn(): void {
		this.turn = this.shellTurn = this.id("t");
		this.stopped = false;
		this.lastText = "";
		this.emit({ kind: "turn_started", turn_id: this.turn });
	}

	shellOutput(id: string, out: Pick<ToolCall, "output" | "truncated">): void {
		if (out.output) this.emit({ kind: "tool_call_updated", turn_id: this.shells.get(id), tool_call: { id, ...out } });
	}

	shellEnd(id: string, ok: boolean, out: Pick<ToolCall, "output" | "truncated">): void {
		const turn_id = this.shells.get(id);
		this.shells.delete(id);
		this.emit({ kind: "tool_call_ended", turn_id, key: `tool:${id}`, tool_call: { id, status: ok ? "completed" : "failed", ...out } });
		if (this.shellTurn && this.shells.size === 0) this.closeTurn("answer");
	}

	// --- Réponse de l'agent ---

	chunk(part: "text" | "thought", s: string): void {
		if (!s) return;
		if (!this.message) {
			this.message = { id: this.id("m"), content: [] };
			this.emit({ kind: "message_started", turn_id: this.turn, message_id: this.message.id, role: "agent" });
		}
		const last = this.message.content.at(-1);
		if (last?.type === part) last.text += s;
		else this.message.content.push({ type: part, text: s });
		this.emit({ kind: "message_delta", turn_id: this.turn, message_id: this.message.id, part, text: s });
	}

	/** Fin de la réponse du modèle : un message sans ligne enregistrée finit ici. */
	stepEnd(): void {
		if (this.message) this.endMessage(this.stopped);
	}

	private endMessage(cancelled: boolean, key?: string): void {
		const m = this.message as NonNullable<Follower["message"]>;
		this.message = undefined;
		this.emit({ kind: "message_ended", turn_id: this.turn, message_id: m.id, role: "agent", content: m.content, status: cancelled ? "cancelled" : "complete", ...(key ? { key } : {}) });
	}

	/** Un texte de l'agent est enregistré : sa version fait foi. */
	private agentText(uuid: string, s: string): void {
		this.lastText = s;
		if (!this.message) {
			this.message = { id: this.id("m"), content: [] };
			this.emit({ kind: "message_started", turn_id: this.turn, message_id: this.message.id, role: "agent", key: uuid });
		}
		this.message.content = [...this.message.content.filter((c) => c.type === "thought"), { type: "text", text: s }];
		this.endMessage(this.stopped, uuid);
	}

	// --- Lignes de la conversation principale ---

	row({ door, uuid, origin, message }: AppendedRow): void {
		if (message.isMeta) return;
		if (message.type === "assistant") {
			for (const b of message.content) {
				if (b.type === "text" && b.text?.trim()) this.agentText(uuid, b.text);
				else if (b.type === "tool_use" && b.id) this.toolStart(b.id, b.name ?? "?", b.input);
			}
			return;
		}
		if (door === "delivery" && origin?.kind === "plugin") {
			// Consigne d'un client lue pendant le tour : son texte est entouré
			// d'une explication pour l'agent.
			const s = textOf(message.content);
			const sent = this.expected.find((e) => s.includes(e.text.trim()));
			if (sent) this.user(uuid, sent.text);
			return;
		}
		if (message.type !== "user") return;
		if (door === "tool-result") {
			for (const b of message.content) if (b.type === "tool_result" && b.tool_use_id) this.toolEnd(b.tool_use_id, textOf(b.content), b.is_error === true);
			return;
		}
		const said = textOf(message.content);
		// Échap dans un dialogue : le tour finit comme une réponse ordinaire,
		// seule cette ligne dit qu'il est interrompu.
		if (door === "note" && this.turn && said.startsWith("[Request interrupted by user")) this.stopped = true;
		const t = typed(said);
		if (!t) return;
		if (door === "queue") {
			// Deux lignes par consigne : quand elle est mise en attente, puis
			// quand l'agent la lit.
			const i = this.queued.indexOf(t.text);
			if (i < 0) {
				this.queued.push(t.text);
				return;
			}
			this.queued.splice(i, 1);
			this.user(uuid, t.text);
			return;
		}
		if (door !== "prompt" && door !== "command") return;
		if (door === "prompt" && AUTOMATIC.has(origin?.kind ?? "")) return;
		// Une consigne que le tour précédent n'a pas lue ouvre le suivant.
		const i = this.queued.indexOf(t.text);
		if (i >= 0) this.queued.splice(i, 1);
		if (this.busy && door === "prompt") {
			this.user(uuid, t.text);
			return;
		}
		// Une commande restée sans tour laisse la place à ce qui la suit.
		this.held = this.held.filter((h) => !h.command);
		this.held.push({ uuid, ...t });
	}

	// --- Outils ---

	private toolStart(id: string, name: string, input: unknown): void {
		this.calls.set(id, {});
		this.emit({ kind: "tool_call_started", turn_id: this.turn, key: `tool:${id}`, tool_call: { id, name, status: "pending", ...args(input) } });
	}

	private toolEnd(id: string, s: string, isError: boolean): void {
		const c = this.calls.get(id);
		// Résultat d'un appel d'avant le chargement du mod.
		if (!c || c.ended) return;
		c.ended = true;
		this.emit({ kind: "tool_call_ended", turn_id: this.turn, key: `tool:${id}`, tool_call: { id, status: c.refused && !c.ran ? "refused" : isError ? "failed" : "completed", ...output(s) } });
	}

	/** Verdict des règles d'autorisation, avant tout dialogue. */
	checked(id: string | undefined, name: string, input: unknown, decision: string): void {
		if (!id) return;
		if (decision === "ask") this.asked.push({ id, name, input: JSON.stringify(input) });
		const c = this.calls.get(id);
		if (c && decision === "deny") c.refused = true;
	}

	/** L'outil est lancé : le terminal a accepté ce qui attendait encore. */
	ran(id: string | undefined): void {
		if (!id) return;
		this.asked = this.asked.filter((a) => a.id !== id);
		this.settleCall(id, { outcome: "accepted", decided_by: { kind: "local_ui" } });
		const c = this.calls.get(id);
		if (!c || c.ran) return;
		c.ran = true;
		this.emit({ kind: "tool_call_updated", turn_id: this.turn, tool_call: { id, status: "in_progress" } });
	}

	/** L'appel est fini, lancé ou non : le terminal a refusé ce qui attendait encore. */
	returned(id: string | undefined): void {
		if (!id) return;
		this.asked = this.asked.filter((a) => a.id !== id);
		this.settleCall(id, { outcome: "denied", decided_by: { kind: "local_ui" } });
		this.closeQuestions(id, { outcome: "declined", decided_by: { kind: "local_ui" } });
	}

	dialogOpened(tool: string, input: unknown): void {
		const prompt = DIALOGS[tool]?.(input);
		if (!prompt) return;
		this.dialog = true;
		const { title, ...rest } = prompt;
		this.emit({ kind: "local_prompt_opened", turn_id: this.turn, local_prompt: { ...rest, ...(title ? { title } : {}) } });
	}

	dialogClosed(): void {
		if (!this.dialog) return;
		this.dialog = false;
		this.emit({ kind: "local_prompt_closed", turn_id: this.turn });
	}

	// --- Approbations ---

	/** L'appel que Claude Code soumet à la personne. */
	private callOf(name: string, input: unknown): string {
		const json = JSON.stringify(input);
		const found = this.asked.find((a) => a.name === name && a.input === json) ?? this.asked.find((a) => a.name === name);
		this.asked = this.asked.filter((a) => a !== found);
		return found?.id ?? this.id("c");
	}

	/** Soumet une demande aux clients ; done reçoit l'issue, une seule fois. */
	request(name: string, input: unknown, done: (r: Resolution) => void): string {
		const call = this.callOf(name, input);
		const id = this.id("ap");
		this.pending.set(id, { id, call, done });
		this.out({ type: "approval_request", approval: { id, turn_id: this.turn, source: "agent", tool_call: { id: call, name, ...args(input) } } });
		return id;
	}

	/** Fixe l'issue d'une demande ; faux si une autre l'a précédée. */
	settle(id: string, resolution: Resolution): boolean {
		const p = this.pending.get(id);
		if (!p) return false;
		this.pending.delete(id);
		const c = this.calls.get(p.call);
		if (c && resolution.outcome !== "accepted") c.refused = true;
		this.out({ type: "approval_result", approval_id: id, resolution });
		p.done(resolution);
		return true;
	}

	private settleCall(call: string, resolution: Resolution): void {
		for (const p of [...this.pending.values()]) if (p.call === call) this.settle(p.id, resolution);
	}

	// --- Questions ---

	/** Pose les questions d'un appel aux clients ; done reçoit l'issue, une seule fois. */
	ask(name: string, input: unknown, questions: Question[], done: (r: QuestionResolution) => void): void {
		const call = this.callOf(name, input);
		const q: Questionnaire = { id: this.id("q"), turn_id: this.turn, tool_call_id: call, questions };
		this.questions.set(q.id, { q, call, done });
		this.emit({ kind: "question_asked", turn_id: this.turn, key: q.id, questionnaire: q });
	}

	/** Clôt un questionnaire ; faux s'il l'était déjà. */
	closeQuestion(id: string, resolution: QuestionResolution): boolean {
		const a = this.questions.get(id);
		if (!a) return false;
		this.questions.delete(id);
		const c = this.calls.get(a.call);
		if (c && resolution.outcome !== "answered") c.refused = true;
		this.emit({ kind: "question_closed", turn_id: a.q.turn_id, key: id, questionnaire: { ...a.q, resolution } });
		a.done(resolution);
		return true;
	}

	private closeQuestions(call: string, resolution: QuestionResolution): void {
		for (const { q, call: c } of [...this.questions.values()]) if (c === call) this.closeQuestion(q.id, resolution);
	}

	/** L'outil a rendu les réponses données au terminal. */
	answered(call: string | undefined, result: unknown): void {
		for (const a of [...this.questions.values()]) {
			if (a.call !== call) continue;
			const answers = answersOf(a.q.questions, result);
			// Sans réponse, returned dira que la personne n'a pas répondu.
			if (answers) this.closeQuestion(a.q.id, { outcome: "answered", answers, decided_by: { kind: "local_ui" } });
		}
	}

	/** Retire ce qui attend la personne : demandes et questions. */
	cancelWaits(): void {
		for (const id of [...this.questions.keys()]) this.closeQuestion(id, { outcome: "closed", decided_by: { kind: "cancellation" } });
		for (const id of [...this.pending.keys()]) this.settle(id, { outcome: "cancelled", decided_by: { kind: "cancellation" } });
	}
}
