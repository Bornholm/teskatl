package local_test

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/proto"
)

// rawAdapter ouvre une session par une connexion brute et rend son écrivain.
func rawAdapter(t *testing.T, socket string) (string, *proto.Writer) {
	t.Helper()
	nc, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	w := proto.NewWriter(nc)
	w.Write(&proto.Hello{Versions: []int{1}, Agent: proto.Agent{Name: "a", Version: "1"}, Cwd: "/w", AgentSessionID: "raw"})
	m, err := proto.NewReader(nc).Read()
	if err != nil {
		t.Fatal(err)
	}
	return m.(*proto.Welcome).SessionID, w
}

// Un abonné qui ne lit plus ne fige ni le client ni sa fermeture.
func TestClientUnreadSubscriptionDoesNotBlock(t *testing.T) {
	env := conformance.NewEnv(t)
	id, w := rawAdapter(t, env.Socket)
	c, err := local.Dial(ctx(t), env.Socket, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	sub, err := c.Subscribe(ctx(t), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5000; i++ {
		w.Write(&proto.EventMsg{Event: proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: "x"}})
	}
	// Le client répond toujours.
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	deadline := time.Now().Add(3 * time.Second)
	for {
		info, err := c.Sessions(sctx)
		if err != nil {
			t.Fatalf("client figé : %v", err)
		}
		if info[0].LastSeq > 5000 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("événements non journalisés")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// L'abonnement trop lent est coupé, avec une cause.
	n := 0
	for range sub.Records() {
		n++
	}
	var re *local.RemoteError
	if !errors.As(sub.Err(), &re) || re.Code != proto.CodeLagging {
		t.Fatalf("cause %v après %d événements", sub.Err(), n)
	}
	done := make(chan struct{})
	go func() { c.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close ne rend pas la main")
	}
}

// Close rend la main même si un abonnement n'est jamais lu.
func TestClientCloseWithFullSubscription(t *testing.T) {
	env := conformance.NewEnv(t)
	id, w := rawAdapter(t, env.Socket)
	c, err := local.Dial(ctx(t), env.Socket, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Subscribe(ctx(t), id, 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600; i++ {
		w.Write(&proto.EventMsg{Event: proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: "x"}})
	}
	time.Sleep(200 * time.Millisecond)
	done := make(chan struct{})
	go func() { c.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close ne rend pas la main")
	}
}

// Deux instructions de même identifiant sur un client : la seconde est
// refusée tant que la première attend, au lieu d'écraser son canal.
func TestClientDuplicatePendingPrompt(t *testing.T) {
	env := conformance.NewEnv(t)
	id, _ := rawAdapter(t, env.Socket)
	c := env.Dial(t)
	p := proto.Prompt{CommandID: "same", SessionID: id, Content: proto.TextContent("x")}
	first, err := c.Prompt(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Prompt(p); err == nil {
		t.Fatal("seconde instruction de même identifiant acceptée")
	}
	if ack := <-first; ack.Status != proto.AckReceived {
		t.Fatalf("accusé %+v", ack)
	}
}
