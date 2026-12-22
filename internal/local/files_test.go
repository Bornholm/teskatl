package local_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/proto"
)

// offerAdapter ouvre (ou rattache) la session "offre" par une connexion
// brute qui déclare file_offer.
func offerAdapter(t *testing.T, socket, cwd string) (string, net.Conn, *proto.Writer, *proto.Reader) {
	t.Helper()
	nc, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	w, r := proto.NewWriter(nc), proto.NewReader(nc)
	w.Write(&proto.Hello{
		Versions: []int{1}, Agent: proto.Agent{Name: "a", Version: "1"}, Cwd: cwd,
		AgentSessionID: "offre", Capabilities: []string{proto.CapFileOffer},
	})
	m, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	return m.(*proto.Welcome).SessionID, nc, w, r
}

func offerResult(t *testing.T, nc net.Conn, r *proto.Reader) *proto.FileOfferResult {
	t.Helper()
	nc.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		m, err := r.Read()
		if err != nil {
			t.Fatal(err)
		}
		if res, ok := m.(*proto.FileOfferResult); ok {
			return res
		}
	}
}

// Une offre renvoyée sous le même identifiant, après une coupure de
// l'adaptateur qui a perdu le résultat, reçoit le même résultat : le
// fichier n'est ni copié deux fois, ni annoncé en échec alors qu'il est
// livré.
func TestOfferResultReplayedAfterReconnect(t *testing.T) {
	env := conformance.NewEnv(t)
	cwd := t.TempDir()
	content := []byte("rapport livré une fois")
	path := filepath.Join(cwd, "r.md")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(content)
	offer := &proto.FileOffer{OfferID: "o-1", Path: path, Name: "r.md", Size: int64(len(content)), SHA256: hex.EncodeToString(h[:])}

	sid, nc, w, r := offerAdapter(t, env.Socket, cwd)
	if err := w.Write(offer); err != nil {
		t.Fatal(err)
	}
	first := offerResult(t, nc, r)
	if first.Status != proto.AckAccepted || first.File == nil {
		t.Fatalf("première offre : %+v", first)
	}
	nc.Close()

	sid2, nc2, w2, r2 := offerAdapter(t, env.Socket, cwd)
	if sid2 != sid {
		t.Fatalf("session %s puis %s", sid, sid2)
	}
	if err := w2.Write(offer); err != nil {
		t.Fatal(err)
	}
	again := offerResult(t, nc2, r2)
	if again.Status != proto.AckAccepted || again.File == nil || again.File.ID != first.File.ID {
		t.Fatalf("offre renvoyée : %+v, attendu le fichier %s", again, first.File.ID)
	}
	if n := len(env.Files.List(sid)); n != 1 {
		t.Fatalf("%d fichiers pour une seule offre", n)
	}
}
