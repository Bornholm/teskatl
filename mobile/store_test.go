package mobile

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func testStore(t *testing.T) *store {
	t.Helper()
	st, err := openStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.close() })
	return st
}

// Les lectures ne sont pas bloquées pendant la copie d'une compaction.
func TestCompactCopyDoesNotBlockReaders(t *testing.T) {
	st := testStore(t)
	blocked := true
	compactCopyHook = func() {
		done := make(chan struct{})
		go func() {
			st.view(func(*bolt.Tx) error { return nil })
			close(done)
		}()
		select {
		case <-done:
			blocked = false
		case <-time.After(time.Second):
		}
	}
	defer func() { compactCopyHook = nil }()
	if err := st.compact(); err != nil {
		t.Fatal(err)
	}
	if blocked {
		t.Fatal("lecture bloquée pendant la copie")
	}
}

// Une écriture pendant la copie n'est pas perdue par l'échange des
// fichiers.
func TestCompactKeepsConcurrentWrite(t *testing.T) {
	st := testStore(t)
	compactCopyHook = func() {
		done := make(chan struct{})
		go func() {
			st.putCommand(&commandView{ID: "pendant", MachineID: "m", SessionID: "s", State: CommandQueued})
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}
	defer func() { compactCopyHook = nil }()
	if err := st.compact(); err != nil {
		t.Fatal(err)
	}
	if cmd, err := st.command("pendant"); err != nil || cmd == nil {
		t.Fatalf("écriture perdue : %v", err)
	}
}

// Une réouverture qui échoue après l'échange est réessayée ; si elle
// échoue toujours, le magasin rend une erreur de stockage au lieu d'un
// accès à une base fermée.
func TestCompactReopenFailure(t *testing.T) {
	st := testStore(t)
	fails := 1
	openDBHook = func(path string) (*bolt.DB, error) {
		if fails > 0 {
			fails--
			return nil, errors.New("réouverture refusée")
		}
		return openBolt(path)
	}
	defer func() { openDBHook = nil }()
	if err := st.compact(); err != nil {
		t.Fatalf("réouverture réessayée : %v", err)
	}
	if err := st.putCommand(&commandView{ID: "apres", MachineID: "m", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	fails = 100
	err := st.compact()
	if CodeOf(errText(err)) != CodeStorage {
		t.Fatalf("échec définitif : %v", err)
	}
	if _, err := st.command("apres"); CodeOf(errText(err)) != CodeStorage {
		t.Fatalf("accès après l'échec : %v", err)
	}
}
