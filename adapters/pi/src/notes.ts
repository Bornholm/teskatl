// Messages que les extensions de l'agent mettent dans la conversation
// (pi.sendMessage, rôle custom) : retour d'un sous-agent en arrière-plan,
// résultat d'une recherche. Seuls ceux que Pi affiche partent aux clients.
//
// Pi ne garde pas l'heure du message dans son entrée d'historique : la clé
// stable vient du type et du contenu.

import { createHash } from "node:crypto";
import type { Content, Event } from "./protocol.ts";

export interface ExtensionNote {
	customType?: string;
	display?: boolean;
	content?: unknown;
}

/** Événements d'un message d'extension ; aucun s'il n'est pas affiché ou s'il est vide. */
export function noteEvents(note: ExtensionNote, id: string, content: Content[], turnId?: string): Event[] {
	if (note.display !== true || !content.some((c) => c.type !== "text" || c.text?.trim())) return [];
	const name = typeof note.customType === "string" && note.customType ? note.customType : "?";
	const hash = createHash("sha256").update(JSON.stringify([name, content])).digest("hex").slice(0, 24);
	const common = { message_id: id, role: "agent" as const, key: `custom:${hash}`, origin: { kind: "extension", name }, ...(turnId ? { turn_id: turnId } : {}) };
	return [
		{ kind: "message_started", ...common },
		{ kind: "message_ended", ...common, content, status: "complete" },
	];
}
