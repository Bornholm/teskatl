// Questions que l'agent pose par l'extension rpiv-ask-user-question.
//
// Cette extension publie un contrat stable sur le bus d'événements partagé
// (son fichier events.ts) : elle annonce ses questions, dit quand l'attente
// commence et finit, et accepte une réponse venue d'ailleurs que du
// terminal. Les noms de canaux et les formes utiles sont recopiés ici : la
// dépendance est au contrat, pas au paquet.
//
//   rpiv:ask-user:prompt         questions, avec l'identifiant de l'appel
//   rpiv:ask-user:blocked        début et fin de l'attente
//   rpiv:ask-user:answer         réponse, émise par l'adaptateur
//   rpiv:ask-user:answer-result  verdict : la première réponse l'emporte
//
// Le bus est ouvert à toutes les extensions : ce qui en vient est contrôlé,
// et ignoré s'il ne convient pas.
//
// La réponse donnée au terminal n'est pas dans ces événements. Elle est lue
// dans le résultat de l'appel (details), qui suit la fin de l'attente ; s'il
// manque ou change de forme, le questionnaire est clos sans réponse connue.
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

import { Codes, type CommandAck, type Event, type Question, type QuestionAnswer, type Questionnaire, type QuestionReply, type QuestionResolution } from "./protocol.ts";

/** Outil de l'extension : sa présence fait déclarer la capacité. */
export const ASK_TOOL = "ask_user_question";

export const Channels = {
	prompt: "rpiv:ask-user:prompt",
	blocked: "rpiv:ask-user:blocked",
	answer: "rpiv:ask-user:answer",
	answerResult: "rpiv:ask-user:answer-result",
} as const;

export interface QuestionDeps {
	/** Émet sur le bus partagé des extensions. */
	emit(channel: string, data: unknown): void;
	publish(event: Event): void;
	sendAck(ack: CommandAck): void;
	currentTurn(): string | undefined;
	newId(): string;
	log?(msg: string): void;
	/** Attente du verdict, en ms. */
	verdictMs?: number;
	/** Attente du résultat de l'appel après la fin de l'attente, en ms. */
	resultMs?: number;
}

type Timer = ReturnType<typeof setTimeout>;

interface Open {
	q: Questionnaire;
	toolCallId: string;
	/** L'attente est finie : l'issue vient du résultat de l'appel, ou de ce délai. */
	ending?: Timer;
	/** Fermé par l'adaptateur, sur interruption du tour. */
	dismissed?: boolean;
}

// Bornes de ce qui est accepté du bus.
const MAX_OPEN = 16;
const MAX_QUESTIONS = 16;
const MAX_OPTIONS = 32;
const MAX_TEXT = 8000;

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);

function text(v: unknown): string {
	return typeof v === "string" ? v.slice(0, MAX_TEXT) : "";
}

function timer(fn: () => void, ms: number): Timer {
	const t = setTimeout(fn, ms);
	t.unref?.();
	return t;
}

/** Lit les questions annoncées ; undefined si l'annonce ne convient pas. */
export function parseQuestions(data: unknown): { toolCallId: string; questions: Question[] } | undefined {
	if (!isRecord(data) || typeof data.toolCallId !== "string" || data.toolCallId === "") return undefined;
	if (!Array.isArray(data.questions) || data.questions.length === 0 || data.questions.length > MAX_QUESTIONS) return undefined;
	const questions: Question[] = [];
	for (const q of data.questions) {
		if (!isRecord(q) || text(q.question).trim() === "") return undefined;
		if (!Array.isArray(q.options) || q.options.length > MAX_OPTIONS) return undefined;
		// Le contrat admet une réponse libre à toute question.
		const question: Question = { text: text(q.question), free_text: true, options: [] };
		if (text(q.header)) question.header = text(q.header);
		if (q.multiSelect === true) question.multiple = true;
		for (const o of q.options) {
			if (!isRecord(o) || text(o.label) === "") return undefined;
			question.options?.push({
				label: text(o.label),
				...(text(o.description) ? { description: text(o.description) } : {}),
				...(o.hasPreview === true ? { preview: true } : {}),
			});
		}
		questions.push(question);
	}
	return { toolCallId: data.toolCallId, questions };
}

/** Issue d'un questionnaire d'après le résultat de l'appel. */
export function resolutionOf(q: Questionnaire, details: unknown): QuestionResolution {
	const closed: QuestionResolution = { outcome: "closed", decided_by: { kind: "cancellation" } };
	if (!isRecord(details) || !Array.isArray(details.answers) || details.error) return closed;
	const note = text(details.globalNote);
	const rest = { ...(note ? { note } : {}), decided_by: { kind: "local_ui" as const } };
	if (details.cancelled === true) return { outcome: "declined", ...rest };
	if (details.cancelled !== false) return closed;
	const answers: QuestionAnswer[] = [];
	for (const a of details.answers) {
		if (!isRecord(a) || !Number.isInteger(a.questionIndex)) continue;
		const question = q.questions[a.questionIndex as number];
		if (!question) continue;
		const labels = a.kind === "option" ? [a.answer] : Array.isArray(a.selected) ? a.selected : [];
		const options = labels.map((l) => (question.options ?? []).findIndex((o) => o.label === l)).filter((i) => i >= 0);
		const answer: QuestionAnswer = { question: a.questionIndex as number };
		if (options.length > 0) answer.options = options;
		if (a.kind !== "option" && text(a.answer)) answer.text = text(a.answer);
		if (text(a.notes)) answer.note = text(a.notes);
		answers.push(answer);
	}
	return { outcome: "answered", answers, ...rest };
}

export class QuestionManager {
	private readonly deps: QuestionDeps;
	/** Questionnaires ouverts, par identifiant d'appel. */
	private readonly open = new Map<string, Open>();
	/** Identifiants des derniers questionnaires clos. */
	private readonly closed = new Set<string>();
	/** Réponses parties, en attente de verdict, par commande. */
	private readonly sent = new Map<string, { entry: Open; reply: QuestionReply; timer: Timer }>();

	constructor(deps: QuestionDeps) {
		this.deps = deps;
	}

	/** Questionnaires ouverts, pour l'annonce au démon. */
	get pending(): Questionnaire[] {
		return [...this.open.values()].map((o) => o.q);
	}

	onPrompt(data: unknown): void {
		const parsed = parseQuestions(data);
		if (!parsed || this.open.has(parsed.toolCallId) || this.open.size >= MAX_OPEN) {
			this.deps.log?.("annonce de questions ignorée");
			return;
		}
		const q: Questionnaire = { id: `q-${this.deps.newId()}`, turn_id: this.deps.currentTurn(), tool_call_id: parsed.toolCallId, questions: parsed.questions };
		this.open.set(parsed.toolCallId, { q, toolCallId: parsed.toolCallId });
		this.deps.publish({ kind: "question_asked", turn_id: q.turn_id, key: q.id, questionnaire: q });
	}

	onBlocked(data: unknown): void {
		if (!isRecord(data) || data.active !== false || typeof data.toolCallId !== "string") return;
		const entry = this.open.get(data.toolCallId);
		if (!entry || entry.ending) return;
		// Répondu au terminal, refusé ou en erreur : le résultat de l'appel,
		// qui suit, le dira.
		entry.ending = timer(() => this.close(entry, resolutionOf(entry.q, undefined)), this.deps.resultMs ?? 1000);
	}

	/** Fin d'un appel d'outil, avec les détails de son résultat. */
	onToolEnd(toolCallId: string, details: unknown): void {
		const entry = this.open.get(toolCallId);
		if (entry) this.close(entry, resolutionOf(entry.q, entry.dismissed ? undefined : details));
	}

	/** Réponse d'un client : elle part sur le bus, le verdict décide. */
	onReply(r: QuestionReply): void {
		if (!r || typeof r.command_id !== "string" || r.command_id === "") return;
		if (this.sent.has(r.command_id)) return;
		const entry = [...this.open.values()].find((o) => o.q.id === r.questionnaire_id);
		if (!entry || entry.ending || entry.dismissed) {
			const known = entry || this.closed.has(r.questionnaire_id);
			this.reject(r, known ? Codes.questionClosed : Codes.unknownQuestion, `questionnaire ${known ? "déjà clos" : "inconnu"}`);
			return;
		}
		const wait = timer(() => {
			this.sent.delete(r.command_id);
			this.reject(r, Codes.notConfirmed, "l'extension n'a pas confirmé la réponse : résultat inconnu");
		}, this.deps.verdictMs ?? 5000);
		// Le verdict peut arriver avant le retour d'emit.
		this.sent.set(r.command_id, { entry, reply: r, timer: wait });
		const note = r.note ? { globalNote: r.note } : {};
		this.deps.emit(Channels.answer, {
			toolCallId: entry.toolCallId,
			requestId: r.command_id,
			...note,
			...(r.decline
				? { cancel: true }
				: {
						answers: (r.answers ?? []).map((a) => ({
							questionIndex: a.question,
							...(a.options?.length ? { optionIndexes: a.options } : {}),
							...(a.text ? { text: a.text } : {}),
							...(a.note ? { notes: a.note } : {}),
						})),
					}),
		});
	}

	onAnswerResult(data: unknown): void {
		if (!isRecord(data) || typeof data.requestId !== "string") return;
		const s = this.sent.get(data.requestId);
		if (!s || data.toolCallId !== s.entry.toolCallId || typeof data.ok !== "boolean") return;
		this.sent.delete(data.requestId);
		clearTimeout(s.timer);
		const r = s.reply;
		if (!data.ok) {
			const code = data.code === "not_found" ? Codes.questionClosed : data.code === "unsupported_host" ? Codes.agentRejected : Codes.badRequest;
			this.reject(r, code, text(data.reason) || "réponse refusée par l'extension");
			return;
		}
		this.close(s.entry, {
			outcome: r.decline ? "declined" : "answered",
			...(r.answers?.length ? { answers: r.answers } : {}),
			...(r.note ? { note: r.note } : {}),
			decided_by: { kind: "client", client: r.origin?.client, command_id: r.command_id },
		});
		this.deps.sendAck({ type: "command_ack", command_id: r.command_id, status: "accepted" });
	}

	/**
	 * Ferme les questionnaires ouverts après l'interruption du tour : leur
	 * dialogue n'écoute pas le signal d'abandon et retiendrait le tour.
	 */
	dismiss(): void {
		for (const entry of [...this.open.values()]) {
			if (entry.ending) continue;
			entry.dismissed = true;
			this.deps.emit(Channels.answer, { toolCallId: entry.toolCallId, cancel: true });
		}
	}

	/** Plus aucun appel n'est en cours : ce qui reste ouvert est clos. */
	closeAll(): void {
		for (const entry of [...this.open.values()]) this.close(entry, resolutionOf(entry.q, undefined));
	}

	private close(entry: Open, resolution: QuestionResolution): void {
		if (entry.ending) clearTimeout(entry.ending);
		if (this.open.get(entry.toolCallId) !== entry) return;
		this.open.delete(entry.toolCallId);
		this.closed.add(entry.q.id);
		if (this.closed.size > 256) this.closed.delete(this.closed.values().next().value as string);
		this.deps.publish({ kind: "question_closed", turn_id: entry.q.turn_id, key: entry.q.id, questionnaire: { ...entry.q, resolution } });
	}

	private reject(r: QuestionReply, code: string, message: string): void {
		this.deps.sendAck({ type: "command_ack", command_id: r.command_id, status: "rejected", code, message });
	}
}
