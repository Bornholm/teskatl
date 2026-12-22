// Modèles et niveau de raisonnement de la session.
//
// Seuls des champs choisis sortent de la description de Pi, qui porte aussi
// l'adresse du fournisseur et des en-têtes. Le changement passe par
// pi.setModel et pi.setThinkingLevel, qui ne valent que pour la session. Pi
// relit le modèle avant chaque requête : pendant un tour, la réponse en
// cours finit avec l'ancien, et la requête suivante du même tour prend le
// nouveau.
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

import type { ModelInfo, Reasoning } from "./protocol.ts";

/** Ce que Teskatl lit d'un modèle de Pi. */
export interface PiModel {
	provider: string;
	id: string;
	name?: string;
	input?: readonly string[];
	reasoning?: boolean;
	contextWindow?: number;
}

export function modelId(m: PiModel): string {
	return `${m.provider}/${m.id}`;
}

export function readsImages(m: PiModel | undefined): boolean {
	return m?.input?.includes("image") ?? false;
}

/** Un raisonnement n'est réglable qu'avec plusieurs niveaux. */
function adjustable(m: PiModel, levels: readonly string[]): boolean {
	return m.reasoning === true && levels.length > 1;
}

function info(m: PiModel, current: string | undefined, favorites: Set<string>, levels: readonly string[]): ModelInfo {
	const id = modelId(m);
	return {
		id,
		...(m.name ? { name: m.name } : {}),
		provider: m.provider,
		...(readsImages(m) ? { images: true } : {}),
		...(adjustable(m, levels) ? { reasoning: true } : {}),
		...(typeof m.contextWindow === "number" && m.contextWindow > 0 ? { context: Math.round(m.contextWindow) } : {}),
		...(id === current ? { current: true } : {}),
		...(favorites.has(id) ? { favorite: true } : {}),
	};
}

/**
 * Modèles utilisables : le courant, les retenus dans leur ordre, puis les
 * autres. levels donne les niveaux de raisonnement d'un modèle.
 */
export function listModels<M extends PiModel>(available: readonly M[], scoped: readonly PiModel[], current: M | undefined, levels: (m: M) => readonly string[]): ModelInfo[] {
	const usable = new Map(available.map((m) => [modelId(m), m]));
	const favorites = new Set(scoped.map(modelId));
	const now = current ? modelId(current) : undefined;
	const order = new Set<string>();
	// Le courant est listé même si Pi ne le dit plus utilisable.
	if (current && now) {
		usable.set(now, current);
		order.add(now);
	}
	for (const id of favorites) if (usable.has(id)) order.add(id);
	for (const id of usable.keys()) order.add(id);
	return [...order].map((id) => {
		const m = usable.get(id) as M;
		return info(m, now, favorites, levels(m));
	});
}

/** Réglage du raisonnement ; undefined si le modèle n'en a pas, ou un seul niveau. */
export function reasoningOf(m: PiModel | undefined, level: string, levels: readonly string[]): Reasoning | undefined {
	if (!m || !adjustable(m, levels) || !levels.includes(level)) return undefined;
	return { level, levels: [...levels] };
}
