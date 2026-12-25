// Package claudecode vérifie, côté Go, que le mod Claude Code respecte le
// contrat local : ses messages de référence, écrits par les tests TypeScript,
// se décodent strictement en types proto. conformance_test.go et
// terminal_test.go l'essaient dans un vrai Claude Code.
package claudecode

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

func TestMessagesMatchContract(t *testing.T) {
	raw, err := os.ReadFile("test/testdata/messages.json")
	if err != nil {
		t.Fatal(err)
	}
	var msgs []json.RawMessage
	if err := json.Unmarshal(raw, &msgs); err != nil {
		t.Fatal(err)
	}
	for _, line := range msgs {
		m, err := proto.Unmarshal(line)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := m.(*proto.Unknown); ok {
			t.Errorf("type inconnu : %s", line)
			continue
		}
		var body map[string]json.RawMessage
		_ = json.Unmarshal(line, &body)
		delete(body, "type")
		rest, _ := json.Marshal(body)
		dec := json.NewDecoder(bytes.NewReader(rest))
		dec.DisallowUnknownFields()
		if err := dec.Decode(m); err != nil {
			t.Errorf("message hors contrat %s : %v", line, err)
		}
	}
}
