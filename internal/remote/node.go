// Package remote est l'accès distant du démon : un hôte libp2p à identité
// persistante (QUIC et TCP, relais Circuit v2, percement de NAT, mDNS et
// rendez-vous), qui sert l'appairage (/teskatl/pair/1) et le contrat des
// clients aux seuls appareils appairés : sessions, abonnements et commandes
// sur /teskatl/session/1, fichiers sur /teskatl/file/1.
//
// Tout flux de session ou de fichiers d'un pair qui n'est pas un appareil
// autorisé est refusé avant toute lecture. Une révocation coupe aussitôt
// les flux ouverts de l'appareil et efface ses transferts inachevés.
package remote

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	ma "github.com/multiformats/go-multiaddr"
	manet "github.com/multiformats/go-multiaddr/net"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/mdns"
	"github.com/bornholm/teskatl/internal/p2p/rendezvous"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/relayurl"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// Options règle l'accès distant.
type Options struct {
	// KeyFile contient l'identité de la machine, créée au besoin en 0600.
	KeyFile string
	// Name est le nom proposé de la machine (nom d'hôte par défaut).
	Name string
	// ListenAddrs : adresses d'écoute (QUIC et TCP, ports libres, par
	// défaut).
	ListenAddrs []string
	// Relays : relais Circuit v2, multiaddrs terminées par /p2p/<id> ou
	// sites (https://) qui les donnent.
	Relays []string
	// Rendezvous : serveurs de rendez-vous, mêmes formes.
	Rendezvous []string
	// RelayCache garde la dernière bonne réponse des sites (vide : en
	// mémoire seulement).
	RelayCache string
	// Resolver lit les sites (défaut : celui de relayurl).
	Resolver *relayurl.Resolver
	// MDNS annonce la machine sur le réseau local.
	MDNS bool
	// PublicReachable déclare la machine joignable directement : pas de
	// réservation de circuit (tests, serveur public).
	PublicReachable bool
	// ShareLocalAddrs donne aussi aux appareils (QR code, status.reach)
	// les relais et rendez-vous qu'un téléphone ne joint pas : boucle
	// locale, lien local, ponts virtuels. Pour les essais sur la boucle
	// locale seulement.
	ShareLocalAddrs bool

	Registry *session.Registry
	// Files garde les fichiers échangés, servis par /teskatl/file/1. Sans
	// lui, les requêtes de fichiers des appareils sont refusées.
	Files   *files.Store
	Devices *pairing.Devices
	Version string
	Logger  *slog.Logger
	// WriteTimeout borne chaque écriture vers un appareil (10 s par
	// défaut) : un appareil qui ne lit plus est coupé.
	WriteTimeout time.Duration
	// HelloTimeout borne l'attente du client_hello (10 s par défaut).
	HelloTimeout time.Duration

	// watch règle le suivi des sites (tests).
	watch watchTiming
	// now est l'horloge des adresses retirées (tests).
	now func() time.Time
}

// Node est l'accès distant du démon.
type Node struct {
	opts Options
	tr   *libp2p.Transport
	pair *pairing.Service
	rdv  *rendezvous.Client
	md   *mdns.Discovery
	err  error
	// sites résout les adresses de site ; applied sont les listes données
	// à l'hôte, que seul watchSites change après le démarrage.
	sites   *relayurl.Directory
	applied relayLists
	// watched se ferme quand watchSites a rendu la main ; nil sans site.
	watched chan struct{}

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	streams map[string]map[*deviceStream]struct{}
	// files : fichiers annoncés par chaque appareil (pair).
	files map[string]map[string]struct{}
}

// New prépare l'accès distant sans démarrer l'hôte. Les appareils restent
// consultables et révocables même si Start échoue.
func New(opts Options) *Node {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = 10 * time.Second
	}
	if opts.HelloTimeout <= 0 {
		opts.HelloTimeout = 10 * time.Second
	}
	if opts.Name == "" {
		opts.Name, _ = os.Hostname()
	}
	if opts.Devices == nil {
		opts.Devices, _ = pairing.NewDevices(nil)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Node{opts: opts, ctx: ctx, cancel: cancel, streams: map[string]map[*deviceStream]struct{}{}, files: map[string]map[string]struct{}{}}
}

// Start démarre l'hôte, les protocoles et la découverte. Un relais ou un
// rendez-vous injoignable n'est pas une erreur : ils sont réessayés en
// arrière-plan.
func (n *Node) Start() error {
	err := n.start()
	if err != nil {
		n.err = err
		if n.tr != nil {
			n.tr.Close()
			n.tr = nil
		}
	}
	return err
}

func (n *Node) start() error {
	if err := n.openSites(); err != nil {
		return err
	}
	// Les adresses connues au dernier arrêt servent tout de suite : pas
	// besoin de réseau ni des sites pour démarrer.
	n.applied = n.wantedRelays()
	servers, err := libp2p.PeerInfos(n.applied.rendezvous)
	if err != nil {
		return fmt.Errorf("rendez-vous : %w", err)
	}
	tr, err := libp2p.New(libp2p.Options{
		KeyFile:                  n.opts.KeyFile,
		ListenAddrs:              n.opts.ListenAddrs,
		Relays:                   n.applied.relays,
		PublicReachable:          n.opts.PublicReachable,
		MaxInboundStreamDuration: 24 * time.Hour,
	})
	if err != nil {
		return err
	}
	n.tr = tr
	if n.pair, err = pairing.NewService(tr); err != nil {
		return err
	}
	if err := tr.RegisterHandler(proto.ProtocolSession, n.handleSession); err != nil {
		return err
	}
	if err := tr.RegisterHandler(proto.ProtocolFile, n.handleFile); err != nil {
		return err
	}
	if len(n.opts.Rendezvous) > 0 {
		n.rdv = &rendezvous.Client{Transport: tr, Addrs: tr, Servers: servers}
		go func() {
			if err := n.rdv.Advertise(n.ctx, pairing.MachineNamespace(string(tr.LocalPeer()))); err != nil {
				n.opts.Logger.Warn("inscription au rendez-vous impossible, nouvel essai en arrière-plan", "err", err)
			}
		}()
	}
	if n.opts.MDNS {
		n.md = mdns.New(tr.Host())
		if err := n.md.Advertise(n.ctx, pairing.LocalNamespace); err != nil {
			n.opts.Logger.Warn("annonce mDNS impossible", "err", err)
		}
	}
	if len(n.siteURLs()) > 0 {
		n.watched = make(chan struct{})
		go func() {
			defer close(n.watched)
			n.watchSites()
		}()
	}
	return nil
}

// Err rend l'erreur de démarrage, s'il y en a eu une.
func (n *Node) Err() error { return n.err }

// PeerID rend l'identité de la machine, vide si l'hôte n'a pas démarré.
func (n *Node) PeerID() string {
	if n.tr == nil {
		return ""
	}
	return string(n.tr.LocalPeer())
}

// Transport rend le transport (tests).
func (n *Node) Transport() *libp2p.Transport { return n.tr }

// Close arrête l'accès distant et coupe tous les flux. Il attend la fin du
// suivi des sites, qui écrit leur cache.
func (n *Node) Close() error {
	n.cancel()
	if n.watched != nil {
		<-n.watched
	}
	if n.tr == nil {
		return nil
	}
	return n.tr.Close()
}

// maxSharedAddrs borne les adresses remises à un appareil.
const maxSharedAddrs = 6

// sharedAddrs rend les adresses à remettre à un appareil, par ordre de
// préférence : circuits, adresses de l'interface de la route par défaut
// (le réseau local réel, plutôt que les ponts de conteneurs), adresses
// publiques, autres adresses privées ; la boucle locale seulement à
// défaut d'autre chose.
//
// Les circuits par relays, les relais remis avec ces adresses, sont omis :
// l'appareil les refait lui-même, et un relais à plusieurs adresses
// prendrait sinon toutes les places des adresses directes.
//
// Le suffixe /p2p/<identité> est retiré : l'identité voyage à part.
func (n *Node) sharedAddrs(relays []string) []string {
	suffix := "/p2p/" + string(n.tr.LocalPeer())
	addrs := withoutCircuits(n.lastingAddrs(n.tr.Addrs()), peerSet(relays))
	out := rankAddrs(machineAddrs(addrs, n.opts.ShareLocalAddrs), outboundIPs(), maxSharedAddrs)
	for i, a := range out {
		out[i] = strings.TrimSuffix(a, suffix)
	}
	return out
}

func rankAddrs(addrs []string, preferred map[string]bool, max int) []string {
	var groups [5][]string
	for _, a := range addrs {
		m, err := ma.NewMultiaddr(a)
		if err != nil {
			continue
		}
		ip, _ := manet.ToIP(m)
		switch {
		case strings.Contains(a, "/p2p-circuit"):
			groups[0] = append(groups[0], a)
		case ip != nil && preferred[ip.String()]:
			groups[1] = append(groups[1], a)
		case manet.IsIPLoopback(m):
			groups[4] = append(groups[4], a)
		case manet.IsPublicAddr(m):
			groups[2] = append(groups[2], a)
		default:
			groups[3] = append(groups[3], a)
		}
	}
	var out []string
	for _, g := range groups[:4] {
		out = append(out, g...)
	}
	if len(out) == 0 {
		out = groups[4]
	}
	if len(out) > max {
		out = out[:max]
	}
	return out
}

// outboundIPs rend les adresses locales des routes par défaut, IPv4 et
// IPv6. Une « connexion » UDP n'envoie rien : elle choisit seulement
// l'adresse source.
func outboundIPs() map[string]bool {
	out := map[string]bool{}
	for _, target := range []string{"192.0.2.1:9", "[2001:db8::1]:9"} {
		c, err := net.Dial("udp", target)
		if err != nil {
			continue
		}
		if a, ok := c.LocalAddr().(*net.UDPAddr); ok {
			out[a.IP.String()] = true
		}
		c.Close()
	}
	return out
}

// errorf rend une erreur du contrat, avec son code.
func errorf(code, format string, args ...any) error {
	return &session.Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// errUnavailable signale un hôte arrêté.
func (n *Node) errUnavailable() error {
	if n.err != nil {
		return errorf(proto.CodeRemoteUnavailable, "accès distant indisponible : %v", n.err)
	}
	return errorf(proto.CodeRemoteUnavailable, "accès distant indisponible")
}
