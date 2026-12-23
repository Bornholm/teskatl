package remote

import (
	"slices"
	"strings"
	"testing"

	"rsc.io/qr"

	"github.com/bornholm/teskatl/internal/pairing"
)

// siteRelays imite un relais publié sous six adresses.
func siteRelays(id string) []string {
	var out []string
	for _, host := range []string{"/dns4/teskatl.example.org", "/ip4/203.0.113.250", "/ip6/2001:db8:1210:adf8:dc00:ff:feaa:e481"} {
		out = append(out, host+"/udp/4002/quic-v1/p2p/"+id, host+"/tcp/4002/p2p/"+id)
	}
	return out
}

// Le QR code tient dans un terminal de 80 colonnes et garde une adresse
// directe et chaque relais, même quand les relais ont beaucoup d'adresses.
func TestCompactInvite(t *testing.T) {
	code := "482-elephant-elephant-elephant"
	addrs := []string{
		"/ip6/2001:db8:1210:adf8:dc00:ff:feaa:e482/udp/45678/quic-v1", "/ip6/2001:db8:1210:adf8:dc00:ff:feaa:e482/tcp/45678",
		"/ip4/192.168.100.200/udp/45678/quic-v1", "/ip4/192.168.100.200/tcp/45678",
	}
	for n := range 3 {
		var relays []string
		for i := range n {
			relays = append(relays, siteRelays(testPeerID(t, i))...)
		}
		d := pairing.Descriptor{PeerID: testPeerID(t, 9), Name: strings.Repeat("n", 60), Addrs: addrs, Relays: relays, Rendezvous: relays}
		text := compactInvite(d, code).String()
		c, err := qr.Encode(text, qr.L)
		if err != nil {
			t.Fatal(err)
		}
		if w := c.Size + 4; w > 80 {
			t.Errorf("%d relais : QR code de %d colonnes", n, w)
		}
		inv, got, err := pairing.ParseInvite(text)
		if err != nil {
			t.Fatal(err)
		}
		m := inv.Machine
		if m.PeerID != d.PeerID || got.String() != code || len(m.Addrs) == 0 || m.Addrs[0] != addrs[2] || len(peerSet(m.Relays)) != n {
			t.Errorf("%d relais : %+v", n, m)
		}
		if n == 1 && (len(m.Relays) != 2 || !strings.Contains(m.Relays[0], "/dns4/") || !strings.Contains(m.Relays[1], "/ip4/203.0.113.250/tcp/")) {
			t.Errorf("relais du QR code : %v", m.Relays)
		}
		t.Logf("%d relais : %d octets, %d colonnes", n, len(text), c.Size+4)
	}
}

// Les circuits d'un relais remis par ailleurs ne prennent pas la place des
// adresses directes ; ceux d'un autre relais restent.
func TestWithoutCircuits(t *testing.T) {
	known, other := siteRelays(testPeerID(t, 0)), siteRelays(testPeerID(t, 1))[0]+"/p2p-circuit"
	direct := "/ip4/192.168.1.20/tcp/4242"
	var addrs []string
	for _, r := range known {
		addrs = append(addrs, r+"/p2p-circuit")
	}
	addrs = append(addrs, other, direct)
	if got := withoutCircuits(addrs, peerSet(known)); !slices.Equal(got, []string{other, direct}) {
		t.Fatal(got)
	}
}
