package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

func userMessage(cmd, text string) proto.Event {
	ev := proto.Event{Kind: proto.EventMessageStarted, Role: proto.RoleUser, Content: proto.TextContent(text)}
	if cmd != "" {
		ev.Origin = &proto.Origin{Kind: proto.OriginClient, CommandID: cmd}
	}
	return ev
}

// Le message d'une instruction peut précéder son accusé « accepted » :
// attach doit quand même quitter à la fin du tour.
func TestTrackerMessageBeforeAck(t *testing.T) {
	for _, cmd := range []string{"c1", ""} {
		var tr commandTracker
		tr.sent("c1", "bonjour")
		tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckReceived})
		tr.event(userMessage(cmd, "bonjour"))
		tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted})
		if tr.settled() {
			t.Fatalf("%q : réglé avant la fin du tour", cmd)
		}
		tr.event(proto.Event{Kind: proto.EventTurnEnded})
		if !tr.settled() {
			t.Fatalf("%q : attach ne quitterait jamais : %+v", cmd, tr)
		}
	}
}

func TestTrackerAckBeforeMessage(t *testing.T) {
	var tr commandTracker
	tr.sent("c1", "x")
	tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted})
	if tr.settled() {
		t.Fatal("réglé avant le message")
	}
	tr.event(userMessage("c1", "x"))
	tr.event(proto.Event{Kind: proto.EventTurnEnded})
	if !tr.settled() {
		t.Fatal("non réglé après le tour")
	}
}

func TestTrackerRejected(t *testing.T) {
	var tr commandTracker
	tr.sent("c1", "x")
	tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckRejected})
	if !tr.settled() {
		t.Fatal("rejet non réglé")
	}
}

// Un message de même texte venu d'ailleurs (interface locale, autre client)
// n'est pas attribué à une commande encore sans accusé.
func TestTrackerTextMatchIgnoresForeignMessages(t *testing.T) {
	for _, origin := range []*proto.Origin{
		{Kind: proto.OriginLocalUI},
		{Kind: proto.OriginClient, Client: "autre"},
	} {
		var tr commandTracker
		tr.sent("c1", "bonjour")
		tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckReceived})
		ev := userMessage("", "bonjour")
		ev.Origin = origin
		tr.event(ev)
		if tr.seen["c1"] || tr.inTurn {
			t.Fatalf("%+v : message étranger attribué à la commande en attente", origin)
		}
		// La commande rejetée ensuite est réglée : attach peut quitter.
		tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckRejected})
		if !tr.settled() {
			t.Fatalf("%+v : non réglé après le rejet", origin)
		}
	}
	// Une commande acceptée peut recevoir un message client sans
	// identifiant, mais jamais un message de l'interface locale.
	var tr commandTracker
	tr.sent("c1", "x")
	tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted})
	local := userMessage("", "x")
	local.Origin = &proto.Origin{Kind: proto.OriginLocalUI}
	tr.event(local)
	if tr.inTurn {
		t.Fatal("message de l'interface locale attribué à la commande acceptée")
	}
	client := userMessage("", "x")
	client.Origin = &proto.Origin{Kind: proto.OriginClient}
	tr.event(client)
	tr.event(proto.Event{Kind: proto.EventTurnEnded})
	if !tr.settled() {
		t.Fatal("commande acceptée non réglée après son tour")
	}
}

// Le rappel de reprise ne s'écrit que sur un terminal : une sortie
// redirigée n'en reçoit pas.
func TestAttachNoReminderWithoutTerminal(t *testing.T) {
	env := conformance.NewEnv(t)
	a, err := testadapter.Connect(context.Background(), testadapter.Config{Socket: env.Socket, Cwd: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	_, code := capture(t, "", "attach", "--socket", env.Socket, a.SessionID)
	os.Stderr = old
	w.Close()
	b, _ := io.ReadAll(r)
	if code != exitOK {
		t.Fatalf("attach : %d", code)
	}
	if strings.Contains(string(b), "Pour reprendre") {
		t.Fatalf("rappel écrit sur une sortie d'erreur redirigée : %q", b)
	}
}
