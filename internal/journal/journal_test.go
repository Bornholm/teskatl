package journal_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"github.com/bornholm/teskatl/internal/journal"
	"github.com/bornholm/teskatl/internal/journal/journaltest"
	"github.com/bornholm/teskatl/proto"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openDB(t testing.TB) *bolt.DB {
	t.Helper()
	db, err := bolt.Open(filepath.Join(t.TempDir(), "j.db"), 0o600, nil)
	must(t, err)
	db.NoSync = true
	t.Cleanup(func() { db.Close() })
	must(t, db.Update(func(tx *bolt.Tx) error {
		if _, err := tx.CreateBucket([]byte("events")); err != nil {
			return err
		}
		_, err := tx.CreateBucket([]byte("blocks"))
		return err
	}))
	return db
}

func logOf(tx *bolt.Tx) journal.Log {
	return journal.Log{Recent: tx.Bucket([]byte("events")), Blocks: tx.Bucket([]byte("blocks"))}
}

type record struct {
	Seq   uint64      `json:"seq"`
	Event proto.Event `json:"event"`
}

func fill(t testing.TB, db *bolt.DB, from uint64, events []proto.Event) {
	t.Helper()
	must(t, db.Update(func(tx *bolt.Tx) error {
		for i, ev := range events {
			v, err := json.Marshal(record{from + uint64(i), ev})
			if err != nil {
				return err
			}
			if err := logOf(tx).Append(from+uint64(i), v); err != nil {
				return err
			}
		}
		return nil
	}))
}

func pack(t testing.TB, db *bolt.DB, opts journal.Options) {
	t.Helper()
	for {
		var b *journal.Batch
		must(t, db.View(func(tx *bolt.Tx) (err error) { b, err = logOf(tx).Prepare(opts); return err }))
		if b == nil {
			return
		}
		ok, err := b.Build()
		must(t, err)
		if !ok {
			return
		}
		must(t, db.Update(func(tx *bolt.Tx) error { return b.Commit(logOf(tx)) }))
	}
}

func read(t testing.TB, db *bolt.DB) []proto.Record {
	t.Helper()
	var out []proto.Record
	must(t, db.View(func(tx *bolt.Tx) error {
		c := logOf(tx).Cursor()
		for seq, v := c.First(); v != nil; seq, v = c.Next() {
			var r record
			if err := json.Unmarshal(v, &r); err != nil {
				return err
			}
			if r.Seq != seq {
				t.Fatalf("numéro %d sous la clé %d", r.Seq, seq)
			}
			out = append(out, proto.Record{Seq: seq, Event: r.Event})
		}
		return c.Err()
	}))
	return out
}

func eventsOf(recs []proto.Record) []proto.Event {
	out := make([]proto.Event, len(recs))
	for i, r := range recs {
		out[i] = r.Event
	}
	return out
}

func numbered(events []proto.Event) []proto.Record {
	out := make([]proto.Record, len(events))
	for i, ev := range events {
		out[i] = proto.Record{Seq: uint64(i + 1), Event: ev}
	}
	return out
}

func TestSuperseded(t *testing.T) {
	delta := func(id, part, text string) proto.Event {
		return proto.Event{Kind: proto.EventMessageDelta, MessageID: id, Part: part, Text: text}
	}
	end := func(id string, cs ...proto.Content) proto.Event {
		return proto.Event{Kind: proto.EventMessageEnded, MessageID: id, Content: cs}
	}
	tool := func(kind string, c proto.ToolCall) proto.Event {
		c.ID = "c"
		return proto.Event{Kind: kind, ToolCall: &c}
	}
	text, thought := proto.Content{Type: proto.ContentText, Text: "a"}, proto.Content{Type: proto.ContentThought, Text: "b"}
	turnEnd := proto.Event{Kind: proto.EventTurnEnded}
	for _, c := range []struct {
		name    string
		events  []proto.Event
		drop    string
		pending int
	}{
		{"texte et réflexion redits", []proto.Event{delta("m", proto.PartThought, "b"), delta("m", proto.PartText, "a"), end("m", thought, text)}, "xx.", 3},
		{"réflexion absente de la fin", []proto.Event{delta("m", proto.PartThought, "b"), delta("m", "", "a"), end("m", text)}, ".x.", 3},
		{"fin sans contenu", []proto.Event{delta("m", proto.PartText, "a"), end("m")}, "..", 2},
		{"message ouvert", []proto.Event{delta("n", proto.PartText, "a"), delta("m", proto.PartText, "a"), end("n", text)}, "x..", 1},
		{"message abandonné", []proto.Event{delta("m", proto.PartText, "a"), turnEnd}, "..", 2},
		{"identifiant repris", []proto.Event{delta("m", proto.PartText, "a"), {Kind: proto.EventMessageStarted, MessageID: "m"}, end("m", text), turnEnd}, "....", 4},
		{"fin d'outil avec sortie", []proto.Event{tool(proto.EventToolCallUpdated, proto.ToolCall{Output: "1", Truncated: true}), tool(proto.EventToolCallEnded, proto.ToolCall{Status: "completed", Output: "2"})}, "x.", 2},
		{"fin d'outil sans sortie", []proto.Event{tool(proto.EventToolCallUpdated, proto.ToolCall{Output: "1"}), tool(proto.EventToolCallUpdated, proto.ToolCall{Output: "2"}), tool(proto.EventToolCallEnded, proto.ToolCall{Status: "completed"})}, "x..", 3},
		{"outil ouvert", []proto.Event{tool(proto.EventToolCallUpdated, proto.ToolCall{Status: "in_progress"}), tool(proto.EventToolCallUpdated, proto.ToolCall{Output: "1"})}, "..", 2},
		{"troncature perdue", []proto.Event{tool(proto.EventToolCallUpdated, proto.ToolCall{Output: "1", Truncated: true}), tool(proto.EventToolCallUpdated, proto.ToolCall{Output: "2"})}, "..", 2},
		{"titre changé", []proto.Event{tool(proto.EventToolCallUpdated, proto.ToolCall{Title: "x"}), tool(proto.EventToolCallEnded, proto.ToolCall{Status: "completed", Output: "2"})}, "..", 2},
	} {
		drop, pending := journal.Superseded(c.events)
		got := ""
		for _, d := range drop {
			got += map[bool]string{true: "x", false: "."}[d]
		}
		if got != c.drop || pending != c.pending {
			t.Errorf("%s : %s %d, attendu %s %d", c.name, got, pending, c.drop, c.pending)
		}
	}
}

// Le repli est le même avant et après le rangement, pour un lecteur neuf comme
// pour celui qui avait déjà reçu le début, où que son curseur se trouve.
func TestPackKeepsFold(t *testing.T) {
	for seed := range uint64(8) {
		full := journaltest.Hard(6, seed)
		want := journaltest.Fold(full)
		for _, opts := range []journal.Options{{}, {KeepLast: true}} {
			db := openDB(t)
			fill(t, db, 1, full)
			pack(t, db, opts)
			got := read(t, db)
			must(t, journaltest.Same(numbered(full), got))
			if len(got) >= len(full) {
				t.Fatalf("%d événements sur %d", len(got), len(full))
			}
			for have := range len(full) + 1 {
				events := append([]proto.Event(nil), full[:have]...)
				for _, r := range got {
					if r.Seq > uint64(have) {
						events = append(events, r.Event)
					}
				}
				if f := journaltest.Fold(events); f != want {
					t.Fatalf("graine %d, curseur %d :\n%s\nattendu :\n%s", seed, have, f, want)
				}
			}
			var first uint64
			var last bool
			must(t, db.View(func(tx *bolt.Tx) error {
				first = logOf(tx).First()
				last = logOf(tx).Recent.Get(journal.Key(uint64(len(full)))) != nil
				return nil
			}))
			if first != 1 || last != opts.KeepLast {
				t.Fatalf("premier numéro %d, dernier parmi les récents %v", first, last)
			}
		}
	}
}

// Ajouts, rangements et coupes au hasard : le parcours, dans les deux sens et
// depuis tout numéro, rend toujours ce qu'un simple tableau rendrait.
func TestCursorAgainstModel(t *testing.T) {
	rnd := rand.New(rand.NewPCG(7, 7))
	db := openDB(t)
	var model []record // ce qui doit rester
	var next, first uint64 = 1, 1
	for step := range 60 {
		var events []proto.Event
		for range rnd.IntN(400) {
			events = append(events, proto.Event{Kind: proto.EventToolCallStarted, ToolCall: &proto.ToolCall{ID: fmt.Sprint(next), Name: strings.Repeat("x", rnd.IntN(900))}})
		}
		if step%7 == 3 {
			// Des trous, comme en reçoit un téléphone.
			next += 5
		}
		fill(t, db, next, events)
		for _, ev := range events {
			model = append(model, record{next, ev})
			next++
		}
		if rnd.IntN(3) > 0 {
			pack(t, db, journal.Options{KeepLast: rnd.IntN(2) == 0})
		}
		if rnd.IntN(3) == 0 && len(model) > 10 {
			model = model[rnd.IntN(len(model)/2):]
			first = model[0].Seq
			var head []byte
			if rnd.IntN(2) == 0 && first > 1 {
				r := record{first - 1, proto.Event{Kind: proto.EventHistoryGap}}
				head, _ = json.Marshal(r)
				model = append([]record{r}, model...)
			}
			must(t, db.Update(func(tx *bolt.Tx) error { _, err := logOf(tx).Trim(first, head); return err }))
		}
		if len(model) == 0 {
			continue
		}
		must(t, db.View(func(tx *bolt.Tx) error {
			c := logOf(tx).Cursor()
			i := 0
			for seq, v := c.First(); v != nil; seq, v = c.Next() {
				if i >= len(model) || model[i].Seq != seq {
					t.Fatalf("étape %d : rang %d, numéro %d", step, i, seq)
				}
				i++
			}
			if i != len(model) {
				t.Fatalf("étape %d : %d événements sur %d", step, i, len(model))
			}
			for seq, v := c.Last(); v != nil; seq, v = c.Prev() {
				i--
				if model[i].Seq != seq {
					t.Fatalf("étape %d, à rebours : rang %d, numéro %d", step, i, seq)
				}
			}
			if i != 0 {
				t.Fatalf("étape %d, à rebours : arrêt à %d", step, i)
			}
			for range 50 {
				i := rnd.IntN(len(model))
				at, v := c.Seek(model[i].Seq)
				if v == nil || at != model[i].Seq {
					t.Fatalf("étape %d : recherche de %d, trouvé %d", step, model[i].Seq, at)
				}
				if i > 0 {
					if at, _ := c.Prev(); at != model[i-1].Seq {
						t.Fatalf("étape %d : avant %d, trouvé %d", step, model[i].Seq, at)
					}
				}
			}
			if at, v := c.Seek(next + 10); v != nil {
				t.Fatalf("au-delà de la fin : %d", at)
			}
			var raw int64
			for _, r := range model {
				v, _ := json.Marshal(r)
				raw += int64(len(v))
			}
			u, err := logOf(tx).Usage()
			if u.Raw != raw || u.Events != int64(len(model)) {
				t.Fatalf("étape %d : place %+v, attendu %d octets", step, u, raw)
			}
			return errors.Join(err, c.Err())
		}))
	}
}

// Un message qui ne finit pas retient ses fragments parmi les récents, mais
// pas au-delà d'une fenêtre.
func TestOpenMessageDoesNotHoldForever(t *testing.T) {
	db := openDB(t)
	events := []proto.Event{{Kind: proto.EventTurnStarted, TurnID: "t"}, {Kind: proto.EventMessageStarted, MessageID: "m"}}
	delta := proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: strings.Repeat("a", 1000)}
	for range 1000 {
		events = append(events, delta)
	}
	fill(t, db, 1, events)
	pack(t, db, journal.Options{})
	recent := func() (n int) {
		must(t, db.View(func(tx *bolt.Tx) error { n = logOf(tx).Recent.Stats().KeyN; return nil }))
		return n
	}
	if n := recent(); n != 1000 {
		t.Fatalf("%d récents sous la fenêtre, 1000 attendus", n)
	}
	more := make([]proto.Event, 8000)
	for i := range more {
		more[i] = delta
	}
	fill(t, db, uint64(len(events)+1), more)
	pack(t, db, journal.Options{})
	if n := recent(); n > 5000 {
		t.Fatalf("%d récents : le message ouvert retient tout", n)
	}
	if got := read(t, db); len(got) != len(events)+len(more) {
		t.Fatalf("%d fragments gardés sur %d", len(got), len(events)+len(more))
	}
}

// Un journal purgé entre la préparation et l'écriture d'un rangement ne reçoit
// pas les blocs de l'ancien.
func TestCommitAfterChange(t *testing.T) {
	db := openDB(t)
	fill(t, db, 1, journaltest.Hard(2, 1))
	var b *journal.Batch
	must(t, db.View(func(tx *bolt.Tx) (err error) { b, err = logOf(tx).Prepare(journal.Options{}); return err }))
	if ok, err := b.Build(); !ok || err != nil {
		t.Fatal(ok, err)
	}
	must(t, db.Update(func(tx *bolt.Tx) error { _, err := logOf(tx).Trim(5, nil); return err }))
	err := db.Update(func(tx *bolt.Tx) error { return b.Commit(logOf(tx)) })
	if !errors.Is(err, journal.ErrMoved) {
		t.Fatalf("%v", err)
	}
}

// Un bloc abîmé se signale : il ne passe ni pour un trou volontaire ni pour la
// fin du journal.
func TestDamagedBlock(t *testing.T) {
	db := openDB(t)
	fill(t, db, 1, journaltest.Hard(3, 2))
	pack(t, db, journal.Options{})
	must(t, db.Update(func(tx *bolt.Tx) error {
		l := logOf(tx)
		k, v := l.Blocks.Cursor().First()
		return l.Blocks.Put(append([]byte(nil), k...), append([]byte(nil), v[:len(v)/2]...))
	}))
	must(t, db.View(func(tx *bolt.Tx) error {
		c := logOf(tx).Cursor()
		for _, v := c.First(); v != nil; _, v = c.Next() {
		}
		if c.Err() == nil {
			t.Error("bloc abîmé lu sans erreur")
		}
		return nil
	}))
}

// Aucun bloc n'annonce couvrir plus loin que son dernier événement, où que
// tombe la coupe, trous et début du journal compris : un événement reçu
// au-delà passerait sinon pour déjà rangé.
func TestTrimCoversOnlyWhatItKeeps(t *testing.T) {
	events := journaltest.Hard(12, 4)
	for _, withHead := range []bool{false, true} {
		for first := uint64(2); first < uint64(len(events)+12); first += 41 {
			db := openDB(t)
			fill(t, db, 10, events)
			pack(t, db, journal.Options{})
			fill(t, db, uint64(len(events)+10), events[:4])
			var head []byte
			if withHead {
				head, _ = json.Marshal(record{first - 1, proto.Event{Kind: proto.EventHistoryGap}})
			}
			must(t, db.Update(func(tx *bolt.Tx) error { _, err := logOf(tx).Trim(first, head); return err }))
			must(t, db.View(func(tx *bolt.Tx) error {
				l := logOf(tx)
				for i, last := range journal.BlockEnds(l) {
					if at, _ := l.Cursor().Seek(last); at != last {
						t.Fatalf("coupe à %d (marque %v) : le bloc %d annonce %d, absent", first, withHead, i, last)
					}
				}
				return nil
			}))
		}
	}
}
