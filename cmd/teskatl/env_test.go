package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/store"
)

const envRunCLI = "TESKATL_TEST_RUN_CLI"

// TestMain isole les tests : ni le socket ni le fichier d'état réels de
// l'utilisateur, ni ses curseurs, ne sont touchés.
// Avec envRunCLI, le binaire de test se comporte comme teskatl : de quoi
// lancer un vrai démon, avec sa ligne de commande, sans le compiler à part.
func TestMain(m *testing.M) {
	if os.Getenv(envRunCLI) != "" {
		os.Exit(run(os.Args[1:]))
	}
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
