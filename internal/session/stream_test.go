package session

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

// Un numéro de flux déjà journalisé qui revient est ignoré, et tracé : un
// adaptateur qui réutiliserait un numéro pour un autre contenu se voit.
func TestDuplicateStreamNumberTraced(t *testing.T) {
	var buf bytes.Buffer
	r := newRegistry(t, Options{Logger: slog.New(slog.NewTextHandler(&buf, nil))})
	a := &fakeAdapter{}
	h := hello("x")
	h.Stream = "flux"
	s, _, _ := r.Open(h, a)
	must(t, r.PublishSeq(s.ID, a, proto.Event{Kind: proto.EventTurnStarted, TurnID: "t1"}, 1))
	must(t, r.PublishSeq(s.ID, a, proto.Event{Kind: proto.EventTurnEnded, TurnID: "t1"}, 1))
	if !strings.Contains(buf.String(), "numéro déjà journalisé") || !strings.Contains(buf.String(), "seq=1") {
		t.Fatalf("trace absente : %q", buf.String())
	}
	if got, _ := r.Get(s.ID); got.State != proto.StateRunning {
		t.Fatalf("le doublon a été journalisé : %s", got.State)
	}
}
