package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/privdir"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/internal/session/storetest"
	"github.com/bornholm/teskatl/proto"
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

// Le répertoire d'état de repli sous $TMPDIR est contrôlé comme celui du
// socket : droits restreints s'ils sont trop larges, lien symbolique refusé.
func TestFallbackDirChecked(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv(EnvState, "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("TMPDIR", tmp)
	dir := filepath.Dir(DefaultPath())
	if filepath.Dir(dir) != tmp {
		t.Fatalf("repli hors de TMPDIR : %s", dir)
	}

	// Pré-créé ouvert à tous : restreint à 0700.
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	b, err := Open(DefaultPath())
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("droits du repli : %v", fi.Mode().Perm())
	}

	// Pré-créé comme lien symbolique vers un répertoire d'un tiers : refusé.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(tmp, "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, dir); err != nil {
		t.Fatal(err)
	}
	if b, err := Open(DefaultPath()); !errors.Is(err, privdir.ErrUnsafe) {
		if b != nil {
			b.Close()
		}
		t.Fatalf("lien symbolique accepté : %v", err)
	}
	if _, err := os.Stat(filepath.Join(other, "state.db")); err == nil {
		t.Fatal("fichier d'état créé derrière le lien")
	}
}

// Une purge sans clé à oublier n'ouvre pas de transaction d'écriture : elle
// ne bloquerait que les autres écrivains pour rien.
func TestBoltPruneKeysReadOnlyWhenNothingToPrune(t *testing.T) {
	b := open(t, filepath.Join(t.TempDir(), "state.db"))
	if err := b.SaveSession(proto.SessionInfo{ID: "s1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Append("s1", time.Now(), proto.Event{Kind: "x", Key: "k1"}, nil); err != nil {
		t.Fatal(err)
	}
	writes := func() int64 { st := b.db.Stats(); return st.TxStats.GetWrite() }
	before := writes()
	if n, err := b.PruneKeys("s1", 10, 100); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	if after := writes(); after != before {
		t.Fatalf("%d écritures pour une purge vide", after-before)
	}
}

func TestDevicesPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := pairing.NewDevices(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Add("12D3KooWphone", "Pixel"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Revoke("Pixel"); err != nil {
		t.Fatal(err)
	}
	b.Close()
	b, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	list, err := b.LoadDevices()
	if err != nil || len(list) != 1 || list[0].Name != "Pixel" || list[0].Authorized() {
		t.Fatalf("%+v %v", list, err)
	}
}
