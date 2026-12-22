// Liste de tâches de l'agent, tenue par l'extension rpiv-todo.
//
// Le résultat de son outil porte la liste entière dans details, et chaque
// changement est aussi gardé dans la conversation, dans une entrée
// rpiv-todo-state. Sa documentation (docs/tool-schema.md, « Persistence »)
// en fait son format d'enregistrement, qu'elle relit d'une version à
// l'autre. Ce n'est pas un contrat promis à d'autres extensions : une forme
// inconnue est ignorée, sans liste de tâches et sans erreur.
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

import type { Task, TaskList } from "./protocol.ts";

export const TODO_TOOL = "todo";
const STATE_ENTRY = "rpiv-todo-state";

const MAX_TASKS = 200;
const MAX_TITLE = 500;

/** Lit une liste de tâches ; undefined si la forme n'est pas la bonne. */
export function parseTasks(details: unknown): TaskList | undefined {
	const d = details as { tasks?: unknown; nextId?: unknown } | null | undefined;
	if (!d || typeof d !== "object" || !Array.isArray(d.tasks) || !Number.isSafeInteger(d.nextId)) return undefined;
	const items: Task[] = [];
	for (const raw of d.tasks) {
		const t = raw as Record<string, unknown> | null;
		if (!t || typeof t !== "object" || !Number.isSafeInteger(t.id) || typeof t.subject !== "string") return undefined;
		if (t.status === "deleted") continue;
		if (t.status !== "pending" && t.status !== "in_progress" && t.status !== "completed") return undefined;
		const task: Task = { id: String(t.id), title: t.subject.slice(0, MAX_TITLE), status: t.status };
		if (t.status === "in_progress" && typeof t.activeForm === "string" && t.activeForm) task.activity = t.activeForm.slice(0, MAX_TITLE);
		if (Array.isArray(t.blockedBy)) {
			const ids = t.blockedBy.filter((id) => Number.isSafeInteger(id)).map(String);
			if (ids.length > 0) task.depends_on = ids;
		}
		items.push(task);
	}
	return { items: items.slice(0, MAX_TASKS) };
}

interface Entry {
	type?: string;
	customType?: string;
	data?: unknown;
	message?: { role?: string; toolName?: string; details?: unknown };
}

/**
 * Dernière liste de la branche courante. Comme le fait l'extension, une
 * entrée d'état l'emporte sur les résultats d'outil.
 */
export function tasksOf(entries: Iterable<unknown>): TaskList | undefined {
	let state: TaskList | undefined;
	let result: TaskList | undefined;
	for (const raw of entries) {
		const e = raw as Entry;
		if (e.type === "custom" && e.customType === STATE_ENTRY) state = parseTasks(e.data) ?? state;
		else if (e.type === "message" && e.message?.role === "toolResult" && e.message.toolName === TODO_TOOL) result = parseTasks(e.message.details) ?? result;
	}
	return state ?? result;
}
