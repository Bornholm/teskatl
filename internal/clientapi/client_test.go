package clientapi

import (
	"context"
	"errors"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

// fakeConn joue le démon : les messages écrits par le client arrivent sur
// out, ceux à lire sont poussés sur in.
type fakeConn struct {
	in   chan proto.Message
	out  chan proto.Message
	done chan struct{}
}

func newFakeConn() *fakeConn {
	return &fakeConn{in: make(chan proto.Message, 16), out: make(chan proto.Message, 64), done: make(chan struct{})}
}

func (f *fakeConn) Read() (proto.Message, error) {
	select {
	case m := <-f.in:
		return m, nil
	case <-f.done:
		return nil, errors.New("fermée")
	}
}

func (f *fakeConn) Write(m proto.Message) error {
	select {
	case f.out <- m:
	default:
	}
	return nil
}

func (f *fakeConn) Close() error {
	select {
	case <-f.done:
	default:
		close(f.done)
	}
	return nil
}

// Un abonnement dont le contexte expire au moment où la réponse arrive ne
// reste pas enregistré : le client se désabonne, et ne garde aucun
// abonnement que personne ne lit.
func TestSubscribeExpiredLeavesNoOrphan(t *testing.T) {
	fc := newFakeConn()
	fc.in <- &proto.Welcome{}
	c, err := Handshake(context.Background(), fc, "test", "1")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	<-fc.out // client_hello
	for i := 0; i < 200; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			m := (<-fc.out).(*proto.Subscribe)
			// La réponse et l'expiration arrivent ensemble.
			cancel()
			fc.in <- &proto.Subscribed{ID: m.ID, Session: proto.SessionInfo{ID: "s1"}}
		}()
		sub, err := c.Subscribe(ctx, "s1", 0)
		if err == nil {
			c.Unsubscribe(sub)
		}
		// Le lecteur a traité la réponse : plus rien ne doit rester.
		c.mu.Lock()
		for len(c.pending) > 0 {
			c.mu.Unlock()
			c.mu.Lock()
		}
		n := len(c.subs)
		c.mu.Unlock()
		if n != 0 {
			t.Fatalf("essai %d : abonnement orphelin après l'expiration (%v)", i, err)
		}
		// Les désabonnements écrits sont ignorés ici.
		for len(fc.out) > 0 {
			if _, ok := (<-fc.out).(*proto.Subscribe); ok {
				t.Fatal("abonnement inattendu")
			}
		}
	}
}
