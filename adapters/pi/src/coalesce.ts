// Regroupement des fragments de texte. Un modèle rapide produit des
// dizaines de fragments par seconde ; chacun devient un événement journalisé
// (une écriture durable) puis transmis à chaque client. Les fragments qui se
// suivent dans un même message et une même partie sont donc regroupés sur
// une courte fenêtre, sans changer l'ordre des événements : tout autre
// événement fait d'abord partir le fragment en attente.

import type { Event } from "./protocol.ts";

/** Fenêtre de regroupement par défaut, en ms : imperceptible à la lecture. */
export const DEFAULT_WINDOW = 50;

export class DeltaCoalescer {
	private pending: Event | undefined;
	private timer: ReturnType<typeof setTimeout> | undefined;
	private readonly send: (ev: Event) => void;
	private readonly windowMs: number;

	constructor(send: (ev: Event) => void, windowMs = DEFAULT_WINDOW) {
		this.send = send;
		this.windowMs = windowMs;
	}

	/** Transmet un événement, ou le garde un instant si c'est un fragment. */
	push(ev: Event): void {
		if (ev.kind !== "message_delta" || this.windowMs <= 0) {
			this.flush();
			this.send(ev);
			return;
		}
		const p = this.pending;
		if (p && p.message_id === ev.message_id && p.part === ev.part && p.turn_id === ev.turn_id) {
			p.text = (p.text ?? "") + (ev.text ?? "");
			return;
		}
		this.flush();
		this.pending = { ...ev };
		this.timer = setTimeout(() => this.flush(), this.windowMs);
		this.timer.unref?.();
	}

	/** Fait partir le fragment en attente. */
	flush(): void {
		if (this.timer) clearTimeout(this.timer);
		this.timer = undefined;
		const p = this.pending;
		this.pending = undefined;
		if (p) this.send(p);
	}
}
