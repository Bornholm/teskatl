package files

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// openNoLinks ouvre path en lecture sans suivre de lien symbolique, à aucun
// niveau du chemin (openat2, RESOLVE_NO_SYMLINKS) : le fichier ouvert est
// celui du chemin contrôlé, même si un répertoire parent a été remplacé
// par un lien depuis. Un noyau sans openat2 (avant 5.6) se contente de
// refuser un lien en dernière position.
func openNoLinks(path string) (*os.File, error) {
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM) {
		return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	}
	if err != nil {
		return nil, &os.PathError{Op: "openat2", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// noLinksAtAnyLevel dit si openNoLinks refuse un lien à tous les niveaux
// (openat2 disponible), et pas seulement en dernière position.
func noLinksAtAnyLevel() bool {
	fd, err := unix.Openat2(unix.AT_FDCWD, "/", &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return false
	}
	unix.Close(fd)
	return true
}
