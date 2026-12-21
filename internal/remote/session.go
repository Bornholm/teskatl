package remote

import (
	"context"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/proto"
)

// deviceStream est un flux de session ouvert par un appareil autorisé.
type deviceStream struct {
	st      transport.Stream
	r       *proto.FrameReader
	w       *proto.FrameWriter
	timeout time.Duration
	mu      sync.Mutex
}

// Read implémente clientapi.Conn.
func (d *deviceStream) Read() (proto.Message, error) { return d.r.Read() }

// Send implémente clientapi.Conn. Une écriture bloquée au-delà du délai
// réinitialise le flux : un appareil qui ne lit plus ne retient pas le
// démon.
func (d *deviceStream) Send(m proto.Message) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := time.AfterFunc(d.timeout, func() { d.st.Reset() })
	err := d.w.Write(m)
	if !t.Stop() || err != nil {
		d.st.Reset()
	}
	return err
}

// handleSession sert /teskatl/session/1.
func (n *Node) handleSession(ctx context.Context, st transport.Stream) {
	peer := string(st.RemotePeer())
	ds := &deviceStream{st: st, r: proto.NewFrameReader(st), w: proto.NewFrameWriter(st), timeout: n.opts.WriteTimeout}
	log := n.opts.Logger.With("peer", peer)

	// L'autorisation est vérifiée et le flux inscrit sous le même verrou
	// que la révocation : un flux accepté est toujours coupé par elle.
	n.mu.Lock()
	dev, ok := n.opts.Devices.Authorized(peer)
	if ok {
		if n.streams[peer] == nil {
			n.streams[peer] = map[*deviceStream]struct{}{}
		}
		n.streams[peer][ds] = struct{}{}
	}
	n.mu.Unlock()
	if !ok {
		// Refus avant toute lecture ; le message distingue le refus d'une
		// panne réseau (F04-08, ERR-15).
		log.Info("flux de session refusé : appareil non autorisé")
		st.SetDeadline(time.Now().Add(5 * time.Second))
		_ = ds.w.Write(&proto.Refused{Code: proto.CodeUnauthorized, Message: "appareil non autorisé sur cette machine : un nouvel appairage est nécessaire"})
		st.CloseWrite()
		return
	}
	defer func() {
		n.mu.Lock()
		delete(n.streams[peer], ds)
		if len(n.streams[peer]) == 0 {
			delete(n.streams, peer)
		}
		n.mu.Unlock()
		n.opts.Devices.Seen(peer, time.Now())
	}()
	n.opts.Devices.Seen(peer, time.Now())
	log = log.With("device", dev.Name)

	st.SetDeadline(time.Now().Add(n.opts.HelloTimeout))
	m, err := ds.Read()
	if err != nil {
		log.Debug("ouverture illisible", "err", err)
		return
	}
	// Flux de longue durée : plus d'échéance globale. Les écritures ont la
	// leur, et les connexions libp2p détectent un pair disparu.
	st.SetDeadline(time.Time{})
	h, ok := m.(*proto.ClientHello)
	if !ok {
		_ = ds.Send(&proto.Refused{Code: proto.CodeBadRequest, Message: "premier message inattendu : " + m.MessageType()})
		return
	}
	log.Info("appareil connecté", "client", h.Client, "path", n.pathOf(peer))
	clientapi.Serve(ds, h, clientapi.Options{
		Registry: n.opts.Registry,
		// Les commandes et les décisions portent le nom de l'appareil.
		Origin: proto.Origin{Kind: proto.OriginClient, Client: dev.Name},
		Logger: log,
		Status: n.clientStatus,
	})
	log.Info("appareil déconnecté")
}

// clientStatus rend l'état du démon vu d'un appareil : sans chemin local
// ni processus.
func (n *Node) clientStatus(id string, version int) *proto.Status {
	sessions, active, adapters := n.opts.Registry.Counts()
	return &proto.Status{ID: id, Version: n.opts.Version, ProtocolVersion: version, Sessions: sessions, ActiveSessions: active, Adapters: adapters}
}

// pathOf rend le chemin vers un pair : "direct", "relayed" ou vide.
func (n *Node) pathOf(peer string) string {
	if n.tr == nil {
		return ""
	}
	return PathOf(n.tr.Paths(transport.PeerID(peer)))
}

// PathOf résume des connexions : "direct" si l'une l'est, "relayed" si
// toutes passent par un relais, vide sans connexion.
func PathOf(paths []transport.Path) string {
	out := ""
	for _, p := range paths {
		if p.Kind == transport.PathDirect {
			return "direct"
		}
		out = "relayed"
	}
	return out
}
