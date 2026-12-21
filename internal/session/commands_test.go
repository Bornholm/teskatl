package session

import (
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// waitAcks attend que le journal d'accusés atteigne n entrées.
func waitAcks(t *testing.T, l *ackLog, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(l.statuses()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("accusés %v, %d attendus", l.statuses(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func submit(r *Registry, sessionID, cmd string) *ackLog {
	l := collect()
	r.Submit(proto.Prompt{CommandID: cmd, SessionID: sessionID, Content: proto.TextContent("x")}, proto.Origin{}, l.notify)
	return l
}

// Une commande reçue dont l'adaptateur disparaît reçoit un accusé final.
func TestDetachRejectsPendingCommands(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	l := submit(r, s.ID, "c1")
	r.Detach(s.ID, a)
	if got := l.statuses(); !equal(got, []string{"received", "rejected"}) {
		t.Fatalf("accusés %v", got)
	}
	if l.last().Code != proto.CodeSessionUnavailable {
		t.Fatalf("code %s", l.last().Code)
	}
}

func TestEndRejectsPendingCommands(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	l := submit(r, s.ID, "c1")
	r.End(s.ID, a, proto.EndClosed)
	if got := l.statuses(); !equal(got, []string{"received", "rejected"}) || l.last().Code != proto.CodeSessionEnded {
		t.Fatalf("accusés %v %s", got, l.last().Code)
	}
}

// Un nouvel adaptateur qui prend la session ne connaît pas les commandes
// transmises à l'ancien : elles sont closes.
func TestReplacedAdapterRejectsPendingCommands(t *testing.T) {
	r := newRegistry(t, Options{})
	s, _, _ := r.Open(hello("x"), &fakeAdapter{})
	l := submit(r, s.ID, "c1")
	r.Open(hello("x"), &fakeAdapter{})
	if got := l.statuses(); !equal(got, []string{"received", "rejected"}) || l.last().Code != proto.CodeSessionUnavailable {
		t.Fatalf("accusés %v %s", got, l.last().Code)
	}
}

// Un adaptateur qui n'acquitte jamais ne laisse pas le client attendre sans fin.
func TestCommandTimeout(t *testing.T) {
	r := newRegistry(t, Options{CommandTimeout: 20 * time.Millisecond})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	l := submit(r, s.ID, "c1")
	waitAcks(t, l, 2)
	if last := l.last(); last.Status != proto.AckRejected || last.Code != proto.CodeCommandTimeout {
		t.Fatalf("accusé %+v", last)
	}
	// Un accusé tardif ne change plus rien.
	must(t, r.Ack(s.ID, a, proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted}))
	time.Sleep(10 * time.Millisecond)
	if n := len(l.statuses()); n != 2 {
		t.Fatalf("%d accusés", n)
	}
}

// L'éviction ne touche jamais une commande en attente, et un identifiant
// finalisé reste idempotent après éviction.
func TestEvictionKeepsPendingAndIdempotence(t *testing.T) {
	r := newRegistry(t, Options{MaxCommands: 2})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	pending := submit(r, s.ID, "c1")
	for _, id := range []string{"c2", "c3", "c4"} {
		submit(r, s.ID, id)
		must(t, r.Ack(s.ID, a, proto.CommandAck{CommandID: id, Status: proto.AckAccepted}))
	}
	must(t, r.Ack(s.ID, a, proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted}))
	if got := pending.statuses(); !equal(got, []string{"received", "accepted"}) {
		t.Fatalf("commande en attente évincée : %v", got)
	}
	sent := len(a.prompts())
	again := submit(r, s.ID, "c2")
	if got := again.statuses(); !equal(got, []string{"accepted"}) {
		t.Fatalf("doublon après éviction : %v", got)
	}
	if len(a.prompts()) != sent {
		t.Fatal("commande finalisée réappliquée après éviction")
	}
}

// Un doublon soumis pendant que l'adaptateur acquitte reçoit ses accusés
// dans l'ordre : reçue, puis finale.
func TestDuplicateAckOrder(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	submit(r, s.ID, "c1")

	var mu sync.Mutex
	var order []string
	entered := make(chan struct{})
	release := make(chan struct{})
	first := true
	notify := func(ack proto.CommandAck) {
		mu.Lock()
		block := first
		first = false
		mu.Unlock()
		if block {
			close(entered)
			<-release
		}
		mu.Lock()
		order = append(order, ack.Status)
		mu.Unlock()
	}
	done := make(chan struct{})
	go func() {
		r.Submit(proto.Prompt{CommandID: "c1", SessionID: s.ID, Content: proto.TextContent("x")}, proto.Origin{}, notify)
		close(done)
	}()
	<-entered
	acked := make(chan struct{})
	go func() {
		r.Ack(s.ID, a, proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted})
		close(acked)
	}()
	time.Sleep(30 * time.Millisecond)
	close(release)
	<-done
	<-acked
	deadline := time.Now().Add(time.Second)
	for {
		mu.Lock()
		got := append([]string(nil), order...)
		mu.Unlock()
		if len(got) == 2 {
			if !equal(got, []string{"received", "accepted"}) {
				t.Fatalf("ordre %v", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("accusés %v", got)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
