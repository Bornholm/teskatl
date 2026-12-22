package client

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/proto"
)

// Les adresses de plusieurs sources et les adresses connues sont
// fusionnées, les trouvées d'abord, sans doublon et bornées.
func TestMergeAddrs(t *testing.T) {
	got := mergeAddrs(
		[]string{"/ip4/192.168.1.5/tcp/4001", "/ip4/203.0.113.7/tcp/4001", "/ip4/192.168.1.5/tcp/4001"},
		[]string{"/ip4/203.0.113.7/tcp/4001", "/ip4/10.0.0.2/tcp/4001"},
	)
	want := []string{"/ip4/192.168.1.5/tcp/4001", "/ip4/203.0.113.7/tcp/4001", "/ip4/10.0.0.2/tcp/4001"}
	if !slices.Equal(got, want) {
		t.Fatalf("fusion : %v", got)
	}
	var many []string
	for i := 0; i < 40; i++ {
		many = append(many, "/ip4/10.0.0."+string(rune('a'+i)))
	}
	if n := len(mergeAddrs(many, many)); n != maxAddrs {
		t.Fatalf("%d adresses gardées", n)
	}
}

// Un accusé intermédiaire arrivé après l'échéance de l'appel n'est plus
// passé à onAck, et le relais ne reste pas bloqué.
func TestRelayAcksNotAfterReturn(t *testing.T) {
	ch := make(chan proto.CommandAck, 4)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	var mu sync.Mutex
	if _, err := relayAcks(ctx, ch, func(proto.CommandAck) { mu.Lock(); calls++; mu.Unlock() }); err == nil {
		t.Fatal("échéance ignorée")
	}
	for i := 0; i < 8; i++ {
		ch <- proto.CommandAck{Status: proto.AckReceived}
	}
	close(ch)
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if calls != 0 {
		t.Fatalf("onAck appelé %d fois après le retour", calls)
	}
}

// Seul un candidat qui n'a pas pu coûter d'essai laisse passer au
// suivant.
func TestNextCandidate(t *testing.T) {
	for _, c := range []struct {
		err  error
		next bool
	}{
		{fmt.Errorf("%w : x", pairing.ErrUnreachable), true},
		{pairing.ErrNoOffer, true},
		{fmt.Errorf("%w : coupé", pairing.ErrAborted), false},
		{&pairing.WrongCodeError{Remaining: 1}, false},
		{pairing.ErrBusy, false},
		{errors.New("autre"), false},
	} {
		if got := nextCandidate(c.err); got != c.next {
			t.Errorf("%v : %v", c.err, got)
		}
	}
}
