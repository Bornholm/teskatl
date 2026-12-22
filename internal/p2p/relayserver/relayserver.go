// Repris de github.com/bornholm/tianguis/cmd/tianguis-relay/main.go (v0.6.2,
// 96cb22f). Adapté : ne garde que le relais Circuit v2 et le rendez-vous,
// les deux seuls services que Teskatl demande à un relais ; passerelle des
// liens publics, métriques et hole punching retirés.

// Package relayserver monte le relais public de Teskatl : un hôte libp2p
// joignable directement, qui offre le relais Circuit v2
// (/libp2p/circuit/relay/0.2.0/hop) et le rendez-vous
// (/tianguis/rendezvous/1). Les identifiants de protocole sont ceux de
// tianguis-relay : les clients Teskatl parlent indifféremment à l'un ou à
// l'autre.
package relayserver

import (
	"errors"
	"fmt"

	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/rendezvous"
)

// DefaultPort est le port d'écoute QUIC et TCP par défaut, celui de
// tianguis-relay.
const DefaultPort = 4002

// DefaultLimits sont les limites d'un relais public, reprises de
// tianguis-relay : réservations et circuits bornés, circuits sans limite
// de durée ni de volume. Une session Teskatl dure : un circuit limité la
// couperait en route.
func DefaultLimits() libp2p.RelayLimits {
	return libp2p.RelayLimits{BufferSize: 64 << 10, MaxReservations: 128, MaxCircuits: 16}
}

// ListenAddrs rend les adresses d'écoute QUIC et TCP, IPv4 et IPv6, sur
// port.
func ListenAddrs(port int) []string {
	return []string{
		fmt.Sprintf("/ip4/0.0.0.0/udp/%d/quic-v1", port),
		fmt.Sprintf("/ip4/0.0.0.0/tcp/%d", port),
		fmt.Sprintf("/ip6/::/udp/%d/quic-v1", port),
		fmt.Sprintf("/ip6/::/tcp/%d", port),
	}
}

// Options règle le relais.
type Options struct {
	// KeyFile contient l'identité du relais ; elle est créée au besoin. Vide :
	// identité éphémère (tests).
	KeyFile string
	// ListenAddrs par défaut : ListenAddrs(DefaultPort).
	ListenAddrs []string
	// Announce : adresses publiques que le relais ne peut pas connaître
	// (voir libp2p.Options.Announce).
	Announce []string
	// Limits règle le relais Circuit v2 ; les valeurs nulles prennent celles
	// de go-libp2p, sauf le tampon (64 Kio) et les limites par circuit
	// (aucune).
	Limits libp2p.RelayLimits
}

// Server est un relais démarré.
type Server struct {
	tr    *libp2p.Transport
	relay *relay.Relay
}

// Start démarre l'hôte, le relais et le rendez-vous.
func Start(opts Options) (*Server, error) {
	if len(opts.ListenAddrs) == 0 {
		opts.ListenAddrs = ListenAddrs(DefaultPort)
	}
	tr, err := libp2p.New(libp2p.Options{
		KeyFile:         opts.KeyFile,
		ListenAddrs:     opts.ListenAddrs,
		PublicReachable: true,
		Announce:        opts.Announce,
		NoHolePunching:  true,
	})
	if err != nil {
		return nil, err
	}
	r, err := libp2p.StartRelayService(tr, opts.Limits)
	if err != nil {
		tr.Close()
		return nil, fmt.Errorf("relais Circuit v2 : %w", err)
	}
	if _, err := rendezvous.Serve(tr); err != nil {
		r.Close()
		tr.Close()
		return nil, fmt.Errorf("rendez-vous : %w", err)
	}
	return &Server{tr: tr, relay: r}, nil
}

// ID rend l'identité du relais.
func (s *Server) ID() string { return string(s.tr.LocalPeer()) }

// Addrs rend les adresses complètes du relais (…/p2p/<id>), à donner à
// teskatl init --relay et --rendezvous.
func (s *Server) Addrs() []string { return s.tr.Addrs() }

// Announced rend les adresses déclarées par Options.Announce ; Addrs les
// contient aussi.
func (s *Server) Announced() []string { return s.tr.Announced() }

// Close arrête le relais : les circuits en cours sont coupés.
func (s *Server) Close() error {
	return errors.Join(s.relay.Close(), s.tr.Close())
}
