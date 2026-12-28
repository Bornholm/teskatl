package proto

import "time"

// Message est un message du contrat local. Son type est celui du champ
// "type" de la ligne JSON.
type Message interface {
	MessageType() string
}

// Types de messages.
const (
	// Adaptateur vers démon.
	TypeHello      = "hello"
	TypeEvent      = "event"
	TypeHistory    = "history"
	TypeCommandAck = "command_ack" // aussi démon vers client
	TypeBye        = "bye"
	// TypeApprovalRequest : l'adaptateur demande une décision sur un appel
	// d'outil.
	TypeApprovalRequest = "approval_request"
	// TypeApprovalResult : l'adaptateur rend la décision effectivement
	// appliquée, quelle que soit son origine.
	TypeApprovalResult = "approval_result"

	// TypeFileOffer : l'agent offre un fichier aux clients.
	TypeFileOffer = "file_offer"

	// Démon vers adaptateur ou client.
	TypeWelcome = "welcome"
	TypeRefused = "refused"
	TypePrompt  = "prompt" // aussi client vers démon
	// TypeApprovalReply : décision d'un client sur une demande d'approbation.
	// Aussi client vers démon.
	TypeApprovalReply = "approval_reply"
	// TypeCancel : interruption d'un tour précis. Aussi client vers démon.
	TypeCancel = "cancel"
	// TypeQuestionReply : réponse d'un client à un questionnaire. Aussi
	// client vers démon.
	TypeQuestionReply = "question_reply"
	// Modèles : liste, changement de modèle et de niveau de raisonnement.
	// Aussi client vers démon.
	TypeListModels   = "list_models"
	TypeSetModel     = "set_model"
	TypeSetReasoning = "set_reasoning"
	// TypeSetTitle : changement du titre d'une session. Aussi client vers
	// démon.
	TypeSetTitle = "set_title"
	// TypeModels : la liste, de l'adaptateur vers le démon, puis du démon
	// vers le client.
	TypeModels = "models"

	// Client vers démon.
	TypeClientHello  = "client_hello"
	TypeGetStatus    = "get_status"
	TypeListSessions = "list_sessions"
	TypeSubscribe    = "subscribe"
	TypeUnsubscribe  = "unsubscribe"
	// Fichiers : annonce, écriture et lecture par morceaux, liste.
	TypeFileAnnounce = "file_announce"
	TypeFileWrite    = "file_write"
	TypeFileRead     = "file_read"
	TypeListFiles    = "list_files"

	// Démon vers adaptateur.
	TypeFileOfferResult = "file_offer_result"

	// Démon vers client.
	TypeStatus     = "status"
	TypeSessions   = "sessions"
	TypeSubscribed = "subscribed"
	TypeRecord     = "record"
	TypeError      = "error"
	TypeFileStatus = "file_status"
	TypeFileData   = "file_data"
	TypeFiles      = "files"
)

// Hello annonce une session : premier message d'un adaptateur.
type Hello struct {
	// Versions du contrat que l'adaptateur sait parler.
	Versions []int `json:"versions"`
	Agent    Agent `json:"agent"`
	// AdapterVersion est la version de l'adaptateur qui tourne, lue à son
	// chargement. Facultatif ; voir « Version de l'adaptateur » dans doc.go.
	AdapterVersion string   `json:"adapter_version,omitempty"`
	Capabilities   []string `json:"capabilities"`
	Cwd            string   `json:"cwd"`
	// AgentSessionID identifie la conversation chez l'agent. Avec le nom de
	// l'agent, il permet au démon de retrouver la session à la reconnexion.
	AgentSessionID string `json:"agent_session_id"`
	Model          string `json:"model,omitempty"`
	// Reasoning est le réglage du raisonnement du modèle courant.
	Reasoning *Reasoning `json:"reasoning,omitempty"`
	Title     string     `json:"title,omitempty"`
	// State vaut "running" si l'adaptateur se (re)connecte pendant un tour.
	State string `json:"state,omitempty"`
	// TurnID est le tour en cours quand State vaut "running", s'il est
	// connu : le démon peut alors refuser seul une interruption qui vise un
	// autre tour.
	TurnID string `json:"turn_id,omitempty"`
	// Link relie la session à celle qu'elle remplace, reprend ou dérive.
	Link *Link `json:"link,omitempty"`
	// Stream identifie le flux d'événements de cette instance de
	// l'adaptateur. Avec les numéros Seq de ses "event" et "history", il
	// permet au démon d'ignorer un envoi en double et à l'adaptateur de
	// renvoyer ce que le démon n'a pas journalisé (ERR-01). Facultatif.
	Stream string `json:"stream,omitempty"`
	// LocalPrompt est le dialogue local ouvert au moment de l'annonce.
	// Facultatif ; voir « État tenu par le journal » dans doc.go.
	LocalPrompt *LocalPrompt `json:"local_prompt,omitempty"`
	// Questions sont les questionnaires ouverts, et Tasks la liste de tâches,
	// au moment de l'annonce ; mêmes règles que LocalPrompt.
	Questions []Questionnaire `json:"questions,omitempty"`
	Tasks     *TaskList       `json:"tasks,omitempty"`
	Extra     Extra           `json:"extra,omitempty"`
}

// ClientHello ouvre une connexion de client.
type ClientHello struct {
	Versions []int  `json:"versions"`
	Client   string `json:"client"`
	// ClientVersion est la version du programme client.
	ClientVersion string `json:"client_version,omitempty"`
	// DeviceName : nom actuel de l'appareil, annoncé par un appareil
	// appairé sur son flux de session. La machine l'applique s'il a changé,
	// sauf si son propriétaire a renommé l'appareil. Ignoré sur le socket
	// local.
	DeviceName string `json:"device_name,omitempty"`
}

// Welcome accepte une connexion.
type Welcome struct {
	Version int `json:"version"`
	// SessionID est l'identifiant Teskatl de la session, pour un adaptateur.
	SessionID string `json:"session_id,omitempty"`
	// Resumed indique que la session existait déjà : l'adaptateur s'y
	// rattache, sans nouvelle session.
	Resumed bool `json:"resumed,omitempty"`
	// Received est le dernier numéro Seq du flux annoncé (Hello.Stream) que
	// le démon a journalisé, 0 s'il n'en connaît aucun. L'adaptateur renvoie
	// ce qui suit, et signale une lacune s'il ne l'a plus.
	Received uint64 `json:"received,omitempty"`
}

// Refused refuse une connexion, avant de la fermer.
type Refused struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Versions acceptées par le démon, en cas de version incompatible.
	Versions []int `json:"versions,omitempty"`
}

// EventMsg porte un événement de session, de l'adaptateur vers le démon.
type EventMsg struct {
	// Seq numérote le message dans le flux de l'adaptateur (Hello.Stream),
	// à partir de 1, sans trou. Le démon ignore un numéro déjà journalisé.
	// 0 : message non numéroté, jamais ignoré.
	Seq   uint64 `json:"seq,omitempty"`
	Event Event  `json:"event"`
}

// History porte des entrées de la conversation antérieures au raccordement,
// dans l'ordre. Un adaptateur peut l'envoyer en plusieurs messages et le
// renvoyer à chaque connexion : le démon ignore les événements dont le
// couple (type, clé) est déjà journalisé dans la session, et refuse ceux
// qui n'ont pas de clé. Les événements d'historique ne changent pas l'état
// de la session.
//
// Le refus est partiel : dans un message qui mêle événements avec et sans
// clé, les événements à clé sont journalisés et l'adaptateur reçoit tout de
// même une "error" de code bad_request, qui signale les seuls événements
// écartés. Le message est consommé : le renvoyer n'importerait rien de
// plus, il faut corriger l'adaptateur.
type History struct {
	// Seq numérote le message dans le flux de l'adaptateur, comme EventMsg.
	Seq    uint64  `json:"seq,omitempty"`
	Events []Event `json:"events"`
}

// Bye annonce le départ d'un adaptateur, avec son seul motif. Le lien vers
// la session qui suit voyage dans le hello de celle-ci (Hello.Link), seul
// moment où le démon connaît les deux sessions.
type Bye struct {
	Reason string `json:"reason"`
}

// Prompt est une instruction. Un client la vise sur une session ; le démon
// la transmet à l'adaptateur de la session sans SessionID.
type Prompt struct {
	// CommandID est l'identifiant d'idempotence, créé par le client.
	CommandID string    `json:"command_id"`
	SessionID string    `json:"session_id,omitempty"`
	Content   []Content `json:"content"`
	// Delivery vaut "standard", "steer" ou "follow_up".
	Delivery string `json:"delivery,omitempty"`
	// Origin est fixé par le démon.
	Origin *Origin `json:"origin,omitempty"`
	Extra  Extra   `json:"extra,omitempty"`
}

// CommandAck accuse une commande.
type CommandAck struct {
	CommandID string `json:"command_id"`
	SessionID string `json:"session_id,omitempty"`
	// Status vaut "received", "accepted" ou "rejected".
	Status  string `json:"status"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	// Resolution est l'issue effective de la demande d'approbation visée
	// par une décision : celle du client si elle a été appliquée, une autre
	// si la demande était déjà tranchée (code approval_resolved).
	Resolution *Resolution `json:"resolution,omitempty"`
}

// ApprovalRequest annonce une demande d'approbation, de l'adaptateur vers le
// démon. Le démon la journalise (approval_requested), la garde parmi les
// demandes en attente de la session et la présente aux clients.
type ApprovalRequest struct {
	// Seq numérote le message dans le flux de l'adaptateur, comme EventMsg :
	// une demande émise pendant une coupure est renvoyée à la reconnexion.
	Seq      uint64   `json:"seq,omitempty"`
	Approval Approval `json:"approval"`
}

// ApprovalResult rend l'issue effective d'une demande, de l'adaptateur vers
// le démon : la décision appliquée et son origine. C'est la seule source de
// vérité sur une demande (F11-12) ; le démon la journalise
// (approval_resolved) et répond aux décisions des clients en conséquence.
type ApprovalResult struct {
	Seq        uint64     `json:"seq,omitempty"`
	ApprovalID string     `json:"approval_id"`
	Resolution Resolution `json:"resolution"`
}

// ApprovalReply est la décision d'un client sur une demande d'approbation.
// Un client la vise sur une session ; le démon transmet à l'adaptateur la
// première reçue, sans SessionID et avec son origine. L'adaptateur y répond
// par un approval_result s'il l'applique, par un command_ack rejeté sinon.
type ApprovalReply struct {
	CommandID  string `json:"command_id"`
	SessionID  string `json:"session_id,omitempty"`
	ApprovalID string `json:"approval_id"`
	// Decision vaut "accept" ou "deny".
	Decision string `json:"decision"`
	// Origin est fixé par le démon.
	Origin *Origin `json:"origin,omitempty"`
}

// Cancel demande l'interruption d'un tour précis. Un client la vise sur une
// session ; le démon la transmet à l'adaptateur sans SessionID. Une
// interruption qui arrive après la fin du tour visé est rejetée (code
// turn_ended) et n'interrompt aucun autre tour (F09-11). L'interruption ne
// ferme pas la session.
type Cancel struct {
	CommandID string `json:"command_id"`
	SessionID string `json:"session_id,omitempty"`
	TurnID    string `json:"turn_id"`
	// Origin est fixé par le démon.
	Origin *Origin `json:"origin,omitempty"`
}

// GetStatus demande l'état du démon.
type GetStatus struct {
	ID string `json:"id"`
}

// Status décrit l'état du démon.
type Status struct {
	ID              string `json:"id"`
	Version         string `json:"version"`
	ProtocolVersion int    `json:"protocol_version"`
	PID             int    `json:"pid"`
	Socket          string `json:"socket"`
	// State et Config : fichiers d'état et de configuration du démon ;
	// absents pour un client distant.
	State          string    `json:"state,omitempty"`
	Config         string    `json:"config,omitempty"`
	StartedAt      time.Time `json:"started_at"`
	Sessions       int       `json:"sessions"`
	ActiveSessions int       `json:"active_sessions"`
	Adapters       int       `json:"adapters"`
	Clients        int       `json:"clients"`
	// Remote décrit l'accès distant ; absent pour un client distant.
	Remote *RemoteStatus `json:"remote,omitempty"`
	// Reach : comment joindre la machine, pour un appareil appairé
	// seulement. L'appareil remplace ses relais et rendez-vous connus par
	// ceux-ci et ajoute les adresses à celles qu'il garde : une machine
	// reconfigurée (nouveau relais, nouveau rendez-vous) reste joignable
	// hors du réseau local sans nouvel appairage.
	Reach *MachineReach `json:"reach,omitempty"`
}

// MachineReach décrit comment joindre une machine : ses adresses (sans
// suffixe /p2p), ses relais et ses rendez-vous (multiaddrs terminées par
// /p2p/<id>), comme dans le QR code d'appairage.
type MachineReach struct {
	Addrs      []string `json:"addrs,omitempty"`
	Relays     []string `json:"relays,omitempty"`
	Rendezvous []string `json:"rendezvous,omitempty"`
}

// ListSessions demande la liste des sessions.
type ListSessions struct {
	ID string `json:"id"`
}

// Sessions répond à ListSessions.
type Sessions struct {
	ID       string        `json:"id"`
	Sessions []SessionInfo `json:"sessions"`
}

// Subscribe abonne le client à une session, à partir du numéro de séquence
// qui suit AfterSeq.
type Subscribe struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	AfterSeq  uint64 `json:"after_seq,omitempty"`
}

// Subscribed confirme un abonnement. Les "record" suivent : d'abord le
// journal après le curseur, puis le direct.
type Subscribed struct {
	ID      string      `json:"id"`
	Session SessionInfo `json:"session"`
	// Gap signale un curseur plus ancien que le journal conservé (CE-12) :
	// les événements entre le curseur et Session.FirstSeq sont purgés, et le
	// rejeu commence à Session.FirstSeq.
	Gap bool `json:"gap,omitempty"`
}

// Unsubscribe met fin à un abonnement.
type Unsubscribe struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
}

// RecordMsg porte un événement journalisé vers un client abonné.
type RecordMsg struct {
	Record
}

// Error répond à une requête impossible, ou signale la fin forcée d'un
// abonnement (ID vide, SessionID rempli).
type Error struct {
	ID        string `json:"id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

// FileAnnounce annonce un fichier qu'un client va écrire, ou reprend un
// envoi interrompu. Pour une annonce, File donne le nom, la taille,
// l'empreinte, le type et le sens ; le démon assainit le nom, vérifie la
// capacité de la session, la taille maximale, le quota et l'espace disque,
// puis répond par un file_status avec l'identifiant du fichier. Pour une
// reprise, File.ID nomme le fichier : le démon répond par son état, dont
// File.Received, l'octet où reprendre.
type FileAnnounce struct {
	ID        string   `json:"id"`
	SessionID string   `json:"session_id"`
	File      FileInfo `json:"file"`
}

// FileWrite écrit un morceau d'un fichier annoncé, à partir de Offset. Un
// morceau doit commencer au plus à File.Received : sans trou, mais un
// morceau renvoyé après une coupure est réécrit sans dommage. Quand la
// taille annoncée est atteinte, le démon vérifie l'empreinte : la réponse
// porte alors l'état "verified" ou "failed". SessionID désigne la session
// du fichier (identifiant ou préfixe) : un fichier d'une autre session est
// refusé (unknown_file), comme un fichier qui n'est pas un envoi vers la
// machine (file_unavailable) ou une session qui ne reçoit plus de fichiers
// (capability_missing).
type FileWrite struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	FileID    string `json:"file_id"`
	Offset    int64  `json:"offset"`
	// Data est le contenu du morceau : en base64 dans le contrat local, en
	// chaîne d'octets CBOR dans le contrat distant.
	Data []byte `json:"data"`
}

// FileRead lit un morceau d'un fichier vérifié de la session SessionID
// (identifiant ou préfixe), à partir de Offset, d'au plus Length octets.
// Un fichier d'une autre session est refusé (unknown_file).
type FileRead struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	FileID    string `json:"file_id"`
	Offset    int64  `json:"offset"`
	Length    int    `json:"length"`
}

// FileStatus répond à FileAnnounce et FileWrite : l'état du fichier.
type FileStatus struct {
	ID   string   `json:"id"`
	File FileInfo `json:"file"`
}

// FileData répond à FileRead. EOF signale la fin du fichier.
type FileData struct {
	ID     string `json:"id"`
	FileID string `json:"file_id"`
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
	EOF    bool   `json:"eof,omitempty"`
}

// ListFiles demande les fichiers d'une session, dans les deux sens.
type ListFiles struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
}

// Files répond à ListFiles, des plus anciens aux plus récents.
type Files struct {
	ID    string     `json:"id"`
	Files []FileInfo `json:"files"`
}

// FileOffer offre aux clients un fichier de l'agent, de l'adaptateur vers
// le démon (outil d'envoi fourni à l'agent). L'adaptateur a vérifié le
// fichier : Path est absolu, sans lien symbolique, et désigne un fichier
// ordinaire. Le démon le copie dans son stockage, vérifie taille et
// empreinte, journalise file_offered et répond par file_offer_result.
type FileOffer struct {
	// OfferID relie l'offre à son résultat ; l'adaptateur le tire.
	OfferID string `json:"offer_id"`
	Path    string `json:"path"`
	// Name est le nom présenté aux clients ; par défaut, celui du chemin.
	Name     string `json:"name,omitempty"`
	Caption  string `json:"caption,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	// Size et SHA256, calculés par l'adaptateur au moment du contrôle : un
	// fichier modifié entre-temps est refusé.
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
}

// FileOfferResult rend l'issue d'une offre : acceptée, avec la description
// du fichier disponible, ou refusée avec un code et un motif (F15-15).
type FileOfferResult struct {
	OfferID string `json:"offer_id"`
	// Status vaut "accepted" ou "rejected".
	Status  string    `json:"status"`
	Code    string    `json:"code,omitempty"`
	Message string    `json:"message,omitempty"`
	File    *FileInfo `json:"file,omitempty"`
}

// Unknown est un message d'un type inconnu, gardé brut.
type Unknown struct {
	Type string
	Raw  []byte
}

func (Hello) MessageType() string           { return TypeHello }
func (ClientHello) MessageType() string     { return TypeClientHello }
func (Welcome) MessageType() string         { return TypeWelcome }
func (Refused) MessageType() string         { return TypeRefused }
func (EventMsg) MessageType() string        { return TypeEvent }
func (History) MessageType() string         { return TypeHistory }
func (Bye) MessageType() string             { return TypeBye }
func (Prompt) MessageType() string          { return TypePrompt }
func (CommandAck) MessageType() string      { return TypeCommandAck }
func (ApprovalRequest) MessageType() string { return TypeApprovalRequest }
func (ApprovalResult) MessageType() string  { return TypeApprovalResult }
func (ApprovalReply) MessageType() string   { return TypeApprovalReply }
func (Cancel) MessageType() string          { return TypeCancel }
func (GetStatus) MessageType() string       { return TypeGetStatus }
func (Status) MessageType() string          { return TypeStatus }
func (ListSessions) MessageType() string    { return TypeListSessions }
func (Sessions) MessageType() string        { return TypeSessions }
func (Subscribe) MessageType() string       { return TypeSubscribe }
func (Subscribed) MessageType() string      { return TypeSubscribed }
func (Unsubscribe) MessageType() string     { return TypeUnsubscribe }
func (RecordMsg) MessageType() string       { return TypeRecord }
func (Error) MessageType() string           { return TypeError }
func (FileAnnounce) MessageType() string    { return TypeFileAnnounce }
func (FileWrite) MessageType() string       { return TypeFileWrite }
func (FileRead) MessageType() string        { return TypeFileRead }
func (FileStatus) MessageType() string      { return TypeFileStatus }
func (FileData) MessageType() string        { return TypeFileData }
func (ListFiles) MessageType() string       { return TypeListFiles }
func (Files) MessageType() string           { return TypeFiles }
func (FileOffer) MessageType() string       { return TypeFileOffer }
func (FileOfferResult) MessageType() string { return TypeFileOfferResult }
func (u Unknown) MessageType() string       { return u.Type }

// decoders associe à chaque type connu une fonction qui crée sa valeur.
var decoders = map[string]func() Message{
	TypeHello:           func() Message { return &Hello{} },
	TypeClientHello:     func() Message { return &ClientHello{} },
	TypeWelcome:         func() Message { return &Welcome{} },
	TypeRefused:         func() Message { return &Refused{} },
	TypeEvent:           func() Message { return &EventMsg{} },
	TypeHistory:         func() Message { return &History{} },
	TypeBye:             func() Message { return &Bye{} },
	TypePrompt:          func() Message { return &Prompt{} },
	TypeCommandAck:      func() Message { return &CommandAck{} },
	TypeApprovalRequest: func() Message { return &ApprovalRequest{} },
	TypeApprovalResult:  func() Message { return &ApprovalResult{} },
	TypeApprovalReply:   func() Message { return &ApprovalReply{} },
	TypeCancel:          func() Message { return &Cancel{} },
	TypeQuestionReply:   func() Message { return &QuestionReply{} },
	TypeListModels:      func() Message { return &ListModels{} },
	TypeModels:          func() Message { return &Models{} },
	TypeSetModel:        func() Message { return &SetModel{} },
	TypeSetReasoning:    func() Message { return &SetReasoning{} },
	TypeSetTitle:        func() Message { return &SetTitle{} },
	TypeGetStatus:       func() Message { return &GetStatus{} },
	TypeStatus:          func() Message { return &Status{} },
	TypeListSessions:    func() Message { return &ListSessions{} },
	TypeSessions:        func() Message { return &Sessions{} },
	TypeSubscribe:       func() Message { return &Subscribe{} },
	TypeSubscribed:      func() Message { return &Subscribed{} },
	TypeUnsubscribe:     func() Message { return &Unsubscribe{} },
	TypeRecord:          func() Message { return &RecordMsg{} },
	TypeError:           func() Message { return &Error{} },
	TypeFileAnnounce:    func() Message { return &FileAnnounce{} },
	TypeFileWrite:       func() Message { return &FileWrite{} },
	TypeFileRead:        func() Message { return &FileRead{} },
	TypeFileStatus:      func() Message { return &FileStatus{} },
	TypeFileData:        func() Message { return &FileData{} },
	TypeListFiles:       func() Message { return &ListFiles{} },
	TypeFiles:           func() Message { return &Files{} },
	TypeFileOffer:       func() Message { return &FileOffer{} },
	TypeFileOfferResult: func() Message { return &FileOfferResult{} },
}
