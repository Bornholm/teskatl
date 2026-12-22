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

// Les messages d'approbation de l'extension se décodent strictement en
// messages du contrat.
func TestAdapterApprovalMessagesMatchContract(t *testing.T) {
	for _, f := range []string{"test/testdata/approvals.messages.json", "test/testdata/files.messages.json"} {
		t.Run(f, func(t *testing.T) { checkMessages(t, f) })
	}
}

func checkMessages(t *testing.T, file string) {
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var msgs []json.RawMessage
	if err := json.Unmarshal(raw, &msgs); err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		var head struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(m, &head)
		var target proto.Message
		switch head.Type {
		case proto.TypeApprovalRequest:
			target = &proto.ApprovalRequest{}
		case proto.TypeApprovalResult:
			target = &proto.ApprovalResult{}
		case proto.TypeCommandAck:
			target = &proto.CommandAck{}
		case proto.TypeFileOffer:
			target = &proto.FileOffer{}
		case proto.TypeEvent:
			target = &proto.EventMsg{}
		default:
			t.Errorf("type inattendu : %s", head.Type)
			continue
		}
		var body map[string]json.RawMessage
		_ = json.Unmarshal(m, &body)
		delete(body, "type")
		rest, _ := json.Marshal(body)
		dec := json.NewDecoder(bytes.NewReader(rest))
		dec.DisallowUnknownFields()
		if err := dec.Decode(target); err != nil {
			t.Errorf("message hors contrat %s : %v", m, err)
		}
	}
}
