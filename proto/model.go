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
	// CapImages : une instruction peut contenir des images.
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
	// Type vaut "text", "image" ou "thought". Un lecteur ignore un type
	// qu'il ne connaît pas.
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"` // base64 pour une image
	MimeType string `json:"mime_type,omitempty"`
}

// Types de blocs de contenu.
const (
	ContentText    = "text"
	ContentImage   = "image"
	ContentThought = "thought"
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
}

// Origines possibles.
const (
	OriginLocalUI = "local_ui"
	OriginClient  = "client"
	OriginAgent   = "agent"
	OriginDaemon  = "daemon"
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
	// Source vaut "agent" (mécanisme d'approbation de l'agent) ou "policy"
	// (politique de l'adaptateur, pour un agent qui n'en a pas).
	Source string `json:"source"`
	// Deadline est l'échéance, si une expiration est configurée. À
	// l'échéance, l'adaptateur refuse l'appel (RG-023).
	Deadline *time.Time `json:"deadline,omitempty"`
	// Resolution est l'issue de la demande, une fois tranchée.
	Resolution *Resolution `json:"resolution,omitempty"`
	Extra      Extra       `json:"extra,omitempty"`
}

// Sources d'une demande d'approbation.
const (
	ApprovalSourceAgent  = "agent"
	ApprovalSourcePolicy = "policy"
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
	// le démon ; session_updated par l'adaptateur (modèle, titre).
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

	// Journal : des événements manquent, par exemple pendant une coupure
	// entre l'adaptateur et le démon.
	EventHistoryGap = "history_gap"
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

	// State d'une session, pour state_changed.
	State string `json:"state,omitempty"`
	// Reason d'une fin de session.
	Reason string `json:"reason,omitempty"`
	// Link d'une session liée.
	Link *Link `json:"link,omitempty"`
	// Model et Title, pour session_updated.
	Model string `json:"model,omitempty"`
	Title string `json:"title,omitempty"`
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
	Title          string   `json:"title,omitempty"`
	State          string   `json:"state"`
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
	Extra     Extra      `json:"extra,omitempty"`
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
	// CodeTurnEnded : le tour visé par une interruption est terminé ; rien
	// n'a été interrompu (ERR-06).
	CodeTurnEnded = "turn_ended"
	// CodeCursorExpired : la purge du journal a rattrapé un rejeu en cours.
	// Le client se réabonne avec son curseur et reçoit la lacune.
	CodeCursorExpired = "cursor_expired"
	CodeInternal      = "internal"
)
