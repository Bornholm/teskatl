package transport

import (
	"errors"
	"testing"
	"time"
)

// fakeTimer simule un minuteur qui tombe au moment même de son arrêt.
type fakeTimer struct{ fire func() }

func (f fakeTimer) Stop() bool { f.fire(); return false }

// Un minuteur qui tombe juste après une écriture réussie ne coupe pas le
// flux.
func TestWriteWithinTimerAfterSuccess(t *testing.T) {
	resets := 0
	after = func(_ time.Duration, f func()) stopper { return fakeTimer{f} }
	defer func() { after = realAfter }()
	if err := WriteWithin(time.Second, func() { resets++ }, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if resets != 0 {
		t.Fatalf("flux sain coupé %d fois", resets)
	}
}

// Une écriture bloquée au-delà du délai coupe le flux et rend une erreur ;
// une écriture en erreur coupe le flux aussi.
func TestWriteWithinTimeout(t *testing.T) {
	resets := make(chan struct{}, 4)
	release := make(chan struct{})
	err := WriteWithin(20*time.Millisecond, func() { resets <- struct{}{}; close(release) }, func() error {
		<-release
		return nil
	})
	if err == nil || len(resets) != 1 {
		t.Fatalf("écriture bloquée : %v, %d coupures", err, len(resets))
	}
	n := 0
	if err := WriteWithin(time.Second, func() { n++ }, func() error { return errors.New("x") }); err == nil || n != 1 {
		t.Fatalf("écriture en erreur : %v, %d coupures", err, n)
	}
}
