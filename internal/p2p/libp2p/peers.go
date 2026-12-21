package libp2p

import (
	"fmt"
	"slices"

	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"

	"github.com/bornholm/teskatl/internal/p2p/transport"
)

// PeerInfos lit des multiaddrs terminées par /p2p/<id> (relais, serveurs de
// rendez-vous) ; les adresses d'un même pair sont regroupées.
func PeerInfos(addrs []string) ([]transport.PeerInfo, error) {
	var out []transport.PeerInfo
	for _, s := range addrs {
		m, err := ma.NewMultiaddr(s)
		if err != nil {
			return nil, fmt.Errorf("adresse %q illisible : %w", s, err)
		}
		ai, err := peer.AddrInfoFromP2pAddr(m)
		if err != nil {
			return nil, fmt.Errorf("adresse %q sans /p2p/<identité> : %w", s, err)
		}
		info := transport.PeerInfo{ID: transport.PeerID(ai.ID.String())}
		for _, a := range ai.Addrs {
			info.Addrs = append(info.Addrs, a.String())
		}
		if i := slices.IndexFunc(out, func(p transport.PeerInfo) bool { return p.ID == info.ID }); i >= 0 {
			out[i].Addrs = append(out[i].Addrs, info.Addrs...)
			continue
		}
		out = append(out, info)
	}
	return out, nil
}
