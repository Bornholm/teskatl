// Modèle et niveau de raisonnement. Claude Code choisit un modèle par un alias
// (« sonnet », « opus[1m] »), dont /config donne la liste, et annonce le modèle
// que l'alias désigne. Le niveau n'est connu qu'une fois une requête partie.

import type { ModelInfo, Reasoning } from "./protocol.ts";

/** Niveaux de /effort, du plus faible au plus fort. */
const LEVELS: readonly string[] = ["low", "medium", "high", "xhigh", "max"];

/** Ligne de /config. */
export interface ConfigRow {
	key: string;
	options?: readonly string[];
	isLocked?: boolean;
}

/** Réglage du raisonnement ; undefined si le modèle n'en a pas, ou s'il est inconnu. */
export function reasoningOf(level: unknown): Reasoning | undefined {
	return typeof level === "string" && LEVELS.includes(level) ? { level, levels: LEVELS } : undefined;
}

/** Alias qu'on peut choisir ; aucun si l'organisation fixe le modèle. */
export function aliases(rows: readonly ConfigRow[]): readonly string[] {
	const row = rows.find((r) => r.key === "model");
	return row && !row.isLocked ? (row.options ?? []) : [];
}

/** Le modèle courant, puis les alias. Tous les modèles de Claude Code lisent les images. */
export function listModels(rows: readonly ConfigRow[], current: string, reasoning: boolean): ModelInfo[] {
	const info = (id: string): ModelInfo => ({ id, images: true, ...(reasoning ? { reasoning } : {}), ...(id === current ? { current: true } : {}) });
	return [current, ...aliases(rows).filter((a) => a !== current)].map(info);
}
