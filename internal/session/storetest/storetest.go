// Package storetest vérifie qu'un session.Store respecte son contrat. Chaque
// implémentation passe la même suite.
package storetest

import (
	"errors"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/journal/journaltest"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// Factory ouvre un stockage vide. Reopen, s'il est fourni, ferme le stockage
// et le rouvre sur les mêmes données, pour vérifier la persistance.
type Factory struct {
	New    func(t *testing.T) session.Store
	Reopen func(t *testing.T, s session.Store) session.Store
}

var t0 = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func info(id string) proto.SessionInfo {
	return proto.SessionInfo{ID: id, Agent: proto.Agent{Name: "a"}, Cwd: "/w", AgentSessionID: "x-" + id, State: proto.StateIdle, StartedAt: t0, LastActivity: t0}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func appendN(t *testing.T, s session.Store, id string, n int) []proto.Record {
	t.Helper()
	var out []proto.Record
	for i := 0; i < n; i++ {
		rec, err := s.Append(id, t0.Add(time.Duration(i)*time.Second), proto.Event{Kind: proto.EventMessageDelta, Text: "x"}, nil)
		must(t, err)
		out = append(out, rec)
	}
	return out
}

func bounds(t *testing.T, s session.Store, id string) (uint64, uint64) {
	t.Helper()
	f, l, err := s.Bounds(id)
	must(t, err)
	return f, l
}

// Run exécute la suite.
func Run(t *testing.T, f Factory) {
	t.Run("numbering", func(t *testing.T) {
		s := f.New(t)
		if _, err := s.Append("nope", t0, proto.Event{Kind: "x"}, nil); !errors.Is(err, session.ErrNoSession) {
			t.Fatalf("session absente : %v", err)
		}
		must(t, s.SaveSession(info("s1")))
		if a, b := bounds(t, s, "s1"); a != 0 || b != 0 {
			t.Fatalf("journal vide : %d %d", a, b)
		}
		recs := appendN(t, s, "s1", 5)
		for i, r := range recs {
			if r.Seq != uint64(i+1) || r.SessionID != "s1" {
				t.Fatalf("numéro %d à la position %d", r.Seq, i)
			}
		}
		got, err := s.Read("s1", 2, 2)
		must(t, err)
		if len(got) != 2 || got[0].Seq != 3 || got[1].Seq != 4 {
			t.Fatalf("lecture %+v", got)
		}
		if got, _ := s.Read("s1", 5, 0); len(got) != 0 {
			t.Fatalf("lecture après la fin : %+v", got)
		}
		if got, _ := s.Read("s1", ^uint64(0), 0); len(got) != 0 {
			t.Fatalf("lecture au-delà : %+v", got)
		}
	})

	t.Run("trim_keeps_numbering", func(t *testing.T) {
		s := f.New(t)
		must(t, s.SaveSession(info("s1")))
		appendN(t, s, "s1", 4)
		size, err := s.Size("s1")
		must(t, err)
		if size <= 0 {
			t.Fatalf("taille %d", size)
		}
		must(t, s.Trim("s1", 3))
		if a, b := bounds(t, s, "s1"); a != 3 || b != 4 {
			t.Fatalf("bornes après purge : %d %d", a, b)
		}
		after, _ := s.Size("s1")
		if after >= size || after <= 0 {
			t.Fatalf("taille après purge : %d (avant %d)", after, size)
		}
		got, _ := s.Read("s1", 0, 0)
		if len(got) != 2 || got[0].Seq != 3 {
			t.Fatalf("lecture après purge : %+v", got)
		}
		// Journal vidé : la numérotation continue (F12-04).
		must(t, s.Trim("s1", 100))
		if a, b := bounds(t, s, "s1"); a != 5 || b != 4 {
			t.Fatalf("bornes d'un journal vidé : %d %d", a, b)
		}
		if sz, _ := s.Size("s1"); sz != 0 {
			t.Fatalf("taille d'un journal vidé : %d", sz)
		}
		rec, err := s.Append("s1", t0, proto.Event{Kind: "x"}, nil)
		must(t, err)
		if rec.Seq != 5 {
			t.Fatalf("numéro après purge totale : %d", rec.Seq)
		}
		if f.Reopen != nil {
			s = f.Reopen(t, s)
			rec, err := s.Append("s1", t0, proto.Event{Kind: "x"}, nil)
			must(t, err)
			if rec.Seq != 6 {
				t.Fatalf("numéro après réouverture : %d", rec.Seq)
			}
		}
	})

	t.Run("keys_and_source", func(t *testing.T) {
		s := f.New(t)
		must(t, s.SaveSession(info("s1")))
		_, err := s.Append("s1", t0, proto.Event{Kind: proto.EventMessageStarted, Key: "k1"}, &session.Source{Stream: "st", Seq: 7})
		must(t, err)
		started := session.EventKey{Kind: proto.EventMessageStarted, Key: "k1"}
		ended := session.EventKey{Kind: proto.EventMessageEnded, Key: "k1"}
		other := session.EventKey{Kind: proto.EventMessageStarted, Key: "k2"}
		got, err := s.HasKeys("s1", []session.EventKey{started, ended, other})
		must(t, err)
		if len(got) != 3 || !got[0] || got[1] || got[2] {
			t.Fatalf("HasKeys : %v, attendu [true false false]", got)
		}
		must(t, s.Trim("s1", 10))
		if got, _ := s.HasKeys("s1", []session.EventKey{started}); !got[0] {
			t.Fatal("clé oubliée après purge")
		}
		if got, err := s.HasKeys("s1", nil); err != nil || len(got) != 0 {
			t.Fatalf("HasKeys vide : %v %v", got, err)
		}
		if f.Reopen != nil {
			s = f.Reopen(t, s)
		}
		list, err := s.LoadSessions()
		must(t, err)
		if len(list) != 1 || list[0].Source != (session.Source{Stream: "st", Seq: 7}) {
			t.Fatalf("flux rechargé : %+v", list)
		}
		must(t, s.SetSource("s1", session.Source{Stream: "st2", Seq: 1}))
		list, _ = s.LoadSessions()
		if list[0].Source != (session.Source{Stream: "st2", Seq: 1}) {
			t.Fatalf("flux après SetSource : %+v", list[0].Source)
		}
	})

	t.Run("prune_keys", func(t *testing.T) {
		s := f.New(t)
		must(t, s.SaveSession(info("s1")))
		key := func(i int) session.EventKey {
			return session.EventKey{Kind: proto.EventMessageStarted, Key: string(rune('a' + i))}
		}
		for i := 0; i < 6; i++ {
			_, err := s.Append("s1", t0, proto.Event{Kind: proto.EventMessageStarted, Key: key(i).Key}, nil)
			must(t, err)
		}
		// La clé 0 revient plus tard : elle devient récente.
		_, err := s.Append("s1", t0, proto.Event{Kind: proto.EventMessageStarted, Key: key(0).Key}, nil)
		must(t, err)
		// Seules les clés d'événements purgés (numéro < 5) peuvent partir.
		n, err := s.PruneKeys("s1", 2, 5)
		must(t, err)
		if n != 3 {
			t.Fatalf("%d clés oubliées, 3 attendues", n)
		}
		if f.Reopen != nil {
			s = f.Reopen(t, s)
		}
		all := []session.EventKey{key(0), key(1), key(2), key(3), key(4), key(5)}
		got, err := s.HasKeys("s1", all)
		must(t, err)
		want := []bool{true, false, false, false, true, true}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("clés après oubli : %v, attendu %v", got, want)
			}
		}
		if n, _ := s.PruneKeys("s1", 10, 100); n != 0 {
			t.Fatalf("oubli sous la borne : %d", n)
		}
	})

	t.Run("read_sized", func(t *testing.T) {
		s := f.New(t)
		must(t, s.SaveSession(info("s1")))
		appendN(t, s, "s1", 5)
		size, err := s.Size("s1")
		must(t, err)
		recs, err := s.ReadSized("s1", 0, 0)
		must(t, err)
		var sum int64
		for i, r := range recs {
			if r.Seq != uint64(i+1) || r.Size <= 0 {
				t.Fatalf("événement %d : %+v", i, r)
			}
			sum += r.Size
		}
		if sum != size {
			t.Fatalf("somme des tailles %d, taille du journal %d", sum, size)
		}
		if recs, _ := s.ReadSized("s1", 3, 1); len(recs) != 1 || recs[0].Seq != 4 {
			t.Fatalf("ReadSized paginé : %+v", recs)
		}
	})

	t.Run("pack", func(t *testing.T) {
		s := f.New(t)
		must(t, s.SaveSession(info("s1")))
		var full []proto.Record
		publish := func(events []proto.Event) {
			for i, ev := range events {
				rec, err := s.Append("s1", t0.Add(time.Duration(i)*time.Second), ev, nil)
				must(t, err)
				full = append(full, rec)
			}
		}
		fold := func(recs []proto.Record) string {
			var events []proto.Event
			for _, r := range recs {
				events = append(events, r.Event)
			}
			return journaltest.Fold(events)
		}
		check := func(step string) {
			t.Helper()
			got, err := s.ReadSized("s1", 0, 0)
			must(t, err)
			var recs []proto.Record
			var sum int64
			for _, r := range got {
				recs = append(recs, r.Record)
				sum += r.Size
			}
			if err := journaltest.Same(full, recs); err != nil {
				t.Fatalf("%s : %v", step, err)
			}
			if fold(recs) != fold(full) {
				t.Fatalf("%s : repli différent", step)
			}
			if size, _ := s.Size("s1"); size != sum {
				t.Fatalf("%s : taille %d, somme des événements %d", step, size, sum)
			}
			if a, b := bounds(t, s, "s1"); a != full[0].Seq || b != full[len(full)-1].Seq {
				t.Fatalf("%s : bornes %d %d", step, a, b)
			}
		}
		for i := range uint64(4) {
			publish(journaltest.Hard(3, i))
			before, _ := s.Size("s1")
			n, err := s.Pack("s1")
			must(t, err)
			if after, _ := s.Size("s1"); n == 0 || after >= before {
				t.Fatalf("rien de retiré : %d événements, %d octets puis %d", n, before, after)
			}
			check("rangé")
			if f.Reopen != nil {
				s = f.Reopen(t, s)
				check("rouvert")
			}
		}
		if n, err := s.Pack("s1"); n != 0 || err != nil {
			t.Fatalf("second rangement : %d %v", n, err)
		}
		// Un curseur au milieu d'un trou reprend à l'événement suivant.
		all, err := s.Read("s1", 0, 0)
		must(t, err)
		for i := 1; i < len(all); i++ {
			for after := all[i-1].Seq; after < all[i].Seq; after++ {
				got, err := s.Read("s1", after, 1)
				must(t, err)
				if len(got) != 1 || got[0].Seq != all[i].Seq {
					t.Fatalf("après %d : %+v", after, got)
				}
			}
		}
		// Les clés des événements retirés ou rangés restent connues.
		for _, r := range full {
			if r.Event.Key == "" {
				continue
			}
			if known, _ := s.HasKeys("s1", []session.EventKey{{Kind: r.Event.Kind, Key: r.Event.Key}}); !known[0] {
				t.Fatalf("clé de l'événement %d oubliée", r.Seq)
			}
		}
		// La coupe passe au milieu de ce qui est rangé.
		cut := all[len(all)/2].Seq
		must(t, s.Trim("s1", cut))
		full = full[cut-full[0].Seq:]
		if a, _ := bounds(t, s, "s1"); a != cut {
			t.Fatalf("premier numéro %d après la coupe à %d", a, cut)
		}
		got, err := s.Read("s1", 0, 0)
		must(t, err)
		if len(got) != len(all)-len(all)/2 || got[0].Seq != cut {
			t.Fatalf("après la coupe : %d événements à partir de %d", len(got), got[0].Seq)
		}
	})

	t.Run("sessions_and_commands", func(t *testing.T) {
		s := f.New(t)
		i1 := info("s1")
		i1.Link = &proto.Link{Relation: proto.RelationForks, AgentSessionID: "p", SessionID: "s0"}
		must(t, s.SaveSession(i1))
		must(t, s.SaveSession(info("s2")))
		appendN(t, s, "s1", 3)
		for _, id := range []string{"c3", "c1", "c2"} {
			must(t, s.SaveCommand("s1", proto.CommandAck{CommandID: id, SessionID: "s1", Status: proto.AckReceived}))
		}
		must(t, s.SaveCommand("s1", proto.CommandAck{CommandID: "c1", SessionID: "s1", Status: proto.AckAccepted}))
		must(t, s.DeleteCommands("s1", []string{"c2"}))
		if f.Reopen != nil {
			s = f.Reopen(t, s)
		}
		list, err := s.LoadSessions()
		must(t, err)
		if len(list) != 2 {
			t.Fatalf("%d sessions", len(list))
		}
		for _, st := range list {
			if st.Info.ID != "s1" {
				continue
			}
			if st.Info.Link == nil || *st.Info.Link != *i1.Link {
				t.Errorf("lien perdu : %+v", st.Info.Link)
			}
			if st.Info.FirstSeq != 1 || st.Info.LastSeq != 3 {
				t.Errorf("bornes %d %d", st.Info.FirstSeq, st.Info.LastSeq)
			}
			if !st.Info.LastActivity.Equal(t0.Add(2 * time.Second)) {
				t.Errorf("dernière activité %v", st.Info.LastActivity)
			}
			if len(st.Commands) != 2 || st.Commands[0].CommandID != "c3" || st.Commands[1].CommandID != "c1" || st.Commands[1].Status != proto.AckAccepted {
				t.Errorf("commandes %+v", st.Commands)
			}
		}
		must(t, s.DeleteSession("s1"))
		list, _ = s.LoadSessions()
		if len(list) != 1 || list[0].Info.ID != "s2" {
			t.Fatalf("après effacement : %+v", list)
		}
		if _, _, err := s.Bounds("s1"); !errors.Is(err, session.ErrNoSession) {
			t.Fatalf("session effacée : %v", err)
		}
	})
}
