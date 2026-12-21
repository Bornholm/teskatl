//go:build linux

package files

import "syscall"

// freeSpace rend l'espace disponible pour un utilisateur ordinaire dans le
// système de fichiers de dir.
func freeSpace(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return -1, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}
