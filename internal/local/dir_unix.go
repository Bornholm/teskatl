//go:build unix

package local

import "github.com/bornholm/teskatl/internal/privdir"

// checkSocketDir vérifie que le répertoire du socket est privé : voir
// privdir.Check.
func checkSocketDir(dir string, fix bool) error {
	return privdir.Check(dir, fix)
}
