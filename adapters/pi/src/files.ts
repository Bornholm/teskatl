// Fichiers côté adaptateur : dépôt des fichiers reçus dans la boîte de
// réception du répertoire de travail, contrôle des fichiers que l'agent
// envoie. Rien de propre à Pi ici : ce module ne connaît que le modèle
// commun et le système de fichiers.

import { createHash, randomBytes } from "node:crypto";
import { createReadStream, realpathSync } from "node:fs";
import { link, lstat, mkdir, open, readdir, realpath, rm, stat, writeFile } from "node:fs/promises";
import { basename, dirname, extname, isAbsolute, join, relative, resolve, sep } from "node:path";
import { Codes, type FileInfo } from "./protocol.ts";

/** Répertoire de Teskatl dans le répertoire de travail, et sa boîte de réception. */
export const DOT_DIR = ".teskatl";
export const INBOX_DIR = "inbox";

const MAX_NAME = 200;
const FALLBACK_NAME = "fichier";

/** Taille maximale par défaut d'un fichier envoyé par l'agent. */
export const DEFAULT_MAX_OFFER = 64 << 20;

/** Erreur de fichier, avec un code du contrat. */
export class FileError extends Error {
	readonly code: string;
	constructor(code: string, message: string) {
		super(message);
		this.code = code;
	}
}

/**
 * Nom de fichier sûr : nom de base seul (après le dernier « / » ou « \ »),
 * sans caractère nul ni de contrôle, jamais « . » ou « .. », borné en
 * longueur avec son extension. Même règle que le démon.
 */
export function sanitizeName(name: string): string {
	let n = String(name ?? "").replaceAll("\\", "/");
	const i = n.lastIndexOf("/");
	if (i >= 0) n = n.slice(i + 1);
	// eslint-disable-next-line no-control-regex
	n = n.replace(/[\u0000-\u001f\u007f-\u009f\ufffd]/g, "").trim();
	if (n.replaceAll(".", "") === "") return FALLBACK_NAME;
	if (Buffer.byteLength(n) > MAX_NAME) {
		let ext = extname(n);
		if (Buffer.byteLength(ext) > 16) ext = "";
		let base = n.slice(0, n.length - ext.length);
		while (Buffer.byteLength(base) + Buffer.byteLength(ext) > MAX_NAME) base = [...base].slice(0, -1).join("");
		n = base + ext;
	}
	return n;
}

/** « nom », puis « nom (1).ext », « nom (2).ext »... */
export function numberedName(name: string, i: number): string {
	if (i === 0) return name;
	let ext = extname(name);
	let base = name.slice(0, name.length - ext.length);
	if (base === "") {
		base = name;
		ext = "";
	}
	return `${base} (${i})${ext}`;
}

/** Erreur d'un appel interrompu (signal). */
export function cancelled(): FileError {
	return new FileError("cancelled", "appel interrompu");
}

/** Empreinte d'un fichier ; signal interrompt la lecture (FileError cancelled). */
export async function sha256File(path: string, signal?: AbortSignal): Promise<{ size: number; sha256: string }> {
	if (signal?.aborted) throw cancelled();
	const h = createHash("sha256");
	let size = 0;
	const stream = createReadStream(path, signal ? { signal } : undefined);
	try {
		for await (const chunk of stream) {
			h.update(chunk as Buffer);
			size += (chunk as Buffer).length;
		}
	} catch (err) {
		if (signal?.aborted) throw cancelled();
		throw err;
	}
	return { size, sha256: h.digest("hex") };
}

/** Crée un répertoire s'il manque ; refuse un lien symbolique ou autre chose qu'un répertoire. */
async function ensureRealDir(dir: string): Promise<{ dev: number; ino: number }> {
	try {
		await mkdir(dir, { mode: 0o700 });
	} catch (err) {
		if ((err as NodeJS.ErrnoException).code !== "EEXIST") throw err;
	}
	return realDir(dir);
}

async function realDir(dir: string): Promise<{ dev: number; ino: number }> {
	const st = await lstat(dir);
	if (st.isSymbolicLink() || !st.isDirectory()) throw new FileError(Codes.pathRefused, `${dir} n'est pas un répertoire ordinaire`);
	return { dev: st.dev, ino: st.ino };
}

// Âge au-delà duquel une copie temporaire est celle d'un dépôt interrompu
// (arrêt du processus) : aucune copie ne dure aussi longtemps.
const STALE_INCOMING_MS = 3600_000;

// Retire les copies temporaires laissées par un dépôt interrompu.
async function sweepIncoming(dot: string): Promise<void> {
	let names: string[];
	try {
		names = await readdir(dot);
	} catch {
		return;
	}
	const limit = Date.now() - STALE_INCOMING_MS;
	for (const n of names) {
		if (!n.startsWith(".incoming-")) continue;
		const p = join(dot, n);
		const st = await lstat(p).catch(() => undefined);
		if (st?.isFile() && st.mtimeMs < limit) await rm(p, { force: true }).catch(() => {});
	}
}

// Le répertoire est-il toujours celui contrôlé, et pas un lien ?
async function sameDir(dir: string, was: { dev: number; ino: number }): Promise<void> {
	const now = await realDir(dir);
	if (now.dev !== was.dev || now.ino !== was.ino) throw new FileError(Codes.pathRefused, `${dir} a changé pendant le dépôt`);
}

/** Fichier déposé dans la boîte de réception. */
export interface Placed {
	/** Chemin relatif au répertoire de travail. */
	rel: string;
	abs: string;
	file: FileInfo;
}

/**
 * Dépose dans la boîte de réception de cwd le fichier vérifié f (f.path :
 * son contenu dans le stockage du démon). Le nom est assaini et ne remplace
 * jamais un fichier présent. La copie se fait dans un fichier temporaire
 * caché, vérifiée (taille, empreinte), puis liée sous son nom : l'agent ne
 * voit jamais de fichier partiel. Le répertoire .teskatl reçoit un
 * .gitignore qui l'exclut du dépôt.
 *
 * Node n'offre pas d'appels relatifs à un descripteur (linkat) : .teskatl
 * et la boîte de réception sont contrôlés de nouveau juste avant le dépôt
 * (même répertoire, pas un lien), et le dépôt vérifié après (le fichier
 * lié est la copie, sous le répertoire attendu). Le dépôt ne remplace
 * jamais un fichier présent, même ailleurs.
 */
export async function placeInInbox(cwd: string, f: FileInfo, hooks: { beforeTemp?: () => void; beforeLink?: () => void } = {}): Promise<Placed> {
	if (!isAbsolute(cwd)) throw new FileError(Codes.pathRefused, `répertoire de travail relatif : ${cwd}`);
	if (!f.path) throw new FileError(Codes.unknownFile, "pièce jointe sans chemin local");
	const root = await realpath(cwd);
	const dot = join(root, DOT_DIR);
	const dotId = await ensureRealDir(dot);
	try {
		await writeFile(join(dot, ".gitignore"), "# Fichiers reçus par Teskatl : hors du dépôt.\n*\n", { flag: "wx", mode: 0o644 });
	} catch (err) {
		if ((err as NodeJS.ErrnoException).code !== "EEXIST") throw err;
	}
	const inbox = join(dot, INBOX_DIR);
	const inboxId = await ensureRealDir(inbox);
	await sweepIncoming(dot);

	hooks.beforeTemp?.();
	await sameDir(dot, dotId);
	const tmp = join(dot, `.incoming-${randomBytes(6).toString("hex")}`);
	try {
		const h = createHash("sha256");
		let size = 0;
		const out = await open(tmp, "wx", 0o600);
		const copy = await out.stat();
		try {
			for await (const chunk of createReadStream(f.path)) {
				h.update(chunk as Buffer);
				size += (chunk as Buffer).length;
				await out.write(chunk as Buffer);
			}
		} finally {
			await out.close();
		}
		if (typeof f.size === "number" && size !== f.size) {
			throw new FileError(Codes.checksumMismatch, `copie de ${size} octets, ${f.size} attendus`);
		}
		if (f.sha256 && h.digest("hex") !== f.sha256.toLowerCase()) {
			throw new FileError(Codes.checksumMismatch, "empreinte de la copie différente de l'empreinte annoncée");
		}
		const name = sanitizeName(f.name ?? "");
		for (let i = 0; i < 1000; i++) {
			const candidate = numberedName(name, i);
			const final = join(inbox, candidate);
			// Le nom assaini n'a pas de séparateur ; le contrôle reste.
			if (dirname(final) !== inbox) throw new FileError(Codes.pathRefused, `nom hors de la boîte de réception : ${candidate}`);
			hooks.beforeLink?.();
			await sameDir(dot, dotId);
			await sameDir(inbox, inboxId);
			try {
				await link(tmp, final);
			} catch (err) {
				if ((err as NodeJS.ErrnoException).code === "EEXIST") continue;
				throw err;
			}
			const landed = await lstat(final).catch(() => undefined);
			const ours = landed !== undefined && landed.ino === copy.ino && landed.dev === copy.dev;
			if (!ours || (await realpath(dirname(final))) !== inbox) {
				// Retirée seulement si c'est bien la copie, mal placée.
				if (ours) await rm(final, { force: true }).catch(() => {});
				throw new FileError(Codes.pathRefused, `${final} : boîte de réception changée pendant le dépôt`);
			}
			return { rel: relative(root, final), abs: final, file: f };
		}
		throw new FileError(Codes.pathRefused, `trop de fichiers nommés ${name}`);
	} finally {
		await rm(tmp, { force: true });
	}
}

/** Fichier contrôlé, prêt à être offert. */
export interface CheckedOffer {
	/** Chemin absolu, liens résolus. */
	path: string;
	name: string;
	size: number;
	sha256: string;
}

/**
 * Dit si path (relatif à cwd ou absolu) sort de cwd, liens résolus autant
 * que possible : la partie existante du chemin est résolue, le reste est
 * pris tel quel. Sert à la décision d'approbation ; checkOffer refait le
 * contrôle au moment de lire le fichier.
 */
export function escapesDir(cwd: string, path: string): boolean {
	if (typeof path !== "string" || path === "") return false;
	let root: string;
	try {
		root = realpathSync(cwd);
	} catch {
		root = resolve(cwd);
	}
	let target = resolve(root, path);
	try {
		target = realpathSync(target);
	} catch {
		// Fichier absent : checkOffer le refusera.
	}
	const rel = relative(root, target);
	return rel === ".." || rel.startsWith(`..${sep}`) || isAbsolute(rel);
}

/**
 * Contrôle un fichier que l'agent veut envoyer : le chemin (relatif au
 * répertoire de travail ou absolu) doit y rester après résolution des
 * liens, sauf allowOutside, désigner un fichier ordinaire et ne pas
 * dépasser maxSize. Lève une FileError avec le motif.
 */
export async function checkOffer(cwd: string, path: string, opts: { allowOutside?: boolean; maxSize?: number; signal?: AbortSignal } = {}): Promise<CheckedOffer> {
	if (typeof path !== "string" || path.trim() === "" || path.includes("\0")) throw new FileError("bad_request", "chemin vide ou invalide");
	const root = await realpath(cwd);
	let real: string;
	try {
		real = await realpath(resolve(root, path));
	} catch (err) {
		throw new FileError(Codes.unknownFile, `fichier introuvable : ${path}`);
	}
	const rel = relative(root, real);
	if (!opts.allowOutside && (rel === ".." || rel.startsWith(`..${sep}`) || isAbsolute(rel))) {
		throw new FileError(Codes.pathRefused, `${path} est hors du répertoire de travail`);
	}
	const st = await stat(real);
	if (!st.isFile()) throw new FileError(Codes.notRegularFile, `${path} n'est pas un fichier ordinaire`);
	const max = opts.maxSize ?? DEFAULT_MAX_OFFER;
	if (max >= 0 && st.size > max) throw new FileError(Codes.fileTooLarge, `${path} fait ${st.size} octets, au plus ${max}`);
	const { size, sha256 } = await sha256File(real, opts.signal);
	if (size !== st.size) throw new FileError(Codes.checksumMismatch, `${path} a changé pendant la lecture`);
	return { path: real, name: basename(real), size, sha256 };
}

/** Types d'image qu'un modèle lit en ligne. */
const INLINE_IMAGES = new Set(["image/png", "image/jpeg", "image/gif", "image/webp"]);

/** Taille maximale d'une image passée en ligne. */
export const MAX_INLINE_IMAGE = 5 << 20;

/** Une pièce jointe que l'agent peut recevoir comme image. */
export function inlineImage(f: FileInfo): boolean {
	return INLINE_IMAGES.has(f.mime_type ?? "") && typeof f.size === "number" && f.size <= MAX_INLINE_IMAGE;
}

/** Taille lisible. */
export function formatSize(n: number): string {
	if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(1)} Gio`;
	if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} Mio`;
	if (n >= 1 << 10) return `${(n / (1 << 10)).toFixed(1)} Kio`;
	return `${n} o`;
}
