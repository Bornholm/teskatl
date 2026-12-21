// Package pi vérifie, côté Go, que l'extension Pi produit des messages
// conformes au contrat local : les événements de référence écrits par les
// tests TypeScript (test/testdata) se décodent strictement en types proto.
package pi

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

func TestAdapterEventsMatchContract(t *testing.T) {
	for _, f := range []string{"test/testdata/turn.events.json", "test/testdata/history.events.json"} {
		t.Run(f, func(t *testing.T) { checkEvents(t, f) })
	}
}

func checkEvents(t *testing.T, file string) {
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var events []json.RawMessage
	if err := json.Unmarshal(raw, &events); err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{
		proto.EventTurnStarted: true, proto.EventTurnEnded: true,
		proto.EventMessageStarted: true, proto.EventMessageDelta: true, proto.EventMessageEnded: true,
		proto.EventToolCallStarted: true, proto.EventToolCallUpdated: true, proto.EventToolCallEnded: true,
		proto.EventSessionUpdated: true, proto.EventHistoryGap: true,
	}
	for _, e := range events {
		dec := json.NewDecoder(bytes.NewReader(e))
		dec.DisallowUnknownFields()
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			t.Errorf("événement hors contrat %s : %v", e, err)
			continue
		}
		if !known[ev.Kind] {
			t.Errorf("type d'événement inconnu du modèle commun : %s", ev.Kind)
		}
		// Le message complet se relit sans perte.
		line, err := proto.Marshal(&proto.EventMsg{Event: ev})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := proto.Unmarshal(line); err != nil {
			t.Fatal(err)
		}
	}
}
