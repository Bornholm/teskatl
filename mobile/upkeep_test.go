package mobile

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/bornholm/teskatl/internal/journal"
	"github.com/bornholm/teskatl/internal/journal/journaltest"
	"github.com/bornholm/teskatl/proto"
)

// put garde un journal, comme le ferait une version qui ne range rien.
func put(t testing.TB, st *store, k logKey, from uint64, events []proto.Event, at time.Time) []proto.Record {
	t.Helper()
	var list []pendingEvent
	var out []proto.Record
	for i, ev := range events {
		se := storedEvent{Seq: from + uint64(i), Time: at, Event: ev}
		list = append(list, pendingEvent{machine: k.machine, session: k.session, ev: se})
		out = append(out, proto.Record{Seq: se.Seq, Event: ev})
	}
	if added, err := st.appendEvents(list); err != nil || len(added) != len(events) {
		t.Fatalf("%d gardés sur %d : %v", len(added), len(events), err)
	}
	return out
}

// kept relit une session page par page, dans les deux sens.
func kept(t testing.TB, st *store, k logKey) []proto.Record {
	t.Helper()
	var out []proto.Record
	for after := uint64(0); ; {
		page, err := st.history(k.machine, k.session, after, 97)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range page.Events {
			out = append(out, proto.Record{Seq: ev.Seq, Event: ev.Event})
			after = ev.Seq
		}
		if !page.More {
			break
		}
	}
	n := len(out)
	for before, more := uint64(0), true; more; {
		page, err := st.historyBefore(k.machine, k.session, before, 61)
		if err != nil {
			t.Fatal(err)
		}
		for i := len(page.Events) - 1; i >= 0; i-- {
			if n--; n < 0 || out[n].Seq != page.Events[i].Seq {
				t.Fatalf("lecture à rebours différente au rang %d", n)
			}
			before = page.Events[i].Seq
		}
		more = page.More
	}
	if n != 0 {
		t.Fatalf("%d événements absents de la lecture à rebours", n)
	}
	return out
}

func sameFold(t testing.TB, full, got []proto.Record) {
	t.Helper()
	fold := func(recs []proto.Record) string {
		var events []proto.Event
		for _, r := range recs {
			events = append(events, r.Event)
		}
		return journaltest.Fold(events)
	}
	if err := journaltest.Same(full, got); err != nil {
		t.Fatal(err)
	}
	if fold(full) != fold(got) {
		t.Fatal("repli différent")
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s : trop long", what)
		}
	}
}

// L'historique d'une version plus ancienne se range et se compacte seul à
// l'ouverture du cœur. L'identité du téléphone et la file d'envoi restent.
func TestOpenPacksOldHistory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "history.db")
	st, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	st.db.NoSync = true
	full := map[logKey][]proto.Record{}
	for i := range 4 {
		k := logKey{"m", fmt.Sprintf("s%d", i)}
		full[k] = put(t, st, k, 1, journaltest.Hard(150, uint64(i)), time.Now())
	}
	if err := st.putCommand(&commandView{ID: "garde", MachineID: "m", SessionID: "s", State: CommandQueued}); err != nil {
		t.Fatal(err)
	}
	st.close()
	before, _ := os.Stat(path)

	c := openCore(t, dir, newRecorder())
	id := c.DeviceID()
	size := func() int64 {
		fi, err := os.Stat(path)
		if err != nil {
			return before.Size()
		}
		return fi.Size()
	}
	waitFor(t, "compaction", func() bool { return size()*4 < before.Size() })
	for k, recs := range full {
		sameFold(t, recs, kept(t, c.st, k))
		if n, err := c.LastSeq(k.machine, k.session); err != nil || n != int64(len(recs)) {
			t.Fatalf("dernier numéro %d sur %d, %v", n, len(recs), err)
		}
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	c = openCore(t, dir, newRecorder())
	if cmd, err := c.st.command("garde"); err != nil || cmd == nil || c.DeviceID() != id {
		t.Fatalf("file d'envoi ou identité perdue : %v %v", cmd, err)
	}
	for k, recs := range full {
		sameFold(t, recs, kept(t, c.st, k))
	}
}

// Une version qui ne connaît pas les blocs reprend au bon numéro. Si elle a
// purgé l'historique, les blocs ne ressortent pas, même quand la session a été
// relevée de nouveau depuis le début.
func TestOldVersionAfterPack(t *testing.T) {
	st := testStore(t)
	resynced, erased, intact := logKey{"m", "a"}, logKey{"m", "b"}, logKey{"n", "c"}
	events := journaltest.Hard(5, 3)
	for _, k := range []logKey{resynced, erased, intact} {
		put(t, st, k, 1, events, time.Now())
		if err := st.pack(k); err != nil {
			t.Fatal(err)
		}
	}
	err := st.update(func(tx *bolt.Tx) error {
		k, _ := tx.Bucket(bucketEvents).Bucket([]byte("n")).Bucket([]byte("c")).Cursor().Last()
		if string(k) != string(journal.Key(uint64(len(events)))) {
			t.Error("dernier événement absent des récents")
		}
		// La purge de l'ancienne version, puis sa resynchronisation.
		if err := tx.Bucket(bucketEvents).DeleteBucket([]byte("m")); err != nil {
			return err
		}
		l, err := createLog(tx, "m", "a", false)
		if err != nil {
			return err
		}
		return l.Append(1, []byte(`{"seq":1,"event":{"kind":"turn_started","turn_id":"x"}}`))
	})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := st.reconcile()
	if err != nil || len(keys) != 2 {
		t.Fatalf("%v %v", keys, err)
	}
	if got := kept(t, st, resynced); len(got) != 1 || got[0].Event.TurnID != "x" {
		t.Fatalf("session relevée de nouveau : %d événements", len(got))
	}
	if got := kept(t, st, erased); len(got) != 0 {
		t.Fatalf("historique purgé ressorti : %d événements", len(got))
	}
	if got := kept(t, st, intact); len(got) < 2 {
		t.Fatal("autre machine touchée")
	}
}

// Un événement déjà couvert par les blocs, reçu de nouveau, n'est pas gardé
// une seconde fois.
func TestAppendIgnoresPacked(t *testing.T) {
	st := testStore(t)
	k := logKey{"m", "s"}
	full := put(t, st, k, 1, journaltest.Hard(4, 5), time.Now())
	if err := st.pack(k); err != nil {
		t.Fatal(err)
	}
	var again []pendingEvent
	for _, r := range full {
		again = append(again, pendingEvent{machine: "m", session: "s", ev: storedEvent{Seq: r.Seq, Event: r.Event}})
	}
	if added, err := st.appendEvents(again); err != nil || len(added) != 0 {
		t.Fatalf("%d événements gardés deux fois, %v", len(added), err)
	}
	sameFold(t, full, kept(t, st, k))
}

// Les bornes : le début d'une session trop grosse part et laisse une lacune,
// les sessions les moins récentes s'effacent, celle qui est suivie reste, et
// une session que la machine ne liste plus finit par disparaître.
func TestLimits(t *testing.T) {
	st := testStore(t)
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	key := func(id string) logKey { return logKey{"m", id} }
	raw := func(id string) (n int64) {
		st.view(func(tx *bolt.Tx) error {
			if l, ok := sessionLog(tx, "m", id); ok {
				u, err := l.Usage()
				n = u.Raw
				return err
			}
			return nil
		})
		return n
	}
	add := func(id string, turns int, age time.Duration, gone bool) {
		at := now.Add(-age)
		put(t, st, key(id), 1, journaltest.Hard(turns, 9), at)
		if err := st.pack(key(id)); err != nil {
			t.Fatal(err)
		}
		if err := st.saveSession(sessionView{MachineID: "m", Gone: gone, SessionInfo: proto.SessionInfo{ID: id, LastActivity: at}}); err != nil {
			t.Fatal(err)
		}
	}
	add("oubliée", 2, 40*24*time.Hour, true)
	add("disparue", 2, time.Hour, true)
	add("ancienne", 10, 50*24*time.Hour, false)
	add("suivie", 10, 60*24*time.Hour, false)
	add("grosse", 60, time.Minute, false)
	evict := func(k logKey, drop func() error) (bool, error) {
		if k.session == "suivie" {
			return false, nil
		}
		return true, drop()
	}
	small := raw("disparue") + raw("suivie")
	lim := limits{session: raw("grosse") / 2, total: raw("grosse")/2 + small + 1000, gone: 30 * 24 * time.Hour}
	if err := st.limit(lim, now, evict); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"oubliée": false, "disparue": true, "ancienne": false, "suivie": true, "grosse": true} {
		if got := raw(id) > 0; got != want {
			t.Errorf("session %s gardée : %v", id, got)
		}
	}
	list, _ := st.sessions("m")
	if len(list) != 4 {
		t.Errorf("%d sessions décrites, 4 attendues : seule celle que la machine ne liste plus disparaît", len(list))
	}
	check := func(from uint64) uint64 {
		t.Helper()
		page, err := st.history("m", "grosse", 0, 5)
		if err != nil || len(page.Events) < 2 {
			t.Fatal(page, err)
		}
		head, next := page.Events[0], page.Events[1]
		if head.Event.Kind != proto.EventHistoryGap || head.Gap == nil || head.Gap.FromSeq != from || head.Gap.ToSeq != head.Seq || next.Seq != head.Seq+1 {
			t.Fatalf("début de la session coupée : %+v puis %d", head, next.Seq)
		}
		if n := raw("grosse"); n > lim.session+500 {
			t.Fatalf("%d octets gardés, borne %d", n, lim.session)
		}
		return head.Gap.ToSeq
	}
	first := check(1)
	// Une seconde coupe agrandit la lacune au lieu d'en ajouter une.
	last, _ := st.lastSeq("m", "grosse")
	put(t, st, key("grosse"), last+1, journaltest.Hard(30, 10), now)
	if err := st.limit(lim, now, evict); err != nil {
		t.Fatal(err)
	}
	if to := check(1); to <= first {
		t.Fatalf("lacune jusqu'à %d, puis %d", first, to)
	}
	kept(t, st, key("grosse"))
}

// Un tour plus gros que la borne, sans début de message où couper, est coupé
// en son milieu ; et ce que la coupe retire vraiment est ce qui compte pour
// l'ensemble : une autre session n'est ni effacée ni gardée à tort.
func TestLimitCutsInsideHugeTurn(t *testing.T) {
	st := testStore(t)
	now := time.Now()
	huge, other := logKey{"m", "enorme"}, logKey{"m", "autre"}
	call := func(i int) proto.Event {
		return proto.Event{Kind: proto.EventToolCallEnded, TurnID: "t", ToolCall: &proto.ToolCall{ID: fmt.Sprint(i), Status: proto.ToolCompleted, Output: fmt.Sprintf("%0900d", i)}}
	}
	events := []proto.Event{{Kind: proto.EventTurnStarted, TurnID: "t"}}
	for i := range 400 {
		events = append(events, call(i))
	}
	// Le prochain début de message est tout à la fin : y couper viderait tout.
	events = append(events, proto.Event{Kind: proto.EventMessageStarted, TurnID: "t", MessageID: "m"}, call(400))
	put(t, st, huge, 1, events, now)
	put(t, st, other, 1, journaltest.Hard(2, 1), now.Add(-time.Hour))
	raw := func(k logKey) (n int64) {
		st.view(func(tx *bolt.Tx) error {
			l, _ := sessionLog(tx, k.machine, k.session)
			if l.Recent != nil {
				u, _ := l.Usage()
				n = u.Raw
			}
			return nil
		})
		return n
	}
	for _, k := range []logKey{huge, other} {
		if err := st.pack(k); err != nil {
			t.Fatal(err)
		}
	}
	size := raw(other)
	lim := limits{session: 200_000, total: 200_000 + size + 2000, gone: time.Hour}
	drop := func(_ logKey, drop func() error) (bool, error) { return true, drop() }
	if err := st.limit(lim, now, drop); err != nil {
		t.Fatal(err)
	}
	if n := raw(huge); n > lim.session+1000 || n < lim.session*3/4 {
		t.Fatalf("%d octets gardés du tour, borne %d", n, lim.session)
	}
	if raw(other) != size {
		t.Fatal("autre session effacée alors que la place suffit")
	}
	if got := kept(t, st, huge); got[0].Event.Kind != proto.EventHistoryGap || got[len(got)-1].Seq != uint64(len(events)) {
		t.Fatalf("début %s, fin %d", got[0].Event.Kind, got[len(got)-1].Seq)
	}
}

// À l'ouverture, l'application n'a pas encore redit ce qu'elle suit : rien ne
// s'efface. Une machine sans lien ne dit rien non plus de ses suivis.
func TestNoEvictionBeforeFollows(t *testing.T) {
	dir := t.TempDir()
	st, err := openStore(filepath.Join(dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	k := logKey{"m", "s"}
	old := time.Now().Add(-2 * goneHistory)
	put(t, st, k, 1, journaltest.Hard(3, 1), old)
	if err := st.saveSession(sessionView{MachineID: "m", Gone: true, SessionInfo: proto.SessionInfo{ID: "s", LastActivity: old}}); err != nil {
		t.Fatal(err)
	}
	st.close()
	c := openCore(t, dir, newRecorder())
	time.Sleep(300 * time.Millisecond)
	if len(kept(t, c.st, k)) == 0 {
		t.Fatal("historique effacé à l'ouverture")
	}
	if done, err := c.unlessFollowed(k, func() error { t.Error("effacement sans lien"); return nil }); done || err != nil {
		t.Fatal(done, err)
	}
}
