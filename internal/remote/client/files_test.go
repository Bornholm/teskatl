package client

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/proto"
)

// La fermeture d'une connexion n'attend pas l'ouverture en cours de son
// flux de fichiers : elle l'interrompt.
func TestCloseDuringFileStreamOpening(t *testing.T) {
	mute, err := libp2p.New(libp2p.Options{KeyFile: filepath.Join(t.TempDir(), "id.key"), ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}})
	if err != nil {
		t.Fatal(err)
	}
	defer mute.Close()
	// La machine accepte le flux de fichiers sans jamais répondre.
	if err := mute.RegisterHandler(proto.ProtocolFile, func(ctx context.Context, st transport.Stream) {
		io.Copy(io.Discard, st)
	}); err != nil {
		t.Fatal(err)
	}
	cl, err := New(Options{StateDir: t.TempDir(), ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}})
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	cl.tr.AddPeer(transport.PeerInfo{ID: mute.LocalPeer(), Addrs: mute.Addrs()})
	s := &Conn{c: cl, machine: string(mute.LocalPeer())}

	opened := make(chan error, 1)
	go func() {
		_, err := s.Files(context.Background())
		opened <- err
	}()
	time.Sleep(500 * time.Millisecond)
	start := time.Now()
	s.closeFiles()
	if d := time.Since(start); d > time.Second {
		t.Fatalf("fermeture retardée de %s par l'ouverture du flux de fichiers", d)
	}
	select {
	case err := <-opened:
		if err == nil {
			t.Fatal("flux de fichiers ouvert sur une connexion fermée")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("l'ouverture continue après la fermeture")
	}
}
