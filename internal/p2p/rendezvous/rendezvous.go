// Copié de github.com/bornholm/tianguis/adapters/discovery/rendezvous
// (v0.6.2, 96cb22f). Adapté : chemins d'import, erreurs sans sdk/errs,
// échange requête-réponse (internal/protocol/rpc) réécrit sur place,
// SetServers ajouté. Le
// protocole et son identifiant ne changent pas : le client parle au
// rendez-vous d'un relais Tianguis.

// Package rendezvous implémente /tianguis/rendezvous/1, un service public
// de rendez-vous : un pair s'inscrit sous un espace de noms avec ses
// adresses, d'autres pairs le retrouvent sous le même espace de noms.
//
// Teskatl y inscrit une machine sous le canal d'une procédure d'appairage
// ouverte, et sous son identité pour rester joignable quand ses adresses
// changent. Une inscription ne prouve rien : l'appairage et l'identité de
// transport authentifient ensuite un pair trouvé ici. Le service borne tout (espaces,
// inscriptions par espace, adresses par inscription, durée de vie).
package rendezvous

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/p2p/discovery"
	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/internal/p2p/wire"
)

// Protocol est l'identifiant du protocole.
const Protocol transport.ProtocolID = "/tianguis/rendezvous/1"

// Limites du service.
const (
	MaxNamespaceLen      = 128
	MaxAddrs             = 16
	MaxAddrLen           = 256
	DefaultTTL           = 2 * time.Hour
	DefaultMaxNamespaces = 10000
	DefaultMaxPerNS      = 256
)

type op uint8

const (
	opRegister op = 1
	opDiscover op = 2
)

type request struct {
	Op        op       `cbor:"1,keyasint"`
	Namespace string   `cbor:"2,keyasint"`
	Addrs     []string `cbor:"3,keyasint,omitempty"`
}

type peerRecord struct {
	ID    transport.PeerID `cbor:"1,keyasint"`
	Addrs []string         `cbor:"2,keyasint"`
}

type discoverResponse struct {
	Peers []peerRecord `cbor:"1,keyasint"`
}

type registration struct {
	addrs   []string
	expires time.Time
}

// Server est le service de rendez-vous.
type Server struct {
	TTL           time.Duration
	MaxNamespaces int
	MaxPerNS      int

	mu  sync.Mutex
	nss map[string]map[transport.PeerID]registration
}

// Serve enregistre le service sur tr.
func Serve(tr transport.Transport) (*Server, error) {
	s := &Server{TTL: DefaultTTL, MaxNamespaces: DefaultMaxNamespaces, MaxPerNS: DefaultMaxPerNS, nss: map[string]map[transport.PeerID]registration{}}
	return s, tr.RegisterHandler(Protocol, func(ctx context.Context, st transport.Stream) {
		serve(ctx, st, s.handle)
	})
}

func validNamespace(ns string) bool { return ns != "" && len(ns) <= MaxNamespaceLen }

func (s *Server) handle(ctx context.Context, r incoming) error {
	var req request
	if err := r.Env.Decode(&req); err != nil {
		return err
	}
	if !validNamespace(req.Namespace) {
		return errInvalid
	}
	switch req.Op {
	case opRegister:
		if len(req.Addrs) == 0 || len(req.Addrs) > MaxAddrs {
			return errInvalid
		}
		for _, a := range req.Addrs {
			if len(a) > MaxAddrLen {
				return errInvalid
			}
		}
		if err := s.register(req.Namespace, r.Stream.RemotePeer(), req.Addrs); err != nil {
			return err
		}
		return wire.Write(r.Stream, r.Env.ID, nil)
	case opDiscover:
		return wire.Write(r.Stream, r.Env.ID, discoverResponse{Peers: s.discover(req.Namespace, r.Stream.RemotePeer())})
	default:
		return errInvalid
	}
}

// register inscrit peer ; l'identité vient du transport, pas de la
// requête : on ne peut inscrire que soi-même.
func (s *Server) register(ns string, peer transport.PeerID, addrs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	regs, ok := s.nss[ns]
	if !ok {
		s.expireLocked(now)
		if len(s.nss) >= s.MaxNamespaces {
			return errNoSpace
		}
		regs = map[transport.PeerID]registration{}
		s.nss[ns] = regs
	}
	if _, exists := regs[peer]; !exists && len(regs) >= s.MaxPerNS {
		s.expireNSLocked(ns, now)
		if len(regs) >= s.MaxPerNS {
			return errNoSpace
		}
	}
	regs[peer] = registration{addrs: slices.Clone(addrs), expires: now.Add(s.TTL)}
	return nil
}

func (s *Server) discover(ns string, asker transport.PeerID) []peerRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.expireNSLocked(ns, now)
	var out []peerRecord
	for id, r := range s.nss[ns] {
		if id != asker {
			out = append(out, peerRecord{ID: id, Addrs: r.addrs})
		}
	}
	slices.SortFunc(out, func(a, b peerRecord) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		}
		return 0
	})
	return out
}

func (s *Server) expireNSLocked(ns string, now time.Time) {
	for id, r := range s.nss[ns] {
		if now.After(r.expires) {
			delete(s.nss[ns], id)
		}
	}
	if len(s.nss[ns]) == 0 {
		delete(s.nss, ns)
	}
}

func (s *Server) expireLocked(now time.Time) {
	for ns := range s.nss {
		s.expireNSLocked(ns, now)
	}
}

// AddrSource donne les adresses à annoncer (le transport libp2p la
// satisfait).
type AddrSource interface {
	Addrs() []string
}

// Client utilise un ou plusieurs serveurs de rendez-vous. Il implémente
// discovery.Discovery.
type Client struct {
	Transport transport.Transport
	Addrs     AddrSource
	// Servers : serveurs connus au démarrage ; AddServers en ajoute.
	Servers []transport.PeerInfo
	// Refresh est l'intervalle de réinscription (TTL / 2 par défaut).
	Refresh time.Duration

	mu    sync.Mutex
	extra []transport.PeerInfo
	// regs : issue de la dernière inscription auprès de chaque serveur.
	regs map[transport.PeerID]Registration
}

// Registration est l'issue de la dernière inscription auprès d'un
// serveur (diagnostic).
type Registration struct {
	Server transport.PeerID
	// At : date de la dernière tentative.
	At time.Time
	// Err : échec de la dernière tentative, nil si elle a réussi.
	Err error
}

// Registrations rend l'issue de la dernière inscription auprès de chaque
// serveur déjà essayé.
func (c *Client) Registrations() map[transport.PeerID]Registration {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[transport.PeerID]Registration, len(c.regs))
	for k, v := range c.regs {
		out[k] = v
	}
	return out
}

// AddServers ajoute des serveurs de rendez-vous (après le démarrage) ; ils servent dès la prochaine inscription ou recherche.
func (c *Client) AddServers(servers ...transport.PeerInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range servers {
		known := slices.ContainsFunc(c.Servers, func(p transport.PeerInfo) bool { return p.ID == s.ID }) ||
			slices.ContainsFunc(c.extra, func(p transport.PeerInfo) bool { return p.ID == s.ID })
		if !known {
			c.extra = append(c.extra, s)
		}
	}
}

// SetServers remplace les serveurs de rendez-vous. Advertise s'inscrit
// aussitôt auprès des nouveaux ; l'inscription chez un serveur retiré
// expire d'elle-même.
func (c *Client) SetServers(servers ...transport.PeerInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Servers, c.extra = slices.Clone(servers), nil
}

func (c *Client) servers() []transport.PeerInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Concat(c.Servers, c.extra)
}

var _ discovery.Discovery = (*Client)(nil)

func (c *Client) call(ctx context.Context, server transport.PeerID, req request, resp any) error {
	st, err := c.Transport.OpenStream(ctx, server, Protocol, transport.AllowLimited())
	if err != nil {
		return err
	}
	defer st.Close()
	if d, ok := ctx.Deadline(); ok {
		st.SetDeadline(d)
	} else {
		st.SetDeadline(time.Now().Add(defaultTimeout))
	}
	if err := wire.Write(st, 0, req); err != nil {
		return err
	}
	st.CloseWrite()
	env, err := wire.Read(bufio.NewReader(st), 1<<20)
	if err != nil {
		return err
	}
	if resp != nil {
		return env.Decode(resp)
	}
	return nil
}

// Advertise s'inscrit auprès de tous les serveurs et maintient
// l'inscription jusqu'à l'annulation de ctx : réinscription dès que les
// adresses annoncées changent (réservation de relais obtenue après le
// démarrage, changement de réseau), et au plus tard à chaque Refresh. Elle
// rend la main après la première tentative.
func (c *Client) Advertise(ctx context.Context, ns discovery.Namespace) error {
	for _, s := range c.servers() {
		c.Transport.AddPeer(s)
	}
	last, lastServers := c.addrs(), c.servers()
	err := c.registerAll(ctx, ns, last)
	refresh := c.Refresh
	if refresh <= 0 {
		refresh = DefaultTTL / 2
	}
	go func() {
		t := time.NewTicker(addrCheckInterval)
		defer t.Stop()
		registered := time.Now()
		failed := err != nil
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			current := c.addrs()
			servers := c.servers()
			if !failed && slices.Equal(current, last) && slices.EqualFunc(servers, lastServers, samePeerInfo) && time.Since(registered) < refresh {
				continue
			}
			failed = c.registerAll(ctx, ns, current) != nil
			last, lastServers, registered = current, servers, time.Now()
		}
	}()
	return err
}

func samePeerInfo(a, b transport.PeerInfo) bool {
	return a.ID == b.ID && slices.Equal(a.Addrs, b.Addrs)
}

// addrCheckInterval sépare deux vérifications des adresses annoncées.
const addrCheckInterval = 5 * time.Second

func (c *Client) addrs() []string {
	addrs := slices.Clone(c.Addrs.Addrs())
	slices.Sort(addrs)
	if len(addrs) > MaxAddrs {
		// Les adresses de circuit d'abord : ce sont les seules joignables
		// derrière un NAT.
		slices.SortStableFunc(addrs, func(a, b string) int {
			ca, cb := strings.Contains(a, "/p2p-circuit"), strings.Contains(b, "/p2p-circuit")
			switch {
			case ca && !cb:
				return -1
			case cb && !ca:
				return 1
			}
			return 0
		})
		addrs = addrs[:MaxAddrs]
	}
	return addrs
}

func (c *Client) registerAll(ctx context.Context, ns discovery.Namespace, addrs []string) error {
	var errList []error
	servers := c.servers()
	for _, s := range servers {
		c.Transport.AddPeer(s)
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := c.call(rctx, s.ID, request{Op: opRegister, Namespace: string(ns), Addrs: addrs}, nil)
		cancel()
		c.mu.Lock()
		if c.regs == nil {
			c.regs = map[transport.PeerID]Registration{}
		}
		c.regs[s.ID] = Registration{Server: s.ID, At: time.Now(), Err: err}
		c.mu.Unlock()
		if err != nil {
			errList = append(errList, err)
		}
	}
	if len(errList) == len(servers) && len(errList) > 0 {
		return fmt.Errorf("%w: %w", ErrOffline, errors.Join(errList...))
	}
	return nil
}

// FindPeers interroge tous les serveurs et fusionne les réponses.
func (c *Client) FindPeers(ctx context.Context, ns discovery.Namespace) ([]transport.PeerInfo, error) {
	servers := c.servers()
	for _, s := range servers {
		c.Transport.AddPeer(s)
	}
	merged := map[transport.PeerID][]string{}
	var errList []error
	for _, s := range servers {
		var resp discoverResponse
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := c.call(rctx, s.ID, request{Op: opDiscover, Namespace: string(ns)}, &resp)
		cancel()
		if err != nil {
			errList = append(errList, err)
			continue
		}
		for _, p := range resp.Peers {
			merged[p.ID] = append(merged[p.ID], p.Addrs...)
		}
	}
	if len(errList) == len(servers) && len(errList) > 0 {
		return nil, fmt.Errorf("%w: %w", ErrOffline, errors.Join(errList...))
	}
	out := make([]transport.PeerInfo, 0, len(merged))
	for id, addrs := range merged {
		slices.Sort(addrs)
		out = append(out, transport.PeerInfo{ID: id, Addrs: slices.Compact(addrs)})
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

// ErrOffline : aucun serveur de rendez-vous n'a répondu.
var ErrOffline = errors.New("aucun serveur de rendez-vous joignable")

// Erreurs du service, transmises au pair avec leur code.
var (
	errInvalid = &codedError{wire.InvalidArgument, "requête invalide"}
	errNoSpace = &codedError{wire.NoSpace, "capacité du rendez-vous atteinte"}
)

type codedError struct {
	code wire.Code
	msg  string
}

func (e *codedError) Error() string { return e.msg }

// defaultTimeout borne un échange.
const defaultTimeout = 30 * time.Second

// maxRequest borne une requête.
const maxRequest = 64 << 10

// incoming est une requête entrante décodée.
type incoming struct {
	Stream transport.Stream
	Env    wire.Envelope
}

// serve lit une requête entrante et appelle handle ; une erreur de handle
// est renvoyée au pair avec son code stable et un message générique.
func serve(ctx context.Context, st transport.Stream, handle func(ctx context.Context, req incoming) error) {
	defer st.Close()
	st.SetDeadline(time.Now().Add(defaultTimeout))
	env, err := wire.Read(bufio.NewReader(st), maxRequest)
	if err != nil {
		wire.WriteError(st, 0, wire.IntegrityFailure, "requête invalide")
		return
	}
	if err := handle(ctx, incoming{Stream: st, Env: env}); err != nil {
		code := wire.Unknown
		var ce *codedError
		if errors.As(err, &ce) {
			code = ce.code
		}
		wire.WriteError(st, env.ID, code, fmt.Sprintf("refusé (%d)", code))
	}
}
