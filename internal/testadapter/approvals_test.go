package testadapter

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/proto"
)

// waitPending attend une demande en attente chez l'adaptateur et connue
// du démon, comme la verrait un client.
func waitPending(t *testing.T, env *conformance.Env, a *Adapter) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, _ := env.Registry.Get(a.SessionID)
		if p := a.Pending(); len(p) == 1 && len(info.Approvals) == 1 && info.Approvals[0].ID == p[0] {
			return p[0]
		}
		if time.Now().After(deadline) {
			t.Fatal("aucune demande en attente")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func waitTurnEnd(t *testing.T, env *conformance.Env, id string, n int) []proto.Record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		recs := journal(t, env, id)
		ends := 0
		for _, r := range recs {
			if r.Event.Kind == proto.EventTurnEnded {
				ends++
			}
		}
		if ends >= n {
			return recs
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d fins de tour sur %d", ends, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Une décision au clavier et une décision d'un client arrivent en même
// temps : l'adaptateur n'en applique qu'une, et l'accusé du client dit
// laquelle (F11-12, CA-F11-03). Joué de nombreuses fois.
func TestLocalAndClientDecisionRace(t *testing.T) {
	env := conformance.NewEnv(t)
	a := <-serve(t, env, Config{Cwd: "/w"})
	c := env.Dial(t)
	for i := range 50 {
		acks, err := c.Prompt(proto.Prompt{CommandID: fmt.Sprintf("p%d", i), SessionID: a.SessionID, Content: proto.TextContent("approve")})
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for range acks {
			}
		}()
		id := waitPending(t, env, a)
		var wg sync.WaitGroup
		var local bool
		var ack proto.CommandAck
		wg.Add(2)
		go func() {
			defer wg.Done()
			local = a.DecideLocally(id, false)
		}()
		go func() {
			defer wg.Done()
			ch, err := c.Reply(proto.ApprovalReply{CommandID: fmt.Sprintf("r%d", i), SessionID: a.SessionID, ApprovalID: id, Decision: proto.DecisionAccept})
			if err != nil {
				t.Error(err)
				return
			}
			for x := range ch {
				ack = x
			}
		}()
		wg.Wait()
		recs := waitTurnEnd(t, env, a.SessionID, i+1)
		var res *proto.Resolution
		resolutions := 0
		for _, r := range recs {
			if r.Event.Kind == proto.EventApprovalResolved && r.Event.Approval.ID == id {
				res = r.Event.Approval.Resolution
				resolutions++
			}
		}
		if resolutions != 1 {
			t.Fatalf("essai %d : %d issues", i, resolutions)
		}
		if local != (res.DecidedBy.Kind == proto.DeciderLocalUI) {
			t.Fatalf("essai %d : décision locale %v, issue %+v", i, local, res)
		}
		if (ack.Status == proto.AckAccepted) == local {
			t.Fatalf("essai %d : accusé %+v alors que la décision locale vaut %v", i, ack, local)
		}
		if ack.Resolution == nil || *ack.Resolution != *res {
			t.Fatalf("essai %d : accusé %+v, issue %+v", i, ack, res)
		}
	}
}

// Une demande issue de l'interface locale simulée est retirée chez les
// clients et l'appel refusé.
func TestLocalDenyScenario(t *testing.T) {
	env := conformance.NewEnv(t)
	a := <-serve(t, env, Config{Cwd: "/w"})
	c := env.Dial(t)
	acks, _ := c.Prompt(proto.Prompt{CommandID: "p", SessionID: a.SessionID, Content: proto.TextContent("approve local-deny")})
	go func() {
		for range acks {
		}
	}()
	recs := waitTurnEnd(t, env, a.SessionID, 1)
	var status string
	for _, r := range recs {
		if r.Event.Kind == proto.EventApprovalResolved {
			if d := r.Event.Approval.Resolution.DecidedBy.Kind; d != proto.DeciderLocalUI {
				t.Fatalf("décideur %s", d)
			}
		}
		if r.Event.Kind == proto.EventToolCallEnded && r.Event.ToolCall.Name == "" {
			status = r.Event.ToolCall.Status
		}
	}
	if status != proto.ToolRefused {
		t.Fatalf("appel %q", status)
	}
	if info, _ := env.Registry.Get(a.SessionID); len(info.Approvals) != 0 || info.State != proto.StateIdle {
		t.Fatalf("session %+v", info)
	}
}

// L'adaptateur perdu pendant une demande la garde ; revenu, il reçoit la
// décision d'un client.
func TestApprovalAcrossAdapterReconnect(t *testing.T) {
	env := conformance.NewEnv(t)
	ready := serve(t, env, Config{Cwd: "/w"})
	a := <-ready
	c := env.Dial(t)
	acks, _ := c.Prompt(proto.Prompt{CommandID: "p", SessionID: a.SessionID, Content: proto.TextContent("approve")})
	go func() {
		for range acks {
		}
	}()
	id := waitPending(t, env, a)
	a.Close()
	b := <-ready
	if b.SessionID != a.SessionID {
		t.Fatalf("nouvelle session %s", b.SessionID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		info, _ := env.Registry.Get(a.SessionID)
		if info.State == proto.StateAwaitingApproval {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("état %s", info.State)
		}
		time.Sleep(5 * time.Millisecond)
	}
	ch, err := c.Reply(proto.ApprovalReply{CommandID: "r", SessionID: a.SessionID, ApprovalID: id, Decision: proto.DecisionAccept})
	if err != nil {
		t.Fatal(err)
	}
	var ack proto.CommandAck
	for x := range ch {
		ack = x
	}
	if ack.Status != proto.AckAccepted {
		t.Fatalf("accusé %+v", ack)
	}
	waitTurnEnd(t, env, a.SessionID, 1)
}
