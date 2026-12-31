// Types du contrat local de Teskatl, côté adaptateur. Ils reprennent ceux du
// paquet Go proto ; les fichiers de référence de proto/testdata font foi.
// Aucun type de Pi ici : ce module décrit le modèle commun.

export const PROTOCOL_VERSIONS = [1];

export interface Agent {
	name: string;
	version?: string;
}

export interface Content {
	type: "text" | "image" | "thought" | "file" | (string & {});
	text?: string;
	data?: string;
	mime_type?: string;
	/** Pièce jointe, pour le type file : le démon y met le chemin local du fichier vérifié. */
	file?: FileInfo;
}

/** Fichier transféré entre un client et la session. */
export interface FileInfo {
	id?: string;
	/** Nom de base, assaini par le démon. */
	name?: string;
	size?: number;
	mime_type?: string;
	/** Empreinte SHA-256 en hexadécimal minuscule. */
	sha256?: string;
	direction?: "to_agent" | "to_client";
	state?: "announced" | "in_progress" | "verified" | "refused" | "failed" | "expired";
	received?: number;
	caption?: string;
	session_id?: string;
	/** Chemin local : fichier vérifié du démon, ou chemin relatif au répertoire de travail dans file_received. */
	path?: string;
	code?: string;
	error?: string;
	created_at?: string;
}

export interface Origin {
	kind: "local_ui" | "client" | "agent" | "daemon" | "extension" | (string & {});
	/** Nom de l'extension, pour l'origine extension. */
	name?: string;
	command_id?: string;
	client?: string;
}

export interface Link {
	relation: "follows" | "resumes" | "forks" | (string & {});
	agent_session_id?: string;
	session_id?: string;
}

export interface ToolCall {
	id: string;
	name?: string;
	title?: string;
	arguments?: unknown;
	/** pending : en attente d'approbation ; refused : non exécuté faute d'approbation. */
	status?: "pending" | "in_progress" | "completed" | "failed" | "refused";
	output?: string;
	truncated?: boolean;
}

export type Extra = Record<string, unknown>;

/** Modèle utilisable dans la session. */
export interface ModelInfo {
	id: string;
	name?: string;
	provider?: string;
	images?: boolean;
	reasoning?: boolean;
	context?: number;
	current?: boolean;
	favorite?: boolean;
}

/** Réglage du raisonnement ; levels vide dans un événement : le modèle n'en a pas. */
export interface Reasoning {
	level: string;
	levels: string[];
}

/** Dialogue de l'interface locale que Teskatl ne sait pas trancher. */
export interface LocalPrompt {
	kind: "confirm" | "select" | "input" | "other";
	title?: string;
}

/** Question de l'agent, avec ses choix. */
export interface Question {
	header?: string;
	text: string;
	multiple?: boolean;
	options?: { label: string; description?: string; preview?: boolean }[];
	free_text?: boolean;
}

/** Réponse à une question ; rangs à partir de 0. */
export interface QuestionAnswer {
	question: number;
	options?: number[];
	text?: string;
	note?: string;
}

export interface QuestionResolution {
	outcome: "answered" | "declined" | "closed";
	answers?: QuestionAnswer[];
	note?: string;
	decided_by: { kind: "local_ui" | "client" | "cancellation"; client?: string; command_id?: string };
}

export interface Questionnaire {
	id: string;
	turn_id?: string;
	tool_call_id?: string;
	questions: Question[];
	resolution?: QuestionResolution;
}

/** Tâche de la liste que tient l'agent. */
export interface Task {
	id: string;
	title: string;
	status: "pending" | "in_progress" | "completed";
	activity?: string;
	depends_on?: string[];
}

export interface TaskList {
	items: Task[];
}

export interface Event {
	kind: string;
	turn_id?: string;
	message_id?: string;
	role?: "user" | "agent";
	part?: "text" | "thought";
	text?: string;
	content?: Content[];
	status?: "complete" | "cancelled" | "error";
	/** Réglage du raisonnement et capacités, pour session_updated. */
	reasoning?: Reasoning;
	capabilities?: string[];
	stop_reason?: "end_turn" | "cancelled" | "error" | "max_tokens" | "refusal";
	error?: string;
	tool_call?: ToolCall;
	model?: string;
	title?: string;
	missing?: number;
	/** Dialogue ouvert, pour local_prompt_opened. */
	local_prompt?: LocalPrompt;
	/** Questionnaire, pour question_asked et question_closed. */
	questionnaire?: Questionnaire;
	/** Liste entière, pour tasks_updated. */
	tasks?: TaskList;
	/** Fichier reçu, pour file_received. */
	file?: FileInfo;
	/** Clé stable de l'entrée de conversation décrite (message, appel d'outil). */
	key?: string;
	/** Date d'origine (RFC 3339), pour une entrée antérieure à sa journalisation. */
	at?: string;
	origin?: Origin;
	extra?: Extra;
}

// Capacités du modèle commun (voir F-20).
export const Capabilities = {
	streaming: "streaming",
	steer: "steer",
	followUp: "follow_up",
	cancel: "cancel",
	images: "images",
	models: "models",
	reasoning: "reasoning",
	title: "title",
	questions: "questions",
	fileUpload: "file_upload",
	fileOffer: "file_offer",
	history: "history",
	toolDetails: "tool_details",
	localUI: "local_ui",
	sessionLinks: "session_links",
	shell: "shell",
} as const;

// Messages de l'adaptateur vers le démon.

export interface Hello {
	type: "hello";
	versions: number[];
	agent: Agent;
	/** Version de cette extension, lue à son chargement. */
	adapter_version?: string;
	capabilities: string[];
	cwd: string;
	agent_session_id: string;
	model?: string;
	title?: string;
	state?: "running";
	/** Tour en cours, quand state vaut running. */
	turn_id?: string;
	link?: Link;
	/** Flux des messages numérotés de cette instance (reprise, ERR-01). */
	stream?: string;
	/** Dialogue local, questionnaires et tâches à l'instant de l'annonce. */
	local_prompt?: LocalPrompt;
	questions?: Questionnaire[];
	tasks?: TaskList;
	reasoning?: Reasoning;
	extra?: Extra;
}

export interface EventMsg {
	type: "event";
	/** Numéro dans le flux de l'adaptateur, à partir de 1. */
	seq?: number;
	event: Event;
}

/** Entrées de la conversation antérieures au raccordement. */
export interface History {
	type: "history";
	seq?: number;
	events: Event[];
}

export interface CommandAck {
	type: "command_ack";
	command_id: string;
	status: "accepted" | "rejected";
	code?: string;
	message?: string;
}

export type ByeReason = "closed" | "new" | "resume" | "fork" | "reload";

/** Fin de session : le motif seul. Le lien voyage dans le hello suivant. */
export interface Bye {
	type: "bye";
	reason: ByeReason;
}

/** Offre d'un fichier de l'agent aux clients ; le démon répond par file_offer_result. */
export interface FileOffer {
	type: "file_offer";
	offer_id: string;
	/** Chemin absolu, liens résolus, d'un fichier ordinaire contrôlé par l'adaptateur. */
	path: string;
	name?: string;
	caption?: string;
	mime_type?: string;
	size: number;
	sha256?: string;
}

export type Outgoing = Hello | EventMsg | History | CommandAck | Bye | FileOffer | Models;

// Messages du démon vers l'adaptateur.

export interface Welcome {
	type: "welcome";
	version: number;
	session_id?: string;
	resumed?: boolean;
	/** Dernier numéro du flux annoncé que le démon a journalisé. */
	received?: number;
}

export interface Refused {
	type: "refused";
	code: string;
	message: string;
	versions?: number[];
}

export interface Prompt {
	type: "prompt";
	command_id: string;
	content: Content[];
	delivery?: "standard" | "steer" | "follow_up";
	origin?: Origin;
	extra?: Extra;
}

/** Interruption d'un tour précis. */
export interface Cancel {
	type: "cancel";
	command_id: string;
	turn_id: string;
	origin?: Origin;
}

/** Demande de la liste des modèles ; la réponse reprend id. */
export interface ListModels {
	type: "list_models";
	id: string;
}

export interface Models {
	type: "models";
	id: string;
	models: ModelInfo[];
	total: number;
}

/** Changement de modèle, pour la session seule. */
export interface SetModel {
	type: "set_model";
	command_id: string;
	model: string;
	origin?: Origin;
}

/** Changement de niveau de raisonnement, pour la session seule. */
export interface SetReasoning {
	type: "set_reasoning";
	command_id: string;
	level: string;
	origin?: Origin;
}

/** Changement du titre de la session. */
export interface SetTitle {
	type: "set_title";
	command_id: string;
	title: string;
	origin?: Origin;
}

/** Réponse d'un client à un questionnaire. */
export interface QuestionReply {
	type: "question_reply";
	command_id: string;
	questionnaire_id: string;
	answers?: QuestionAnswer[];
	note?: string;
	decline?: boolean;
	origin?: Origin;
}

/** Résultat d'une offre de fichier. */
export interface FileOfferResult {
	type: "file_offer_result";
	offer_id: string;
	status: "accepted" | "rejected";
	code?: string;
	message?: string;
	file?: FileInfo;
}

export interface DaemonError {
	type: "error";
	code: string;
	message: string;
}

export type Incoming = Welcome | Refused | Prompt | Cancel | QuestionReply | ListModels | SetModel | SetReasoning | SetTitle | FileOfferResult | DaemonError | { type: string };

// Codes de rejet utilisés par l'adaptateur.
export const Codes = {
	badRequest: "bad_request",
	agentRejected: "agent_rejected",
	notConfirmed: "not_confirmed",
	unsupportedVersion: "unsupported_version",
	turnEnded: "turn_ended",
	terminalOnly: "terminal_only",
	agentBusy: "agent_busy",
	questionClosed: "question_closed",
	unknownModel: "unknown_model",
	modelUnavailable: "model_unavailable",
	unknownLevel: "unknown_level",
	unknownQuestion: "unknown_question",
	fileTooLarge: "file_too_large",
	pathRefused: "path_refused",
	notRegularFile: "not_regular_file",
	unknownFile: "unknown_file",
	checksumMismatch: "checksum_mismatch",
	sessionUnavailable: "session_unavailable",
} as const;

/** Texte d'un contenu, blocs de texte seuls. */
export function contentText(content: Content[] | undefined): string {
	if (!content) return "";
	return content
		.filter((c) => c.type === "text" && typeof c.text === "string")
		.map((c) => c.text as string)
		.join("\n");
}
