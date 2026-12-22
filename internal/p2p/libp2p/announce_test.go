package libp2p

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/peerstore"

	"github.com/bornholm/teskatl/internal/p2p/transport"
)

// Un hôte seul prend les transports et ports d'écoute ; une adresse
// complète est gardée ; les pairs qui se connectent apprennent les deux.
func TestAnnounce(t *testing.T) {
	relay, err := New(Options{
		ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0", "/ip4/127.0.0.1/udp/0/quic-v1"}, PublicReachable: true,
		Announce: []string{"/dns4/relay.example.org", "/dns4/relay.example.org", "/dns4/relay.example.org/tcp/443", "/dns4/relay.example.org/tcp/443"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	got := relay.Announced()
	if len(got) != 3 || !strings.HasSuffix(got[2], "/dns4/relay.example.org/tcp/443/p2p/"+string(relay.LocalPeer())) {
		t.Fatalf("%v", got)
	}
	if all := relay.Addrs(); len(all) != 5 || slices.ContainsFunc(got, func(a string) bool { return !slices.Contains(all, a) }) {
		t.Fatalf("adresses de l'hôte : %v", all)
	}

	c, err := New(Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, PublicReachable: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	id := relay.Host().ID()
	c.Host().Peerstore().AddAddrs(id, relay.Host().Network().ListenAddresses(), peerstore.TempAddrTTL)
	if err := c.Host().Connect(ctx, peer.AddrInfo{ID: id}); err != nil {
		t.Fatal(err)
	}
	for {
		known := c.Host().Peerstore().Addrs(id)
		n := 0
		for _, a := range known {
			if strings.HasPrefix(a.String(), "/dns4/relay.example.org/") {
				n++
			}
		}
		if n == 3 {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("adresses apprises : %v", known)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAnnounceInvalid(t *testing.T) {
	for _, a := range []string{
		"relay.example.org", "/tcp/443", "/ip4/0.0.0.0", "/ip4/127.0.0.1", "/ip4/127.0.0.1/tcp/4002", "/ip6/::1", "/ip4/169.254.1.1", "/ip6/fe80::1", "/dns4/localhost", "/dns4/a b", "/dns4/a;id", "/dns4/$(id)",
		"/dns4/a/udp/4002", "/dns4/a/tcp/443/p2p-circuit",
		"/dns4/a/tcp/1/p2p/12D3KooWBysjcDyzknsx8AxBhxnngJCk5hPvSCMxnx7BKNbyevrK",
	} {
		tr, err := New(Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, PublicReachable: true, Announce: []string{a}})
		if err == nil {
			tr.Close()
			t.Errorf("%q accepté", a)
		} else if !strings.Contains(err.Error(), transport.ErrInvalidArgument.Error()) {
			t.Errorf("%q : %v", a, err)
		}
	}
}
