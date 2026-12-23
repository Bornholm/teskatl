package remote

import (
	"slices"
	"strings"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/pairing"
)

// maxInviteText borne la forme texte d'une invitation : ce que contient un
// QR code de version 14 au niveau L, soit 77 colonnes marges comprises. Au
// delà, il ne tient plus dans un terminal de 80 colonnes.
const maxInviteText = 458

// compactInvite réduit une description à ce qu'il faut pour joindre la
// machine une fois : l'appareil reçoit la description entière, chiffrée, à
// la fin de l'appairage. Le nom et les rendez-vous n'y servent pas ; les
// adresses entrent par ordre d'utilité tant que le QR code reste lisible.
func compactInvite(d pairing.Descriptor, code string) pairing.Invite {
	inv := pairing.Invite{Machine: pairing.Descriptor{PeerID: d.PeerID}, Code: code}
	// add ajoute à list la première des adresses qui tient encore.
	add := func(list *[]string, addrs ...string) {
		for _, a := range addrs {
			if slices.Contains(*list, a) {
				continue
			}
			*list = append(*list, a)
			if len(inv.String()) <= maxInviteText {
				return
			}
			*list = (*list)[:len(*list)-1]
		}
	}
	// IPv4 d'abord : beaucoup de réseaux locaux n'ont pas d'IPv6.
	var v4, others []string
	for _, a := range d.Addrs {
		if strings.HasPrefix(a, "/ip4/") {
			v4 = append(v4, a)
		} else {
			others = append(others, a)
		}
	}
	direct := varied(append(v4, others...))
	add(&inv.Machine.Addrs, direct...)
	// Une adresse de chaque relais avant la deuxième de l'un d'eux.
	byPeer := map[string][]string{}
	var peers []string
	for _, a := range d.Relays {
		infos, err := libp2p.PeerInfos([]string{a})
		if err != nil || len(infos) != 1 {
			continue
		}
		id := string(infos[0].ID)
		if byPeer[id] == nil {
			peers = append(peers, id)
		}
		byPeer[id] = append(byPeer[id], a)
	}
	for range 2 {
		for _, id := range peers {
			add(&inv.Machine.Relays, varied(byPeer[id])...)
		}
	}
	for _, a := range direct {
		add(&inv.Machine.Addrs, a)
	}
	return inv
}

// varied met en deuxième place l'adresse la plus différente de la première :
// un autre transport (un réseau peut bloquer UDP), puis une autre sorte
// d'hôte (nom DNS, IPv4, IPv6). Le reste garde son ordre.
func varied(addrs []string) []string {
	if len(addrs) < 3 {
		return addrs
	}
	kind := func(a string) (host string, udp bool) {
		host, _, _ = strings.Cut(strings.TrimPrefix(a, "/"), "/")
		return host, strings.Contains(a, "/udp/")
	}
	host, udp := kind(addrs[0])
	best, score := 1, -1
	for i, a := range addrs[1:] {
		h, u := kind(a)
		s := 0
		if u != udp {
			s += 2
		}
		if h != host {
			s++
		}
		if s > score {
			best, score = i+1, s
		}
	}
	out := []string{addrs[0], addrs[best]}
	for i, a := range addrs {
		if i != 0 && i != best {
			out = append(out, a)
		}
	}
	return out
}
