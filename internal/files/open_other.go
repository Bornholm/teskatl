//go:build !linux

package files

import (
	"os"
	"syscall"
)

// openNoLinks ouvre path en lecture sans suivre de lien en dernière
// position.
func openNoLinks(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// noLinksAtAnyLevel : seul le dernier composant est protégé ici.
func noLinksAtAnyLevel() bool { return false }
