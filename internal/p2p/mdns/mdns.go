// Copié de github.com/bornholm/tianguis/adapters/discovery/mdns/mdns.go
// (v0.6.2, 96cb22f). Adapté : chemins d'import, erreurs sans sdk/errs ;
// Refresh ajouté ; annonces comptées par propriétaire.

// Package mdns découvre des pairs sur le réseau local, avec le mDNS de
// go-libp2p. Le nom de service annoncé est dérivé de l'espace de noms.
package mdns

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/peerstore"
	lpmdns "github.com/libp2p/go-libp2p/p2p/discovery/mdns"

	"github.com/bornholm/teskatl/internal/p2p/discovery"
	"github.com/bornholm/teskatl/internal/p2p/transport"
)

// Discovery est une découverte mDNS.
type Discovery struct {
	h host.Host

	mu       sync.Mutex
	services map[discovery.Namespace]*advert
	found    map[discovery.Namespace]map[peer.ID]peer.AddrInfo

	// newService crée le service mDNS ; remplacé dans les tests.
	newService func(h host.Host, name string, n lpmdns.Notifee) lpmdns.Service
}

// advert est l'annonce d'un espace de noms. owners compte les Advertise
// dont le contexte n'est pas encore annulé : le service n'est fermé qu'au
// départ du dernier. Une réannonce rapide (contexte précédent annulé, mais
// son nettoyage pas encore passé) garde ainsi le service, au lieu de le
// trouver présent, de s'en contenter, puis de le voir fermé.
type advert struct {
	svc    lpmdns.Service
	owners int
}

var _ discovery.Discovery = (*Discovery)(nil)

// New crée une découverte mDNS sur h.
func New(h host.Host) *Discovery {
	return &Discovery{
		h: h, services: map[discovery.Namespace]*advert{}, found: map[discovery.Namespace]map[peer.ID]peer.AddrInfo{},
		newService: func(h host.Host, name string, n lpmdns.Notifee) lpmdns.Service {
			return lpmdns.NewMdnsService(h, name, n)
		},
	}
}

// serviceName respecte la limite de 63 caractères d'une étiquette DNS.
func serviceName(ns discovery.Namespace) (string, error) {
	if len(ns) == 0 || len(ns) > 62 {
		return "", fmt.Errorf("espace de noms de %d caractères: %w", len(ns), transport.ErrInvalidArgument)
	}
	return "_" + string(ns) + "._udp", nil
}

type notifee struct {
	d  *Discovery
	ns discovery.Namespace
}

func (n notifee) HandlePeerFound(ai peer.AddrInfo) {
	if ai.ID == n.d.h.ID() {
		return
	}
	n.d.h.Peerstore().AddAddrs(ai.ID, ai.Addrs, peerstore.TempAddrTTL)
	n.d.mu.Lock()
	defer n.d.mu.Unlock()
	if n.d.found[n.ns] == nil {
		n.d.found[n.ns] = map[peer.ID]peer.AddrInfo{}
	}
	n.d.found[n.ns][ai.ID] = ai
}

// Advertise annonce et écoute sous ns jusqu'à l'annulation de ctx.
func (d *Discovery) Advertise(ctx context.Context, ns discovery.Namespace) error {
	name, err := serviceName(ns)
	if err != nil {
		return err
	}
	d.mu.Lock()
	a, ok := d.services[ns]
	if !ok {
		svc := d.newService(d.h, name, notifee{d, ns})
		if err := svc.Start(); err != nil {
			d.mu.Unlock()
			return err
		}
		a = &advert{svc: svc}
		d.services[ns] = a
	}
	a.owners++
	d.mu.Unlock()
	go func() {
		<-ctx.Done()
		d.mu.Lock()
		a.owners--
		last := a.owners == 0 && d.services[ns] == a
		if last {
			delete(d.services, ns)
		}
		d.mu.Unlock()
		if last {
			a.svc.Close()
		}
	}()
	return nil
}

// Refresh oublie les pairs trouvés sous ns et relance une requête : un
// pair qui a redémarré sur d'autres ports n'est pas réannoncé de lui-même.
// Sans effet si ns n'est pas annoncé.
func (d *Discovery) Refresh(ns discovery.Namespace) error {
	name, err := serviceName(ns)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	a, ok := d.services[ns]
	if !ok {
		return nil
	}
	a.svc.Close()
	delete(d.found, ns)
	a.svc = d.newService(d.h, name, notifee{d, ns})
	return a.svc.Start()
}

// FindPeers renvoie les pairs trouvés sous ns depuis l'annonce.
func (d *Discovery) FindPeers(ctx context.Context, ns discovery.Namespace) ([]transport.PeerInfo, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []transport.PeerInfo
	for id, ai := range d.found[ns] {
		info := transport.PeerInfo{ID: transport.PeerID(id.String())}
		for _, a := range ai.Addrs {
			info.Addrs = append(info.Addrs, a.String())
		}
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b transport.PeerInfo) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		}
		return 0
	})
	return out, nil
}
