//go:build unix

package local

import (
	"fmt"
	"os"
	"syscall"
)

// checkSocketDir vérifie que le répertoire du socket appartient à
// l'utilisateur courant et n'est accessible qu'à lui. Sans cela, son
// propriétaire pourrait y substituer son propre socket (répertoire de repli
// dans /tmp créé d'avance par un autre utilisateur, ou lien symbolique). Avec
// fix, des droits trop larges sont restreints plutôt que refusés.
func checkSocketDir(dir string, fix bool) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w : %s est un lien symbolique", ErrUnsafeSocketDir, dir)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w : %s n'est pas un répertoire", ErrUnsafeSocketDir, dir)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w : propriétaire de %s inconnu", ErrUnsafeSocketDir, dir)
	}
	if uid := os.Getuid(); int(st.Uid) != uid {
		return fmt.Errorf("%w : %s appartient à l'uid %d, pas à %d", ErrUnsafeSocketDir, dir, st.Uid, uid)
	}
	if fi.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if !fix {
		return fmt.Errorf("%w : %s est accessible à d'autres utilisateurs (%v)", ErrUnsafeSocketDir, dir, fi.Mode().Perm())
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	return checkSocketDir(dir, false)
}
