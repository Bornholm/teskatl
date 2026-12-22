// Package netaddr dit quelles adresses d'une machine ne sont joignables que
// d'elle-même : boucle locale, lien local, ponts virtuels.
package netaddr

import (
	"net"
	"strings"

	ma "github.com/multiformats/go-multiaddr"
	manet "github.com/multiformats/go-multiaddr/net"
)

// ReasonLoopback est la raison donnée pour une adresse en boucle locale.
const ReasonLoopback = "adresse en boucle locale"

// bridgePrefixes : préfixes des interfaces de ponts virtuels.
var bridgePrefixes = []string{"docker", "br-", "virbr", "veth", "cni", "podman", "lxcbr", "lxdbr", "vboxnet", "vmnet", "flannel", "cali"}

// BridgeNets rend les réseaux des ponts virtuels de la machine.
func BridgeNets() []*net.IPNet {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []*net.IPNet
	for _, it := range ifs {
		bridge := false
		for _, p := range bridgePrefixes {
			if strings.HasPrefix(it.Name, p) {
				bridge = true
				break
			}
		}
		if !bridge {
			continue
		}
		addrs, err := it.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				out = append(out, n)
			}
		}
	}
	return out
}

// Unreachable dit pourquoi une autre machine ne peut pas joindre addr
// (multiaddr), ou rend "" si elle le peut peut-être : nom DNS, adresse
// publique ou de réseau local. bridges vient de BridgeNets.
func Unreachable(addr string, bridges []*net.IPNet) string {
	m, err := ma.NewMultiaddr(addr)
	if err != nil {
		return ""
	}
	ip, err := manet.ToIP(m)
	if err != nil {
		// Nom DNS, ou adresse sans IP : rien à en dire ici.
		return ""
	}
	switch {
	case ip.IsLoopback():
		return ReasonLoopback
	case ip.IsLinkLocalUnicast():
		return "adresse de lien local"
	case ip.IsUnspecified():
		return "adresse non spécifiée"
	}
	if manet.IsPublicAddr(m) {
		// Un pont peut porter l'adresse publique d'un serveur (br-ext…).
		return ""
	}
	for _, n := range bridges {
		if n.Contains(ip) {
			return "adresse d'un pont virtuel de la machine (Docker, libvirt…)"
		}
	}
	return ""
}
