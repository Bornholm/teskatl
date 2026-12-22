package session_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/internal/store"
	"github.com/bornholm/teskatl/proto"
)

type adapter struct{}

func (adapter) Send(proto.Message) error { return nil }
func (adapter) Close() error             { return nil }

func helloStream(agentSession, stream string) proto.Hello {
	return proto.Hello{
		Versions: []int{1}, Agent: proto.Agent{Name: "agent-a", Version: "1"},
		Capabilities: []string{proto.CapStreaming, proto.CapHistory}, Cwd: "/w",
		AgentSessionID: agentSession, Stream: stream,
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// stores donne chaque implémentation à tester, avec de quoi la rouvrir.
func stores(t *testing.T) map[string]func() (session.Store, func() session.Store) {
	return map[string]func() (session.Store, func() session.Store){
		"memory": func() (session.Store, func() session.Store) {
			s := session.NewMemoryStore()
			return s, func() session.Store { return s }
		},
		"bolt": func() (session.Store, func() session.Store) {
			path := filepath.Join(t.TempDir(), "state.db")
			b, err := store.Open(path)
			must(t, err)
			cur := b
			t.Cleanup(func() { cur.Close() })
			return b, func() session.Store {
				cur.Close()
				nb, err := store.Open(path)
				must(t, err)
				cur = nb
				return nb
			}
		},
	}
}

func newReg(t testing.TB, opts session.Options) *session.Registry {
	t.Helper()
	if opts.Retention.Interval == 0 {
		opts.Retention.Interval = -1
	}
	r, err := session.New(opts)
	must(t, err)
	t.Cleanup(r.Close)
	return r
}

func backlog(t testing.TB, sub *session.Subscription) []proto.Record {
	t.Helper()
	recs, err := sub.Backlog()
	must(t, err)
	return recs
}

func all(t testing.TB, r *session.Registry, id string) []proto.Record {
	t.Helper()
	sub, err := r.Subscribe(id, 0)
	must(t, err)
	defer r.Unsubscribe(sub)
	return backlog(t, sub)
}

// Après un redémarrage du démon, la session revient indisponible, avec son
// journal ; l'adaptateur qui revient la retrouve, et la numérotation suit
// (F05-10, F12-04, F01-08).
func TestRestartKeepsSessionsAndJournal(t *testing.T) {
	for name, mk := range stores(t) {
		t.Run(name, func(t *testing.T) {
			st, reopen := mk()
			r1, err := session.New(session.Options{Store: st, Retention: session.Retention{Interval: -1}})
			must(t, err)
			o, err := r1.Attach(helloStream("conv", "s1"), adapter{})
			must(t, err)
			id := o.Info.ID
			for i := 1; i <= 3; i++ {
				must(t, r1.PublishSeq(id, adapter{}, proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: fmt.Sprint(i)}, uint64(i)))
			}
			before := all(t, r1, id)
			r1.Close()

			r2 := newReg(t, session.Options{Store: reopen()})
			got, ok := r2.Get(id)
			if !ok || got.State != proto.StateUnavailable {
				t.Fatalf("session après redémarrage : %+v", got)
			}
			// Le journal reprend où il en était, avec le passage à
			// l'indisponibilité.
			if got.LastSeq != before[len(before)-1].Seq+1 {
				t.Fatalf("dernier numéro %d, attendu %d", got.LastSeq, before[len(before)-1].Seq+1)
			}
			// Même flux : le démon dit où il en est.
			a := adapter{}
			o2, err := r2.Attach(helloStream("conv", "s1"), a)
			must(t, err)
			if !o2.Resumed || o2.Info.ID != id || o2.Received != 3 {
				t.Fatalf("rattachement : %+v", o2)
			}
			// Renvoi d'un message déjà journalisé : ignoré.
			must(t, r2.PublishSeq(id, a, proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: "3"}, 3))
			must(t, r2.PublishSeq(id, a, proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: "4"}, 4))
			after := all(t, r2, id)
			for i, rec := range after {
				if rec.Seq != uint64(i+1) {
					t.Fatalf("numéro %d à la position %d", rec.Seq, i)
				}
			}
			texts := ""
			for _, rec := range after {
				texts += rec.Event.Text
				if rec.Seq == got.LastSeq && rec.Event.State != proto.StateUnavailable {
					t.Errorf("événement %d : %+v, passage à l'indisponibilité attendu", rec.Seq, rec.Event)
				}
			}
			if texts != "1234" {
				t.Fatalf("fragments %q", texts)
			}
			// Un autre flux (adaptateur rechargé) repart de zéro.
			o3, err := r2.Attach(helloStream("conv", "s2"), adapter{})
			must(t, err)
			if o3.Received != 0 {
				t.Fatalf("flux nouveau : %d", o3.Received)
			}
		})
	}
}

// Les identifiants de commande finalisés survivent au redémarrage, et une
// commande en attente au moment de l'arrêt est close au résultat inconnu.
func TestRestartKeepsCommands(t *testing.T) {
	for name, mk := range stores(t) {
		t.Run(name, func(t *testing.T) {
			st, reopen := mk()
			r1, err := session.New(session.Options{Store: st, Retention: session.Retention{Interval: -1}})
			must(t, err)
			a := adapter{}
			o, _ := r1.Attach(helloStream("conv", ""), a)
			id := o.Info.ID
			text := proto.TextContent("x")
			r1.Submit(proto.Prompt{CommandID: "done", SessionID: id, Content: text}, proto.Origin{Kind: proto.OriginClient}, func(proto.CommandAck) {})
			must(t, r1.Ack(id, a, proto.CommandAck{CommandID: "done", Status: proto.AckAccepted}))
			r1.Submit(proto.Prompt{CommandID: "pending", SessionID: id, Content: text}, proto.Origin{Kind: proto.OriginClient}, func(proto.CommandAck) {})
			r1.Close()

			r2 := newReg(t, session.Options{Store: reopen()})
			r2.Attach(helloStream("conv", ""), adapter{})
			for cmd, want := range map[string]string{"done": proto.AckAccepted, "pending": proto.AckRejected} {
				var acks []proto.CommandAck
				r2.Submit(proto.Prompt{CommandID: cmd, SessionID: id, Content: text}, proto.Origin{Kind: proto.OriginClient}, func(a proto.CommandAck) { acks = append(acks, a) })
				if len(acks) != 1 || acks[0].Status != want {
					t.Errorf("%s : accusés %+v, attendu %s", cmd, acks, want)
				}
			}
		})
	}
}

// L'historique importé deux fois n'est journalisé qu'une fois (F12-06), et
// ne change pas l'état de la session.
func TestHistoryDeduplicated(t *testing.T) {
	for name, mk := range stores(t) {
		t.Run(name, func(t *testing.T) {
			st, reopen := mk()
			r := newReg(t, session.Options{Store: st})
			a := adapter{}
			o, _ := r.Attach(helloStream("conv", "s1"), a)
			id := o.Info.ID
			hist := []proto.Event{
				{Kind: proto.EventMessageStarted, MessageID: "h1", Role: proto.RoleUser, Content: proto.TextContent("avant"), Key: "e1"},
				{Kind: proto.EventMessageEnded, MessageID: "h1", Role: proto.RoleUser, Content: proto.TextContent("avant"), Key: "e1"},
				{Kind: proto.EventMessageEnded, MessageID: "h2", Role: proto.RoleAgent, Content: proto.TextContent("réponse"), Key: "e2"},
			}
			n, err := r.History(id, a, hist, 1)
			must(t, err)
			if n != 3 {
				t.Fatalf("%d importés", n)
			}
			if got, _ := r.Get(id); got.State != proto.StateIdle {
				t.Fatalf("l'historique a changé l'état : %s", got.State)
			}
			// Même numéro de flux : renvoi ignoré en bloc.
			if n, _ := r.History(id, a, hist, 1); n != 0 {
				t.Fatalf("renvoi importé : %d", n)
			}
			r.Close()
			// Une autre instance de l'adaptateur renvoie l'historique, avec
			// une entrée nouvelle : seule celle-ci est importée.
			r2 := newReg(t, session.Options{Store: reopen()})
			a2 := adapter{}
			r2.Attach(helloStream("conv", "s2"), a2)
			more := append(hist[:3:3], proto.Event{Kind: proto.EventMessageStarted, MessageID: "h3", Role: proto.RoleUser, Content: proto.TextContent("après"), Key: "e3"})
			n, err = r2.History(id, a2, more, 1)
			must(t, err)
			if n != 1 {
				t.Fatalf("%d importés au second passage, 1 attendu", n)
			}
			keys := 0
			for _, rec := range all(t, r2, id) {
				if rec.Event.Key != "" {
					keys++
				}
			}
			if keys != 4 {
				t.Fatalf("%d événements d'historique dans le journal, 4 attendus", keys)
			}
		})
	}
}

// La date d'origine d'une entrée d'historique est journalisée telle quelle ;
// la date de l'enregistrement reste celle de l'import, dont dépend la
// rétention.
func TestHistoryKeepsOriginalDate(t *testing.T) {
	for name, mk := range stores(t) {
		t.Run(name, func(t *testing.T) {
			st, reopen := mk()
			r := newReg(t, session.Options{Store: st})
			a := adapter{}
			o, _ := r.Attach(helloStream("conv", "s1"), a)
			before := time.Now()
			old := before.Add(-72 * time.Hour).UTC().Truncate(time.Millisecond)
			_, err := r.History(o.Info.ID, a, []proto.Event{
				{Kind: proto.EventMessageStarted, MessageID: "h1", Role: proto.RoleUser, Key: "e1", At: &old},
				{Kind: proto.EventMessageStarted, MessageID: "h2", Role: proto.RoleUser, Key: "e2"},
			}, 1)
			must(t, err)
			r.Close()
			r2 := newReg(t, session.Options{Store: reopen()})
			var got []proto.Record
			for _, rec := range all(t, r2, o.Info.ID) {
				if rec.Event.Key != "" {
					got = append(got, rec)
				}
			}
			if len(got) != 2 || got[0].Event.At == nil || !got[0].Event.At.Equal(old) || got[1].Event.At != nil {
				t.Fatalf("dates d'origine : %+v", got)
			}
			if got[0].Time.Before(before) {
				t.Fatalf("date de journalisation remplacée : %v", got[0].Time)
			}
		})
	}
}

// Un événement d'historique sans clé n'est jamais journalisé : renvoyé à
// chaque raccordement, il serait dupliqué (F12-06). Les autres événements
// du message passent, et le refus est signalé.
func TestHistoryWithoutKeyRefused(t *testing.T) {
	r := newReg(t, session.Options{})
	for i := 0; i < 2; i++ {
		a := adapter{}
		o, err := r.Attach(helloStream("conv", ""), a)
		must(t, err)
		hist := []proto.Event{
			{Kind: proto.EventMessageStarted, MessageID: "h1", Role: proto.RoleUser, Content: proto.TextContent("avant"), Key: "k1"},
			{Kind: proto.EventMessageEnded, MessageID: "h1", Role: proto.RoleUser, Content: proto.TextContent("avant")},
			{Kind: proto.EventMessageStarted, MessageID: "h1", Role: proto.RoleUser, Content: proto.TextContent("avant"), Key: "k1"},
		}
		n, err := r.History(o.Info.ID, a, hist, 0)
		var se *session.Error
		if !errors.As(err, &se) || se.Code != proto.CodeBadRequest {
			t.Fatalf("passage %d : refus non signalé : %v", i, err)
		}
		if want := 1 - i; n != want {
			t.Fatalf("passage %d : %d importés, %d attendu", i, n, want)
		}
		r.Detach(o.Info.ID, a)
	}
	o, _ := r.Attach(helloStream("conv", ""), adapter{})
	count := 0
	for _, rec := range all(t, r, o.Info.ID) {
		if rec.Event.MessageID == "h1" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("%d événements d'historique journalisés, 1 attendu", count)
	}
}

// Les clés des événements purgés sont bornées par MaxKeys ; celles du
// journal conservé restent, et l'historique renvoyé n'est pas réimporté.
func TestPurgeBoundsHistoryKeys(t *testing.T) {
	r := newReg(t, session.Options{Retention: session.Retention{MaxBytes: 2000, MaxKeys: 4, Interval: -1}})
	a := adapter{}
	o, _ := r.Attach(helloStream("conv", ""), a)
	id := o.Info.ID
	var hist []proto.Event
	for i := 0; i < 20; i++ {
		k := fmt.Sprintf("k%02d", i)
		hist = append(hist, proto.Event{Kind: proto.EventMessageEnded, MessageID: k, Role: proto.RoleUser, Content: proto.TextContent("une entrée"), Key: k})
	}
	_, err := r.History(id, a, hist, 0)
	must(t, err)
	r.Purge()
	info, _ := r.Get(id)
	if info.FirstSeq <= 1 {
		t.Fatal("rien n'a été purgé")
	}
	// Le renvoi des entrées encore journalisées n'importe rien.
	recs := all(t, r, id)
	var kept []proto.Event
	for _, rec := range recs {
		if rec.Event.Key != "" {
			kept = append(kept, rec.Event)
		}
	}
	if n, _ := r.History(id, a, kept, 0); n != 0 {
		t.Fatalf("entrées conservées réimportées : %d", n)
	}
	// Au plus MaxKeys clés en tout : les clés des purgés partent, les plus
	// anciennes d'abord, jamais celles du journal conservé.
	purged := 20 - len(kept)
	if purged <= 4 {
		t.Fatalf("trop peu de purgés pour le test : %d", purged)
	}
	want := purged - max(0, 4-len(kept))
	n, err := r.History(id, a, hist[:purged], 0)
	must(t, err)
	if n != want {
		t.Fatalf("%d entrées purgées réimportées, %d attendues (borne 4 clés, %d conservées)", n, want, len(kept))
	}
}

// Un message numéroté refusé avance quand même le flux : il ne sera pas
// renvoyé en boucle.
func TestRejectedNumberedEventConsumed(t *testing.T) {
	r := newReg(t, session.Options{})
	a := adapter{}
	o, _ := r.Attach(helloStream("conv", "s1"), a)
	if err := r.PublishSeq(o.Info.ID, a, proto.Event{Kind: proto.EventSessionEnded}, 1); err == nil {
		t.Fatal("événement réservé accepté")
	}
	o2, _ := r.Attach(helloStream("conv", "s1"), a)
	if o2.Received != 1 {
		t.Fatalf("flux : %d", o2.Received)
	}
}

// Le passage du rejeu au direct ne perd ni ne double rien, même quand des
// événements arrivent pendant le rejeu et que le client se coupe et se
// réabonne sans cesse avec son curseur (F12-09 à F12-12).
func TestReplayToLiveUnderConcurrency(t *testing.T) {
	for name, mk := range stores(t) {
		t.Run(name, func(t *testing.T) {
			st, _ := mk()
			r := newReg(t, session.Options{Store: st, ReplayPage: 3, SubscriberBuffer: 8})
			a := adapter{}
			o, _ := r.Attach(helloStream("conv", "s1"), a)
			id := o.Info.ID
			const n = 600
			var wg sync.WaitGroup
			wg.Add(1)
			// done : tout est publié. La remise aux abonnés est synchrone :
			// passé ce point, chaque événement est dans le canal de l'abonné
			// ou ce canal est fermé (abonné en retard). Aucune attente
			// minutée n'est donc nécessaire pour conclure.
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer wg.Done()
				for i := 0; i < n; i++ {
					if err := r.Publish(id, a, proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: "x"}); err != nil {
						t.Error(err)
						return
					}
					if i%7 == 0 {
						time.Sleep(time.Duration(rand.IntN(200)) * time.Microsecond)
					}
				}
			}()
			var got []uint64
			var cursor uint64
			last := uint64(n + 1) // état initial + n fragments
			for cursor < last {
				sub, err := r.Subscribe(id, cursor)
				must(t, err)
				if sub.Gap {
					t.Fatal("lacune sans purge")
				}
				take := func(rec proto.Record) {
					if rec.Seq != cursor+1 {
						t.Fatalf("reçu %d après %d : trou ou doublon", rec.Seq, cursor)
					}
					got = append(got, rec.Seq)
					cursor = rec.Seq
				}
				err = sub.Replay(func(rec proto.Record) error {
					take(rec)
					// Rejeu lent : le direct s'accumule.
					if rand.IntN(4) == 0 {
						time.Sleep(50 * time.Microsecond)
					}
					return nil
				})
				must(t, err)
				// Un peu de direct, puis coupure volontaire ; un abonné lent
				// est aussi coupé par le démon.
				budget := rand.IntN(40)
			live:
				for budget > 0 && cursor < last {
					var rec proto.Record
					var ok bool
					select {
					case rec, ok = <-sub.C():
					case <-done:
						select {
						case rec, ok = <-sub.C():
						default:
							info, _ := r.Get(id)
							t.Fatalf("événement perdu : direct vide et ouvert au curseur %d, journal jusqu'à %d", cursor, info.LastSeq)
						}
					}
					if !ok {
						break live
					}
					take(rec)
					budget--
				}
				r.Unsubscribe(sub)
			}
			wg.Wait()
			if len(got) != int(last) {
				t.Fatalf("%d événements reçus, %d attendus", len(got), last)
			}
		})
	}
}

// Un curseur plus ancien que le journal conservé donne une lacune avec les
// bornes, et le rejeu part du premier événement conservé (CE-12, ERR-09).
func TestGapAfterPurge(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	r := newReg(t, session.Options{Now: clock, Retention: session.Retention{MaxAge: time.Hour, Interval: -1}})
	a := adapter{}
	o, _ := r.Attach(helloStream("conv", ""), a)
	id := o.Info.ID
	publishTurn(t, r, id, a, "t1", 3)
	now = now.Add(2 * time.Hour)
	publishTurn(t, r, id, a, "t2", 3)
	r.Purge()
	info, _ := r.Get(id)
	if info.FirstSeq <= 1 {
		t.Fatalf("rien n'a été purgé : %+v", info)
	}
	sub, err := r.Subscribe(id, 1)
	must(t, err)
	if !sub.Gap || sub.Session.FirstSeq != info.FirstSeq || sub.Session.LastSeq != info.LastSeq {
		t.Fatalf("lacune %v, bornes %d-%d", sub.Gap, sub.Session.FirstSeq, sub.Session.LastSeq)
	}
	recs := backlog(t, sub)
	if len(recs) == 0 || recs[0].Seq != info.FirstSeq {
		t.Fatalf("rejeu %+v", recs)
	}
	// Un curseur dans la partie conservée : pas de lacune.
	sub2, _ := r.Subscribe(id, info.FirstSeq)
	if sub2.Gap {
		t.Fatal("lacune à tort")
	}
}

// Les bornes du journal purgé survivent au redémarrage du démon : un
// abonnement sous FirstSeq reçoit la lacune et les bonnes bornes. La purge
// ne sauve pas FirstSeq : le stockage le recalcule au chargement.
func TestGapAfterPurgeAndRestart(t *testing.T) {
	for name, mk := range stores(t) {
		t.Run(name, func(t *testing.T) {
			st, reopen := mk()
			now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			clock := func() time.Time { return now }
			opts := session.Options{Store: st, Now: clock, Retention: session.Retention{MaxAge: time.Hour, Interval: -1}}
			r := newReg(t, opts)
			a := adapter{}
			o, _ := r.Attach(helloStream("conv", ""), a)
			id := o.Info.ID
			publishTurn(t, r, id, a, "t1", 3)
			now = now.Add(2 * time.Hour)
			publishTurn(t, r, id, a, "t2", 3)
			r.Purge()
			before, _ := r.Get(id)
			if before.FirstSeq <= 1 {
				t.Fatal("rien n'a été purgé")
			}
			r.Close()

			opts.Store = reopen()
			r2 := newReg(t, opts)
			after, ok := r2.Get(id)
			if !ok {
				t.Fatal("session perdue au redémarrage")
			}
			if after.FirstSeq != before.FirstSeq {
				t.Fatalf("FirstSeq %d après redémarrage, %d avant", after.FirstSeq, before.FirstSeq)
			}
			sub, err := r2.Subscribe(id, 1)
			must(t, err)
			defer r2.Unsubscribe(sub)
			if !sub.Gap || sub.Session.FirstSeq != before.FirstSeq || sub.Session.LastSeq <= before.LastSeq-1 {
				t.Fatalf("lacune %v, bornes %d-%d", sub.Gap, sub.Session.FirstSeq, sub.Session.LastSeq)
			}
			recs := backlog(t, sub)
			if len(recs) == 0 || recs[0].Seq != before.FirstSeq {
				t.Fatalf("rejeu depuis %+v", recs)
			}
		})
	}
}

// publishTurn publie un tour : début, message de l'agent en fragments, fin.
func publishTurn(t testing.TB, r *session.Registry, id string, a session.Adapter, turn string, deltas int) {
	t.Helper()
	must(t, r.Publish(id, a, proto.Event{Kind: proto.EventTurnStarted, TurnID: turn}))
	must(t, r.Publish(id, a, proto.Event{Kind: proto.EventMessageStarted, TurnID: turn, MessageID: turn + "m", Role: proto.RoleAgent}))
	for i := 0; i < deltas; i++ {
		must(t, r.Publish(id, a, proto.Event{Kind: proto.EventMessageDelta, TurnID: turn, MessageID: turn + "m", Text: "abcdefghij"}))
	}
	must(t, r.Publish(id, a, proto.Event{Kind: proto.EventMessageEnded, TurnID: turn, MessageID: turn + "m", Role: proto.RoleAgent}))
	must(t, r.Publish(id, a, proto.Event{Kind: proto.EventTurnEnded, TurnID: turn, StopReason: proto.StopEndTurn}))
}

// La purge par taille ne coupe jamais un message : le journal conservé
// commence toujours hors d'un message, et chaque fragment gardé a son début.
func TestPurgeRespectsMessageBoundaries(t *testing.T) {
	for name, mk := range stores(t) {
		t.Run(name, func(t *testing.T) {
			st, _ := mk()
			r := newReg(t, session.Options{Store: st, Retention: session.Retention{MaxBytes: 4000, Interval: -1}})
			a := adapter{}
			o, _ := r.Attach(helloStream("conv", ""), a)
			id := o.Info.ID
			for i := 0; i < 40; i++ {
				publishTurn(t, r, id, a, fmt.Sprintf("t%d", i), 1+i%5)
				r.Purge()
				size, err := st.Size(id)
				must(t, err)
				recs := all(t, r, id)
				// La borne est tenue, au plus un tour près.
				if size > 4000+2000 {
					t.Fatalf("taille %d après purge", size)
				}
				started := map[string]bool{}
				for _, rec := range recs {
					switch rec.Event.Kind {
					case proto.EventMessageStarted:
						started[rec.Event.MessageID] = true
					case proto.EventMessageDelta, proto.EventMessageEnded:
						if !started[rec.Event.MessageID] {
							t.Fatalf("tour %d : fragment de %s sans son début (journal à partir de %d)", i, rec.Event.MessageID, recs[0].Seq)
						}
					}
				}
			}
			info, _ := r.Get(id)
			if info.FirstSeq <= 1 {
				t.Fatal("rien n'a été purgé")
			}
		})
	}
}

// Un message en cours plus gros que la borne (mais sous le double) n'est pas
// coupé : la purge garde son début.
func TestPurgeKeepsOpenMessageStart(t *testing.T) {
	r := newReg(t, session.Options{Retention: session.Retention{MaxBytes: 1500, Interval: -1}})
	a := adapter{}
	o, _ := r.Attach(helloStream("conv", ""), a)
	id := o.Info.ID
	publishTurn(t, r, id, a, "t0", 2)
	must(t, r.Publish(id, a, proto.Event{Kind: proto.EventTurnStarted, TurnID: "t1"}))
	must(t, r.Publish(id, a, proto.Event{Kind: proto.EventMessageStarted, TurnID: "t1", MessageID: "big", Role: proto.RoleAgent}))
	for i := 0; i < 14; i++ {
		must(t, r.Publish(id, a, proto.Event{Kind: proto.EventMessageDelta, TurnID: "t1", MessageID: "big", Text: "0123456789"}))
	}
	r.Purge()
	recs := all(t, r, id)
	found := false
	for _, rec := range recs {
		if rec.Event.Kind == proto.EventMessageStarted && rec.Event.MessageID == "big" {
			found = true
		}
	}
	if !found {
		t.Fatalf("début du message en cours purgé ; journal à partir de %d", recs[0].Seq)
	}
	if recs[0].Event.Kind == proto.EventMessageDelta {
		t.Fatal("le journal commence par un fragment")
	}
}

// Un message resté ouvert qui garderait plus de deux fois la borne ne bloque
// pas la rétention : la coupe passe au milieu, et un client qui reprend avant
// elle reçoit la lacune.
func TestPurgeCutsStuckOpenMessage(t *testing.T) {
	r := newReg(t, session.Options{Retention: session.Retention{MaxBytes: 1500, Interval: -1}})
	a := adapter{}
	o, _ := r.Attach(helloStream("conv", ""), a)
	id := o.Info.ID
	must(t, r.Publish(id, a, proto.Event{Kind: proto.EventTurnStarted, TurnID: "t1"}))
	must(t, r.Publish(id, a, proto.Event{Kind: proto.EventMessageStarted, TurnID: "t1", MessageID: "stuck", Role: proto.RoleAgent}))
	for i := 0; i < 60; i++ {
		must(t, r.Publish(id, a, proto.Event{Kind: proto.EventMessageDelta, TurnID: "t1", MessageID: "stuck", Text: "0123456789"}))
	}
	r.Purge()
	recs := all(t, r, id)
	if recs[0].Seq <= 3 {
		t.Fatalf("message bloqué non coupé : journal à partir de %d", recs[0].Seq)
	}
	var size int64
	for _, rec := range recs {
		size += session.RecordSize(rec)
	}
	if size > 1500 {
		t.Fatalf("journal de %d octets après la coupe, borne 1500", size)
	}
	sub, err := r.Subscribe(id, 0)
	must(t, err)
	defer r.Unsubscribe(sub)
	if !sub.Gap {
		t.Fatal("lacune non signalée après la coupe forcée")
	}
}

// Limite documentée : le lien « reprend » disparaît avec la session
// précédente, une fois celle-ci effacée par la rétention.
func TestRelaunchAfterPreviousSessionDeleted(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	r := newReg(t, session.Options{Now: func() time.Time { return now }, Retention: session.Retention{EndedTTL: time.Hour, Interval: -1}})
	a := adapter{}
	o1, _ := r.Attach(helloStream("conv", ""), a)
	r.End(o1.Info.ID, a, proto.EndClosed)
	now = now.Add(2 * time.Hour)
	r.Purge()
	if _, ok := r.Get(o1.Info.ID); ok {
		t.Fatal("session terminée non effacée")
	}
	o2, err := r.Attach(helloStream("conv", ""), adapter{})
	must(t, err)
	if o2.Info.Link != nil {
		t.Fatalf("lien vers une session effacée : %+v", o2.Info.Link)
	}
}

// Une session terminée est effacée après son délai de conservation ; ses
// abonnés l'apprennent.
func TestEndedSessionDeleted(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	r := newReg(t, session.Options{Now: func() time.Time { return now }, Retention: session.Retention{EndedTTL: time.Hour, Interval: -1}})
	a := adapter{}
	o, _ := r.Attach(helloStream("conv", ""), a)
	live, _ := r.Attach(helloStream("other", ""), adapter{})
	r.End(o.Info.ID, a, proto.EndClosed)
	sub, _ := r.Subscribe(o.Info.ID, 0)
	now = now.Add(30 * time.Minute)
	r.Purge()
	if _, ok := r.Get(o.Info.ID); !ok {
		t.Fatal("session effacée trop tôt")
	}
	now = now.Add(time.Hour)
	r.Purge()
	if _, ok := r.Get(o.Info.ID); ok {
		t.Fatal("session terminée conservée au-delà du délai")
	}
	if _, ok := r.Get(live.Info.ID); !ok {
		t.Fatal("session active effacée")
	}
	for range sub.C() {
	}
	var e *session.Error
	if !errors.As(sub.Err(), &e) || e.Code != proto.CodeUnknownSession {
		t.Fatalf("cause %v", sub.Err())
	}
}

// Une purge qui rattrape un rejeu en cours le signale au lieu de sauter
// des événements.
func TestReplayOvertakenByPurge(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	r := newReg(t, session.Options{ReplayPage: 2, Now: func() time.Time { return now }, Retention: session.Retention{MaxAge: time.Hour, Interval: -1}})
	a := adapter{}
	o, _ := r.Attach(helloStream("conv", ""), a)
	id := o.Info.ID
	publishTurn(t, r, id, a, "t1", 4)
	now = now.Add(2 * time.Hour)
	publishTurn(t, r, id, a, "t2", 1)
	sub, _ := r.Subscribe(id, 0)
	n := 0
	err := sub.Replay(func(proto.Record) error {
		if n++; n == 1 {
			r.Purge()
		}
		return nil
	})
	var e *session.Error
	if !errors.As(err, &e) || e.Code != proto.CodeCursorExpired {
		t.Fatalf("rejeu rattrapé : %v", err)
	}
}

// Les liens de succession et de dérivation survivent au redémarrage.
func TestLinksPersisted(t *testing.T) {
	for name, mk := range stores(t) {
		t.Run(name, func(t *testing.T) {
			st, reopen := mk()
			r1, err := session.New(session.Options{Store: st, Retention: session.Retention{Interval: -1}})
			must(t, err)
			a := adapter{}
			o1, _ := r1.Attach(helloStream("first", ""), a)
			r1.End(o1.Info.ID, a, proto.EndFork)
			h := helloStream("second", "")
			h.Link = &proto.Link{Relation: proto.RelationForks, AgentSessionID: "first"}
			o2, _ := r1.Attach(h, adapter{})
			r1.Close()
			r2 := newReg(t, session.Options{Store: reopen()})
			got, _ := r2.Get(o2.Info.ID)
			if got.Link == nil || got.Link.Relation != proto.RelationForks || got.Link.SessionID != o1.Info.ID {
				t.Fatalf("lien après redémarrage : %+v", got.Link)
			}
			old, _ := r2.Get(o1.Info.ID)
			if old.State != proto.StateEnded || old.EndReason != proto.EndFork {
				t.Fatalf("session d'origine : %+v", old)
			}
		})
	}
}

// Un agent relancé sur une conversation déjà suivie ouvre une session liée
// à la précédente, même sans lien annoncé.
func TestRelaunchedConversationLinked(t *testing.T) {
	r := newReg(t, session.Options{})
	a := adapter{}
	o1, _ := r.Attach(helloStream("conv", ""), a)
	r.End(o1.Info.ID, a, proto.EndClosed)
	o2, err := r.Attach(helloStream("conv", ""), adapter{})
	must(t, err)
	if o2.Resumed || o2.Info.ID == o1.Info.ID {
		t.Fatal("session terminée rouverte")
	}
	if l := o2.Info.Link; l == nil || l.Relation != proto.RelationResumes || l.SessionID != o1.Info.ID {
		t.Fatalf("lien %+v", o2.Info.Link)
	}
}
