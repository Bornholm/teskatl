package main

import (
	"testing"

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
