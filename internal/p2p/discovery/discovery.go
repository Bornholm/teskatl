// Copié de github.com/bornholm/tianguis/discovery/discovery.go (v0.6.2,
// 96cb22f). Adapté : chemins d'import.

// Package discovery définit la découverte des pairs : machines et
// procédures d'appairage.
//
// Les adaptateurs (rendez-vous public, mDNS) vivent dans les paquets voisins.
// Les tests injectent une liste fixe avec Static, sans rendez-vous.
package discovery

import (
	"context"
	"slices"
	"sync"

	"github.com/bornholm/teskatl/internal/p2p/transport"
)

// Namespace identifie ce que l'on cherche : le canal d'une procédure
// d'appairage, ou une machine.
type Namespace string

// Discovery trouve des pairs candidats. Un pair renvoyé n'est pas
// authentifié : seuls l'appairage et l'identité de transport le font.
type Discovery interface {
	// Advertise annonce le pair local sous ns jusqu'à l'annulation de ctx.
	Advertise(ctx context.Context, ns Namespace) error
	// FindPeers renvoie les pairs connus sous ns au moment de l'appel.
	FindPeers(ctx context.Context, ns Namespace) ([]transport.PeerInfo, error)
}

// Static est une découverte à liste fixe, pour les tests et le dépannage.
type Static struct {
	mu    sync.Mutex
	peers map[Namespace][]transport.PeerInfo
}

// NewStatic crée une découverte à liste fixe.
func NewStatic() *Static {
	return &Static{peers: map[Namespace][]transport.PeerInfo{}}
}

// Add ajoute un pair sous ns.
func (s *Static) Add(ns Namespace, p transport.PeerInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peers[ns] = append(s.peers[ns], p)
}

// Advertise ne fait rien : la liste est fixée par Add.
func (s *Static) Advertise(ctx context.Context, ns Namespace) error { return nil }

// FindPeers renvoie une copie de la liste.
func (s *Static) FindPeers(ctx context.Context, ns Namespace) ([]transport.PeerInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.peers[ns]), nil
}

var _ Discovery = (*Static)(nil)
