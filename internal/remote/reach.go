package remote

import "github.com/bornholm/teskatl/internal/p2p/netaddr"

// Adresses données aux appareils (QR code, status.reach). Un téléphone ne
// joint jamais une adresse en boucle locale, de lien local ou d'un pont
// virtuel de la machine (Docker, libvirt, conteneurs) : un relais ou un
// rendez-vous configuré ainsi sert la machine, pas l'appareil.

// PhoneUnreachable dit pourquoi un téléphone ne peut pas joindre addr
// (multiaddr), ou rend "" s'il le peut peut-être : nom DNS, adresse
// publique ou de réseau local.
func PhoneUnreachable(addr string) string {
	return netaddr.Unreachable(addr, netaddr.BridgeNets())
}

// machineAddrs choisit les adresses d'écoute de la machine à donner aux
// appareils : ni pont virtuel ni lien local, et la boucle locale
// seulement si la machine n'écoute nulle part ailleurs (essais).
func machineAddrs(addrs []string, keep bool) []string {
	if keep {
		return addrs
	}
	bridges := netaddr.BridgeNets()
	var loop, out []string
	for _, a := range addrs {
		why := netaddr.Unreachable(a, bridges)
		switch {
		case why == "":
			out = append(out, a)
		case why == netaddr.ReasonLoopback:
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
	bridges := netaddr.BridgeNets()
	var out []string
	for _, a := range addrs {
		if netaddr.Unreachable(a, bridges) == "" {
			out = append(out, a)
		}
	}
	return out
}
