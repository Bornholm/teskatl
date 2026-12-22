package netaddr

import (
	"net"
	"testing"
)

func TestUnreachable(t *testing.T) {
	_, docker, _ := net.ParseCIDR("172.17.0.0/16")
	_, public, _ := net.ParseCIDR("1.1.1.0/24") // pont portant l'adresse publique du serveur
	for addr, bad := range map[string]bool{
		"/ip4/172.17.0.1/tcp/1": true, "/ip4/127.0.0.1/tcp/1": true, "/ip6/fe80::1/tcp/1": true, "/ip4/0.0.0.0/tcp/1": true,
		"/ip4/1.1.1.1/tcp/1": false, "/ip4/192.168.1.5/tcp/1": false, "/dns4/a.example.org/tcp/1": false,
	} {
		if got := Unreachable(addr, []*net.IPNet{docker, public}); (got != "") != bad {
			t.Errorf("%s : %q", addr, got)
		}
	}
}
