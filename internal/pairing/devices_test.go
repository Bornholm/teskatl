package pairing

import (
	"sync"
	"testing"
	"time"
)

// countingStore compte les écritures.
type countingStore struct {
	MemoryDevices
	mu    sync.Mutex
	saves int
}

func (c *countingStore) SaveDevice(d Device) error {
	c.mu.Lock()
	c.saves++
	c.mu.Unlock()
	return c.MemoryDevices.SaveDevice(d)
}

// Seen n'écrit pas à chaque flux : la dernière connexion est tenue à jour
// en mémoire et enregistrée au plus une fois par seenPersistEvery.
func TestSeenAmortized(t *testing.T) {
	st := &countingStore{}
	d, err := NewDevices(st)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Add("p1", "Pixel"); err != nil {
		t.Fatal(err)
	}
	base := st.saves
	t0 := time.Now()
	for i := 0; i < 100; i++ {
		d.Seen("p1", t0.Add(time.Duration(i)*time.Second/10))
	}
	if n := st.saves - base; n != 1 {
		t.Fatalf("%d écritures pour 100 flux en 10 s", n)
	}
	last := t0.Add(99 * time.Second / 10).UTC()
	if dev, _ := d.Authorized("p1"); dev.LastSeen == nil || !dev.LastSeen.Equal(last) {
		t.Fatalf("dernière connexion en mémoire : %v", dev.LastSeen)
	}
	d.Seen("p1", t0.Add(seenPersistEvery+time.Second))
	if n := st.saves - base; n != 2 {
		t.Fatalf("%d écritures après l'intervalle", n)
	}
}
