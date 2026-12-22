package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// configLockTimeout borne l'attente d'une autre commande : elle ne tient le
// verrou que le temps de lire et d'écrire.
const configLockTimeout = 5 * time.Second

// lockConfig réserve la configuration à cette commande, de la lecture à
// l'écriture : deux ajouts simultanés ne se perdent pas. Le verrou porte
// sur le répertoire du fichier, que le renommage ne remplace pas, et ne
// laisse aucun fichier. Il tombe avec le processus. Le démon ne le prend
// pas : l'écriture par renommage lui suffit.
func lockConfig(path string) (unlock func(), err error) {
	target, err := configFileTarget(path)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(configLockTimeout); ; time.Sleep(20 * time.Millisecond) {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return func() { f.Close() }, nil
		case errors.Is(err, syscall.EINTR), errors.Is(err, syscall.EWOULDBLOCK) && time.Now().Before(deadline):
			continue
		}
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("une autre commande modifie déjà %s ; réessayer", target)
		}
		return nil, fmt.Errorf("verrou de %s : %w", dir, err)
	}
}

// configFileTarget suit un lien symbolique : le renommage remplace le
// fichier visé, pas le lien. Un lien cassé est une erreur : le remplacer
// par un fichier ordinaire détacherait la configuration de sa vraie place.
func configFileTarget(path string) (string, error) {
	target, err := filepath.EvalSymlinks(path)
	if err == nil {
		return target, nil
	}
	st, lerr := os.Lstat(path)
	switch {
	case lerr == nil && st.Mode()&os.ModeSymlink != 0:
		dest, _ := os.Readlink(path)
		return "", fmt.Errorf("lien symbolique cassé : %s vers %s", path, dest)
	case errors.Is(err, os.ErrNotExist):
		return path, nil
	}
	return "", err
}
