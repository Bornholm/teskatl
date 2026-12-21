package session

import "testing"

// Un curseur au-delà du journal ne signale aucun trou.
func TestSubscribeCursorPastEndNoGap(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	info, _ := r.Get(s.ID)
	for _, after := range []uint64{info.LastSeq, info.LastSeq + 5, ^uint64(0)} {
		sub, err := r.Subscribe(s.ID, after)
		if err != nil {
			t.Fatal(err)
		}
		if sub.Gap {
			t.Errorf("curseur %d : trou signalé à tort", after)
		}
		r.Unsubscribe(sub)
	}
}
