
// Copié de github.com/bornholm/tianguis/transport/transport.go (v0.6.2,
// 96cb22f). Adapté : les simulateurs et suites de contrat de Tianguis ne
// sont pas repris.

// Package transport définit la frontière entre les protocoles distants de
// Teskatl et le réseau. Il n'expose que ce dont les protocoles ont besoin : des flux
// fiables, ordonnés, authentifiés au niveau de l'identité du pair.
//
// # Contrat
//
//   - OpenStream respecte l'annulation de ctx pendant l'établissement, y
//     compris pendant la connexion au pair.
//   - Après ouverture, ctx n'a plus d'effet : l'appelant interrompt les E/S
//     par SetDeadline ou Reset.
//   - Close du transport débloque toutes les opérations en attente, qui
//     renvoient une erreur. Close est idempotent.
//   - Un handler possède le flux qu'il reçoit et doit le fermer (Close ou
//     Reset) avant de rendre la main. Son contexte est annulé à la fermeture
//     du transport.
//   - Les flux entrants ont une durée maximale et un budget de ressources
//     fixés par le transport ; au-delà, le transport les réinitialise.
//   - RemotePeer est authentifié par le transport (la clé du pair a signé le
//     handshake). Cela ne dit rien de son autorisation, que vérifie le
//     démon (liste des appareils appairés).
//   - Une connexion relayée soumise à des limites de durée ou de volume est
//     dite limitée. OpenStream ne l'utilise que si l'appelant le permet
//     (AllowLimited) ; sinon il attend une connexion non limitée, dans la
//     limite de ctx.
//
// La résolution d'adresses et les particularités QUIC, TCP ou relais restent
// dans les adaptateurs. Les adresses de PeerInfo sont opaques pour le
// démon.
package transport

import (
	"context"
	"io"
	"time"
)

// PeerID identifie un pair par sa clé de machine, dans la représentation
// textuelle de l'adaptateur.
type PeerID string

// ProtocolID identifie un protocole et sa version, par exemple
// "/teskatl/session/1".
type ProtocolID string

// Stream est un flux bidirectionnel fiable et ordonné.
type Stream interface {
	io.Reader
	io.Writer
	// Close ferme le flux dans les deux sens.
	io.Closer

	// CloseWrite signale la fin des données envoyées ; la lecture reste
	// possible.
	CloseWrite() error
	// Reset abandonne le flux dans les deux sens ; le pair reçoit une
	// erreur.
	Reset() error
	// SetDeadline borne les lectures et écritures en cours et à venir.
	SetDeadline(time.Time) error
	RemotePeer() PeerID
}

// Handler traite un flux entrant.
type Handler func(context.Context, Stream)

// PeerInfo associe un pair à des adresses candidates, par exemple fournies
// par la découverte.
type PeerInfo struct {
	ID    PeerID
	Addrs []string
}

// PathKind distingue les chemins vers un pair.
type PathKind uint8

const (
	PathDirect PathKind = iota + 1
	PathRelayed
)

// Path décrit une connexion établie vers un pair.
type Path struct {
	Kind PathKind
	// Limited indique une connexion relayée soumise à des limites de durée
	// ou de volume.
	Limited bool
	// Transport est un nom indicatif ("quic-v1", "tcp", "p2p-circuit"…).
	Transport string
	// KeyExchange est le groupe TLS négocié ("X25519MLKEM768"…), vide si
	// inconnu.
	KeyExchange string
}

// OpenOption règle OpenStream.
type OpenOption func(*OpenOptions)

// OpenOptions regroupe les options d'OpenStream, pour les implémentations.
type OpenOptions struct {
	AllowLimited bool
}

// AllowLimited autorise l'ouverture sur une connexion relayée limitée. À
// réserver aux échanges peu volumineux (sessions, appairage) : un transfert
// de fichier sur un circuit limité risque d'être coupé.
func AllowLimited() OpenOption {
	return func(o *OpenOptions) { o.AllowLimited = true }
}

// PeerCloser est implémenté par les transports qui savent fermer les
// connexions vers un pair : après un échec par délai, une connexion devenue
// muette (changement d'adresse, NAT réinitialisé) peut encore passer pour
// vivante. La fermer force une nouvelle connexion.
type PeerCloser interface {
	ClosePeer(peer PeerID) error
}

// Transport ouvre et accepte des flux.
type Transport interface {
	LocalPeer() PeerID

	// AddPeer enregistre des adresses candidates pour un pair.
	AddPeer(PeerInfo)

	OpenStream(ctx context.Context, peer PeerID, protocol ProtocolID, opts ...OpenOption) (Stream, error)

	// RegisterHandler associe un handler à un protocole. Enregistrer deux
	// fois le même protocole est une erreur.
	RegisterHandler(protocol ProtocolID, handler Handler) error

	// Paths renvoie les connexions établies vers peer.
	Paths(peer PeerID) []Path

	Close() error
}
