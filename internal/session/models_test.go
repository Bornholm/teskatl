package session

import (
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

func modelHello(h *proto.Hello) {
	h.Capabilities = []string{proto.CapModels, proto.CapReasoning, proto.CapImages}
	h.Model = "p/m1"
	h.Reasoning = &proto.Reasoning{Level: "low", Levels: []string{"low", "high"}}
}

func lastSent[T proto.Message](t *testing.T, a *fakeAdapter) T {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		a.mu.Lock()
		for i := len(a.sent) - 1; i >= 0; i-- {
			if m, ok := a.sent[i].(T); ok {
				a.mu.Unlock()
				return m
			}
		}
		a.mu.Unlock()
	}
	t.Fatal("message non transmis")
	panic("")
}

func TestListModels(t *testing.T) {
	r := newRegistry(t, Options{})
	s, a := attach(t, r, "s1", modelHello)
	var list []proto.ModelInfo
	for i := range 551 {
		list = append(list, proto.ModelInfo{ID: "p/m" + strconv.Itoa(i), Name: "Modèle " + strconv.Itoa(i), Provider: "p"})
	}
	list = append(list, proto.ModelInfo{Name: "sans identifiant"})
	// Deux clients en même temps : une seule demande à l'agent.
	var wg sync.WaitGroup
	results := make([]*proto.Models, 2)
	for i, q := range []proto.ListModels{{ID: "a", SessionID: s.ID, Offset: 550}, {ID: "b", SessionID: s.ID, Query: "MODÈLE m1", Limit: 5}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := r.ListModels(q)
			if err != nil {
				t.Error(err)
				return
			}
			results[i] = m
		}()
	}
	req := lastSent[*proto.ListModels](t, a)
	time.Sleep(20 * time.Millisecond)
	must(t, r.Models(s.ID, a, proto.Models{ID: "autre", Models: nil}))
	must(t, r.Models(s.ID, a, proto.Models{ID: req.ID, Models: list}))
	wg.Wait()
	if t.Failed() {
		return
	}
	if m := results[0]; m.ID != "a" || m.Total != 551 || len(m.Models) != 1 || m.Models[0].ID != "p/m550" {
		t.Errorf("page : %+v", m)
	}
	if m := results[1]; m.Total <= 5 || len(m.Models) != 5 || !m.Models[0].Current {
		t.Errorf("recherche : %d, %+v", m.Total, m.Models)
	}
	a.mu.Lock()
	n := 0
	for _, m := range a.sent {
		if _, ok := m.(*proto.ListModels); ok {
			n++
		}
	}
	a.mu.Unlock()
	if n != 1 {
		t.Errorf("%d demandes à l'agent", n)
	}
	// Un adaptateur qui part libère ceux qui attendent.
	errc := make(chan error, 1)
	go func() { _, err := r.ListModels(proto.ListModels{SessionID: s.ID}); errc <- err }()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		r.mu.Lock()
		waiting := r.sessions[s.ID].models != nil
		r.mu.Unlock()
		if waiting {
			break
		}
	}
	r.Detach(s.ID, a)
	select {
	case err := <-errc:
		if codeOf(err, "") != proto.CodeSessionUnavailable {
			t.Errorf("erreur %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("demande jamais libérée")
	}
}

func TestSetModelAndReasoning(t *testing.T) {
	r := newRegistry(t, Options{})
	s, a := attach(t, r, "s1", modelHello)
	if s.Model != "p/m1" || s.Reasoning == nil || s.Reasoning.Level != "low" {
		t.Fatalf("session %+v", s)
	}
	tel := proto.Origin{Kind: proto.OriginClient, Client: "tel"}
	l := collect()
	r.SetModel(proto.SetModel{CommandID: "c1", SessionID: s.ID, Model: "p/m2"}, tel, l.notify)
	if m := lastSent[*proto.SetModel](t, a); m.Model != "p/m2" || m.SessionID != "" || m.Origin.Client != "tel" {
		t.Fatalf("transmis %+v", m)
	}
	// Rien ne change avant l'adaptateur.
	if got, _ := r.Get(s.ID); got.Model != "p/m1" {
		t.Fatalf("modèle %s", got.Model)
	}
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventSessionUpdated, Model: "p/m2", Reasoning: &proto.Reasoning{}, Capabilities: []string{proto.CapModels, proto.CapReasoning}, Origin: &tel}))
	must(t, r.Ack(s.ID, a, proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted}))
	got, _ := r.Get(s.ID)
	if got.Model != "p/m2" || got.Reasoning != nil || got.HasCapability(proto.CapImages) || l.last().Status != proto.AckAccepted {
		t.Fatalf("session %+v", got)
	}
	l = collect()
	r.SetReasoning(proto.SetReasoning{CommandID: "c2", SessionID: s.ID, Level: "high"}, tel, l.notify)
	if l.last().Code != proto.CodeUnknownLevel {
		t.Fatalf("accusé %+v", l.last())
	}
	// Une autre instance avec un autre modèle : le journal le dit.
	attach(t, r, "s2", modelHello)
	recs, _ := r.opts.Store.Read(s.ID, 0, 1000)
	last := recs[len(recs)-1].Event
	if last.Kind != proto.EventSessionUpdated || last.Model != "p/m1" || last.Reasoning == nil || last.Origin.Kind != proto.OriginDaemon || !reflect.DeepEqual(last.Capabilities, []string{proto.CapModels, proto.CapReasoning, proto.CapImages}) {
		t.Errorf("journal : %+v", last)
	}
}

// Une liste en vol échoue aussitôt que l'adaptateur part, est remplacé, que
// la session se termine ou que le démon s'arrête, et son minuteur est arrêté.
func TestModelsCallEndsAtOnce(t *testing.T) {
	for name, c := range map[string]struct {
		end  func(r *Registry, id string, a *fakeAdapter)
		code string
	}{
		"réponse":     {func(r *Registry, id string, a *fakeAdapter) { r.Models(id, a, proto.Models{ID: "models-1"}) }, ""},
		"détachement": {func(r *Registry, id string, a *fakeAdapter) { r.Detach(id, a) }, proto.CodeSessionUnavailable},
		"remplacement": {func(r *Registry, id string, a *fakeAdapter) {
			attach(t, r, "s2", modelHello)
		}, proto.CodeSessionUnavailable},
		"fin":   {func(r *Registry, id string, a *fakeAdapter) { r.End(id, a, proto.EndClosed) }, proto.CodeSessionEnded},
		"arrêt": {func(r *Registry, id string, a *fakeAdapter) { r.Close() }, proto.CodeSessionUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRegistry(t, Options{})
			s, a := attach(t, r, "s1", modelHello)
			errc := make(chan error, 1)
			go func() { _, err := r.ListModels(proto.ListModels{SessionID: s.ID}); errc <- err }()
			lastSent[*proto.ListModels](t, a)
			r.mu.Lock()
			call := r.sessions[s.ID].models
			r.mu.Unlock()
			c.end(r, s.ID, a)
			select {
			case err := <-errc:
				if codeOf(err, "") != c.code {
					t.Errorf("erreur %v, code %q attendu", err, c.code)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("la demande attend encore")
			}
			if call.timer.Stop() {
				t.Error("minuteur encore armé")
			}
		})
	}
}
