package store

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/bornholm/teskatl/internal/journal"
	"github.com/bornholm/teskatl/internal/journal/journaltest"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/proto"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// oldFile écrit un fichier d'état comme le faisait une version qui ne range
// rien : un événement par clé. Il rend le journal de chaque session.
func oldFile(t testing.TB, path string, sessions, turns int) map[string][]proto.Record {
	t.Helper()
	b, err := Open(path)
	must(t, err)
	defer b.Close()
	b.db.NoSync = true
	d, err := pairing.NewDevices(b)
	must(t, err)
	_, err = d.Add("12D3KooWphone", "Pixel")
	must(t, err)
	out := map[string][]proto.Record{}
	for i := range sessions {
		id := fmt.Sprintf("s%d", i)
		must(t, b.SaveSession(proto.SessionInfo{ID: id, Cwd: "/w"}))
		for _, ev := range journaltest.Hard(turns, uint64(i)) {
			rec, err := b.Append(id, time.Unix(1_800_000_000, 0).UTC(), ev, nil)
			must(t, err)
			out[id] = append(out[id], rec)
		}
	}
	must(t, b.db.Sync())
	return out
}

func events(recs []proto.Record) (out []proto.Event) {
	for _, r := range recs {
		out = append(out, r.Event)
	}
	return out
}

// checkFile vérifie qu'un fichier rouvert garde les appareils, la numérotation
// et le repli de chaque journal.
func checkFile(t testing.TB, b *Bolt, want map[string][]proto.Record) {
	t.Helper()
	devices, err := b.LoadDevices()
	must(t, err)
	if len(devices) != 1 || !devices[0].Authorized() {
		t.Fatalf("appareils : %+v", devices)
	}
	list, err := b.LoadSessions()
	must(t, err)
	if len(list) != len(want) {
		t.Fatalf("%d sessions sur %d", len(list), len(want))
	}
	for id, full := range want {
		got, err := b.Read(id, 0, 0)
		must(t, err)
		must(t, journaltest.Same(full, got))
		if journaltest.Fold(events(got)) != journaltest.Fold(events(full)) {
			t.Fatalf("session %s : repli différent", id)
		}
		if first, last, _ := b.Bounds(id); first != 1 || last != uint64(len(full)) {
			t.Fatalf("session %s : bornes %d %d", id, first, last)
		}
	}
	must(t, b.db.View(func(tx *bolt.Tx) error {
		for err := range tx.Check() {
			t.Errorf("fichier incohérent : %v", err)
		}
		return nil
	}))
}

func recentEvents(t testing.TB, b *Bolt) (n int) {
	t.Helper()
	must(t, b.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bSessions).ForEachBucket(func(id []byte) error {
			n += sessionBucket(tx, string(id)).Bucket(bEvents).Stats().KeyN
			return nil
		})
	}))
	return n
}

// Un fichier d'une version plus ancienne est rangé puis compacté à
// l'ouverture, sans rien perdre ; une seconde ouverture ne refait rien.
func TestOpenPacksOldFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	want := oldFile(t, path, 3, 110)
	b := open(t, path)
	u := b.Upkeep()
	if u.Err != nil || u.Dropped == 0 || u.After*4 > u.Before {
		t.Fatalf("entretien : %+v", u)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 || b.Path() != path {
		t.Fatalf("fichier compacté : %v, %s", fi.Mode(), b.Path())
	}
	checkFile(t, b, want)
	// Le fichier compacté est verrouillé comme l'était l'original.
	if _, err := Open(path); err == nil {
		t.Fatal("fichier compacté ouvert deux fois")
	}
	must(t, b.Close())
	again := open(t, path)
	if u := again.Upkeep(); u.Err != nil || u.Dropped != 0 || u.After != u.Before {
		t.Fatalf("second entretien : %+v", u)
	}
	checkFile(t, again, want)
	if _, err := os.Stat(path + journal.CompactSuffix); !os.IsNotExist(err) {
		t.Fatalf("copie laissée : %v", err)
	}
}

// Une version qui ne connaît pas les blocs lit des événements récents qui se
// suivent, une taille qui ne compte qu'eux et la suite de la numérotation.
// L'historique ancien reparaît ensuite, complété de ce qu'elle a écrit.
func TestOldVersionReadsPackedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	want := oldFile(t, path, 1, 30)
	b := open(t, path)
	full := want["s0"]
	last := uint64(len(full))
	// Ce que fait l'ancienne version, sans passer par le paquet journal.
	must(t, b.db.Update(func(tx *bolt.Tx) error {
		if v := tx.Bucket(bMeta).Get(kVersion); binary.BigEndian.Uint64(v) != 1 {
			t.Fatal("version du format changée")
		}
		s := sessionBucket(tx, "s0")
		var size uint64
		ev := s.Bucket(bEvents)
		next := uint64(0)
		must(t, ev.ForEach(func(k, v []byte) error {
			if seq := binary.BigEndian.Uint64(k); next != 0 && seq != next {
				t.Fatalf("trou parmi les récents : %d après %d", seq, next-1)
			}
			next = binary.BigEndian.Uint64(k) + 1
			size += uint64(len(v))
			return nil
		}))
		if got := binary.BigEndian.Uint64(s.Get(kSize)); got != size {
			t.Fatalf("taille des récents %d, notée %d", size, got)
		}
		for range 3 {
			seq, err := ev.NextSequence()
			if err != nil {
				return err
			}
			if last++; seq != last {
				t.Fatalf("numéro %d, attendu %d", seq, last)
			}
			rec := proto.Record{SessionID: "s0", Seq: seq, Event: proto.Event{Kind: proto.EventSessionUpdated, Title: "x"}}
			full = append(full, rec)
			v, _ := json.Marshal(rec)
			if err := ev.Put(u64(seq), v); err != nil {
				return err
			}
			if err := addSize(s, int64(len(v))); err != nil {
				return err
			}
		}
		return nil
	}))
	must(t, b.Close())
	checkFile(t, open(t, path), map[string][]proto.Record{"s0": full})
}

// Les tests qui suivent relancent ce binaire : l'entretien s'y fait dans un
// autre processus, qu'on peut tuer ou priver de place.
func TestMain(m *testing.M) {
	if path := os.Getenv("TESKATL_TEST_OPEN"); path != "" {
		if s := os.Getenv("TESKATL_TEST_FSIZE"); s != "" {
			var n uint64
			fmt.Sscan(s, &n)
			signal.Ignore(syscall.SIGXFSZ)
			if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: n, Max: n}); err != nil {
				panic(err)
			}
		}
		b, err := Open(path)
		if err != nil {
			fmt.Println("ouverture :", err)
			os.Exit(1)
		}
		// Le fichier reste utilisable, même si l'entretien a échoué.
		if _, err := b.LoadSessions(); err != nil {
			fmt.Println("lecture :", err)
			os.Exit(1)
		}
		fmt.Println("entretien :", b.Upkeep().Err)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func reopenElsewhere(path string, env ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), append(env, "TESKATL_TEST_OPEN="+path)...)
	return cmd
}

func copyFile(t testing.TB, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	must(t, err)
	must(t, os.WriteFile(to, data, 0o600))
}

// Un processus tué à n'importe quel moment de la migration laisse un fichier
// entier, que l'ouverture suivante finit de ranger.
func TestKilledDuringUpkeep(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.db")
	want := oldFile(t, old, 3, 60)
	copyFile(t, old, filepath.Join(dir, "whole.db"))
	start := time.Now()
	must(t, reopenElsewhere(filepath.Join(dir, "whole.db")).Run())
	whole := time.Since(start)
	partial := 0
	const tries = 6
	for i := range tries {
		path := filepath.Join(dir, fmt.Sprintf("k%d.db", i))
		copyFile(t, old, path)
		cmd := reopenElsewhere(path)
		must(t, cmd.Start())
		time.Sleep(whole * time.Duration(i+1) / tries)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		db, err := bolt.Open(path, 0o600, nil)
		must(t, err)
		if n := recentEvents(t, &Bolt{db: db}); n > 0 && n < recentCount(want) {
			partial++
		}
		must(t, db.Close())
		b := open(t, path)
		if u := b.Upkeep(); u.Err != nil {
			t.Fatalf("reprise : %+v", u)
		}
		checkFile(t, b, want)
		must(t, b.Close())
		must(t, os.Remove(path))
	}
	t.Logf("%d arrêts sur %d au milieu du rangement (%v en tout)", partial, tries, whole)
}

func recentCount(want map[string][]proto.Record) (n int) {
	for _, recs := range want {
		n += len(recs)
	}
	return n
}

// Un fichier qui ne peut plus grandir, comme sur un disque plein, reste en
// service avec tout son contenu ; l'entretien reprend quand la place revient.
func TestUpkeepWithoutSpace(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.db")
	want := oldFile(t, old, 2, 60)
	failed := 0
	for i, limit := range []int{4 << 10, 64 << 10, 256 << 10, 1 << 20} {
		path := filepath.Join(dir, fmt.Sprintf("f%d.db", i))
		copyFile(t, old, path)
		out, err := reopenElsewhere(path, fmt.Sprintf("TESKATL_TEST_FSIZE=%d", limit)).CombinedOutput()
		if err != nil && !bytes.Contains(out, []byte("ouverture : ")) {
			t.Fatalf("limite %d : %v %s", limit, err, out)
		}
		if !bytes.Contains(out, []byte("<nil>")) {
			failed++
		}
		if _, err := os.Stat(path + journal.CompactSuffix); !os.IsNotExist(err) {
			t.Fatalf("limite %d : copie incomplète laissée", limit)
		}
		b := open(t, path)
		if u := b.Upkeep(); u.Err != nil {
			t.Fatalf("limite %d, place revenue : %+v", limit, u)
		}
		checkFile(t, b, want)
		must(t, b.Close())
	}
	if failed == 0 {
		t.Fatal("aucun manque de place provoqué")
	}
}

// Un fichier dont l'état ne se lit pas n'est pas « utilisé par un autre
// démon » : l'erreur du disque est rendue.
func TestOpenFileReportsStatError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	cause := errors.New("erreur du disque")
	statFile = func(string) (os.FileInfo, error) { return nil, cause }
	defer func() { statFile = os.Stat }()
	if _, err := openFile(path); !errors.Is(err, cause) || errors.Is(err, ErrLocked) {
		t.Fatalf("%v", err)
	}
}
