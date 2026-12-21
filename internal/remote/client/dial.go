package client

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/rendezvous"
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
	t := time.AfterFunc(s.timeout, func() { s.st.Reset() })
	err := s.w.Write(m)
	if !t.Stop() || err != nil {
		s.st.Reset()
	}
	return err
}

func (s *streamConn) Close() error { return s.st.Reset() }

// dialTimeout borne une connexion quand le contexte n'a pas d'échéance.
const dialTimeout = 30 * time.Second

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
	st, err := c.open(ctx, id)
	if err != nil && !c.opts.ForceRelay && ctx.Err() == nil {
		if c.lookup(ctx, m) {
			st, err = c.open(ctx, id)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w : %v", ErrUnreachable, err)
	}
	mc := &streamConn{st: st, r: proto.NewFrameReader(st), w: proto.NewFrameWriter(st), timeout: 10 * time.Second}
	cl, err := clientapi.Handshake(ctx, mc, c.opts.ClientName, c.opts.Version)
	if err != nil {
		var re *clientapi.RemoteError
		if errors.As(err, &re) && re.Code == proto.CodeUnauthorized {
			return nil, fmt.Errorf("%w (%s)", ErrUnauthorized, re.Message)
		}
		return nil, err
	}
	c.seen(m.ID)
	return &Conn{Client: cl, c: c, machine: m.ID}, nil
}

func (c *Client) open(ctx context.Context, id transport.PeerID) (transport.Stream, error) {
	// Les flux de session sont peu volumineux : un circuit limité convient.
	return c.tr.OpenStream(ctx, id, proto.ProtocolSession, transport.AllowLimited())
}

// lookup interroge les rendez-vous de la machine et ceux du client ; il
// rend true s'il a trouvé des adresses.
func (c *Client) lookup(ctx context.Context, m Machine) bool {
	servers, err := libp2p.PeerInfos(append(append([]string{}, m.Rendezvous...), c.opts.Rendezvous...))
	if err != nil || len(servers) == 0 {
		return false
	}
	rc := &rendezvous.Client{Transport: c.tr, Addrs: c.tr, Servers: servers}
	lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	peers, err := rc.FindPeers(lctx, pairing.MachineNamespace(m.ID))
	if err != nil {
		return false
	}
	for _, p := range peers {
		if string(p.ID) == m.ID {
			c.addPeer(m.ID, p.Addrs, m.Relays)
			return true
		}
	}
	return false
}
