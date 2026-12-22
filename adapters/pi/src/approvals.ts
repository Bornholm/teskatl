// Demandes d'approbation ajoutées par l'adaptateur, et leur arbitrage.
//
// Une demande peut être tranchée par quatre voies : le dialogue local de
// l'agent, un client Teskatl (par le démon), l'échéance, l'interruption du
// tour. Elles se font concurrence ; settle n'applique que la première et
// ignore les suivantes (F11-12). Le dialogue local fermé par l'adaptateur
// après une autre issue rend une réponse que settle ignore : cette
// fermeture technique n'est jamais prise pour une décision (F11-20).
//
// L'issue part au démon dans le flux numéroté, comme la demande : elles
// sont renvoyées après une coupure. Démon absent, le dialogue local
// fonctionne seul (PF-01) ; l'issue rejoint le démon à la reconnexion et
// retire la demande chez les clients.
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

import { randomUUID } from "node:crypto";
import { Codes, type Approval, type ApprovalReply, type ApprovalRequest, type ApprovalResult, type CommandAck, type Resolution, type ToolCall } from "./protocol.ts";
import { MAX_TIMEOUT_MS } from "./policy.ts";

/** Dialogue local : rend vrai pour une acceptation. Fermé par le signal. */
export type ConfirmFn = (title: string, message: string, signal: AbortSignal) => Promise<boolean>;

export interface ApprovalDeps {
	/** Envoie une demande ou une issue dans le flux numéroté. */
	send(msg: ApprovalRequest | ApprovalResult): void;
	/** Envoie un accusé (rejet d'une décision non appliquée). */
	sendAck(ack: CommandAck): void;
	/** Le démon est-il joignable en ce moment ? */
	connected(): boolean;
	log?: (msg: string) => void;
	newId?: () => string;
	now?: () => number;
}

export interface ApprovalCall {
	toolCall: ToolCall;
	turnId?: string;
}

export interface ApprovalOptions {
	/** Dialogue local ; absent sans interface locale. */
	confirm?: ConfirmFn;
	/** Échéance en ms ; absente : sans échéance. */
	timeoutMs?: number;
	/** Signal d'interruption du tour. */
	signal?: AbortSignal;
}

interface Pending {
	approval: Approval;
	settle: (res: Resolution) => boolean;
}

/** Nombre d'issues gardées pour répondre aux décisions tardives. */
const MAX_RESOLVED = 256;

export class ApprovalManager {
	private readonly deps: ApprovalDeps;
	private readonly pending = new Map<string, Pending>();
	private readonly resolved = new Map<string, Resolution>();

	constructor(deps: ApprovalDeps) {
		this.deps = deps;
	}

	/** Demandes en attente. */
	get size(): number {
		return this.pending.size;
	}

	/**
	 * Ouvre une demande et rend son issue. Ne rejette jamais : une erreur
	 * interne donne une annulation, donc un refus.
	 */
	request(call: ApprovalCall, opts: ApprovalOptions = {}): Promise<Resolution> {
		const now = this.deps.now ?? Date.now;
		const id = `ap-${(this.deps.newId ?? randomUUID)()}`;
		const approval: Approval = { id, turn_id: call.turnId, tool_call: call.toolCall, source: "policy" };
		// Plafond d'un minuteur (voir MAX_TIMEOUT_MS) : l'échéance annoncée
		// est celle du minuteur réel.
		const timeoutMs = opts.timeoutMs !== undefined && opts.timeoutMs > 0 ? Math.min(opts.timeoutMs, MAX_TIMEOUT_MS) : undefined;
		if (timeoutMs !== undefined) {
			approval.deadline = new Date(now() + timeoutMs).toISOString();
		}
		return new Promise<Resolution>((resolve) => {
			let done = false;
			let timer: ReturnType<typeof setTimeout> | undefined;
			const dialog = new AbortController();
			const onAbort = () =>
				settle({ outcome: "cancelled", decided_by: { kind: "cancellation" }, reason: "tour interrompu" });
			const settle = (res: Resolution): boolean => {
				if (done) return false;
				done = true;
				this.pending.delete(id);
				this.resolved.set(id, res);
				if (this.resolved.size > MAX_RESOLVED) this.resolved.delete(this.resolved.keys().next().value as string);
				if (timer) clearTimeout(timer);
				opts.signal?.removeEventListener("abort", onAbort);
				// Ferme le dialogue local : sa réponse sera ignorée.
				dialog.abort();
				this.safe(() => this.deps.send({ type: "approval_result", approval_id: id, resolution: res }));
				this.deps.log?.(`approbation ${id} : ${res.outcome} (${res.decided_by.kind})`);
				resolve(res);
				return true;
			};
			this.pending.set(id, { approval, settle });
			this.safe(() => this.deps.send({ type: "approval_request", approval }));

			if (opts.signal?.aborted) {
				onAbort();
				return;
			}
			opts.signal?.addEventListener("abort", onAbort, { once: true });
			if (approval.deadline) {
				timer = setTimeout(
					() => settle({ outcome: "expired", decided_by: { kind: "expiry" } }),
					timeoutMs,
				);
				timer.unref?.();
			}
			if (opts.confirm) {
				const { title, message } = describe(call.toolCall, approval);
				let answer: Promise<boolean>;
				try {
					answer = opts.confirm(title, message, dialog.signal);
				} catch (err) {
					answer = Promise.reject(err);
				}
				answer.then(
					(ok) => {
						// Après une autre issue, le dialogue a été fermé par
						// l'adaptateur : sa réponse n'est pas une décision.
						if (done || dialog.signal.aborted) return;
						settle({ outcome: ok ? "accepted" : "denied", decided_by: { kind: "local_ui" } });
					},
					(err) => {
						this.deps.log?.(`dialogue local impossible : ${String(err)}`);
						// Sans dialogue, la demande reste aux clients, ou
						// s'annule si personne ne peut décider.
						if (!done && !this.deps.connected()) {
							settle({ outcome: "cancelled", decided_by: { kind: "cancellation" }, reason: "aucune interface pour décider" });
						}
					},
				);
			} else if (!this.deps.connected()) {
				// Ni interface locale ni démon : personne ne peut décider.
				// Refus immédiat plutôt qu'une attente sans fin.
				settle({ outcome: "cancelled", decided_by: { kind: "cancellation" }, reason: "ni interface locale ni démon joignable" });
			}
		});
	}

	/** Applique la décision d'un client, ou la rejette si elle arrive trop tard. */
	onReply(r: ApprovalReply): void {
		if (!r || typeof r.command_id !== "string" || r.command_id === "") return;
		const reject = (code: string, message: string, resolution?: Resolution) => {
			const ack: CommandAck = { type: "command_ack", command_id: r.command_id, status: "rejected", code, message };
			if (resolution) ack.resolution = resolution;
			this.safe(() => this.deps.sendAck(ack));
		};
		if (r.decision !== "accept" && r.decision !== "deny") {
			// Une réponse invalide n'est jamais une acceptation (PF-08).
			reject(Codes.badRequest, `décision inconnue : ${String(r.decision)}`);
			return;
		}
		const p = this.pending.get(r.approval_id);
		if (p) {
			const applied = p.settle({
				outcome: r.decision === "accept" ? "accepted" : "denied",
				decided_by: { kind: "client", client: r.origin?.client, command_id: r.command_id },
			});
			if (applied) return;
		}
		const res = this.resolved.get(r.approval_id);
		if (res) {
			reject(Codes.approvalResolved, `demande déjà tranchée : ${res.outcome}`, res);
			return;
		}
		reject(Codes.unknownApproval, `demande inconnue : ${r.approval_id}`);
	}

	/** Annule toutes les demandes en attente (fermeture de la session). */
	cancelAll(reason: string): void {
		for (const p of [...this.pending.values()]) {
			p.settle({ outcome: "cancelled", decided_by: { kind: "cancellation" }, reason });
		}
	}

	private safe(fn: () => void): void {
		try {
			fn();
		} catch (err) {
			this.deps.log?.(`approbation : ${String(err)}`);
		}
	}
}

/** Taille maximale des arguments montrés dans le dialogue local. */
const MAX_DIALOG_ARGS = 600;

/** Titre et texte du dialogue local. */
export function describe(call: ToolCall, approval: Approval): { title: string; message: string } {
	const name = call.name ?? "?";
	const args = call.arguments as Record<string, unknown> | undefined;
	let detail: string;
	if (args && typeof args.command === "string") {
		detail = args.command;
	} else if (args && typeof args.path === "string") {
		detail = args.path;
	} else {
		try {
			detail = JSON.stringify(args ?? {});
		} catch {
			detail = "";
		}
	}
	if (detail.length > MAX_DIALOG_ARGS) detail = `${detail.slice(0, MAX_DIALOG_ARGS)}…`;
	const lines = [`${name} ${detail}`.trim()];
	if (approval.deadline) lines.push(`Refus automatique à ${new Date(approval.deadline).toLocaleTimeString()}.`);
	lines.push("Décision possible aussi depuis un client Teskatl.");
	return { title: `Teskatl : autoriser l'outil ${name} ?`, message: lines.join("\n") };
}
