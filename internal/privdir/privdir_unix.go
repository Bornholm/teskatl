//go:build unix

// Package privdir vérifie qu'un répertoire est privé : à l'utilisateur
// courant, accessible à lui seul, et pas un lien symbolique. Le socket du
// démon et son fichier d'état vivent dans de tels répertoires.
package privdir

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// ErrUnsafe signale un répertoire qui n'appartient pas à l'utilisateur ou
// qui est ouvert aux autres.
var ErrUnsafe = errors.New("répertoire non sûr")

// Check vérifie que dir appartient à l'utilisateur courant et n'est
// accessible qu'à lui. Sans cela, son propriétaire pourrait y substituer ses
// propres fichiers (répertoire de repli dans /tmp créé d'avance par un autre
// utilisateur, ou lien symbolique). Avec fix, des droits trop larges sont
// restreints plutôt que refusés.
func Check(dir string, fix bool) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w : %s est un lien symbolique", ErrUnsafe, dir)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w : %s n'est pas un répertoire", ErrUnsafe, dir)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w : propriétaire de %s inconnu", ErrUnsafe, dir)
	}
	if uid := os.Getuid(); int(st.Uid) != uid {
		return fmt.Errorf("%w : %s appartient à l'uid %d, pas à %d", ErrUnsafe, dir, st.Uid, uid)
	}
	if fi.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if !fix {
		return fmt.Errorf("%w : %s est accessible à d'autres utilisateurs (%v)", ErrUnsafe, dir, fi.Mode().Perm())
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	return Check(dir, false)
}

// Ensure crée dir en 0700 s'il manque, puis le vérifie avec Check en
// restreignant ses droits au besoin.
func Ensure(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return Check(dir, true)
}
