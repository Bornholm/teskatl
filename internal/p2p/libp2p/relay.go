// Copié de github.com/bornholm/tianguis/adapters/libp2p/relay.go (v0.6.2,
// 96cb22f). Adapté : chemins d'import, erreurs sans sdk/errs ; hole
// punching désactivable (NoHolePunching), métriques Prometheus retirées,
// limite non donnée réellement sans effet (relayLimit), SetRelays et
// RelayAddrs ajoutés, AddRelays retiré.

package libp2p

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/host/autorelay"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"
	ma "github.com/multiformats/go-multiaddr"

	"github.com/bornholm/teskatl/internal/p2p/transport"
)

// relaySet est l'ensemble des relais connus : ceux du démarrage, puis ceux
// donnés ensuite (SetRelays), sans redémarrer l'hôte.
type relaySet struct {
	mu    sync.Mutex
	infos []peer.AddrInfo
}

func parseRelay(s string) (peer.AddrInfo, error) {
	m, err := ma.NewMultiaddr(s)
	if err != nil {
		return peer.AddrInfo{}, fmt.Errorf("relais %q: %w", s, transport.ErrInvalidArgument)
	}
	ai, err := peer.AddrInfoFromP2pAddr(m)
	if err != nil {
		return peer.AddrInfo{}, fmt.Errorf("relais %q: %w", s, transport.ErrInvalidArgument)
	}
	return *ai, nil
}

// add ajoute des relais (adresses fusionnées pour un relais déjà connu).
func (r *relaySet) add(addrs []string) error {
	var infos []peer.AddrInfo
	for _, s := range addrs {
		ai, err := parseRelay(s)
		if err != nil {
			return err
		}
		infos = append(infos, ai)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ai := range infos {
		i := slices.IndexFunc(r.infos, func(p peer.AddrInfo) bool { return p.ID == ai.ID })
		if i < 0 {
			r.infos = append(r.infos, ai)
			continue
		}
		for _, a := range ai.Addrs {
			if !slices.ContainsFunc(r.infos[i].Addrs, a.Equal) {
				r.infos[i].Addrs = append(r.infos[i].Addrs, a)
			}
		}
	}
	return nil
}

// set remplace les relais et rend ceux qui n'y sont plus.
func (r *relaySet) set(addrs []string) (removed []peer.ID, err error) {
	next := &relaySet{}
	if err := next.add(addrs); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.infos {
		if !slices.ContainsFunc(next.infos, func(q peer.AddrInfo) bool { return q.ID == p.ID }) {
			removed = append(removed, p.ID)
		}
	}
	r.infos = next.infos
	return removed, nil
}

// source est la source de candidats d'AutoRelay, relue à chaque recherche.
func (r *relaySet) source(ctx context.Context, num int) <-chan peer.AddrInfo {
	r.mu.Lock()
	infos := slices.Clone(r.infos)
	r.mu.Unlock()
	ch := make(chan peer.AddrInfo, len(infos))
	for _, ai := range infos {
		ch <- ai
	}
	close(ch)
	return ch
}

// relayOptions configure AutoRelay sur l'ensemble des relais connus, et
// déclare la joignabilité privée pour réserver un créneau sans attendre
// AutoNAT, qui a peu de pairs à sonder dans un petit groupe. Un relais
// public (PublicReachable) n'en réserve pas.
func relayOptions(opts Options, set *relaySet) ([]libp2p.Option, error) {
	// Le hole punching (DCUtR) sert dès qu'une connexion relayée existe.
	var out []libp2p.Option
	if !opts.NoHolePunching {
		out = append(out, libp2p.EnableHolePunching())
	}
	if err := set.add(opts.Relays); err != nil {
		return nil, err
	}
	if opts.PublicReachable {
		return out, nil
	}
	out = append(out,
		libp2p.EnableAutoRelayWithPeerSource(set.source,
			autorelay.WithNumRelays(MaxReservations),
			autorelay.WithBootDelay(0),
			autorelay.WithMinInterval(10*time.Second),
		),
		libp2p.ForceReachabilityPrivate(),
	)
	return out, nil
}

// MaxReservations borne les relais où l'hôte réserve un circuit à la fois :
// assez pour garder l'ancien le temps que les appareils apprennent le
// nouveau.
const MaxReservations = 4

// SetRelays remplace les relais, sans redémarrer l'hôte. AutoRelay essaie
// les nouveaux à sa prochaine recherche (10 s). La connexion à un relais
// retiré est fermée, avec sa réservation et les circuits qui y passent.
func (t *Transport) SetRelays(addrs []string) error {
	removed, err := t.relays.set(addrs)
	for _, id := range removed {
		t.h.Network().ClosePeer(id)
	}
	return err
}

// RelayAddrs rend les relais utilisés.
func (t *Transport) RelayAddrs() []string {
	t.relays.mu.Lock()
	defer t.relays.mu.Unlock()
	var out []string
	for _, i := range t.relays.infos {
		for _, a := range i.Addrs {
			out = append(out, a.String()+"/p2p/"+i.ID.String())
		}
	}
	return out
}

// RelayLimits règle le service de relais.
type RelayLimits struct {
	// Duration et Data limitent chaque circuit ; 0 pour aucune limite sur
	// cet axe. Dès que l'une est posée, les clients voient le circuit comme
	// limité (go-libp2p ne distingue pas les deux axes). Un
	// circuit limité est refusé pour les transferts de blocs (il serait
	// coupé en route) : sans limite, le relais reste un chemin de secours
	// complet quand le hole punching échoue.
	Duration time.Duration
	Data     int64
	// BufferSize est le tampon de copie par circuit (64 Kio par défaut ;
	// go-libp2p utilise 2 Kio, qui bride le débit, voir P0.3).
	BufferSize      int
	MaxReservations int
	MaxCircuits     int
	// Protection contre les abus : réservations par adresse IP et par
	// système autonome (valeurs de go-libp2p par défaut).
	MaxReservationsPerIP  int
	MaxReservationsPerASN int
}

// StartRelayService active le service de relais Circuit v2 sur t.
func StartRelayService(t *Transport, l RelayLimits) (*relay.Relay, error) {
	res := relay.DefaultResources()
	res.BufferSize = 64 << 10
	if l.BufferSize > 0 {
		res.BufferSize = l.BufferSize
	}
	if l.MaxReservations > 0 {
		res.MaxReservations = l.MaxReservations
	}
	if l.MaxCircuits > 0 {
		res.MaxCircuits = l.MaxCircuits
	}
	if l.MaxReservationsPerIP > 0 {
		res.MaxReservationsPerIP = l.MaxReservationsPerIP
	}
	if l.MaxReservationsPerASN > 0 {
		res.MaxReservationsPerASN = l.MaxReservationsPerASN
	}
	res.Limit = relayLimit(l.Duration, l.Data)
	return relay.New(t.h, relay.WithResources(res))
}

// Plus grandes limites que go-libp2p sait transmettre : la durée part en
// secondes sur 32 bits (136 ans environ), le volume borne un io.LimitReader.
const (
	maxLimitDuration = math.MaxUint32 * time.Second
	maxLimitData     = math.MaxInt64
)

// relayLimit rend la limite par circuit, nil sans limite. go-libp2p
// applique les deux champs d'une limite : une durée nulle coupe le circuit
// tout de suite, un volume nul n'en laisse rien passer. L'option non donnée
// prend donc la plus grande valeur transmissible, qui ne limite rien en
// pratique.
func relayLimit(duration time.Duration, data int64) *relay.RelayLimit {
	if duration <= 0 && data <= 0 {
		return nil
	}
	if duration <= 0 || duration > maxLimitDuration {
		duration = maxLimitDuration
	}
	if data <= 0 {
		data = maxLimitData
	}
	return &relay.RelayLimit{Duration: duration, Data: data}
}
