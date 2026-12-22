package session_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/journal/journaltest"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

func eventsOf(recs []proto.Record) (out []proto.Event) {
	for _, r := range recs {
		out = append(out, r.Event)
	}
	return out
}

// Un abonné prend un journal en cours de message, et le rangement passe avant,
// pendant ou après son rejeu : il ne voit jamais de lacune, ne reçoit rien en
// double et arrive au même état que celui qui a tout reçu.
func TestPackUnderSubscriber(t *testing.T) {
	for name, mk := range stores(t) {
		t.Run(name, func(t *testing.T) {
			events := journaltest.Hard(4, 11)
			for _, at := range []int{0, 1, len(events) / 3, len(events) / 2, len(events) - 1} {
				for _, during := range []int{0, 1, 20} {
					st, _ := mk()
					r := newReg(t, session.Options{Store: st, ReplayPage: 7})
					a := adapter{}
					o, err := r.Attach(helloStream("conv", ""), a)
					must(t, err)
					id := o.Info.ID
					for _, ev := range events[:at] {
						must(t, r.Publish(id, a, ev))
					}
					sub, err := r.Subscribe(id, 0)
					must(t, err)
					// La suite arrive pendant le rejeu, et finit les messages
					// dont le client a reçu le début.
					for _, ev := range events[at:] {
						must(t, r.Publish(id, a, ev))
					}
					var got []proto.Record
					must(t, sub.Replay(func(rec proto.Record) error {
						if len(got) == during {
							r.Purge()
						}
						got = append(got, rec)
						return nil
					}))
					info, _ := r.Get(id)
					for last := uint64(0); last < info.LastSeq; {
						rec := <-sub.C()
						got = append(got, rec)
						last = rec.Seq
					}
					must(t, journaltest.Holes(got, 0))
					if sub.Gap || journaltest.Fold(eventsOf(got)) != journaltest.Fold(events) {
						t.Fatalf("abonné à %d, rangement après %d : repli différent (lacune %v)", at, during, sub.Gap)
					}
					// Reprise depuis chaque curseur, trous compris.
					r.Purge()
					for after := uint64(0); after <= info.LastSeq; after += 13 {
						sub, err := r.Subscribe(id, after)
						must(t, err)
						if sub.Gap {
							t.Fatalf("lacune annoncée après %d", after)
						}
						must(t, journaltest.Holes(backlog(t, sub), after))
						r.Unsubscribe(sub)
					}
				}
			}
		})
	}
}

// Le rangement suit la fin d'un tour sans attendre la purge, et l'état de la
// session reste celui que donne la lecture de son journal.
func TestPackAtTurnEnd(t *testing.T) {
	r := newReg(t, session.Options{Retention: session.Retention{Interval: time.Hour}})
	a := adapter{}
	o, _ := r.Attach(helloStream("conv", ""), a)
	id := o.Info.ID
	turn := []proto.Event{
		{Kind: proto.EventTurnStarted, TurnID: "t"},
		{Kind: proto.EventMessageStarted, TurnID: "t", MessageID: "m", Role: proto.RoleAgent},
		{Kind: proto.EventMessageDelta, TurnID: "t", MessageID: "m", Text: "a"},
		{Kind: proto.EventSessionUpdated, Title: "titre"},
		{Kind: proto.EventMessageEnded, TurnID: "t", MessageID: "m", Role: proto.RoleAgent, Content: proto.TextContent("a")},
		{Kind: proto.EventTurnEnded, TurnID: "t"},
	}
	for _, ev := range turn {
		must(t, r.Publish(id, a, ev))
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		deltas, title := 0, ""
		for _, rec := range all(t, r, id) {
			if rec.Event.Kind == proto.EventMessageDelta {
				deltas++
			}
			if rec.Event.Title != "" {
				title = rec.Event.Title
			}
		}
		info, _ := r.Get(id)
		if title != info.Title || info.FirstSeq != 1 {
			t.Fatalf("journal : titre %q, session : %q, à partir de %d", title, info.Title, info.FirstSeq)
		}
		if deltas == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("journal non rangé à la fin du tour")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// L'historique que l'adaptateur renvoie à chaque raccordement n'est pas
// réimporté une fois le journal rangé.
func TestPackKeepsHistoryKeys(t *testing.T) {
	for name, mk := range stores(t) {
		t.Run(name, func(t *testing.T) {
			st, _ := mk()
			r := newReg(t, session.Options{Store: st})
			a := adapter{}
			o, _ := r.Attach(helloStream("conv", ""), a)
			id := o.Info.ID
			var events []proto.Event
			for i := range 20 {
				k := fmt.Sprint(i)
				events = append(events,
					proto.Event{Kind: proto.EventMessageStarted, MessageID: k, Role: proto.RoleAgent, Key: k},
					proto.Event{Kind: proto.EventMessageEnded, MessageID: k, Role: proto.RoleAgent, Content: proto.TextContent(k), Key: k})
			}
			if n, err := r.History(id, a, events, 0); n != len(events) || err != nil {
				t.Fatal(n, err)
			}
			r.Purge()
			if n, err := r.History(id, a, events, 0); n != 0 || err != nil {
				t.Fatalf("%d événements réimportés, %v", n, err)
			}
		})
	}
}

// Au-delà de la place totale, les sessions terminées partent les premières,
// des plus anciennes aux plus récentes ; les autres se partagent la place.
func TestPurgeTotal(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	st := session.NewMemoryStore()
	limit := int64(30_000)
	r := newReg(t, session.Options{Store: st, Now: func() time.Time { now = now.Add(time.Second); return now }, Retention: session.Retention{MaxTotal: limit}})
	open := func(name string, turns int) (string, session.Adapter) {
		a := &struct{ adapter }{}
		o, err := r.Attach(helloStream(name, ""), a)
		must(t, err)
		for i := range turns {
			publishTurn(t, r, o.Info.ID, a, fmt.Sprintf("t%d", i), 5)
		}
		return o.Info.ID, a
	}
	total := func() (sum int64) {
		for _, info := range r.List() {
			n, err := st.Size(info.ID)
			must(t, err)
			sum += n
		}
		return sum
	}
	var ended []string
	for i := range 3 {
		id, a := open(fmt.Sprintf("finie%d", i), 8)
		r.End(id, a, proto.EndClosed)
		ended = append(ended, id)
	}
	live, a := open("ouverte", 2)
	r.Purge()
	if _, ok := r.Get(ended[0]); ok || total() > limit {
		t.Fatalf("%d octets gardés, plus ancienne session présente : %v", total(), ok)
	}
	if _, ok := r.Get(ended[2]); !ok {
		t.Fatal("session récente effacée alors que la place suffisait")
	}
	// Une session ouverte n'est jamais effacée : elle est raccourcie.
	for i := range 40 {
		publishTurn(t, r, live, a, fmt.Sprintf("u%d", i), 5)
	}
	small, _ := open("petite", 1)
	r.Purge()
	info, ok := r.Get(live)
	if !ok || info.FirstSeq <= 1 || total() > limit {
		t.Fatalf("session ouverte : %v, à partir de %d, %d octets en tout", ok, info.FirstSeq, total())
	}
	if info, ok := r.Get(small); !ok || info.FirstSeq != 1 {
		t.Fatalf("petite session touchée : %+v", info)
	}
}

// Une part nulle, quand les sessions sont plus nombreuses que les octets
// permis, coupe au plus court ; elle ne lève pas la borne.
func TestPurgeTotalTinyShare(t *testing.T) {
	st := session.NewMemoryStore()
	r := newReg(t, session.Options{Store: st, Retention: session.Retention{MaxTotal: 1}})
	for i := range 2 {
		a := &struct{ adapter }{}
		o, err := r.Attach(helloStream(fmt.Sprint(i), ""), a)
		must(t, err)
		publishTurn(t, r, o.Info.ID, a, "t", 5)
	}
	r.Purge()
	for _, info := range r.List() {
		if n, _ := st.Size(info.ID); n != 0 {
			t.Errorf("session %s : %d octets gardés", info.ID, n)
		}
	}
}
