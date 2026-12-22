// Copié de github.com/bornholm/tianguis/adapters/libp2p/transport.go (v0.6.2,
// 96cb22f). Adapté : chemins d'import, erreurs sans sdk/errs ; ForgetAddrs
// ajouté, NoHolePunching et Announce ajoutés.

// Package libp2p adapte go-libp2p à l'interface transport.Transport.
//
// Hôte QUIC et TCP, sécurité TLS 1.3 seule (pas de Noise), échange de clés
// X25519MLKEM768 imposé, identité Ed25519 persistante, adresses d'interface
// obtenues par anet (Android).
package libp2p

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/libp2p/go-libp2p"
	ci "github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/peerstore"
	"github.com/libp2p/go-libp2p/core/protocol"
	libp2ptls "github.com/libp2p/go-libp2p/p2p/security/tls"
	libp2pquic "github.com/libp2p/go-libp2p/p2p/transport/quic"
	"github.com/libp2p/go-libp2p/p2p/transport/tcp"
	ma "github.com/multiformats/go-multiaddr"
	msmux "github.com/multiformats/go-multistream"

	"github.com/bornholm/teskatl/internal/p2p/transport"
)

// Options règle l'adaptateur.
type Options struct {
	// KeyFile contient l'identité de machine ; elle est créée au besoin
	// (mode 0600).
	KeyFile string
	// ListenAddrs par défaut : QUIC et TCP, IPv4 et IPv6, ports choisis par
	// le système.
	ListenAddrs []string
	// MaxInboundStreamDuration borne un flux entrant (10 min par défaut).
	MaxInboundStreamDuration time.Duration
	// Relays liste des relais (multiaddrs terminées par /p2p/<id>) :
	// AutoRelay y réserve un créneau.
	Relays []string
	// PublicReachable déclare l'hôte joignable directement : il ne réserve
	// pas de créneau de relais (serveur, relais lui-même).
	PublicReachable bool
	// NoHolePunching désactive le hole punching (DCUtR) : un relais public
	// n'est jamais joint par un circuit, il n'en a pas l'usage.
	NoHolePunching bool
	// Announce liste les adresses publiques que l'hôte ne peut pas
	// connaître (NAT, nom DNS), annoncées en plus des siennes : /dns4/<nom>
	// prend chaque transport et port d'écoute, /dns4/<nom>/tcp/443 est
	// gardée telle quelle. Une identité /p2p/<id> finale doit être celle
	// de l'hôte.
	Announce []string
	// Extra ajoute des options libp2p.
	Extra []libp2p.Option
}

// DefaultListenAddrs écoute en QUIC et TCP, IPv4 et IPv6.
var DefaultListenAddrs = []string{
	"/ip4/0.0.0.0/udp/0/quic-v1",
	"/ip4/0.0.0.0/tcp/0",
	"/ip6/::/udp/0/quic-v1",
	"/ip6/::/tcp/0",
}

// Transport est un transport.Transport adossé à un hôte libp2p.
type Transport struct {
	h      host.Host
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	handlers map[transport.ProtocolID]bool
	closed   atomic.Bool
	relays   *relaySet
	announce []ma.Multiaddr
}

var _ transport.Transport = (*Transport)(nil)

// New crée l'hôte et commence à écouter.
func New(opts Options) (*Transport, error) {
	if opts.MaxInboundStreamDuration <= 0 {
		opts.MaxInboundStreamDuration = 10 * time.Minute
	}
	if len(opts.ListenAddrs) == 0 {
		opts.ListenAddrs = DefaultListenAddrs
	}
	key, err := loadOrCreateKey(opts.KeyFile)
	if err != nil {
		return nil, err
	}
	announce, err := parseAnnounce(opts.Announce, key)
	if err != nil {
		return nil, err
	}
	var self atomic.Value
	factory := func(addrs []ma.Multiaddr) []ma.Multiaddr {
		h, ok := self.Load().(host.Host)
		if !ok {
			return addrs
		}
		listen := h.Network().ListenAddresses()
		return unique(append(announcedAddrs(announce, listen), expandAddrs(listen, addrs)...))
	}
	relays := &relaySet{}
	relayOpts, err := relayOptions(opts, relays)
	if err != nil {
		return nil, err
	}
	if opts.PublicReachable {
		relayOpts = append(relayOpts, libp2p.ForceReachabilityPublic())
	}
	options := append([]libp2p.Option{
		libp2p.Identity(key),
		libp2p.Security(libp2ptls.ID, newPQTLS),
		libp2p.Transport(libp2pquic.NewTransport),
		libp2p.Transport(tcp.NewTCPTransport),
		libp2p.ListenAddrStrings(opts.ListenAddrs...),
		libp2p.AddrsFactory(factory),
	}, append(relayOpts, opts.Extra...)...)
	h, err := libp2p.New(options...)
	if err != nil {
		return nil, err
	}
	self.Store(h)
	ctx, cancel := context.WithCancel(context.Background())
	t := &Transport{h: h, opts: opts, ctx: ctx, cancel: cancel, handlers: map[transport.ProtocolID]bool{}, relays: relays, announce: announce}
	// QUIC ne passe pas par l'upgrader : on vérifie son échange de clés à
	// l'établissement et on ferme une connexion classique.
	h.Network().Notify(&network.NotifyBundle{ConnectedF: func(_ network.Network, c network.Conn) {
		if curve, ok := keyExchange(c); ok && curve != RequiredKeyExchange {
			c.Close()
		}
	}})
	return t, nil
}

// Host renvoie l'hôte libp2p (diagnostic, relais, découverte).
func (t *Transport) Host() host.Host { return t.h }

func (t *Transport) LocalPeer() transport.PeerID { return transport.PeerID(t.h.ID().String()) }

// Addrs renvoie les adresses annoncées, suffixées par l'identité.
func (t *Transport) Addrs() []string {
	var out []string
	for _, a := range t.h.Addrs() {
		out = append(out, a.String()+"/p2p/"+t.h.ID().String())
	}
	return out
}

// Announced renvoie les adresses déclarées par Options.Announce, suffixées
// par l'identité.
func (t *Transport) Announced() []string {
	var out []string
	for _, a := range announcedAddrs(t.announce, t.h.Network().ListenAddresses()) {
		out = append(out, a.String()+"/p2p/"+t.h.ID().String())
	}
	return out
}

// AddPeer enregistre des adresses candidates.
func (t *Transport) AddPeer(info transport.PeerInfo) {
	id, err := peer.Decode(string(info.ID))
	if err != nil {
		return
	}
	var addrs []ma.Multiaddr
	for _, s := range info.Addrs {
		m, err := ma.NewMultiaddr(s)
		if err != nil {
			continue
		}
		if ai, err := peer.AddrInfoFromP2pAddr(m); err == nil && ai.ID == id {
			addrs = append(addrs, ai.Addrs...)
			continue
		}
		addrs = append(addrs, m)
	}
	t.h.Peerstore().AddAddrs(id, addrs, peerstore.TempAddrTTL)
}

// ForgetAddrs oublie les adresses connues d'un pair, apprises compris : un
// pair redémarré sur d'autres ports n'y répond plus, et les essayer toutes
// retarde la connexion.
func (t *Transport) ForgetAddrs(p transport.PeerID) {
	if id, err := peer.Decode(string(p)); err == nil {
		t.h.Peerstore().ClearAddrs(id)
	}
}

func (t *Transport) OpenStream(ctx context.Context, p transport.PeerID, proto transport.ProtocolID, opts ...transport.OpenOption) (transport.Stream, error) {
	if t.closed.Load() {
		return nil, transport.ErrClosed
	}
	var o transport.OpenOptions
	for _, opt := range opts {
		opt(&o)
	}
	id, err := peer.Decode(string(p))
	if err != nil {
		return nil, fmt.Errorf("pair %q: %w", p, transport.ErrInvalidArgument)
	}
	if o.AllowLimited {
		ctx = network.WithAllowLimitedConn(ctx, "teskatl")
	}
	// La fermeture du transport annule les ouvertures en cours.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(t.ctx, cancel)
	defer stop()
	s, err := t.h.NewStream(ctx, id, protocol.ID(proto))
	if err != nil {
		return nil, mapError(err)
	}
	return &stream{s: s}, nil
}

func (t *Transport) RegisterHandler(proto transport.ProtocolID, h transport.Handler) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed.Load() {
		return transport.ErrClosed
	}
	if t.handlers[proto] {
		return fmt.Errorf("%s: %w", proto, transport.ErrHandlerExists)
	}
	t.handlers[proto] = true
	t.h.SetStreamHandler(protocol.ID(proto), func(s network.Stream) {
		s.SetDeadline(time.Now().Add(t.opts.MaxInboundStreamDuration))
		st := &stream{s: s}
		defer st.Close()
		h(t.ctx, st)
	})
	return nil
}

// Paths décrit les connexions ouvertes vers p.
func (t *Transport) Paths(p transport.PeerID) []transport.Path {
	id, err := peer.Decode(string(p))
	if err != nil {
		return nil
	}
	var out []transport.Path
	for _, c := range t.h.Network().ConnsToPeer(id) {
		kind := transport.PathDirect
		if c.Stat().Limited || strings.Contains(c.RemoteMultiaddr().String(), "/p2p-circuit") {
			kind = transport.PathRelayed
		}
		path := transport.Path{Kind: kind, Limited: c.Stat().Limited, Transport: c.ConnState().Transport}
		if curve, ok := keyExchange(c); ok {
			path.KeyExchange = curve.String()
		}
		out = append(out, path)
	}
	return out
}

// ClosePeer ferme les connexions vers p, ainsi que celles vers les relais
// par lesquels passaient ses circuits : après un changement d'adresse, la
// connexion au relais est aussi muette, et un nouveau circuit l'emprunterait.
// AutoRelay rétablit ensuite la réservation.
func (t *Transport) ClosePeer(p transport.PeerID) error {
	id, err := peer.Decode(string(p))
	if err != nil {
		return err
	}
	for _, c := range t.h.Network().ConnsToPeer(id) {
		if relay, err := c.RemoteMultiaddr().ValueForProtocol(ma.P_P2P); err == nil {
			if rid, err := peer.Decode(relay); err == nil && rid != id {
				t.h.Network().ClosePeer(rid)
			}
		}
	}
	return t.h.Network().ClosePeer(id)
}

var _ transport.PeerCloser = (*Transport)(nil)

// Close arrête l'hôte ; les opérations en attente échouent. Idempotent.
func (t *Transport) Close() error {
	if !t.closed.CompareAndSwap(false, true) {
		return nil
	}
	t.cancel()
	return t.h.Close()
}

type stream struct {
	s network.Stream
}

func (s *stream) Read(p []byte) (int, error) {
	n, err := s.s.Read(p)
	return n, mapError(err)
}

func (s *stream) Write(p []byte) (int, error) {
	n, err := s.s.Write(p)
	return n, mapError(err)
}

func (s *stream) Close() error                  { return s.s.Close() }
func (s *stream) CloseWrite() error             { return s.s.CloseWrite() }
func (s *stream) Reset() error                  { return s.s.Reset() }
func (s *stream) SetDeadline(d time.Time) error { return s.s.SetDeadline(d) }
func (s *stream) RemotePeer() transport.PeerID {
	return transport.PeerID(s.s.Conn().RemotePeer().String())
}

// mapError traduit les erreurs libp2p vers celles du contrat de transport.
func mapError(err error) error {
	var notSupported msmux.ErrNotSupported[protocol.ID]
	var timeout interface{ Timeout() bool }
	switch {
	case err == nil:
		return nil
	case errors.Is(err, os.ErrDeadlineExceeded):
		return err
	case errors.As(err, &timeout) && timeout.Timeout():
		// yamux a sa propre erreur d'échéance.
		return fmt.Errorf("%w: %v", os.ErrDeadlineExceeded, err)
	case errors.Is(err, network.ErrReset), errors.Is(err, network.ErrResourceLimitExceeded):
		return fmt.Errorf("%w: %v", transport.ErrStreamReset, err)
	case errors.As(err, &notSupported), errors.Is(err, msmux.ErrNotSupported[protocol.ID]{}):
		return fmt.Errorf("%w: %v", transport.ErrProtocolNotSupported, err)
	}
	return err
}

func loadOrCreateKey(path string) (ci.PrivKey, error) {
	if path == "" {
		key, _, err := ci.GenerateEd25519Key(rand.Reader)
		return key, err
	}
	if raw, err := os.ReadFile(path); err == nil {
		return ci.UnmarshalPrivateKey(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key, _, err := ci.GenerateEd25519Key(rand.Reader)
	if err != nil {
		return nil, err
	}
	raw, err := ci.MarshalPrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return key, os.WriteFile(path, raw, 0o600)
}
