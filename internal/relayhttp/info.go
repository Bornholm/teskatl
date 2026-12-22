// Package relayhttp sert la page d'information d'un relais : ce qu'il faut
// pour configurer une machine, et le document /.well-known/teskatl.json
// qu'une machine ou un téléphone lit tout seul (relayurl). Elle ne dit rien
// des clients du relais, seulement ce qu'il annonce déjà à chaque pair.
package relayhttp

import (
	"regexp"
	"slices"
	"strings"

	ma "github.com/multiformats/go-multiaddr"
	manet "github.com/multiformats/go-multiaddr/net"

	"github.com/bornholm/teskatl/internal/p2p/netaddr"
	"github.com/bornholm/teskatl/internal/relayurl"
)

const (
	repository = "https://github.com/Bornholm/teskatl"
	docsURL    = repository + "/blob/main/docs/relay.md"
)

// Service est un protocole offert par le relais.
type Service struct{ Name, Protocol string }

// Commands sont les commandes à lancer sur la machine.
type Commands struct{ RelayAdd, Init string }

// Info est le contenu de la page.
type Info struct {
	PeerID   string
	Version  string
	Services []Service
	// PublicURL est l'adresse du site du relais, vide si elle n'est pas
	// donnée : elle ne se déduit pas de la requête, que le visiteur écrit.
	PublicURL string
	// Addresses : adresses publiques ou déclarées, la plus utile d'abord.
	Addresses []string
	// PrivateAddresses : joignables sur le réseau du relais seulement ;
	// vide dès qu'il a une adresse publique, pour ne pas montrer son réseau
	// interne.
	PrivateAddresses []string
	// Commands est nil si le relais ne connaît aucune adresse utile.
	Commands      *Commands
	Documentation string
	Source        string
	License       string
}

// Document rend le document du relais, qui sert aussi de rendez-vous à la
// même adresse ; false sans adresse utile.
func (in Info) Document() (relayurl.Document, bool) {
	addrs := slices.Concat(in.Addresses, in.PrivateAddresses)
	addrs = addrs[:min(len(addrs), relayurl.MaxAddrs)]
	return relayurl.Document{Version: relayurl.Version, Relays: addrs, Rendezvous: addrs}, len(addrs) > 0
}

// NewInfo trie les adresses d'un relais : announced (déclarées par son
// administrateur) d'abord, puis les publiques ; les privées à part, et
// seulement à défaut des premières ; ni boucle locale, ni lien local, ni
// pont virtuel.
func NewInfo(peerID, version, publicURL string, services []Service, announced, addrs []string) Info {
	in := Info{
		PeerID: peerID, Version: version, PublicURL: publicURL, Services: services,
		Addresses: []string{}, PrivateAddresses: []string{},
		Documentation: docsURL, Source: sourceURL(version), License: "AGPL-3.0-or-later",
	}
	bridges := netaddr.BridgeNets()
	var public []string
	for _, a := range addrs {
		m, err := ma.NewMultiaddr(a)
		switch {
		case err != nil, slices.Contains(announced, a), netaddr.Unreachable(a, bridges) != "":
		case manet.IsPublicAddr(m):
			public = append(public, a)
		default:
			in.PrivateAddresses = append(in.PrivateAddresses, a)
		}
	}
	declared := slices.Clone(announced)
	for _, l := range [][]string{declared, public, in.PrivateAddresses} {
		slices.SortStableFunc(l, func(a, b string) int { return rank(a) - rank(b) })
	}
	in.Addresses = append(append(in.Addresses, declared...), public...)
	if len(in.Addresses) > 0 {
		in.PrivateAddresses = []string{}
	}
	if d, ok := in.Document(); ok {
		best := d.Relays[0]
		if publicURL != "" {
			best = publicURL
		}
		in.Commands = &Commands{
			RelayAdd: "teskatl relay add " + best,
			Init:     "teskatl init --relay " + best + " --rendezvous " + best,
		}
	}
	return in
}

// rank met QUIC avant TCP, puis IPv6 après le reste.
func rank(a string) int {
	r := 0
	if !strings.Contains(a, "/quic-v1") {
		r += 2
	}
	if strings.HasPrefix(a, "/ip6/") {
		r++
	}
	return r
}

// release reconnaît une version publiée, donc une étiquette du dépôt ;
// « v1.2.0-3-gabcdef » ou « dev » n'en sont pas.
var release = regexp.MustCompile(`^v\d+\.\d+\.\d+(-(alpha|beta|rc)[.\d]*)?$`)

// sourceURL rend le code source de cette version (AGPL, article 13), ou le
// dépôt si elle n'est pas publiée.
func sourceURL(version string) string {
	if release.MatchString(version) {
		return repository + "/tree/" + version
	}
	return repository
}
