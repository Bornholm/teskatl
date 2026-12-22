package main

import (
	"testing"

	"github.com/bornholm/teskatl/proto"
)

// Une rafale d'étapes ne fait jamais perdre l'état final.
func TestPairUpdatesKeepFinalState(t *testing.T) {
	q := newUpdateQueue()
	for i := 0; i < 40; i++ {
		q.push(proto.PairUpdate{State: proto.PairAttemptFailed, Remaining: 40 - i})
	}
	q.push(proto.PairUpdate{State: proto.PairSucceeded})
	var last proto.PairUpdate
	n := 0
	for {
		select {
		case <-q.ready():
		default:
			if last.State != proto.PairSucceeded || n != 41 {
				t.Fatalf("%d étapes, dernière %s", n, last.State)
			}
			return
		}
		u, ok := q.pop()
		if !ok {
			continue
		}
		last = u
		n++
	}
}
