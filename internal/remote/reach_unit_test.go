package remote

import (
	"github.com/bornholm/teskatl/internal/p2p/netaddr"
	"net"
	"testing"

	"github.com/bornholm/teskatl/internal/pairing"
)

func TestPhoneUnreachable(t *testing.T) {
	_, docker, _ := net.ParseCIDR("172.17.0.1/16")
	for addr, bad := range map[string]bool{
		"/ip4/127.0.0.1/tcp/4001/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB": true,
		"/ip6/::1/udp/4001/quic-v1":         true,
		"/ip4/169.254.3.4/tcp/1":            true,
		"/ip4/172.17.0.2/tcp/4001":          true,
		"/ip4/192.168.1.20/tcp/4001":        false,
		"/ip4/203.0.113.7/udp/4002/quic-v1": false,
		"/dns4/relais.example.org/tcp/4001": false,
		"/dns4/localhost/tcp/4001":          false,
	} {
		if got := netaddr.Unreachable(addr, []*net.IPNet{docker}) != ""; got != bad {
			t.Errorf("%s : injoignable %v, attendu %v", addr, got, bad)
		}
	}
}

// Le QR code ne donne au téléphone ni relais ni rendez-vous qu'il ne
// pourrait pas joindre.
func TestInviteLeavesOutLocalRelays(t *testing.T) {
	loop := "/ip4/127.0.0.1/tcp/4001/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB"
	public := "/dns4/relais.example.org/tcp/4001/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB"
	f := newFixture(t, Options{ListenAddrs: []string{freeTCP(t)}, Relays: []string{loop, public}, Rendezvous: []string{loop}})
	p, err := f.node.StartPairing(60e9, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Cancel()
	inv, _, err := pairing.ParseInvite(p.Offer().Invite)
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Machine.Relays) != 1 || inv.Machine.Relays[0] != public || len(inv.Machine.Rendezvous) != 0 {
		t.Fatalf("QR code : relais %v, rendez-vous %v", inv.Machine.Relays, inv.Machine.Rendezvous)
	}
}

func TestMachineAddrs(t *testing.T) {
	loop, lan := "/ip4/127.0.0.1/tcp/1", "/ip4/192.168.1.20/tcp/1"
	if got := machineAddrs([]string{loop, lan, "/ip4/169.254.1.1/tcp/1"}, false); len(got) != 1 || got[0] != lan {
		t.Fatalf("avec une adresse de réseau local : %v", got)
	}
	if got := machineAddrs([]string{loop}, false); len(got) != 1 || got[0] != loop {
		t.Fatalf("boucle locale seule : %v", got)
	}
}
