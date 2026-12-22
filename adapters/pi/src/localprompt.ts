// Dialogues ouverts dans le terminal par l'agent ou ses extensions.
//
// L'agent prévient de l'ouverture et de la fermeture d'une période
// d'attente, sans dire quelle extension l'a ouverte, et fond les dialogues
// imbriqués ou simultanés dans la première. L'adaptateur le signale aux
// clients ; il n'ouvre lui-même aucun dialogue et ne répond à aucun.
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

import type { LocalPrompt } from "./protocol.ts";

/** Longueur maximale du titre transmis. */
const MAX_TITLE = 200;

const KINDS: Record<string, LocalPrompt["kind"]> = { confirm: "confirm", select: "select", input: "input", editor: "input" };

/** Dialogue à signaler, d'après le genre et le titre donnés par l'agent. */
export function localPrompt(kind: string, title?: string): LocalPrompt {
	const prompt: LocalPrompt = { kind: KINDS[kind] ?? "other" };
	const clean = cleanTitle(title);
	if (clean) prompt.title = clean;
	return prompt;
}

/** Première ligne du titre, sans séquences de terminal ni caractères de contrôle. */
function cleanTitle(title: string | undefined): string {
	const line = (title ?? "")
		.replace(/\u001b\[[0-9;?]*[ -/]*[@-~]/g, "")
		.trim()
		.split(/\r?\n/, 1)[0]
		.replace(/[\u0000-\u001f\u007f-\u009f]/g, "")
		.trim();
	const chars = [...line];
	return chars.length > MAX_TITLE ? `${chars.slice(0, MAX_TITLE).join("")}…` : line;
}
