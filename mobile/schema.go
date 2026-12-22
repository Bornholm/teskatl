package mobile

import (
	"encoding/json"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// Schéma JSON de la façade (version SchemaVersion), décrit dans SCHEMA.md
// et figé par les fichiers de testdata/. Les types restent non exportés :
// gomobile ne les voit pas, seules leurs formes JSON traversent le pont.
// Tous les noms de champ sont en snake_case ; un champ facultatif absent
// vaut sa valeur par défaut ; un lecteur ignore un champ inconnu.

// SchemaVersion est la version du schéma JSON de la façade. Elle change à
// chaque modification incompatible.
const SchemaVersion = 1

// États d'une commande sortante (SPEC 10.3).
const (
	// CommandQueued : conservée sur le téléphone, en attente de la machine.
	CommandQueued = "queued"
	// CommandSending : écrite vers la machine, sans accusé.
	CommandSending = "sending"
	// CommandReceived : enregistrée par le démon de la machine.
	CommandReceived = "received"
	// CommandAccepted : prise par l'agent. Terminal.
	CommandAccepted = "accepted"
	// CommandRejected : rejetée par la machine ou l'agent, avec un code.
	// Terminal.
	CommandRejected = "rejected"
	// CommandFailed : le téléphone ne l'a pas transmise et ne la
	// transmettra pas (session terminée ou inconnue, tour visé fini,
	// réorientation hors ligne). Terminal.
	CommandFailed = "failed"
	// CommandUnknown : la machine n'a pas pu confirmer la prise par
	// l'agent (not_confirmed, command_timeout, session_unavailable).
	// L'instruction a pu être traitée. Terminal.
	CommandUnknown = "unknown"
)

// États du lien avec une machine (SPEC 10.6).
const (
	LinkConnecting = "connecting"
	LinkDirect     = "direct"
	LinkRelayed    = "relayed"
	LinkOffline    = "offline"
	LinkRefused    = "refused"
)

// failure est un motif d'échec : un code stable et, pour le diagnostic, le
// message de la machine ou du téléphone.
type failure struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

// linkView est l'état du lien avec une machine.
type linkView struct {
	State string `json:"state"`
	// Detail est la cause d'un état hors ligne ou refusé, pour le
	// diagnostic.
	Detail string    `json:"detail,omitempty"`
	Since  time.Time `json:"since"`
}

// machineView est une machine appairée (SPEC 13.1).
type machineView struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	ProposedName string     `json:"proposed_name"`
	Addrs        []string   `json:"addrs"`
	Relays       []string   `json:"relays"`
	Rendezvous   []string   `json:"rendezvous"`
	PairedAt     time.Time  `json:"paired_at"`
	LastSeen     *time.Time `json:"last_seen,omitempty"`
	// LastSync est la dernière liste de sessions obtenue de la machine,
	// depuis l'ouverture du cœur.
	LastSync         *time.Time `json:"last_sync,omitempty"`
	Link             linkView   `json:"link"`
	KnownSessions    int        `json:"known_sessions"`
	ActiveSessions   int        `json:"active_sessions"`
	PendingApprovals int        `json:"pending_approvals"`
}

// sessionView est une session d'une machine : la description du contrat
// (proto.SessionInfo), à plat, avec la machine.
type sessionView struct {
	MachineID string `json:"machine_id"`
	// Gone : la machine ne la liste plus (journal purgé) ; seul
	// l'historique local en reste.
	Gone bool `json:"gone,omitempty"`
	proto.SessionInfo
}

// gapView décrit une lacune constatée par le téléphone : la machine ne
// conserve plus les événements FromSeq à ToSeq.
type gapView struct {
	FromSeq uint64 `json:"from_seq"`
	ToSeq   uint64 `json:"to_seq"`
}

// eventView est un événement journalisé d'une session.
type eventView struct {
	MachineID string    `json:"machine_id"`
	SessionID string    `json:"session_id"`
	Seq       uint64    `json:"seq"`
	Time      time.Time `json:"time"`
	// Event est l'événement du modèle commun (proto.Event), tel que la
	// machine l'a journalisé. Pour une lacune constatée par le téléphone,
	// Event.Kind vaut "history_gap" et Gap est rempli.
	Event proto.Event `json:"event"`
	Gap   *gapView    `json:"gap,omitempty"`
}

// storedEvent est la forme gardée dans l'historique local : la machine
// et la session sont celles du compartiment.
type storedEvent struct {
	Seq   uint64      `json:"seq"`
	Time  time.Time   `json:"time"`
	Event proto.Event `json:"event"`
	Gap   *gapView    `json:"gap,omitempty"`
}

// historyPage est une page de l'historique local d'une session.
type historyPage struct {
	Events []eventView `json:"events"`
	// More : d'autres événements suivent dans le sens de la lecture.
	More bool `json:"more"`
}

// commandView est une commande sortante (SPEC 13.8). Seules les
// instructions passent par la file : une réponse d'approbation et une
// interruption ne sont jamais conservées.
type commandView struct {
	// ID est la clé d'idempotence, créée par le téléphone.
	ID        string `json:"id"`
	MachineID string `json:"machine_id"`
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
	// Delivery vaut "standard", "steer" ou "follow_up".
	Delivery string `json:"delivery"`
	// TargetTurn est le tour visé par une réorientation.
	TargetTurn string   `json:"target_turn,omitempty"`
	State      string   `json:"state"`
	Failure    *failure `json:"failure,omitempty"`
	// Undeliverable : la session visée est terminée ou inconnue ; la
	// commande ne partira jamais (F13-11).
	Undeliverable bool `json:"undeliverable,omitempty"`
	// Attempts compte les écritures vers la machine, renvois après coupure
	// compris (même identifiant).
	Attempts  int       `json:"attempts"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Order est le rang de la commande dans la file du téléphone.
	Order uint64 `json:"order"`
	// Attachments : transferts vers l'agent joints à l'instruction
	// (identifiants de transfer). L'instruction ne part qu'une fois tous
	// vérifiés par la machine (F14-11).
	Attachments []string `json:"attachments,omitempty"`
	// Deleted : la commande vient d'être retirée (rappel OnCommand
	// seulement).
	Deleted bool `json:"deleted,omitempty"`
}

// États d'un transfert de fichier (SPEC 10.5).
const (
	// TransferOffered : fichier offert par l'agent, pas encore récupéré.
	TransferOffered = "offered"
	// TransferQueued : transfert demandé, en attente de la machine.
	TransferQueued = "queued"
	// TransferInProgress : octets en cours d'envoi ou de réception.
	TransferInProgress = "in_progress"
	// TransferSuspended : lien coupé en route ; le transfert reprendra seul
	// où il en était, au retour de la connexion.
	TransferSuspended = "suspended"
	// TransferVerified : fichier complet, taille et empreinte vérifiées
	// (par la machine pour un envoi, par le téléphone pour une
	// récupération). Terminal.
	TransferVerified = "verified"
	// TransferFailed : refusé ou échoué, avec son motif (taille, quota,
	// empreinte, fichier expiré…). Terminal ; ResumeTransfer le relance.
	TransferFailed = "failed"
	// TransferCancelled : annulé par CancelTransfer. Terminal ;
	// ResumeTransfer le relance.
	TransferCancelled = "cancelled"
	// TransferDeletedLocally : fichier reçu, puis effacé du téléphone par
	// RemoveTransfer(t, true). Le transfert reste dans la liste ;
	// DownloadFile le récupère de nouveau tant que la machine l'a.
	TransferDeletedLocally = "deleted_locally"
)

// Sens d'un transfert : ceux du contrat.
const (
	// DirectionToAgent : du téléphone vers l'agent.
	DirectionToAgent = proto.DirectionToAgent
	// DirectionToClient : de la machine (l'agent) vers le téléphone.
	DirectionToClient = proto.DirectionToClient
)

// transferView est un transfert de fichier, dans un sens ou dans l'autre
// (SPEC 13.9). Il est gardé sur le téléphone avec son état et sa
// progression, et survit à la fermeture du cœur.
type transferView struct {
	// ID est l'identifiant du transfert sur le téléphone.
	ID        string `json:"id"`
	MachineID string `json:"machine_id"`
	SessionID string `json:"session_id"`
	// Direction vaut "to_agent" ou "to_client".
	Direction string `json:"direction"`
	// FileID est l'identifiant du fichier sur la machine, connu dès
	// l'annonce d'un envoi ou l'offre de l'agent.
	FileID   string `json:"file_id,omitempty"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type,omitempty"`
	// SHA256 est l'empreinte du contenu, en hexadécimal.
	SHA256  string `json:"sha256,omitempty"`
	Caption string `json:"caption,omitempty"`
	State   string `json:"state"`
	// Transferred : octets envoyés et reçus par la machine, ou reçus par
	// le téléphone.
	Transferred int64    `json:"transferred"`
	Failure     *failure `json:"failure,omitempty"`
	// SourcePath : fichier local envoyé (envoi).
	SourcePath string `json:"source_path,omitempty"`
	// DestPath : destination demandée d'une récupération (répertoire ou
	// chemin de fichier).
	DestPath string `json:"dest_path,omitempty"`
	// LocalPath : fichier écrit par une récupération vérifiée.
	LocalPath string `json:"local_path,omitempty"`
	// CommandID : instruction à laquelle l'envoi est joint.
	CommandID string    `json:"command_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Deleted : le transfert vient d'être retiré (rappel OnTransfer
	// seulement).
	Deleted bool `json:"deleted,omitempty"`
}

// Issues d'un appairage.
const (
	PairSucceeded     = "succeeded"
	PairAlreadyPaired = "already_paired"
	PairAttemptFailed = "attempt_failed"
	PairExhausted     = "exhausted"
	PairExpired       = "expired"
	PairCancelled     = "cancelled"
	PairFailed        = "failed"
)

// pairResult est l'issue d'un appairage.
type pairResult struct {
	Outcome string `json:"outcome"`
	// Machine, pour succeeded et already_paired.
	Machine *machineView `json:"machine,omitempty"`
	// Code est le code d'appairage lu, pour attempt_failed et exhausted.
	Code string `json:"code,omitempty"`
	// Remaining : essais restants, pour attempt_failed.
	Remaining *int     `json:"remaining,omitempty"`
	Failure   *failure `json:"failure,omitempty"`
}

// Issues d'une réponse d'approbation.
const (
	// ApprovalApplied : la décision de ce téléphone est appliquée.
	ApprovalApplied = "applied"
	// ApprovalRejected : la demande était déjà tranchée ; Resolution porte
	// l'issue effective et son décideur (F11-13).
	ApprovalRejected = "rejected"
	// ApprovalFailed : la décision n'a pas été appliquée (Failure).
	ApprovalFailed = "failed"
)

// approvalResult est l'issue d'une réponse d'approbation.
type approvalResult struct {
	Outcome    string            `json:"outcome"`
	Resolution *proto.Resolution `json:"resolution,omitempty"`
	Failure    *failure          `json:"failure,omitempty"`
}

// Issues d'une interruption.
const (
	InterruptRequested = "requested"
	InterruptRefused   = "refused"
)

// Issues d'une réponse à un questionnaire.
const (
	// QuestionApplied : l'agent a pris la réponse.
	QuestionApplied = "applied"
	// QuestionRejected : le questionnaire était déjà clos, répondu ailleurs
	// ou fermé.
	QuestionRejected = "rejected"
	// QuestionFailed : la réponse n'est pas partie, ne convient pas, ou son
	// sort est inconnu.
	QuestionFailed = "failed"
)

// questionResult est l'issue d'une réponse à un questionnaire.
type questionResult struct {
	Outcome string   `json:"outcome"`
	Failure *failure `json:"failure,omitempty"`
}

// questionAnswer est la réponse que donne l'application.
type questionAnswer struct {
	Answers []proto.QuestionAnswer `json:"answers,omitempty"`
	Note    string                 `json:"note,omitempty"`
	Decline bool                   `json:"decline,omitempty"`
}

// Issues d'un changement de modèle ou de niveau de raisonnement.
const (
	ChangeApplied = "applied"
	ChangeRefused = "refused"
)

// changeResult est l'issue d'un changement de modèle ou de raisonnement.
type changeResult struct {
	Outcome string   `json:"outcome"`
	Failure *failure `json:"failure,omitempty"`
}

// modelsPage est une page de modèles.
type modelsPage struct {
	Models []proto.ModelInfo `json:"models"`
	Total  int               `json:"total"`
	Offset int               `json:"offset"`
}

// interruptResult est l'issue d'une demande d'interruption.
type interruptResult struct {
	Outcome string   `json:"outcome"`
	Failure *failure `json:"failure,omitempty"`
}

// pendingApproval est une demande d'approbation en attente, connue par la
// dernière liste de sessions de sa machine.
type pendingApproval struct {
	MachineID string `json:"machine_id"`
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
	// CreatedAt : date de la demande sur la machine (approval.requested_at),
	// absente d'une machine qui ne la donne pas.
	CreatedAt *time.Time     `json:"created_at,omitempty"`
	Approval  proto.Approval `json:"approval"`
}

// storageView est la place occupée sur le téléphone.
type storageView struct {
	// HistoryBytes : place des événements gardés (clés et valeurs), une
	// fois compressés.
	HistoryBytes int64 `json:"history_bytes"`
	// Events : nombre d'événements gardés.
	Events int64 `json:"events"`
	// DatabaseBytes : taille du fichier de l'historique, pages libres
	// comprises.
	DatabaseBytes int64 `json:"database_bytes"`
	// FilesBytes : fichiers récupérés par le cœur et encore présents, et
	// récupérations partielles.
	FilesBytes int64 `json:"files_bytes"`
}

// statusView est l'état du cœur.
type statusView struct {
	SchemaVersion    int    `json:"schema_version"`
	Version          string `json:"version"`
	DeviceID         string `json:"device_id"`
	DeviceName       string `json:"device_name"`
	NetworkAvailable bool   `json:"network_available"`
	Foreground       bool   `json:"foreground"`
	Machines         int    `json:"machines"`
}

// Formes d'une adresse de relais.
const (
	// RelayURL : adresse d'un site, qui donne celles du relais.
	RelayURL = "url"
	// RelayMultiaddr : adresse libp2p du relais lui-même.
	RelayMultiaddr = "multiaddr"
)

// relayView est ce que donne une adresse de relais saisie.
type relayView struct {
	// Address est la forme canonique de la saisie, ou la saisie elle-même
	// si elle est refusée.
	Address string `json:"address"`
	Kind    string `json:"kind,omitempty"`
	// Relays et Rendezvous : multiaddrs trouvées. Avec Failure, celles de
	// la dernière bonne réponse, s'il y en a eu une.
	Relays     []string `json:"relays"`
	Rendezvous []string `json:"rendezvous"`
	// FetchedAt : date de la dernière bonne réponse du site ; CheckedAt,
	// du dernier essai.
	FetchedAt *time.Time `json:"fetched_at,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	// ServedBy : URL qui a servi la dernière bonne réponse, si le site a
	// redirigé vers un autre hôte.
	ServedBy string `json:"served_by,omitempty"`
	// Failure : échec du dernier essai.
	Failure *failure `json:"failure,omitempty"`
}

// options est la configuration facultative passée à Open.
type options struct {
	// ListenAddrs : adresses d'écoute libp2p (défaut : QUIC et TCP, ports
	// libres).
	ListenAddrs []string `json:"listen_addrs,omitempty"`
	// Rendezvous : serveurs de rendez-vous à interroger en plus de ceux
	// des machines. Multiaddrs, ou adresses de site (https://).
	Rendezvous []string `json:"rendezvous,omitempty"`
	// Relays : relais Circuit v2 (multiaddrs terminées par /p2p/<id>, ou
	// adresses de site) par lesquels joindre les machines, en plus des leurs. Utile pour un
	// appairage par le seul code hors du réseau local.
	Relays []string `json:"relays,omitempty"`
	// MDNS : chercher les machines sur le réseau local (défaut : vrai).
	MDNS *bool `json:"mdns,omitempty"`
	// ForceRelay : ne passer que par les relais (essais).
	ForceRelay bool `json:"force_relay,omitempty"`
	// SessionPollMillis : intervalle de relève de la liste des sessions
	// d'une machine connectée (défaut 5000).
	SessionPollMillis int64 `json:"session_poll_ms,omitempty"`
	// CommandTimeoutMillis : attente de l'accusé final d'une commande
	// (défaut 60000).
	CommandTimeoutMillis int64 `json:"command_timeout_ms,omitempty"`
	// AppVersion est présentée aux machines.
	AppVersion string `json:"app_version,omitempty"`
	// LogLevel : debug, info, warn (défaut) ou error, sur la sortie
	// d'erreur (logcat sous Android).
	LogLevel string `json:"log_level,omitempty"`
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		// Les types du schéma s'encodent toujours.
		panic(err)
	}
	return string(b)
}
