package libp2p

import (
	"testing"
	"time"
)

// Une seule limite donnée : l'autre ne limite rien (go-libp2p applique les
// deux champs, un zéro couperait le circuit).
func TestRelayLimit(t *testing.T) {
	if l := relayLimit(0, 0); l != nil {
		t.Fatalf("sans limite : %+v", l)
	}
	if l := relayLimit(0, 1<<20); l == nil || l.Data != 1<<20 || l.Duration != maxLimitDuration {
		t.Fatalf("volume seul : %+v", l)
	}
	if l := relayLimit(time.Hour, 0); l == nil || l.Duration != time.Hour || l.Data != maxLimitData {
		t.Fatalf("durée seule : %+v", l)
	}
	if l := relayLimit(time.Hour, 1<<20); l == nil || l.Duration != time.Hour || l.Data != 1<<20 {
		t.Fatalf("deux limites : %+v", l)
	}
	// La durée part en secondes sur 32 bits : pas de débordement à l'envoi.
	if got := uint64(maxLimitDuration / time.Second); got != 1<<32-1 {
		t.Fatalf("durée maximale : %d s", got)
	}
}
