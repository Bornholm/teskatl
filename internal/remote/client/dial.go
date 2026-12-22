package client

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/p2p/discovery"
	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/proto"
)

// États du lien avec une machine (SPEC 10.6).
const (
	LinkConnecting = "connecting"
	LinkDirect     = "direct"
	LinkRelayed    = "relayed"
	LinkOffline    = "offline"
	LinkRefused    = "refused"
)

// Conn est une connexion de session à une machine : un flux
// /teskatl/session/1 qui porte le contrat des clients. Ses méthodes sont
// celles du client local (liste, abonnements, commandes).
type Conn struct {
	*clientapi.Client
	c       *Client
	machine string

	// fmu protège files, le flux de fichiers (/teskatl/file/1), ouvert à
	// la première requête de fichier, closed et opening. Il n'est jamais
	// tenu pendant l'ouverture du flux : omu fait passer les ouvertures
	// l'une après l'autre, et opening permet à la fermeture d'interrompre
	// celle en cours.
	fmu     sync.Mutex
	omu     sync.Mutex
	files   *clientapi.Client
	closed  bool
	opening context.CancelFunc
}

// Path rend le chemin de la connexion : LinkDirect ou LinkRelayed, ou
// LinkOffline si elle est tombée.
func (s *Conn) Path() string {
	select {
	case <-s.Done():
		return LinkOffline
	default:
	}
	switch p := pathOf(s.c.tr.Paths(transport.PeerID(s.machine))); p {
	case "":
		return LinkOffline
	default:
		return p
	}
}

func pathOf(paths []transport.Path) string {
	out := ""
	for _, p := range paths {
		if p.Kind == transport.PathDirect {
			return LinkDirect
		}
		out = LinkRelayed
	}
	return out
}

// streamConn porte le contrat en CBOR sur un flux libp2p.
type streamConn struct {
	st      transport.Stream
	r       *proto.FrameReader
	w       *proto.FrameWriter
	timeout time.Duration
	mu      sync.Mutex
}

func (s *streamConn) Read() (proto.Message, error) { return s.r.Read() }

// Write écrit un message ; une écriture bloquée au-delà du délai coupe le
// flux.
func (s *streamConn) Write(m proto.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return transport.WriteWithin(s.timeout, func() { s.st.Reset() }, func() error { return s.w.Write(m) })
}

func (s *streamConn) Close() error { return s.st.Reset() }

// dialTimeout borne une connexion quand le contexte n'a pas d'échéance.
const dialTimeout = 30 * time.Second

// firstDialTimeout borne l'essai sur les adresses connues quand une
// recherche d'adresses est possible ensuite.
const firstDialTimeout = 5 * time.Second

// Dial ouvre une connexion de session à une machine appairée : directe si
// possible, sinon par un relais de la machine. Si la machine ne répond pas
// à ses adresses connues, ses rendez-vous sont consultés pour en trouver
// de nouvelles (F19-12). Une machine qui refuse l'appareil rend
// ErrUnauthorized ; une machine injoignable, ErrUnreachable.
func (c *Client) Dial(ctx context.Context, ref string) (*Conn, error) {
	m, err := c.Machine(ref)
	if err != nil {
		return nil, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, dialTimeout)
		defer cancel()
	}
	c.addPeer(m.ID, m.Addrs, m.Relays)
	id := transport.PeerID(m.ID)
	start := time.Now()
	canLookup := !c.opts.ForceRelay && (c.md != nil || len(m.Rendezvous) > 0 || c.hasRendezvous())
	first := ctx
	if canLookup {
		// Un premier essai court : au-delà, les adresses connues sont
		// probablement périmées (machine redémarrée, réseau changé).
		var cancel context.CancelFunc
		first, cancel = context.WithTimeout(ctx, firstDialTimeout)
		defer cancel()
	}
	st, err := c.open(first, id)
	if err != nil && canLookup && ctx.Err() == nil {
		c.opts.Logger.Debug("adresses connues injoignables, recherche", "machine", m.ID, "after", time.Since(start), "err", err)
		if c.lookup(ctx, m) {
			c.opts.Logger.Debug("nouvelles adresses trouvées", "machine", m.ID, "after", time.Since(start))
		}
		// Avec ou sans nouvelles adresses, un second essai prend le temps
		// qui reste : le premier, court, a pu manquer une machine lente à
		// répondre (relais, réseau chargé) à ses adresses connues.
		if ctx.Err() == nil {
			st, err = c.open(ctx, id)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w : %v", ErrUnreachable, err)
	}
	mc := &streamConn{st: st, r: proto.NewFrameReader(st), w: proto.NewFrameWriter(st), timeout: 10 * time.Second}
	cl, err := clientapi.HandshakeHello(ctx, mc, proto.ClientHello{Client: c.opts.ClientName, ClientVersion: c.opts.Version, DeviceName: c.announcedName()})
	if err != nil {
		var re *clientapi.RemoteError
		if errors.As(err, &re) && re.Code == proto.CodeUnauthorized {
			return nil, fmt.Errorf("%w : %s", ErrUnauthorized, re.Message)
		}
		return nil, err
	}
	c.seen(m.ID)
	c.refreshReach(ctx, cl, m.ID)
	conn := &Conn{Client: cl, c: c, machine: m.ID}
	// Le flux de fichiers suit le sort du flux de session.
	go func() {
		<-cl.Done()
		conn.closeFiles()
	}()
	return conn, nil
}

func (c *Client) open(ctx context.Context, id transport.PeerID) (transport.Stream, error) {
	// Les flux de session sont peu volumineux : un circuit limité convient.
	return c.tr.OpenStream(ctx, id, proto.ProtocolSession, transport.AllowLimited())
}

// lookupTimeout borne la recherche de nouvelles adresses d'une machine.
const lookupTimeout = 10 * time.Second

// lookup cherche de nouvelles adresses de la machine : sur le réseau local
// (mDNS) et auprès de ses rendez-vous et de ceux du client. Il rend true
// s'il en a trouvé.
func (c *Client) lookup(ctx context.Context, m Machine) bool {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	type source struct {
		d  discovery.Discovery
		ns discovery.Namespace
	}
	var sources []source
	if c.md != nil {
		// Le cache mDNS peut garder les ports d'avant un redémarrage.
		if err := c.md.Refresh(pairing.LocalNamespace); err == nil {
			sources = append(sources, source{c.md, pairing.LocalNamespace})
		}
	}
	tried := map[string]bool{}
	for _, a := range m.Addrs {
		tried[a] = true
	}
	// Les sites de relais dont la réponse date sont relus pendant la
	// recherche ; ce qu'on en sait déjà sert aussitôt.
	refreshed := c.refreshSites(lookupSiteAge)
	local := len(sources)
	if rc := c.rendezvousClient(m.Rendezvous); rc != nil {
		sources = append(sources, source{rc, pairing.MachineNamespace(m.ID)})
	}
	if len(sources) == 0 && refreshed == nil {
		return false
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		// Toutes les sources d'un tour sont lues : la première qui répond
		// (mDNS, avec l'adresse du réseau local) n'efface pas ce que les
		// autres savent (rendez-vous, avec l'adresse publique).
		var found []string
		for _, s := range sources {
			peers, _ := s.d.FindPeers(ctx, s.ns)
			for _, p := range peers {
				if string(p.ID) == m.ID {
					found = append(found, p.Addrs...)
				}
			}
		}
		if hasNew(found, tried) {
			addrs := mergeAddrs(found, m.Addrs)
			c.tr.ForgetAddrs(transport.PeerID(m.ID))
			c.addPeer(m.ID, addrs, m.Relays)
			c.relocate(m.ID, addrs)
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-refreshed:
			refreshed = nil
			sources = sources[:local]
			if rc := c.rendezvousClient(m.Rendezvous); rc != nil {
				sources = append(sources, source{rc, pairing.MachineNamespace(m.ID)})
			}
			// Les circuits par un relais nouvellement connu, aussi.
			c.addPeer(m.ID, m.Addrs, m.Relays)
			if len(sources) == 0 {
				return false
			}
		case <-tick.C:
		}
	}
}

// maxAddrs borne les adresses gardées d'une machine.
const maxAddrs = 16

// mergeAddrs fusionne les adresses trouvées (d'abord, sans doublon) et
// celles déjà connues, qui peuvent redevenir bonnes (retour sur un autre
// réseau), dans la limite de maxAddrs.
func mergeAddrs(found, known []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, list := range [][]string{found, known} {
		for _, a := range list {
			if a == "" || seen[a] || len(out) >= maxAddrs {
				continue
			}
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}

// hasNew dit si addrs contient une adresse pas encore essayée.
func hasNew(addrs []string, tried map[string]bool) bool {
	for _, a := range addrs {
		if !tried[a] {
			return true
		}
	}
	return false
}
