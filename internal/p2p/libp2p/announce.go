package libp2p

import (
	"fmt"
	"regexp"
	"strings"

	ci "github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"

	"github.com/bornholm/teskatl/internal/p2p/netaddr"
	"github.com/bornholm/teskatl/internal/p2p/transport"
)

// dnsName borne un nom annoncé : go-multiaddr accepte tout sauf « / », et
// ces adresses finissent dans des commandes à copier.
var dnsName = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_.-]{0,252})$`)

// parseAnnounce valide les adresses à annoncer et retire leur identité.
func parseAnnounce(addrs []string, key ci.PrivKey) ([]ma.Multiaddr, error) {
	bad := func(s, why string) error {
		return fmt.Errorf("adresse à annoncer %q : %s : %w", s, why, transport.ErrInvalidArgument)
	}
	bridges := netaddr.BridgeNets()
	var out []ma.Multiaddr
	for _, s := range addrs {
		m, err := ma.NewMultiaddr(s)
		if err != nil {
			return nil, bad(s, err.Error())
		}
		if ai, err := peer.AddrInfoFromP2pAddr(m); err == nil {
			if self, err := peer.IDFromPrivateKey(key); err != nil || ai.ID != self {
				return nil, bad(s, "identité différente de celle de l'hôte")
			}
			if len(ai.Addrs) != 1 {
				return nil, bad(s, "ni adresse ni nom")
			}
			m = ai.Addrs[0]
		}
		host, rest := ma.SplitFirst(m)
		switch host.Protocol().Code {
		case ma.P_IP4, ma.P_IP6:
			if why := netaddr.Unreachable(m.String(), bridges); why != "" {
				return nil, bad(s, why+", injoignable depuis une autre machine")
			}
		case ma.P_DNS, ma.P_DNS4, ma.P_DNS6:
			if !dnsName.MatchString(host.Value()) {
				return nil, bad(s, "nom DNS invalide")
			}
			if n := strings.ToLower(strings.TrimSuffix(host.Value(), ".")); n == "localhost" || strings.HasSuffix(n, ".localhost") {
				return nil, bad(s, "nom de la boucle locale, injoignable depuis une autre machine")
			}
		default:
			return nil, bad(s, "attendu /ip4, /ip6, /dns, /dns4 ou /dns6")
		}
		if len(rest) > 0 && !dialable(rest) {
			return nil, bad(s, "attendu un hôte seul, …/udp/<port>/quic-v1 ou …/tcp/<port>")
		}
		out = append(out, m)
	}
	return unique(out), nil
}

// dialable dit si rest est un transport que les clients Teskatl savent
// joindre.
func dialable(rest ma.Multiaddr) bool {
	var codes []int
	ma.ForEach(rest, func(c ma.Component) bool { codes = append(codes, c.Protocol().Code); return true })
	return len(codes) == 1 && codes[0] == ma.P_TCP ||
		len(codes) == 2 && codes[0] == ma.P_UDP && codes[1] == ma.P_QUIC_V1
}

// announcedAddrs complète les hôtes seuls avec les transports et les ports
// d'écoute de la même famille d'adresses.
func announcedAddrs(announce, listen []ma.Multiaddr) []ma.Multiaddr {
	var out []ma.Multiaddr
	for _, a := range announce {
		host, rest := ma.SplitFirst(a)
		if len(rest) > 0 {
			out = append(out, a)
			continue
		}
		for _, l := range listen {
			lhost, lrest := ma.SplitFirst(l)
			if lhost == nil || !dialable(lrest) || !sameFamily(host.Protocol().Code, lhost.Protocol().Code) {
				continue
			}
			out = append(out, a.Encapsulate(lrest))
		}
	}
	return unique(out)
}

func sameFamily(announced, listen int) bool {
	switch announced {
	case ma.P_IP4, ma.P_DNS4:
		return listen == ma.P_IP4
	case ma.P_IP6, ma.P_DNS6:
		return listen == ma.P_IP6
	}
	return listen == ma.P_IP4 || listen == ma.P_IP6
}

// unique retire les doublons sans changer l'ordre.
func unique(addrs []ma.Multiaddr) []ma.Multiaddr {
	seen := map[string]bool{}
	var out []ma.Multiaddr
	for _, a := range addrs {
		if k := string(a.Bytes()); !seen[k] {
			seen[k] = true
			out = append(out, a)
		}
	}
	return out
}
