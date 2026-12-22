package proto

import "time"

// Administration de l'accès distant, réservée aux clients locaux : un
// client distant qui envoie ces messages reçoit une erreur bad_request.
// Seule exception : revoke_self, par lequel un appareil appairé retire son
// propre appairage, et seulement le sien.

// Types des messages d'administration.
const (
	// Client local vers démon.
	TypePairStart    = "pair_start"
	TypeListDevices  = "list_devices"
	TypeRevokeDevice = "revoke_device"
	TypeRenameDevice = "rename_device"

	// Appareil distant vers démon.
	TypeRevokeSelf = "revoke_self"

	// Démon vers client local.
	TypePairOffer  = "pair_offer"
	TypePairUpdate = "pair_update"
	TypeDevices    = "devices"
	TypeDevice     = "device"
)

// Codes propres à l'accès distant.
const (
	// CodeUnauthorized : le pair n'est pas un appareil autorisé (jamais
	// appairé, ou révoqué). Un nouvel appairage est nécessaire.
	CodeUnauthorized = "unauthorized"
	// CodePairingBusy : une procédure d'appairage est déjà ouverte.
	CodePairingBusy = "pairing_busy"
	// CodeRemoteUnavailable : l'accès distant du démon est arrêté.
	CodeRemoteUnavailable = "remote_unavailable"
	// CodeUnknownDevice : aucun appareil ne correspond, ou plusieurs.
	CodeUnknownDevice = "unknown_device"
)

// États d'une procédure d'appairage (SPEC 10.7).
const (
	PairOpen          = "open"
	PairInProgress    = "in_progress"
	PairSucceeded     = "succeeded"
	PairAttemptFailed = "attempt_failed"
	PairFailed        = "failed"
	PairExpired       = "expired"
	PairCancelled     = "cancelled"
)

// PairStart ouvre une procédure d'appairage. Elle vit tant que la
// connexion du client qui l'a ouverte : la fermer annule la procédure.
type PairStart struct {
	ID string `json:"id"`
	// TTL est la durée de validité du code, en secondes (défaut du démon
	// si 0).
	TTL int `json:"ttl,omitempty"`
	// Attempts est le nombre d'essais (défaut du démon si 0).
	Attempts int `json:"attempts,omitempty"`
}

// PairOffer répond à PairStart : le code et le contenu du QR code.
type PairOffer struct {
	ID       string    `json:"id"`
	Code     string    `json:"code"`
	Invite   string    `json:"invite"`
	Expires  time.Time `json:"expires"`
	Attempts int       `json:"attempts"`
	Machine  string    `json:"machine"`
	PeerID   string    `json:"peer_id"`
}

// PairUpdate signale la progression d'une procédure ouverte par PairStart
// (même ID). Les états succeeded, failed, expired et cancelled sont
// définitifs.
type PairUpdate struct {
	ID    string `json:"id"`
	State string `json:"state"`
	// Remaining : essais restants.
	Remaining int `json:"remaining"`
	// Device : l'appareil appairé, pour succeeded.
	Device  *DeviceInfo `json:"device,omitempty"`
	Message string      `json:"message,omitempty"`
}

// DeviceInfo décrit un appareil appairé (SPEC 13.2).
type DeviceInfo struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	PairedAt  time.Time  `json:"paired_at"`
	LastSeen  *time.Time `json:"last_seen,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	// Connected : l'appareil a un flux de session ouvert.
	Connected bool `json:"connected,omitempty"`
	// Path : "direct" ou "relayed", pour un appareil connecté.
	Path string `json:"path,omitempty"`
}

// ListDevices demande la liste des appareils.
type ListDevices struct {
	ID string `json:"id"`
}

// Devices répond à ListDevices.
type Devices struct {
	ID      string       `json:"id"`
	Devices []DeviceInfo `json:"devices"`
}

// RevokeDevice révoque un appareil, désigné par son identité, un préfixe
// ou un suffixe de celle-ci, ou son nom. Ses flux ouverts sont coupés.
type RevokeDevice struct {
	ID     string `json:"id"`
	Device string `json:"device"`
}

// RenameDevice renomme un appareil.
type RenameDevice struct {
	ID     string `json:"id"`
	Device string `json:"device"`
	Name   string `json:"name"`
}

// RevokeSelf est envoyé par un appareil appairé, sur son flux de session
// (/teskatl/session/1), pour retirer son propre appairage : la machine le
// révoque, répond par DeviceMsg (même ID), puis coupe tous ses flux.
// L'appareil oublie alors la machine. Un client local reçoit bad_request :
// il dispose de revoke_device.
type RevokeSelf struct {
	ID string `json:"id"`
}

// DeviceMsg répond à RevokeDevice, RenameDevice et RevokeSelf.
type DeviceMsg struct {
	ID     string     `json:"id"`
	Device DeviceInfo `json:"device"`
}

// RemoteStatus décrit l'accès distant dans Status.
type RemoteStatus struct {
	// Error : l'accès distant n'a pas démarré, et pourquoi.
	Error  string `json:"error,omitempty"`
	PeerID string `json:"peer_id,omitempty"`
	Name   string `json:"name,omitempty"`
	// Listen : adresses d'écoute.
	Listen []string `json:"listen,omitempty"`
	// Addrs : adresses annoncées, de circuit comprises.
	Addrs      []string      `json:"addrs,omitempty"`
	Relays     []RelayStatus `json:"relays,omitempty"`
	Rendezvous []string      `json:"rendezvous,omitempty"`
	// ConfiguredRelays et ConfiguredRendezvous : ce que la configuration
	// donne, multiaddrs et sites (https://). Relays et Rendezvous en sont
	// les multiaddrs, sites résolus.
	ConfiguredRelays     []string `json:"configured_relays,omitempty"`
	ConfiguredRendezvous []string `json:"configured_rendezvous,omitempty"`
	// RelaySites : ce que chaque site configuré a donné.
	RelaySites []RelaySite `json:"relay_sites,omitempty"`
	// RendezvousStatus : inscription de la machine à chaque serveur de
	// rendez-vous configuré.
	RendezvousStatus []RendezvousStatus `json:"rendezvous_status,omitempty"`
	// Pairing : une procédure d'appairage est ouverte.
	Pairing bool `json:"pairing,omitempty"`
	// Devices : nombre d'appareils autorisés.
	Devices int `json:"devices"`
	// Connected : appareils connectés.
	Connected []DeviceInfo `json:"connected,omitempty"`
}

// RendezvousStatus décrit l'inscription à un serveur de rendez-vous.
type RendezvousStatus struct {
	Addr string `json:"addr"`
	// Registered : la dernière inscription a réussi.
	Registered bool `json:"registered"`
	// At : date de la dernière tentative ; absente avant la première.
	At *time.Time `json:"at,omitempty"`
	// Error : échec de la dernière tentative.
	Error string `json:"error,omitempty"`
}

// RelaySite décrit un site de relais : le document
// /.well-known/teskatl.json qu'il sert.
type RelaySite struct {
	URL string `json:"url"`
	// Relays et Rendezvous : dernière bonne réponse.
	Relays     []string `json:"relays,omitempty"`
	Rendezvous []string `json:"rendezvous,omitempty"`
	// ServedBy : URL qui a servi cette réponse, si le site a redirigé vers
	// un autre hôte.
	ServedBy string `json:"served_by,omitempty"`
	// RetiredRelays et RetiredRendezvous : adresses que le site ne donne
	// plus, encore utilisées quelques jours pour les appareils qui ne
	// connaissent qu'elles. Vide pour un rôle que la configuration ne
	// demande pas au site.
	RetiredRelays     []string `json:"retired_relays,omitempty"`
	RetiredRendezvous []string `json:"retired_rendezvous,omitempty"`
	// FetchedAt : date de la dernière bonne réponse ; CheckedAt, du dernier
	// essai.
	FetchedAt *time.Time `json:"fetched_at,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	// Code et Error : échec du dernier essai.
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

// RelayStatus décrit un relais configuré.
type RelayStatus struct {
	Addr string `json:"addr"`
	// Connected : une connexion au relais est ouverte.
	Connected bool `json:"connected"`
	// Reserved : un circuit est réservé et annoncé.
	Reserved bool `json:"reserved"`
}

func (PairStart) MessageType() string    { return TypePairStart }
func (PairOffer) MessageType() string    { return TypePairOffer }
func (PairUpdate) MessageType() string   { return TypePairUpdate }
func (ListDevices) MessageType() string  { return TypeListDevices }
func (Devices) MessageType() string      { return TypeDevices }
func (RevokeDevice) MessageType() string { return TypeRevokeDevice }
func (RenameDevice) MessageType() string { return TypeRenameDevice }
func (DeviceMsg) MessageType() string    { return TypeDevice }
func (RevokeSelf) MessageType() string   { return TypeRevokeSelf }

func init() {
	for t, mk := range map[string]func() Message{
		TypePairStart:    func() Message { return &PairStart{} },
		TypePairOffer:    func() Message { return &PairOffer{} },
		TypePairUpdate:   func() Message { return &PairUpdate{} },
		TypeListDevices:  func() Message { return &ListDevices{} },
		TypeDevices:      func() Message { return &Devices{} },
		TypeRevokeDevice: func() Message { return &RevokeDevice{} },
		TypeRenameDevice: func() Message { return &RenameDevice{} },
		TypeDevice:       func() Message { return &DeviceMsg{} },
		TypeRevokeSelf:   func() Message { return &RevokeSelf{} },
	} {
		decoders[t] = mk
	}
}
