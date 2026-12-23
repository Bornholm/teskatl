package main

import (
	"encoding/binary"
	"net"
	"net/netip"
	"strings"
	"testing"
)

// Le propriétaire d'une connexion est trouvé, que le client utilise un
// socket IPv4 ou IPv6.
func TestPeerAllowed(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	client, server := netip.MustParseAddrPort(c.LocalAddr().String()), netip.MustParseAddrPort(l.Addr().String())
	if !peerAllowed(client, server) {
		t.Error("connexion du compte courant refusée")
	}
	if peerAllowed(netip.AddrPortFrom(client.Addr(), 1), server) {
		t.Error("connexion inconnue acceptée")
	}
}

func TestSocketOwner(t *testing.T) {
	if binary.NativeEndian.Uint16([]byte{1, 0}) != 1 {
		t.Skip("table écrite pour une machine petit-boutiste")
	}
	client, server := netip.MustParseAddrPort("127.0.0.1:40000"), netip.MustParseAddrPort("127.0.0.1:8080")
	v4 := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:1F90 0100007F:9C40 01 00000000:00000000 00:00000000 00000000  1000        0 1\n" +
		"   1: 0100007F:9C40 0100007F:1F90 01 00000000:00000000 00:00000000 00000000  1001        0 2\n"
	if uid, ok := socketOwner(strings.NewReader(v4), procAddr4(client), procAddr4(server)); !ok || uid != 1001 {
		t.Errorf("IPv4 : %d %v", uid, ok)
	}
	v6 := "   0: 0000000000000000FFFF00000100007F:9C40 0000000000000000FFFF00000100007F:1F90 01 00000000:00000000 00:00000000 00000000  1002        0 3\n"
	if uid, ok := socketOwner(strings.NewReader(v6), procAddr6(client), procAddr6(server)); !ok || uid != 1002 {
		t.Errorf("IPv6 : %d %v", uid, ok)
	}
}
