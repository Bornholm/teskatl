package proto

import (
	"encoding/json"
	"time"
)

// Version est la version courante du contrat local.
const Version = 1

// SupportedVersions liste les versions du contrat que ce code sait parler.
var SupportedVersions = []int{1}

// Negotiate retient la plus haute version commune aux deux listes, ou 0 si
// elles n'ont rien en commun.
func Negotiate(ours, theirs []int) int {
	best := 0
	for _, a := range ours {
		for _, b := range theirs {
			if a == b && a > best {
				best = a
			}
		}
	}
	return best
}

// Extra porte des données propres à un agent, sans équivalent dans le modèle
// commun. Chaque clé est le nom d'un agent ; un lecteur peut tout ignorer.
type Extra map[string]json.RawMessage

// Agent identifie l'agent d'une session.
type Agent struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// Capacités du modèle commun, déclarées par session (voir F-20). Un client
// ignore une capacité qu'il ne connaît pas.
const (
	// CapStreaming : la réponse arrive par fragments.
	CapStreaming = "streaming"
	// CapSteer : une instruction peut réorienter un tour en cours.
	CapSteer = "steer"
	// CapFollowUp : une instruction peut être mise à la suite d'un tour.
	CapFollowUp = "follow_up"
	// CapCancel : un tour peut être interrompu.
	CapCancel = "cancel"
	// CapApprovals : la session émet des demandes d'approbation.
	CapApprovals = "approvals"
	// CapQuestions : l'agent peut poser des questions, et un client y
	// répondre (question_reply).
	CapQuestions = "questions"
	// CapModels : un client peut lister les modèles et changer celui de la
	// session (list_models, set_model).
	CapModels = "models"
	// CapReasoning : un client peut changer le niveau de raisonnement
	// (set_reasoning), quand SessionInfo.Reasoning est présent.
	CapReasoning = "reasoning"
	// CapModelDefault : l'agent retient aussi un changement de modèle ou de
	// niveau comme réglage par défaut de ses prochaines sessions.
	CapModelDefault = "model_default"
	// CapTitle : un client peut changer le titre de la session (set_title).
	CapTitle = "title"
	// CapImages : une instruction peut contenir des images. Elle suit le
	// modèle de la session.
	CapImages = "images"
	// CapFileUpload : la session reçoit des fichiers.
	CapFileUpload = "file_upload"
	// CapFileOffer : l'agent peut envoyer des fichiers.
	CapFileOffer = "file_offer"
	// CapHistory : l'historique antérieur est transmis à l'ouverture.
	CapHistory = "history"
	// CapToolDetails : les appels d'outils portent arguments et résultats.
	CapToolDetails = "tool_details"
	// CapLocalUI : l'agent a une interface locale, son terminal le plus souvent.
	CapLocalUI = "local_ui"
	// CapSessionLinks : la session signale reprises et dérivations.
	CapSessionLinks = "session_links"
	// CapShell : une instruction qui commence par « ! » est une commande de
	// shell, lancée telle quelle dans le répertoire de la session. L'agent en
	// lit la sortie sans y répondre ; après « !! », il n'en sait rien.
	CapShell = "shell"
)

// États d'une session (voir 10.1).
const (
	StateIdle             = "idle"
	StateRunning          = "running"
	StateAwaitingApproval = "awaiting_approval"
	StateUnavailable      = "unavailable"
	StateEnded            = "ended"
)

// Motifs de fin de session, ou de départ d'un adaptateur.
const (
	// EndClosed : l'agent a été fermé.
	EndClosed = "closed"
	// EndNew : une nouvelle conversation remplace la session.
	EndNew = "new"
	// EndResume : une autre conversation est reprise à sa place.
	EndResume = "resume"
	// EndFork : une conversation dérivée remplace la session.
	EndFork = "fork"
	// EndReload : l'adaptateur est rechargé ; la session continue après
	// sa reconnexion et n'est pas terminée.
	EndReload = "reload"
	// EndAdapterLost : l'adaptateur a disparu et n'est pas revenu à temps.
	// Seul le démon emploie ce motif.
	EndAdapterLost = "adapter_lost"
)

// Relations entre deux sessions.
const (
	// RelationFollows : la session succède à une autre (nouvelle conversation).
	RelationFollows = "follows"
	// RelationResumes : la session reprend une conversation antérieure.
	RelationResumes = "resumes"
	// RelationForks : la session dérive d'une autre.
	RelationForks = "forks"
)

// Link relie une session à une autre. L'adaptateur désigne l'autre session
// par son identifiant propre à l'agent ; le démon y ajoute l'identifiant
// Teskatl quand il la connaît.
type Link struct {
	Relation       string `json:"relation"`
	AgentSessionID string `json:"agent_session_id,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
}

// Content est un bloc de contenu d'un message ou d'une instruction.
type Content struct {
	// Type vaut "text", "image", "thought" ou "file". Un lecteur ignore un
	// type qu'il ne connaît pas.
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"` // base64 pour une image
	MimeType string `json:"mime_type,omitempty"`
	// File désigne une pièce jointe, pour le type "file". Un client n'y met
	// que l'identifiant d'un fichier vérifié ; le démon la complète pour
	// l'adaptateur, chemin local compris.
	File *FileInfo `json:"file,omitempty"`
}

// Types de blocs de contenu.
const (
	ContentText    = "text"
	ContentImage   = "image"
	ContentThought = "thought"
	ContentFile    = "file"
)

// FileInfo décrit un fichier transféré entre un client et une session, dans
// un sens ou dans l'autre (voir 13.9). Seuls les champs utiles au message
// qui le porte sont remplis.
type FileInfo struct {
	// ID identifie le transfert sur la machine. Le démon le tire au hasard ;
	// il ne sert jamais de nom de fichier hors du démon.
	ID string `json:"id,omitempty"`
	// Name est le nom de base du fichier, assaini par le démon : ni
	// séparateur, ni "..", ni caractère nul ou de contrôle.
	Name string `json:"name,omitempty"`
	// Size est la taille en octets, annoncée par l'émetteur.
	Size     int64  `json:"size,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	// SHA256 est l'empreinte du contenu, en hexadécimal minuscule,
	// calculée par l'émetteur et vérifiée par le destinataire.
	SHA256 string `json:"sha256,omitempty"`
	// Direction vaut "to_agent" (du client vers l'agent) ou "to_client"
	// (de l'agent ou de la machine vers les clients).
	Direction string `json:"direction,omitempty"`
	// State vaut "announced", "in_progress", "verified", "refused",
	// "failed" ou "expired".
	State string `json:"state,omitempty"`
	// Received compte les octets reçus et écrits sans trou : le point de
	// reprise d'un envoi interrompu.
	Received int64 `json:"received,omitempty"`
	// Caption est la légende d'un fichier offert.
	Caption   string `json:"caption,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	// Path est un chemin local. Du démon vers l'adaptateur : le fichier
	// vérifié, à copier. Dans un événement file_received : l'emplacement
	// du fichier, relatif au répertoire de travail de la session.
	Path string `json:"path,omitempty"`
	// Code et Error disent pourquoi un fichier est refusé ou a échoué.
	Code      string     `json:"code,omitempty"`
	Error     string     `json:"error,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

// Sens d'un transfert.
const (
	// DirectionToAgent : un client envoie le fichier à la session.
	DirectionToAgent = "to_agent"
	// DirectionToClient : l'agent, ou la machine, offre le fichier aux
	// clients.
	DirectionToClient = "to_client"
)

// États d'un transfert (voir 10.5).
const (
	// FileAnnounced : le fichier est annoncé, aucun octet n'est reçu.
	FileAnnounced = "announced"
	// FileInProgress : des morceaux sont reçus ; l'envoi peut reprendre à
	// Received après une coupure.
	FileInProgress = "in_progress"
	// FileVerified : taille et empreinte correspondent, le fichier est
	// disponible.
	FileVerified = "verified"
	// FileRefused : le fichier est refusé avant tout transfert (taille,
	// quota, espace disque, chemin).
	FileRefused = "refused"
	// FileFailed : le transfert a échoué (empreinte ou taille fausse) ; le
	// contenu reçu est supprimé.
	FileFailed = "failed"
	// FileExpired : le fichier n'est plus conservé.
	FileExpired = "expired"
)

// TextContent construit un contenu fait d'un seul bloc de texte.
func TextContent(text string) []Content {
	return []Content{{Type: ContentText, Text: text}}
}

// Origin indique d'où vient un événement ou une instruction.
type Origin struct {
	// Kind vaut "local_ui" (interface locale de l'agent), "client" (un
	// client Teskatl), "agent" ou "daemon".
	Kind string `json:"kind"`
	// CommandID relie un message utilisateur à la commande qui l'a produit.
	CommandID string `json:"command_id,omitempty"`
	// Client nomme le client à l'origine d'une commande.
	Client string `json:"client,omitempty"`
	// Name nomme l'extension, pour une origine "extension".
	Name string `json:"name,omitempty"`
}

// Origines possibles.
const (
	OriginLocalUI = "local_ui"
	OriginClient  = "client"
	OriginAgent   = "agent"
	OriginDaemon  = "daemon"
	// OriginExtension : une extension de l'agent a mis le message dans la
	// conversation. Il porte le rôle "agent", faute de mieux pour un
	// lecteur qui ne connaît pas cette origine, mais le modèle ne l'a pas
	// écrit.
	OriginExtension = "extension"
)

// Rôles d'un message.
const (
	RoleUser  = "user"
	RoleAgent = "agent"
)

// Parties d'un fragment de message.
const (
	PartText    = "text"
	PartThought = "thought"
)

// États d'un message.
const (
	MessageComplete  = "complete"
	MessageCancelled = "cancelled"
	MessageError     = "error"
)

// Motifs de fin de tour, repris d'ACP.
const (
	StopEndTurn   = "end_turn"
	StopCancelled = "cancelled"
	StopError     = "error"
	StopMaxTokens = "max_tokens"
	StopRefusal   = "refusal"
)

// États d'un appel d'outil, repris d'ACP.
const (
	ToolPending    = "pending"
	ToolInProgress = "in_progress"
	ToolCompleted  = "completed"
	ToolFailed     = "failed"
	// ToolRefused : l'appel n'a pas été exécuté, faute d'approbation
	// (refus, expiration ou annulation de la demande). Absent d'ACP, qui
	// n'a que failed ; le modèle commun le distingue (F10-07).
	ToolRefused = "refused"
)

// Approval est une demande d'approbation d'un appel d'outil (voir 13.7).
type Approval struct {
	// ID est unique sur la machine : l'adaptateur le tire au hasard.
	ID     string `json:"id"`
	TurnID string `json:"turn_id,omitempty"`
	// ToolCall décrit l'appel visé : identifiant, nom, arguments.
	ToolCall *ToolCall `json:"tool_call,omitempty"`
	// Source vaut "agent" : le mécanisme d'approbation de l'agent, que
	// l'adaptateur relaie. "policy" désigne une demande ajoutée par un
	// adaptateur ; aucun ne le fait plus, la valeur reste acceptée pour les
	// journaux et les adaptateurs plus anciens.
	Source string `json:"source"`
	// Deadline est l'échéance, si une expiration est configurée. À
	// l'échéance, l'adaptateur refuse l'appel (RG-023).
	Deadline *time.Time `json:"deadline,omitempty"`
	// RequestedAt est la date de la demande, fixée par le démon quand il
	// la journalise (celle de l'adaptateur est ignorée).
	RequestedAt *time.Time `json:"requested_at,omitempty"`
	// Resolution est l'issue de la demande, une fois tranchée.
	Resolution *Resolution `json:"resolution,omitempty"`
	Extra      Extra       `json:"extra,omitempty"`
}

// Sources d'une demande d'approbation.
const (
	ApprovalSourceAgent  = "agent"
	ApprovalSourcePolicy = "policy"
)

// LocalPrompt décrit un dialogue ouvert dans l'interface locale de l'agent
// et que Teskatl ne sait pas trancher : l'agent, ou une de ses extensions,
// y attend une réponse. Les demandes d'approbation n'en sont pas.
type LocalPrompt struct {
	// Kind vaut "confirm", "select", "input" ou "other" (écran dont on ne
	// sait pas s'il attend vraiment une réponse).
	Kind string `json:"kind"`
	// Title est le titre du dialogue, s'il est connu.
	Title string `json:"title,omitempty"`
	// OpenedAt est fixé par le démon.
	OpenedAt *time.Time `json:"opened_at,omitempty"`
}

// Genres de dialogue local.
const (
	PromptConfirm = "confirm"
	PromptSelect  = "select"
	PromptInput   = "input"
	PromptOther   = "other"
)

// Décisions d'un client.
const (
	DecisionAccept = "accept"
	DecisionDeny   = "deny"
)

// Resolution est l'issue d'une demande d'approbation (voir 10.4). Une issue
// est définitive.
type Resolution struct {
	// Outcome vaut "accepted", "denied", "expired" ou "cancelled".
	Outcome   string  `json:"outcome"`
	DecidedBy Decider `json:"decided_by"`
	// Reason précise une annulation, en clair.
	Reason string `json:"reason,omitempty"`
}

// Issues d'une demande d'approbation. Seule "accepted" autorise l'appel.
const (
	OutcomeAccepted  = "accepted"
	OutcomeDenied    = "denied"
	OutcomeExpired   = "expired"
	OutcomeCancelled = "cancelled"
)

// Decider dit qui a tranché une demande.
type Decider struct {
	// Kind vaut "local_ui" (interface locale de l'agent), "client" (un
	// client Teskatl), "expiry" (échéance dépassée) ou "cancellation"
	// (demande devenue sans objet : tour interrompu, session close).
	Kind string `json:"kind"`
	// Client nomme le client qui a décidé.
	Client string `json:"client,omitempty"`
	// CommandID est la commande du client qui a décidé.
	CommandID string `json:"command_id,omitempty"`
}

// Décideurs possibles.
const (
	DeciderLocalUI      = "local_ui"
	DeciderClient       = "client"
	DeciderExpiry       = "expiry"
	DeciderCancellation = "cancellation"
)

// ToolCall décrit un appel d'outil, ou la partie qui en change.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name,omitempty"`
	Title     string          `json:"title,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Status    string          `json:"status,omitempty"`
	Output    string          `json:"output,omitempty"`
	// Truncated signale une sortie tronquée par l'adaptateur.
	Truncated bool `json:"truncated,omitempty"`
}

// Types d'événements du modèle commun (voir 14.4). Un lecteur ignore un type
// qu'il ne connaît pas.
const (
	// Session. state_changed, session_ended et session_linked sont émis par
	// le démon ; session_updated par l'adaptateur (modèle, raisonnement,
	// capacités, titre), avec les seuls champs qui changent.
	EventStateChanged   = "state_changed"
	EventSessionEnded   = "session_ended"
	EventSessionLinked  = "session_linked"
	EventSessionUpdated = "session_updated"

	// Tour.
	EventTurnStarted = "turn_started"
	EventTurnEnded   = "turn_ended"

	// Message.
	EventMessageStarted = "message_started"
	EventMessageDelta   = "message_delta"
	EventMessageEnded   = "message_ended"

	// Outil.
	EventToolCallStarted = "tool_call_started"
	EventToolCallUpdated = "tool_call_updated"
	EventToolCallEnded   = "tool_call_ended"

	// Approbation, émis par le démon à réception d'un approval_request et
	// d'un approval_result de l'adaptateur. La clé de l'événement est
	// l'identifiant de la demande.
	EventApprovalRequested = "approval_requested"
	EventApprovalResolved  = "approval_resolved"

	// Dialogue local, émis par l'adaptateur : un dialogue que Teskatl ne
	// tranche pas s'est ouvert ou fermé dans l'interface locale. Un seul
	// est décrit à la fois. L'état de la session ne change pas : un lecteur
	// qui ignore ces événements voit un tour en cours.
	EventLocalPromptOpened = "local_prompt_opened"
	EventLocalPromptClosed = "local_prompt_closed"

	// Questionnaire, émis par l'adaptateur : question_asked à l'ouverture,
	// question_closed à l'issue, avec sa Resolution. La clé des deux est
	// l'identifiant du questionnaire. L'état de la session ne change pas.
	EventQuestionAsked  = "question_asked"
	EventQuestionClosed = "question_closed"

	// EventTasksUpdated, émis par l'adaptateur : la liste de tâches de
	// l'agent a changé. L'événement la porte en entier.
	EventTasksUpdated = "tasks_updated"

	// Journal : des événements manquent, par exemple pendant une coupure
	// entre l'adaptateur et le démon.
	EventHistoryGap = "history_gap"

	// Fichier. file_offered est émis par le démon quand un fichier de
	// l'agent (ou de la machine) est vérifié et disponible pour les
	// clients ; sa clé est l'identifiant du fichier. file_received est émis
	// par l'adaptateur quand un fichier venu d'un client est déposé à
	// portée de l'agent.
	EventFileOffered  = "file_offered"
	EventFileReceived = "file_received"
)

// Event est un événement du modèle commun. Seuls les champs utiles à son
// type sont remplis.
type Event struct {
	Kind string `json:"kind"`

	TurnID    string `json:"turn_id,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	// Role du message : "user" ou "agent".
	Role string `json:"role,omitempty"`
	// Part d'un fragment : "text" ou "thought".
	Part string `json:"part,omitempty"`
	// Text d'un fragment.
	Text string `json:"text,omitempty"`
	// Content d'un message, au début (message utilisateur) ou à la fin.
	Content []Content `json:"content,omitempty"`
	// Status d'un message terminé.
	Status string `json:"status,omitempty"`
	// StopReason d'un tour terminé.
	StopReason string `json:"stop_reason,omitempty"`
	// Error décrit un échec, en clair.
	Error string `json:"error,omitempty"`

	ToolCall *ToolCall `json:"tool_call,omitempty"`
	// Approval d'une demande d'approbation, avec son issue une fois résolue.
	Approval *Approval `json:"approval,omitempty"`
	// LocalPrompt, pour local_prompt_opened.
	LocalPrompt *LocalPrompt `json:"local_prompt,omitempty"`
	// Questionnaire, pour question_asked et question_closed.
	Questionnaire *Questionnaire `json:"questionnaire,omitempty"`
	// Tasks, pour tasks_updated.
	Tasks *TaskList `json:"tasks,omitempty"`
	// File d'un fichier offert ou reçu.
	File *FileInfo `json:"file,omitempty"`

	// State d'une session, pour state_changed.
	State string `json:"state,omitempty"`
	// Reason d'une fin de session.
	Reason string `json:"reason,omitempty"`
	// Link d'une session liée.
	Link *Link `json:"link,omitempty"`
	// Model, Reasoning, Capabilities et Title, pour session_updated. Origin
	// dit qui a changé le modèle ou le raisonnement : "local_ui" ou
	// "client".
	Model string `json:"model,omitempty"`
	// Reasoning remplace le réglage ; Levels vide dit que le modèle n'en a
	// pas.
	Reasoning *Reasoning `json:"reasoning,omitempty"`
	// Capabilities remplace toutes les capacités de la session.
	Capabilities []string `json:"capabilities,omitempty"`
	Title        string   `json:"title,omitempty"`
	// Missing compte les événements perdus, pour history_gap (0 si inconnu).
	Missing int `json:"missing,omitempty"`

	// Key identifie de façon stable, pour l'adaptateur, l'entrée de la
	// conversation que l'événement décrit : un message, un appel d'outil.
	// Les événements d'une même entrée partagent la clé. Le démon retient
	// les couples (type, clé) journalisés dans une session et n'importe pas
	// deux fois un événement d'historique (F12-06). Obligatoire dans un
	// "history" (un événement sans clé y est refusé) ; facultative dans un
	// "event", où elle doit valoir celle que l'historique donnera à la même
	// entrée.
	Key string `json:"key,omitempty"`
	// At est la date d'origine de l'événement, donnée par l'adaptateur
	// quand elle précède sa journalisation : une entrée d'historique est
	// journalisée à l'import, longtemps après avoir eu lieu. Absente,
	// l'événement a eu lieu à Record.Time, sauf dans un "history", où la
	// date est alors inconnue. Le démon la transmet telle quelle ; l'ordre
	// du journal et sa rétention ne dépendent que de Seq et de Record.Time.
	At *time.Time `json:"at,omitempty"`

	Origin *Origin `json:"origin,omitempty"`
	Extra  Extra   `json:"extra,omitempty"`
}

// Record est un événement journalisé : numéroté et daté par le démon.
type Record struct {
	SessionID string    `json:"session_id"`
	Seq       uint64    `json:"seq"`
	Time      time.Time `json:"time"`
	Event     Event     `json:"event"`
}

// SessionInfo décrit une session vue par le démon.
type SessionInfo struct {
	ID             string   `json:"id"`
	Agent          Agent    `json:"agent"`
	Capabilities   []string `json:"capabilities"`
	Cwd            string   `json:"cwd"`
	AgentSessionID string   `json:"agent_session_id,omitempty"`
	Model          string   `json:"model,omitempty"`
	// Reasoning est le réglage du raisonnement ; absent si le modèle n'en a
	// pas, ou si l'adaptateur ne le dit pas.
	Reasoning *Reasoning `json:"reasoning,omitempty"`
	Title     string     `json:"title,omitempty"`
	State     string     `json:"state"`
	// TurnID est le tour en cours, quand le démon le connaît : la cible
	// d'une interruption.
	TurnID       string    `json:"turn_id,omitempty"`
	Link         *Link     `json:"link,omitempty"`
	EndReason    string    `json:"end_reason,omitempty"`
	StartedAt    time.Time `json:"started_at"`
	LastActivity time.Time `json:"last_activity"`
	// FirstSeq et LastSeq bornent le journal conservé : premier numéro
	// conservé et dernier numéro attribué. Un journal entièrement purgé a
	// FirstSeq = LastSeq + 1 ; les numéros ne repartent jamais de zéro.
	FirstSeq uint64 `json:"first_seq"`
	LastSeq  uint64 `json:"last_seq"`
	// Approvals sont les demandes d'approbation en attente, dans l'ordre de
	// leur arrivée : un client qui se (re)connecte les retrouve (F11-18).
	Approvals []Approval `json:"approvals,omitempty"`
	// LocalPrompt est le dialogue qui attend une réponse dans l'interface
	// locale, absent sinon.
	LocalPrompt *LocalPrompt `json:"local_prompt,omitempty"`
	// Questions sont les questionnaires en attente, dans l'ordre de leur
	// arrivée : un client qui se (re)connecte les retrouve.
	Questions []Questionnaire `json:"questions,omitempty"`
	// Tasks est la liste de tâches de l'agent ; absente s'il n'en tient pas.
	Tasks *TaskList `json:"tasks,omitempty"`
	// Outdated : l'adaptateur est plus ancien que le démon. L'agent doit le
	// recharger pour que la session ait toutes ses fonctions.
	Outdated bool  `json:"outdated,omitempty"`
	Extra    Extra `json:"extra,omitempty"`
}

// HasCapability indique si la session déclare la capacité.
func (s SessionInfo) HasCapability(c string) bool {
	for _, x := range s.Capabilities {
		if x == c {
			return true
		}
	}
	return false
}

// Modes de livraison d'une instruction.
const (
	// DeliveryStandard : instruction ordinaire. Pendant un tour, l'adaptateur
	// la met à la suite si son agent exige un mode.
	DeliveryStandard = "standard"
	// DeliverySteer : réorienter le tour en cours.
	DeliverySteer = "steer"
	// DeliveryFollowUp : traiter après le tour en cours.
	DeliveryFollowUp = "follow_up"
)

// États d'une commande dans un accusé.
const (
	// AckReceived : la commande est enregistrée par le démon.
	AckReceived = "received"
	// AckAccepted : l'agent a pris la commande.
	AckAccepted = "accepted"
	// AckRejected : la commande est rejetée, avec un code et un motif.
	AckRejected = "rejected"
)

// Codes stables d'erreur et de rejet.
const (
	CodeBadRequest         = "bad_request"
	CodeUnsupportedVersion = "unsupported_version"
	CodeUnknownSession     = "unknown_session"
	CodeAmbiguousSession   = "ambiguous_session"
	CodeSessionEnded       = "session_ended"
	CodeSessionUnavailable = "session_unavailable"
	CodeCapabilityMissing  = "capability_missing"
	CodeAgentRejected      = "agent_rejected"
	// CodeNotConfirmed : l'agent n'a pas confirmé la prise en compte à
	// temps. Résultat inconnu : l'instruction peut encore être traitée, et
	// un message relié à la commande peut apparaître ensuite.
	CodeNotConfirmed = "not_confirmed"
	CodeLagging      = "lagging"
	// CodeCommandTimeout : l'adaptateur n'a pas accusé la commande à temps.
	// Résultat inconnu, comme not_confirmed.
	CodeCommandTimeout = "command_timeout"
	// CodeApprovalResolved : la demande d'approbation est déjà tranchée ;
	// l'accusé porte l'issue effective (ERR-04, ERR-05).
	CodeApprovalResolved = "approval_resolved"
	// CodeUnknownApproval : aucune demande de ce nom dans la session.
	CodeUnknownApproval = "unknown_approval"
	// CodeUnknownQuestion : aucun questionnaire de ce nom dans la session.
	CodeUnknownQuestion = "unknown_question"
	// CodeQuestionClosed : le questionnaire est déjà clos ; la réponse n'a
	// pas été appliquée.
	CodeQuestionClosed = "question_closed"
	// CodeBusy : trop de demandes en cours sur cette connexion ; réessayer
	// quand l'une d'elles a sa réponse.
	CodeBusy = "busy"
	// CodeUnknownModel : l'agent n'a aucun modèle de ce nom.
	CodeUnknownModel = "unknown_model"
	// CodeModelUnavailable : l'agent connaît le modèle mais ne peut pas s'en
	// servir, faute d'authentification le plus souvent.
	CodeModelUnavailable = "model_unavailable"
	// CodeUnknownLevel : le modèle courant n'accepte pas ce niveau de
	// raisonnement.
	CodeUnknownLevel = "unknown_level"
	// CodeTerminalOnly : cette commande de l'agent ne s'exécute que tapée dans
	// son terminal ; elle n'a pas été transmise.
	CodeTerminalOnly = "terminal_only"
	// CodeTerminalInput : interrompu dans son terminal, l'agent n'accepte plus
	// rien d'un client avant la prochaine saisie à ce terminal.
	CodeTerminalInput = "terminal_input_required"
	// CodeAgentBusy : l'agent ne peut pas exécuter cette commande pendant un
	// tour ou un compactage ; réessayer quand il a fini.
	CodeAgentBusy = "agent_busy"
	// CodeTurnEnded : le tour visé par une interruption est terminé ; rien
	// n'a été interrompu (ERR-06).
	CodeTurnEnded = "turn_ended"
	// CodeCursorExpired : la purge du journal a rattrapé un rejeu en cours.
	// Le client se réabonne avec son curseur et reçoit la lacune.
	CodeCursorExpired = "cursor_expired"
	CodeInternal      = "internal"

	// Fichiers (F14-14, ERR-11, ERR-12).
	//
	// CodeFileTooLarge : le fichier dépasse la taille maximale de la machine.
	CodeFileTooLarge = "file_too_large"
	// CodeQuotaExceeded : le stockage des fichiers de la machine est plein.
	CodeQuotaExceeded = "quota_exceeded"
	// CodeNoSpace : l'espace disque manque pour recevoir le fichier.
	CodeNoSpace = "no_space"
	// CodeChecksumMismatch : l'empreinte du contenu reçu diffère de
	// l'empreinte annoncée ; le contenu est supprimé.
	CodeChecksumMismatch = "checksum_mismatch"
	// CodeSizeMismatch : le contenu dépasse ou n'atteint pas la taille
	// annoncée.
	CodeSizeMismatch = "size_mismatch"
	// CodeBadOffset : un morceau ne suit pas les octets déjà reçus ; le
	// client reprend à FileInfo.Received.
	CodeBadOffset = "bad_offset"
	// CodeUnknownFile : aucun fichier de ce nom, ou plus conservé.
	CodeUnknownFile = "unknown_file"
	// CodeFileUnavailable : le fichier existe mais n'est pas vérifié, ou
	// ne peut pas servir ici (autre session, autre sens).
	CodeFileUnavailable = "file_unavailable"
	// CodePathRefused : le chemin offert sort du périmètre autorisé.
	CodePathRefused = "path_refused"
	// CodeNotRegularFile : le chemin offert n'est pas un fichier ordinaire.
	CodeNotRegularFile = "not_regular_file"
)
