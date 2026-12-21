package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/internal/session/storetest"
)

func open(t *testing.T, path string) *Bolt {
	t.Helper()
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

func TestBolt(t *testing.T) {
	storetest.Run(t, storetest.Factory{
		New: func(t *testing.T) session.Store { return open(t, filepath.Join(t.TempDir(), "state.db")) },
		Reopen: func(t *testing.T, s session.Store) session.Store {
			b := s.(*Bolt)
			path := b.Path()
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
			return open(t, path)
		},
	})
}

func TestBoltLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	open(t, path)
	if _, err := Open(path); !errors.Is(err, ErrLocked) {
		t.Fatalf("second démon : %v", err)
	}
}

func TestDefaultPath(t *testing.T) {
	t.Setenv(EnvState, "")
	t.Setenv("XDG_STATE_HOME", "/x/state")
	if got := DefaultPath(); got != "/x/state/teskatl/state.db" {
		t.Errorf("XDG : %s", got)
	}
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/home/u")
	if got := DefaultPath(); got != "/home/u/.local/state/teskatl/state.db" {
		t.Errorf("repli : %s", got)
	}
	t.Setenv(EnvState, "/tmp/s.db")
	if got := DefaultPath(); got != "/tmp/s.db" {
		t.Errorf("variable : %s", got)
	}
}
