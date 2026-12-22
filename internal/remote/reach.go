package remote

import (
	"net"
	"strings"

	ma "github.com/multiformats/go-multiaddr"
	manet "github.com/multiformats/go-multiaddr/net"
)

// Adresses données aux appareils (QR code, status.reach). Un téléphone ne
// joint jamais une adresse en boucle locale, de lien local ou d'un pont
// virtuel de la machine (Docker, libvirt, conteneurs) : un relais ou un
// rendez-vous configuré ainsi sert la machine, pas l'appareil.

const reasonLoopback = "adresse en boucle locale"

// bridgePrefixes : préfixes des interfaces de ponts virtuels.
var bridgePrefixes = []string{"docker", "br-", "virbr", "veth", "cni", "podman", "lxcbr", "lxdbr", "vboxnet", "vmnet", "flannel", "cali"}

// bridgeNets rend les réseaux des ponts virtuels de la machine.
func bridgeNets() []*net.IPNet {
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

// PhoneUnreachable dit pourquoi un téléphone ne peut pas joindre addr
// (multiaddr), ou rend "" s'il le peut peut-être : nom DNS, adresse
// publique ou de réseau local.
func PhoneUnreachable(addr string) string {
	return phoneUnreachable(addr, bridgeNets())
}

func phoneUnreachable(addr string, bridges []*net.IPNet) string {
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
		return reasonLoopback
	case ip.IsLinkLocalUnicast():
		return "adresse de lien local"
	case ip.IsUnspecified():
		return "adresse non spécifiée"
	}
	for _, n := range bridges {
		if n.Contains(ip) {
			return "adresse d'un pont virtuel de la machine (Docker, libvirt…)"
		}
	}
	return ""
}

// machineAddrs choisit les adresses d'écoute de la machine à donner aux
// appareils : ni pont virtuel ni lien local, et la boucle locale
// seulement si la machine n'écoute nulle part ailleurs (essais).
func machineAddrs(addrs []string, keep bool) []string {
	if keep {
		return addrs
	}
	bridges := bridgeNets()
	var loop, out []string
	for _, a := range addrs {
		why := phoneUnreachable(a, bridges)
		switch {
		case why == "":
			out = append(out, a)
		case why == reasonLoopback:
			loop = append(loop, a)
		}
	}
	if len(out) == 0 {
		return loop
	}
	return out
}

// phoneAddrs garde de addrs celles qu'un téléphone peut joindre, sauf si
// keep (essais sur la boucle locale).
func phoneAddrs(addrs []string, keep bool) []string {
	if keep || len(addrs) == 0 {
		return addrs
	}
	bridges := bridgeNets()
	var out []string
	for _, a := range addrs {
		if phoneUnreachable(a, bridges) == "" {
			out = append(out, a)
		}
	}
	return out
}
