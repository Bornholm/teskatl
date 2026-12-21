//go:build !linux

package local

import "net"

// checkPeer s'en remet aux droits du répertoire du socket hors de Linux.
func checkPeer(net.Conn) error { return nil }
