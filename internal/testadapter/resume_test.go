package testadapter

import (
	"context"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/proto"
)

func serve(t *testing.T, env *conformance.Env, cfg Config) <-chan *Adapter {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan *Adapter, 16)
	done := make(chan struct{})
	cfg.Socket = env.Socket
	go func() {
		defer close(done)
		Serve(ctx, cfg, func(a *Adapter) { ready <- a })
	}()
	t.Cleanup(func() { cancel(); <-done })
	return ready
}

func journal(t *testing.T, env *conformance.Env, id string) []proto.Record {
	t.Helper()
	sub, err := env.Registry.Subscribe(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Registry.Unsubscribe(sub)
	recs, err := sub.Backlog()
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func texts(recs []proto.Record) []string {
	var out []string
	for _, r := range recs {
		if r.Event.Kind == proto.EventMessageDelta {
			out = append(out, r.Event.Text)
		}
	}
	return out
}

// Des événements émis pendant que le démon est arrêté sont remis à la
// reconnexion, dans l'ordre, sans doublon (ERR-01).
func TestEventsKeptWhileDaemonDown(t *testing.T) {
	env := conformance.NewEnv(t)
	ready := serve(t, env, Config{Cwd: "/w"})
	a := <-ready
	id := a.SessionID
	a.Emit(proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: "1"})
	env.Stop()
	for _, s := range []string{"2", "3", "4"} {
		a.Emit(proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: s})
	}
	env.Start(t)
	b := <-ready
	// Received peut valoir 0 : le premier événement a pu partir sans être
	// journalisé avant l'arrêt ; il est alors renvoyé.
	if b.SessionID != id || !b.Resumed {
		t.Fatalf("reconnexion : %+v", b)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		got := texts(journal(t, env, id))
		if len(got) == 4 {
			if got[0] != "1" || got[1] != "2" || got[2] != "3" || got[3] != "4" {
				t.Fatalf("fragments %v", got)
			}
			break
		}
		if len(got) > 4 || time.Now().After(deadline) {
			t.Fatalf("fragments %v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Au-delà de sa réserve, l'adaptateur signale une lacune avec le nombre
// d'événements perdus, puis remet ce qu'il a gardé.
func TestGapBeyondReserve(t *testing.T) {
	env := conformance.NewEnv(t)
	ready := serve(t, env, Config{Cwd: "/w", Buffer: 3})
	a := <-ready
	id := a.SessionID
	env.Stop()
	for i := 1; i <= 10; i++ {
		a.Emit(proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: string(rune('a' + i - 1))})
	}
	env.Start(t)
	<-ready
	deadline := time.Now().Add(3 * time.Second)
	for {
		recs := journal(t, env, id)
		var gap *proto.Event
		for i := range recs {
			if recs[i].Event.Kind == proto.EventHistoryGap {
				gap = &recs[i].Event
			}
		}
		got := texts(recs)
		if gap != nil && len(got) == 3 {
			if gap.Missing != 7 || got[0] != "h" || got[2] != "j" {
				t.Fatalf("lacune %+v, fragments %v", gap, got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("lacune %+v, fragments %v", gap, got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Un adaptateur sans flux numéroté envoie aussi son historique, que le
// démon ne duplique pas quand il se reconnecte.
func TestHistoryWithoutStream(t *testing.T) {
	env := conformance.NewEnv(t)
	hist := []proto.Event{
		{Kind: proto.EventMessageStarted, MessageID: "h1", Role: proto.RoleUser, Content: proto.TextContent("avant"), Key: "k1"},
		{Kind: proto.EventMessageEnded, MessageID: "h1", Role: proto.RoleUser, Content: proto.TextContent("avant"), Key: "k1"},
	}
	cfg := Config{Socket: env.Socket, Cwd: "/w", AgentSessionID: "conv", History: hist}
	for i := 0; i < 2; i++ {
		a, err := Connect(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		// Un message quelconque : quand il est journalisé, l'historique
		// envoyé avant lui l'est aussi.
		a.Emit(proto.Event{Kind: proto.EventSessionUpdated, Title: "x"})
		deadline := time.Now().Add(2 * time.Second)
		for {
			recs := journal(t, env, a.SessionID)
			if recs[len(recs)-1].Event.Kind == proto.EventSessionUpdated {
				n := 0
				for _, r := range recs {
					if r.Event.Key == "k1" {
						n++
					}
				}
				if n != 2 {
					t.Fatalf("connexion %d : %d événements d'historique, 2 attendus", i, n)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("journal incomplet")
			}
			time.Sleep(10 * time.Millisecond)
		}
		a.Close()
	}
}

// Le démon refuse un événement d'historique sans clé, et la suite de
// conformance le voit (Env.Refused) : c'est ce qu'elle contrôle chez un
// adaptateur qui déclare l'historique.
func TestKeylessHistoryRefused(t *testing.T) {
	env := conformance.NewEnv(t)
	hist := []proto.Event{
		{Kind: proto.EventMessageStarted, MessageID: "h1", Role: proto.RoleUser, Content: proto.TextContent("avant"), Key: "k1"},
		{Kind: proto.EventMessageEnded, MessageID: "h1", Role: proto.RoleUser, Content: proto.TextContent("avant")},
	}
	a, err := Connect(context.Background(), Config{Socket: env.Socket, Cwd: "/w", History: hist})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	deadline := time.Now().Add(3 * time.Second)
	for len(env.Refused("history")) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("refus non vu par la suite")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, rec := range journal(t, env, a.SessionID) {
		if rec.Event.MessageID == "h1" && rec.Event.Key == "" {
			t.Fatal("événement d'historique sans clé journalisé")
		}
	}
}
