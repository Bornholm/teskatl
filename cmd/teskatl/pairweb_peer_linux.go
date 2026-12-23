package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// peerAllowed dit si la connexion client → server, sur la boucle locale,
// vient du compte courant : le noyau donne le propriétaire de chaque socket.
// Un propriétaire introuvable est refusé.
func peerAllowed(client, server netip.AddrPort) bool {
	// Un navigateur peut joindre une adresse IPv4 par un socket IPv6.
	for path, enc := range map[string]func(netip.AddrPort) string{"/proc/net/tcp": procAddr4, "/proc/net/tcp6": procAddr6} {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		uid, ok := socketOwner(f, enc(client), enc(server))
		f.Close()
		if ok {
			return uid == os.Getuid()
		}
	}
	return false
}

// socketOwner cherche dans une table /proc/net/tcp* le propriétaire du
// socket d'adresses local et remote.
func socketOwner(r io.Reader, local, remote string) (uid int, ok bool) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) > 7 && f[1] == local && f[2] == remote {
			uid, err := strconv.Atoi(f[7])
			return uid, err == nil
		}
	}
	return 0, false
}

// procAddr4 et procAddr6 écrivent une adresse comme /proc/net/tcp et tcp6 :
// des mots de 32 bits dans l'ordre d'octets de la machine.
func procAddr4(a netip.AddrPort) string {
	b := a.Addr().Unmap().As4()
	return fmt.Sprintf("%08X:%04X", binary.NativeEndian.Uint32(b[:]), a.Port())
}

func procAddr6(a netip.AddrPort) string {
	b := a.Addr().As16()
	var s strings.Builder
	for i := 0; i < 16; i += 4 {
		fmt.Fprintf(&s, "%08X", binary.NativeEndian.Uint32(b[i:]))
	}
	return fmt.Sprintf("%s:%04X", s.String(), a.Port())
}
