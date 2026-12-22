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

// Le nom annoncé par l'appareil s'applique, sauf après un renommage sur la
// machine.
func TestAnnounceName(t *testing.T) {
	d, err := NewDevices(&MemoryDevices{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Add("12D3KooWA", "Pixel"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Add("12D3KooWB", "Tablette"); err != nil {
		t.Fatal(err)
	}
	if dev, changed, err := d.Announce("12D3KooWA", "Pixel 9"); err != nil || !changed || dev.Name != "Pixel 9" {
		t.Fatalf("annonce : %+v %v %v", dev, changed, err)
	}
	if _, changed, _ := d.Announce("12D3KooWA", "Pixel 9"); changed {
		t.Fatal("même nom : changement")
	}
	if dev, _, _ := d.Announce("12D3KooWA", "tablette"); dev.Name != "tablette (2)" {
		t.Fatalf("nom déjà pris : %q", dev.Name)
	}
	if _, err := d.Rename("12D3KooWA", "Téléphone de Paul"); err != nil {
		t.Fatal(err)
	}
	if dev, changed, _ := d.Announce("12D3KooWA", "Pixel 10"); changed || dev.Name != "Téléphone de Paul" {
		t.Fatalf("nom choisi sur la machine remplacé : %+v", dev)
	}
	if _, err := d.Revoke("12D3KooWB"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Announce("12D3KooWB", "x"); err == nil {
		t.Fatal("annonce d'un appareil révoqué acceptée")
	}
}
