package main

import (
	"strings"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

// Après une coupure en plein message, la machine a pu ranger son journal et ne
// renvoie plus les fragments manquants : la fin du message complète ce qui est
// affiché, sans le répéter.
func TestRenderCompletesPartialMessage(t *testing.T) {
	var out strings.Builder
	r := newRenderer(&out, false)
	r.record(proto.Record{Seq: 1, Event: proto.Event{Kind: proto.EventMessageStarted, MessageID: "m", Role: proto.RoleAgent}})
	r.record(proto.Record{Seq: 2, Event: proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Part: proto.PartText, Text: "un deux"}})
	r.record(proto.Record{Seq: 7, Event: proto.Event{Kind: proto.EventMessageEnded, MessageID: "m", Role: proto.RoleAgent, Content: proto.TextContent("un deux trois"), Status: proto.MessageComplete}})
	if got := out.String(); got != "● un deux trois\n" {
		t.Fatalf("%q", got)
	}
}
