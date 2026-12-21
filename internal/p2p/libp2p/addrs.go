// Copié de github.com/bornholm/tianguis/adapters/libp2p/addrs.go (v0.6.2,
// 96cb22f). Adapté : chemins d'import, erreurs sans sdk/errs.

package libp2p

import (
	"net"

	ma "github.com/multiformats/go-multiaddr"
	manet "github.com/multiformats/go-multiaddr/net"
	"github.com/wlynxg/anet"
)

// expandAddrs remplace chaque adresse d'écoute non spécifiée (0.0.0.0, ::)
// par les adresses des interfaces trouvées par anet. libp2p utilise
// net.InterfaceAddrs, qui échoue sur Android 11 et plus (RTM_GETLINK
// refusé) : sans ce correctif, un téléphone n'annonce que 127.0.0.1 (lot
// P0.1). Les adresses déjà connues (observées, relayées) sont conservées.
func expandAddrs(listen, known []ma.Multiaddr) []ma.Multiaddr {
	ifaceAddrs, err := anet.InterfaceAddrs()
	if err != nil {
		return known
	}
	var ips []net.IP
	for _, a := range ifaceAddrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLinkLocalUnicast() {
			continue
		}
		ips = append(ips, ipnet.IP)
	}
	seen := map[string]bool{}
	var out []ma.Multiaddr
	add := func(m ma.Multiaddr) {
		if !seen[m.String()] {
			seen[m.String()] = true
			out = append(out, m)
		}
	}
	for _, l := range listen {
		first, rest := ma.SplitFirst(l)
		if first == nil {
			continue
		}
		code := first.Protocol().Code
		if code != ma.P_IP4 && code != ma.P_IP6 {
			// L'écouteur de circuit se déclare comme un /p2p-circuit nu.
			continue
		}
		lip := net.ParseIP(first.Value())
		if !lip.IsUnspecified() {
			add(l)
			continue
		}
		wantV4 := lip.To4() != nil
		for _, ip := range ips {
			if (ip.To4() != nil) != wantV4 {
				continue
			}
			if ipAddr, err := manet.FromIP(ip); err == nil {
				add(ipAddr.Encapsulate(rest))
			}
		}
	}
	for _, k := range known {
		first, _ := ma.SplitFirst(k)
		if first == nil {
			continue
		}
		switch first.Protocol().Code {
		case ma.P_IP4, ma.P_IP6:
			if net.ParseIP(first.Value()).IsUnspecified() {
				continue
			}
		case ma.P_DNS, ma.P_DNS4, ma.P_DNS6:
		default:
			continue
		}
		add(k)
	}
	return out
}
