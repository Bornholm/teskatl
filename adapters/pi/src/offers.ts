// Offres de fichiers de l'agent aux clients : contrôle local du fichier,
// envoi de l'offre au démon, attente de son résultat.

import { cancelled, checkOffer, FileError, formatSize } from "./files.ts";
import type { FileInfo, FileOffer, FileOfferResult } from "./protocol.ts";

export interface OfferOptions {
	/** Envoie un message au démon ; faux s'il est injoignable. */
	send: (msg: FileOffer) => boolean;
	connected: () => boolean;
	/** Accepter un fichier hors du répertoire de travail (option explicite). */
	allowOutside?: boolean;
	maxSize?: number;
	timeoutMs?: number;
	newId?: () => string;
}

interface Waiting {
	resolve: (r: FileOfferResult) => void;
	timer: ReturnType<typeof setTimeout>;
	/** Offre envoyée, renvoyée telle quelle après une reconnexion. */
	msg?: FileOffer;
}

/** Résultat d'une offre acceptée. */
export interface Offered {
	file: FileInfo;
	/** Chemin du fichier envoyé, liens résolus. */
	path: string;
}

export class OfferManager {
	private readonly waiting = new Map<string, Waiting>();
	private readonly opts: OfferOptions;
	private n = 0;

	constructor(opts: OfferOptions) {
		this.opts = opts;
	}

	/** Dit si les offres peuvent sortir du répertoire de travail. */
	get allowOutside(): boolean {
		return this.opts.allowOutside === true;
	}

	/**
	 * Offre le fichier path (relatif à cwd ou absolu) aux clients. Lève une
	 * FileError avec le motif si le fichier est refusé, ici ou par le démon.
	 * outside, s'il est faux, refuse un chemin hors du répertoire de
	 * travail même quand l'option le permet (appel non approuvé).
	 */
	async offer(cwd: string, path: string, caption?: string, signal?: AbortSignal, outside = true): Promise<Offered> {
		if (signal?.aborted) throw cancelled();
		const checked = await checkOffer(cwd, path, { allowOutside: this.opts.allowOutside === true && outside, maxSize: this.opts.maxSize, signal });
		// Interrompu pendant le calcul d'empreinte : l'offre ne part pas.
		if (signal?.aborted) throw cancelled();
		if (!this.opts.connected()) throw new FileError("daemon_unavailable", "démon Teskatl injoignable : fichier non envoyé");
		const offerId = this.opts.newId?.() ?? `offer-${Date.now().toString(36)}-${++this.n}`;
		const result = new Promise<FileOfferResult>((resolve) => {
			const timer = setTimeout(() => {
				this.waiting.delete(offerId);
				resolve({ type: "file_offer_result", offer_id: offerId, status: "rejected", code: "timeout", message: "le démon n'a pas répondu à temps" });
			}, this.opts.timeoutMs ?? 60_000);
			timer.unref?.();
			this.waiting.set(offerId, { resolve, timer });
			signal?.addEventListener("abort", () => this.settle({ type: "file_offer_result", offer_id: offerId, status: "rejected", code: "cancelled", message: "appel interrompu" }), { once: true });
		});
		const msg: FileOffer = {
			type: "file_offer",
			offer_id: offerId,
			path: checked.path,
			name: checked.name,
			caption: caption?.trim() || undefined,
			size: checked.size,
			sha256: checked.sha256,
		};
		const w = this.waiting.get(offerId);
		if (w) w.msg = msg;
		const sent = this.opts.send(msg);
		if (!sent) this.settle({ type: "file_offer_result", offer_id: offerId, status: "rejected", code: "daemon_unavailable", message: "démon Teskatl injoignable : fichier non envoyé" });
		const res = await result;
		if (res.status !== "accepted" || !res.file) throw new FileError(res.code ?? "rejected", res.message ?? "offre refusée");
		return { file: res.file, path: checked.path };
	}

	/** Résultat reçu du démon. */
	onResult(r: FileOfferResult): void {
		this.settle(r);
	}

	private settle(r: FileOfferResult): void {
		const w = this.waiting.get(r.offer_id);
		if (!w) return;
		this.waiting.delete(r.offer_id);
		clearTimeout(w.timer);
		w.resolve(r);
	}

	/**
	 * Après une reconnexion au démon : renvoie les offres sans résultat sous
	 * leur identifiant. Le démon rejoue le résultat d'une offre déjà
	 * traitée (fichier livré pendant la coupure) au lieu de la recopier ;
	 * l'agent n'apprend pas l'échec d'un fichier livré.
	 */
	resend(): void {
		for (const w of this.waiting.values()) if (w.msg) this.opts.send(w.msg);
	}

	/** Toutes les offres en attente échouent (fermeture définitive). */
	failAll(message: string): void {
		for (const id of [...this.waiting.keys()]) this.settle({ type: "file_offer_result", offer_id: id, status: "rejected", code: "daemon_unavailable", message });
	}
}

/** Texte rendu au modèle après une offre acceptée. */
export function offeredText(o: Offered): string {
	const f = o.file;
	return `Fichier ${f.name ?? o.path} (${formatSize(f.size ?? 0)}, sha256 ${f.sha256 ?? "?"}) envoyé : il est disponible pour les clients Teskatl de la session (identifiant ${f.id}).`;
}
