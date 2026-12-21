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

	// Démon vers adaptateur ou client.
	TypeWelcome = "welcome"
	TypeRefused = "refused"
	TypePrompt  = "prompt" // aussi client vers démon

	// Client vers démon.
	TypeClientHello  = "client_hello"
	TypeGetStatus    = "get_status"
	TypeListSessions = "list_sessions"
	TypeSubscribe    = "subscribe"
	TypeUnsubscribe  = "unsubscribe"

	// Démon vers client.
	TypeStatus     = "status"
	TypeSessions   = "sessions"
	TypeSubscribed = "subscribed"
	TypeRecord     = "record"
	TypeError      = "error"
)

// Hello annonce une session : premier message d'un adaptateur.
type Hello struct {
	// Versions du contrat que l'adaptateur sait parler.
	Versions     []int    `json:"versions"`
	Agent        Agent    `json:"agent"`
	Capabilities []string `json:"capabilities"`
	Cwd          string   `json:"cwd"`
	// AgentSessionID identifie la conversation chez l'agent. Avec le nom de
	// l'agent, il permet au démon de retrouver la session à la reconnexion.
	AgentSessionID string `json:"agent_session_id"`
	Model          string `json:"model,omitempty"`
	Title          string `json:"title,omitempty"`
	// State vaut "running" si l'adaptateur se (re)connecte pendant un tour.
	State string `json:"state,omitempty"`
	// Link relie la session à celle qu'elle remplace, reprend ou dérive.
	Link  *Link `json:"link,omitempty"`
	Extra Extra `json:"extra,omitempty"`
}

// ClientHello ouvre une connexion de client.
type ClientHello struct {
	Versions []int  `json:"versions"`
	Client   string `json:"client"`
	// ClientVersion est la version du programme client.
	ClientVersion string `json:"client_version,omitempty"`
}

// Welcome accepte une connexion.
type Welcome struct {
	Version int `json:"version"`
	// SessionID est l'identifiant Teskatl de la session, pour un adaptateur.
	SessionID string `json:"session_id,omitempty"`
	// Resumed indique que la session existait déjà : l'adaptateur s'y
	// rattache, sans nouvelle session.
	Resumed bool `json:"resumed,omitempty"`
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
	Event Event `json:"event"`
}

// History porte les événements antérieurs au raccordement.
type History struct {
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
}

// GetStatus demande l'état du démon.
type GetStatus struct {
	ID string `json:"id"`
}

// Status décrit l'état du démon.
type Status struct {
	ID              string    `json:"id"`
	Version         string    `json:"version"`
	ProtocolVersion int       `json:"protocol_version"`
	PID             int       `json:"pid"`
	Socket          string    `json:"socket"`
	StartedAt       time.Time `json:"started_at"`
	Sessions        int       `json:"sessions"`
	ActiveSessions  int       `json:"active_sessions"`
	Adapters        int       `json:"adapters"`
	Clients         int       `json:"clients"`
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
	// Gap signale un curseur plus ancien que le journal conservé.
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

// Unknown est un message d'un type inconnu, gardé brut.
type Unknown struct {
	Type string
	Raw  []byte
}

func (Hello) MessageType() string        { return TypeHello }
func (ClientHello) MessageType() string  { return TypeClientHello }
func (Welcome) MessageType() string      { return TypeWelcome }
func (Refused) MessageType() string      { return TypeRefused }
func (EventMsg) MessageType() string     { return TypeEvent }
func (History) MessageType() string      { return TypeHistory }
func (Bye) MessageType() string          { return TypeBye }
func (Prompt) MessageType() string       { return TypePrompt }
func (CommandAck) MessageType() string   { return TypeCommandAck }
func (GetStatus) MessageType() string    { return TypeGetStatus }
func (Status) MessageType() string       { return TypeStatus }
func (ListSessions) MessageType() string { return TypeListSessions }
func (Sessions) MessageType() string     { return TypeSessions }
func (Subscribe) MessageType() string    { return TypeSubscribe }
func (Subscribed) MessageType() string   { return TypeSubscribed }
func (Unsubscribe) MessageType() string  { return TypeUnsubscribe }
func (RecordMsg) MessageType() string    { return TypeRecord }
func (Error) MessageType() string        { return TypeError }
func (u Unknown) MessageType() string    { return u.Type }

// decoders associe à chaque type connu une fonction qui crée sa valeur.
var decoders = map[string]func() Message{
	TypeHello:        func() Message { return &Hello{} },
	TypeClientHello:  func() Message { return &ClientHello{} },
	TypeWelcome:      func() Message { return &Welcome{} },
	TypeRefused:      func() Message { return &Refused{} },
	TypeEvent:        func() Message { return &EventMsg{} },
	TypeHistory:      func() Message { return &History{} },
	TypeBye:          func() Message { return &Bye{} },
	TypePrompt:       func() Message { return &Prompt{} },
	TypeCommandAck:   func() Message { return &CommandAck{} },
	TypeGetStatus:    func() Message { return &GetStatus{} },
	TypeStatus:       func() Message { return &Status{} },
	TypeListSessions: func() Message { return &ListSessions{} },
	TypeSessions:     func() Message { return &Sessions{} },
	TypeSubscribe:    func() Message { return &Subscribe{} },
	TypeSubscribed:   func() Message { return &Subscribed{} },
	TypeUnsubscribe:  func() Message { return &Unsubscribe{} },
	TypeRecord:       func() Message { return &RecordMsg{} },
	TypeError:        func() Message { return &Error{} },
}
