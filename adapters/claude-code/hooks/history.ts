// Historique : la conversation enregistrée, en événements du modèle commun.

import type { Event } from "./protocol.ts";
import { args, output, text, typed } from "./text.ts";

/** Ligne rendue par $.session.messages({ last }). */
export interface Row {
	role: "user" | "assistant";
	text: string;
	uuid?: string;
	toolUses?: { tool_use_id: string; tool: string; input?: unknown; text?: string; isError?: boolean }[];
}

/** Taille visée d'un message d'historique, en caractères encodés. */
export const CHUNK = 512 << 10;

/**
 * Chaque événement porte la clé qu'il aurait eue en direct. Une commande n'y
 * figure que si une réponse la suit : les autres (/clear, /context) n'ont rien
 * demandé à l'agent. La date des lignes n'est pas connue.
 */
export function historyEvents(rows: readonly Row[]): Event[] {
	const out: Event[] = [];
	let command: Event[] = [];
	for (const row of rows) {
		const key = row.uuid;
		if (!key) continue;
		if (row.role === "user") {
			const t = typed(row.text);
			if (!t) continue;
			const m = { message_id: key, role: "user" as const, content: text(t.text), key };
			const events: Event[] = [
				{ kind: "message_started", ...m },
				{ kind: "message_ended", ...m, status: "complete" },
			];
			command = t.command ? events : [];
			if (!t.command) out.push(...events);
			continue;
		}
		out.push(...command);
		command = [];
		if (row.text.trim() !== "") {
			out.push({ kind: "message_started", message_id: key, role: "agent", key }, { kind: "message_ended", message_id: key, role: "agent", content: text(row.text), status: "complete", key });
		}
		for (const u of row.toolUses ?? []) {
			const key = `tool:${u.tool_use_id}`;
			out.push({ kind: "tool_call_started", key, tool_call: { id: u.tool_use_id, name: u.tool, status: "in_progress", ...args(u.input) } });
			// Sans résultat, l'appel n'a pas abouti : la session s'est arrêtée.
			const status = u.text === undefined || u.isError ? "failed" : "completed";
			out.push({ kind: "tool_call_ended", key, tool_call: { id: u.tool_use_id, status, ...output(u.text ?? "") } });
		}
	}
	return out;
}

/** Découpe l'historique en messages de taille raisonnable. */
export function chunks(events: Event[], max = CHUNK): Event[][] {
	const out: Event[][] = [];
	let chunk: Event[] = [];
	let size = 0;
	for (const ev of events) {
		const n = JSON.stringify(ev).length;
		if (chunk.length === 0 || size + n > max) {
			out.push((chunk = []));
			size = 0;
		}
		chunk.push(ev);
		size += n;
	}
	return out;
}
