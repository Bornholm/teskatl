// Questions de l'agent (outil AskUserQuestion), traduites du et vers le
// contrat. Claude Code repère une question par son texte, et rend une réponse
// en une seule chaîne : les libellés retenus, puis le texte libre, séparés par
// des virgules.

import type { Question, QuestionAnswer, QuestionReply } from "./protocol.ts";

export const ASK_TOOL = "AskUserQuestion";

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const str = (v: unknown): string => (typeof v === "string" ? v : "");

/** Questions d'un appel ; undefined si leur forme n'est pas reconnue. */
export function questionsOf(input: unknown): Question[] | undefined {
	const list = isRecord(input) ? input.questions : undefined;
	if (!Array.isArray(list) || list.length === 0) return undefined;
	const questions: Question[] = [];
	for (const q of list) {
		if (!isRecord(q) || !str(q.question).trim()) return undefined;
		const options = q.options ?? [];
		if (!Array.isArray(options) || !options.every((o) => isRecord(o) && str(o.label))) return undefined;
		questions.push({
			...(str(q.header) ? { header: str(q.header) } : {}),
			text: str(q.question),
			...(q.multiSelect === true ? { multiple: true } : {}),
			options: options.map((o) => ({ label: str(o.label), ...(str(o.description) ? { description: str(o.description) } : {}), ...(o.preview ? { preview: true } : {}) })),
			free_text: true,
		});
	}
	return questions;
}

/** Ce que l'outil attend dans ses arguments pour une réponse donnée ailleurs qu'au terminal. */
export function inputOf(questions: Question[], reply: Pick<QuestionReply, "answers" | "note">): { answers: Record<string, string>; annotations?: Record<string, { notes: string }> } {
	const answers: Record<string, string> = {};
	const notes: Record<string, { notes: string }> = {};
	for (const a of reply.answers ?? []) {
		const q = questions[a.question];
		if (!q) continue;
		answers[q.text] = [...(a.options ?? []).map((i) => q.options?.[i]?.label), a.text?.trim()].filter(Boolean).join(", ");
		if (a.note?.trim()) notes[q.text] = { notes: a.note.trim() };
	}
	// L'outil n'a pas de note d'ensemble : elle suit celle de la dernière question.
	const last = questions.at(-1);
	if (reply.note?.trim() && last) notes[last.text] = { notes: [notes[last.text]?.notes, `Pour l'ensemble : ${reply.note.trim()}`].filter(Boolean).join("\n") };
	return { answers, ...(Object.keys(notes).length > 0 ? { annotations: notes } : {}) };
}

/** Choix et texte libre d'une réponse ; un libellé peut contenir une virgule. */
function answerOf(q: Question, said: string): Pick<QuestionAnswer, "options" | "text"> {
	const labels = (q.options ?? []).map((o, i) => ({ label: o.label, i })).sort((a, b) => b.label.length - a.label.length);
	const options: number[] = [];
	let rest = said.trim();
	while (rest && (q.multiple || options.length === 0)) {
		const found = labels.find(({ label, i }) => !options.includes(i) && (rest === label || (q.multiple && rest.startsWith(`${label}, `))));
		if (!found) break;
		options.push(found.i);
		rest = rest.slice(found.label.length + 2);
	}
	return { ...(options.length > 0 ? { options } : {}), ...(rest ? { text: rest } : {}) };
}

/** Réponses données au terminal, lues dans le résultat de l'outil ; undefined s'il n'y en a pas. */
export function answersOf(questions: Question[], result: unknown): QuestionAnswer[] | undefined {
	if (!isRecord(result) || !isRecord(result.answers)) return undefined;
	const annotations = isRecord(result.annotations) ? result.annotations : {};
	const out: QuestionAnswer[] = [];
	for (const [question, q] of questions.entries()) {
		const said = str(result.answers[q.text]);
		if (!said.trim()) continue;
		const about = annotations[q.text];
		const note = isRecord(about) ? str(about.notes) : "";
		out.push({ question, ...answerOf(q, said), ...(note ? { note } : {}) });
	}
	return out.length > 0 ? out : undefined;
}
