package mdns

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	lpmdns "github.com/libp2p/go-libp2p/p2p/discovery/mdns"
)

// fakeService tient le compte des services ouverts, sans réseau.
type fakeService struct {
	mu   *sync.Mutex
	open *int
}

func (f fakeService) Start() error {
	f.mu.Lock()
	*f.open++
	f.mu.Unlock()
	return nil
}

func (f fakeService) Close() error {
	f.mu.Lock()
	*f.open--
	f.mu.Unlock()
	return nil
}

// Une réannonce juste après l'annulation de l'annonce précédente laisse
// l'espace de noms annoncé ; il ne cesse qu'avec la dernière annonce.
func TestQuickReadvertiseKeepsService(t *testing.T) {
	var mu sync.Mutex
	open := 0
	d := New(nil)
	d.newService = func(host.Host, string, lpmdns.Notifee) lpmdns.Service { return fakeService{&mu, &open} }
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return open
	}
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		c1, cancel1 := context.WithCancel(ctx)
		if err := d.Advertise(c1, "teskatl-test"); err != nil {
			t.Fatal(err)
		}
		c2, cancel2 := context.WithCancel(ctx)
		cancel1()
		if err := d.Advertise(c2, "teskatl-test"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
		d.mu.Lock()
		_, ok := d.services["teskatl-test"]
		d.mu.Unlock()
		if !ok || count() != 1 {
			t.Fatalf("essai %d : annoncé %v, %d services ouverts", i, ok, count())
		}
		cancel2()
		deadline := time.Now().Add(time.Second)
		for count() != 0 {
			if time.Now().After(deadline) {
				t.Fatalf("essai %d : service non fermé après la dernière annonce", i)
			}
			time.Sleep(time.Millisecond)
		}
	}
}
