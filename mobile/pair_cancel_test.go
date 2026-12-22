package mobile

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/internal/pairing"
)

// mutePairer est une machine qui accepte l'échange d'appairage sans
// jamais répondre.
func mutePairer(t *testing.T) string {
	t.Helper()
	tr, err := libp2p.New(libp2p.Options{KeyFile: filepath.Join(t.TempDir(), "id.key"), ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	if err := tr.RegisterHandler(pairing.Protocol, func(ctx context.Context, st transport.Stream) {
		io.Copy(io.Discard, st)
	}); err != nil {
		t.Fatal(err)
	}
	code, err := pairing.ParseCode("227-panier-elephant-tresor")
	if err != nil {
		t.Fatal(err)
	}
	inv := pairing.Invite{Machine: pairing.Descriptor{PeerID: string(tr.LocalPeer()), Name: "muette", Addrs: tr.Addrs()}, Code: code.String()}
	return inv.String()
}

// slowSteps tient le premier rappel d'étape un moment.
type slowSteps struct {
	*recorder
	once sync.Once
}

func (s *slowSteps) OnPairingStep(step string) {
	s.once.Do(func() { time.Sleep(500 * time.Millisecond) })
	s.recorder.OnPairingStep(step)
}

// CancelPairing rend la main vite à Pair, même pendant l'échange avec la
// machine, et les étapes de l'appairage annulé qui n'ont pas encore été
// livrées ne le sont plus.
func TestCancelPairingDuringExchange(t *testing.T) {
	invite := mutePairer(t)
	rec := newRecorder()
	l := &slowSteps{recorder: rec}
	c, err := Open(t.TempDir(), "Pixel", testOptions, l)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	done := make(chan string, 1)
	go func() {
		js, _ := c.Pair(invite)
		done <- js
	}()
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	c.CancelPairing()
	select {
	case js := <-done:
		if res := decode[pairResult](t, js); res.Outcome != PairCancelled {
			t.Fatalf("issue : %s", js)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Pair ne rend pas la main après CancelPairing")
	}
	t.Logf("rendu en %s", time.Since(start))
	time.Sleep(600 * time.Millisecond)
	rec.mu.Lock()
	steps := strings.Join(rec.steps, ",")
	rec.mu.Unlock()
	if steps != "code_read" {
		t.Fatalf("étapes livrées après l'annulation : %s", steps)
	}
}
