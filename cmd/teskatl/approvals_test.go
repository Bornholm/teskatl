package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

// attachRun est un attach en cours, piloté ligne par ligne.
type attachRun struct {
	in   io.WriteCloser
	mu   sync.Mutex
	out  bytes.Buffer
	done chan int
}

func (s *attachRun) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out.String()
}

// waitFor attend que la sortie contienne want n fois.
func (s *attachRun) waitFor(t *testing.T, want string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for strings.Count(s.text(), want) < n {
		if time.Now().After(deadline) {
			t.Fatalf("%q absent (%d attendus) de\n%s", want, n, s.text())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *attachRun) send(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(s.in, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

// interactive lance attach avec une entrée qu'on écrit au fil du test.
func interactive(t *testing.T, args ...string) *attachRun {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldIn := os.Stdout, os.Stdin
	os.Stdout, os.Stdin = outW, inR
	s := &attachRun{in: inW, done: make(chan int, 1)}
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		buf := make([]byte, 4096)
		for {
			n, err := outR.Read(buf)
			s.mu.Lock()
			s.out.Write(buf[:n])
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() {
		code := run(args)
		outW.Close()
		<-copied
		s.done <- code
	}()
	t.Cleanup(func() {
		inW.Close()
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			t.Error("attach ne rend pas la main")
		}
		os.Stdout, os.Stdin = oldOut, oldIn
		inR.Close()
	})
	return s
}

func serveScripted(t *testing.T, env *conformance.Env) *testadapter.Adapter {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	ready := make(chan *testadapter.Adapter, 4)
	go func() {
		defer close(done)
		testadapter.Serve(ctx, testadapter.Config{Socket: env.Socket, Cwd: "/w"}, func(a *testadapter.Adapter) { ready <- a })
	}()
	t.Cleanup(func() { cancel(); <-done })
	return <-ready
}

// attach affiche une demande, l'accepte ou la refuse, montre l'issue et son
// origine, et interrompt un tour.
func TestAttachApprovalsAndAbort(t *testing.T) {
	env := conformance.NewEnv(t)
	a := serveScripted(t, env)
	s := interactive(t, "attach", "--socket", env.Socket, a.SessionID)
	s.waitFor(t, "Session "+a.SessionID, 1)

	s.send(t, "/accept")
	s.waitFor(t, "aucune demande d'approbation en attente", 1)
	s.send(t, "/abort")
	s.waitFor(t, "aucun tour en cours", 1)

	s.send(t, "approve ceci")
	s.waitFor(t, "approbation requise : write", 1)
	s.waitFor(t, "en attente d'approbation", 1)
	s.send(t, "/accept")
	s.waitFor(t, "décision appliquée : acceptée", 1)
	s.waitFor(t, "acceptée par le client teskatl-cli", 1)
	s.waitFor(t, "fin du tour", 1)

	s.send(t, "approve encore")
	s.waitFor(t, "approbation requise : write", 2)
	s.send(t, "/deny")
	s.waitFor(t, "refusée par le client teskatl-cli", 1)
	s.waitFor(t, "write non exécuté", 1)
	s.waitFor(t, "fin du tour", 2)

	// Une décision prise au clavier de l'agent est visible avec son origine.
	s.send(t, "approve local-deny")
	s.waitFor(t, "refusée par l'interface locale", 1)
	s.waitFor(t, "fin du tour", 3)

	s.send(t, "slow, très lentement")
	s.waitFor(t, "── tour", 4)
	s.send(t, "/abort")
	s.waitFor(t, "interruption appliquée", 1)
	s.waitFor(t, "fin du tour (cancelled)", 1)

	// La session reste utilisable.
	s.send(t, "bonjour")
	s.waitFor(t, "fin du tour", 5)
	if info, _ := env.Registry.Get(a.SessionID); info.State != proto.StateIdle {
		t.Fatalf("état %s", info.State)
	}
}

// Une décision tardive dit qui a tranché.
func TestAttachLateDecision(t *testing.T) {
	env := conformance.NewEnv(t)
	a := serveScripted(t, env)
	s := interactive(t, "attach", "--socket", env.Socket, a.SessionID)
	s.send(t, "approve expire")
	s.waitFor(t, "expirée à l'échéance", 1)
	text := s.text()
	i := strings.Index(text, "approbation requise")
	j := strings.Index(text[i:], "demande ")
	id := strings.Fields(text[i+j+len("demande "):])[0]
	s.send(t, "/accept "+id[:len(id)-2])
	s.waitFor(t, "décision non appliquée : la demande est déjà expirée à l'échéance", 1)
}

func TestApprovalTarget(t *testing.T) {
	s := newApprovalSet([]proto.Approval{{ID: "ap-1a"}, {ID: "ap-1b"}, {ID: "ap-2"}})
	if _, err := s.target(""); err == nil {
		t.Fatal("cible ambiguë acceptée")
	}
	if _, err := s.target("ap-1"); err == nil {
		t.Fatal("préfixe ambigu accepté")
	}
	if id, _ := s.target("ap-2"); id != "ap-2" {
		t.Fatal(id)
	}
	if id, _ := s.target("ap-1b"); id != "ap-1b" {
		t.Fatal(id)
	}
	if id, _ := s.target("zz"); id != "zz" {
		t.Fatal("une référence inconnue part telle quelle")
	}
	s.update(proto.Event{Kind: proto.EventApprovalResolved, Approval: &proto.Approval{ID: "ap-1a"}})
	s.update(proto.Event{Kind: proto.EventApprovalResolved, Approval: &proto.Approval{ID: "ap-1b"}})
	if id, _ := s.target(""); id != "ap-2" {
		t.Fatal(id)
	}
	// Une demande tranchée se désigne encore par un préfixe : le démon
	// répondra avec son issue.
	if id, _ := s.target("ap-1b"[:5]); id != "ap-1b" {
		t.Fatal(id)
	}
}

// Entrée close : attach attend la fin du tour en cours, même quand ce tour
// est bloqué sur une demande d'approbation (aide d'attach), qu'il vienne
// d'attach ou d'un autre client.
func TestAttachClosedInputWaitsForApproval(t *testing.T) {
	env := conformance.NewEnv(t)
	a := serveScripted(t, env)
	c := env.Dial(t)
	if _, err := c.Prompt(proto.Prompt{CommandID: "p1", SessionID: a.SessionID, Content: proto.TextContent("approve ceci")}); err != nil {
		t.Fatal(err)
	}
	var id string
	deadline := time.Now().Add(5 * time.Second)
	for id == "" {
		if info, _ := env.Registry.Get(a.SessionID); len(info.Approvals) == 1 {
			id = info.Approvals[0].ID
		}
		if time.Now().After(deadline) {
			t.Fatal("aucune demande en attente")
		}
		time.Sleep(5 * time.Millisecond)
	}
	type result struct {
		out  string
		code int
	}
	done := make(chan result, 1)
	go func() {
		out, code := capture(t, "", "attach", "--socket", env.Socket, a.SessionID)
		done <- result{out, code}
	}()
	select {
	case r := <-done:
		t.Fatalf("attach a quitté pendant le tour en attente d'approbation :\n%s", r.out)
	case <-time.After(300 * time.Millisecond):
	}
	acks, err := c.Reply(proto.ApprovalReply{CommandID: "r1", SessionID: a.SessionID, ApprovalID: id, Decision: proto.DecisionAccept})
	if err != nil {
		t.Fatal(err)
	}
	for range acks {
	}
	select {
	case r := <-done:
		if r.code != exitOK || !strings.Contains(r.out, "fin du tour") {
			t.Fatalf("code %d, sortie :\n%s", r.code, r.out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("attach ne quitte pas après la fin du tour")
	}
}

// Après une reconnexion, une demande tranchée avant la coupure se désigne
// encore par un préfixe.
func TestApprovalTargetSurvivesResubscribe(t *testing.T) {
	s := newApprovalSet([]proto.Approval{{ID: "ap-1a"}, {ID: "ap-2"}})
	s.update(proto.Event{Kind: proto.EventApprovalResolved, Approval: &proto.Approval{ID: "ap-1a"}})
	s = s.resubscribed([]proto.Approval{{ID: "ap-2"}, {ID: "ap-3"}})
	if id, _ := s.target("ap-1"); id != "ap-1a" {
		t.Fatalf("préfixe d'une demande tranchée avant la coupure : %s", id)
	}
	if id, _ := s.target("ap-3"); id != "ap-3" {
		t.Fatal(id)
	}
	if _, err := s.target(""); err == nil {
		t.Fatal("deux demandes en attente : cible ambiguë")
	}
}
