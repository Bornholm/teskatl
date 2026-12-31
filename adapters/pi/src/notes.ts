// Messages que les extensions de l'agent mettent dans la conversation
// (pi.sendMessage, rôle custom) : retour d'un sous-agent en arrière-plan,
// résultat d'une recherche. Seuls ceux que Pi affiche partent aux clients.
//
// Pi n'annonce pas aux extensions un message ajouté hors d'un tour, ou à la
// fin d'un tour : NoteTracker les retrouve dans la conversation, à chaque
// début et fin de tour.
//
// Pi ne garde pas l'heure du message dans son entrée d'historique : la clé
// stable vient du type et du contenu.

import { createHash } from "node:crypto";
import type { Content, Event } from "./protocol.ts";
import { SHELL_TYPE } from "./shell.ts";

export interface ExtensionNote {
	customType?: string;
	display?: boolean;
	content?: unknown;
}

/** Événements d'un message d'extension ; aucun s'il n'est pas affiché ou s'il est vide. */
export function noteEvents(note: ExtensionNote, id: string, content: Content[], turnId?: string): Event[] {
	// Une commande de shell a déjà ses propres événements.
	if (note.customType === SHELL_TYPE) return [];
	if (note.display !== true || !content.some((c) => c.type !== "text" || c.text?.trim())) return [];
	const name = typeof note.customType === "string" && note.customType ? note.customType : "?";
	const hash = createHash("sha256").update(JSON.stringify([name, content])).digest("hex").slice(0, 24);
	const common = { message_id: id, role: "agent" as const, key: `custom:${hash}`, origin: { kind: "extension", name }, ...(turnId ? { turn_id: turnId } : {}) };
	return [
		{ kind: "message_started", ...common },
		{ kind: "message_ended", ...common, content, status: "complete" },
	];
}

interface NoteEntry extends ExtensionNote {
	type?: string;
	id?: string;
}

/** Suit les messages d'extension déjà transmis. */
export class NoteTracker {
	private readonly entries = new Set<string>();
	/** Messages transmis en direct, dont l'entrée n'a pas encore été vue. */
	private live: string[] = [];

	/** Note un message transmis en direct. */
	sent(note: ExtensionNote): void {
		this.live.push(signature(note));
		if (this.live.length > 1000) this.live.shift();
	}

	/** Entrées affichées de la conversation qui n'ont pas été transmises. */
	missed(branch: Iterable<unknown>): NoteEntry[] {
		const out: NoteEntry[] = [];
		for (const raw of branch) {
			const e = raw as NoteEntry;
			if (e.type !== "custom_message" || e.display !== true || !e.id || this.entries.has(e.id)) continue;
			this.entries.add(e.id);
			const i = this.live.indexOf(signature(e));
			if (i >= 0) this.live.splice(i, 1);
			else out.push(e);
		}
		return out;
	}
}

function signature(note: ExtensionNote): string {
	return JSON.stringify([note.customType, note.content]);
}
