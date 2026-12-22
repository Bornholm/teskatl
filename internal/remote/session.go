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
	return transport.WriteWithin(d.timeout, func() { d.st.Reset() }, func() error { return d.w.Write(m) })
}

// handleSession sert /teskatl/session/1.
func (n *Node) handleSession(ctx context.Context, st transport.Stream) {
	n.serveDevice(st, proto.ProtocolSession)
}

// handleFile sert /teskatl/file/1 : les requêtes de fichiers d'un
// appareil, sur un flux à part, pour qu'un gros transfert ne retarde ni
// les événements ni les accusés du flux de session.
func (n *Node) handleFile(ctx context.Context, st transport.Stream) {
	n.serveDevice(st, proto.ProtocolFile)
}

// serveDevice sert un flux d'appareil, de session ou de fichiers.
func (n *Node) serveDevice(st transport.Stream, protocol string) {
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
		log.Info("flux refusé : appareil non autorisé", "protocol", protocol)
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
	if protocol == proto.ProtocolSession && h.DeviceName != "" {
		// Nom changé sur l'appareil depuis l'appairage.
		if d, changed, err := n.opts.Devices.Announce(peer, h.DeviceName); err != nil {
			log.Warn("nom annoncé non enregistré", "err", err)
		} else if changed {
			log.Info("appareil renommé par lui-même", "name", d.Name)
			dev = d
			log = n.opts.Logger.With("peer", peer, "device", dev.Name)
		}
	}
	opts := clientapi.Options{
		Registry: n.opts.Registry,
		// Les commandes et les décisions portent le nom de l'appareil.
		Origin: proto.Origin{Kind: proto.OriginClient, Client: dev.Name},
		Logger: log,
	}
	if protocol == proto.ProtocolFile {
		// Les fichiers ont leur flux : mêmes requêtes, même stockage,
		// mêmes limites que pour un client local.
		opts.Files, opts.FilesOnly = n.opts.Files, true
		opts.OnFile = func(info proto.FileInfo) { n.trackFile(peer, info.ID) }
		log.Debug("flux de fichiers ouvert", "client", h.Client)
		clientapi.Serve(ds, h, opts)
		log.Debug("flux de fichiers fermé")
		return
	}
	opts.Status = n.clientStatus
	opts.FilesElsewhere = proto.ProtocolFile
	// Seule requête d'administration ouverte à un appareil : retirer son
	// propre appairage. Les autres restent réservées aux clients locaux
	// (bad_request).
	opts.Handle = func(m proto.Message) bool {
		rs, ok := m.(*proto.RevokeSelf)
		if ok {
			n.revokeSelf(peer, ds, rs.ID)
		}
		return ok
	}
	log.Info("appareil connecté", "client", h.Client, "path", n.pathOf(peer))
	clientapi.Serve(ds, h, opts)
	log.Info("appareil déconnecté")
}

// trackFile retient un fichier annoncé par un appareil : sa révocation
// efface ceux qui ne sont pas encore vérifiés. Sous le verrou de la
// révocation : un fichier annoncé pendant qu'elle a lieu est effacé ici.
func (n *Node) trackFile(peer, fileID string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, ok := n.opts.Devices.Authorized(peer); !ok {
		n.dropFiles(peer, map[string]struct{}{fileID: {}})
		return
	}
	if n.files[peer] == nil {
		n.files[peer] = map[string]struct{}{}
	}
	n.files[peer][fileID] = struct{}{}
}

// dropFiles efface les transferts inachevés d'un appareil (révocation) et
// rend leur nombre. Un fichier déjà vérifié reste : il appartient à la
// session.
func (n *Node) dropFiles(peer string, ids map[string]struct{}) int {
	if n.opts.Files == nil {
		return 0
	}
	dropped := 0
	for id := range ids {
		info, err := n.opts.Files.Get(id)
		if err != nil || info.State == proto.FileVerified {
			continue
		}
		n.opts.Files.Remove(id)
		dropped++
	}
	return dropped
}

// clientStatus rend l'état du démon vu d'un appareil : sans chemin local
// ni processus.
func (n *Node) clientStatus(id string, version int) *proto.Status {
	sessions, active, adapters := n.opts.Registry.Counts()
	st := &proto.Status{ID: id, Version: n.opts.Version, ProtocolVersion: version, Sessions: sessions, ActiveSessions: active, Adapters: adapters}
	if n.tr != nil {
		relays, rendezvous := n.currentRelays()
		st.Reach = &proto.MachineReach{
			Addrs:      n.sharedAddrs(),
			Relays:     phoneAddrs(relays, n.opts.ShareLocalAddrs),
			Rendezvous: phoneAddrs(rendezvous, n.opts.ShareLocalAddrs),
		}
	}
	return st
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
