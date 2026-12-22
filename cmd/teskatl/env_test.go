package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/store"
)

// TestMain isole les tests : ni le socket ni le fichier d'état réels de
// l'utilisateur, ni ses curseurs, ne sont touchés.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tk-cli")
	if err != nil {
		panic(err)
	}
	os.Setenv(store.EnvState, filepath.Join(dir, "state.db"))
	os.Setenv(local.EnvSocket, filepath.Join(dir, "none.sock"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
