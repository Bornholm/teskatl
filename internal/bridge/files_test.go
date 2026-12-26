package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/proto"
)

func TestFiles(t *testing.T) {
	env := conformance.NewEnv(t)
	a := launch(t, Options{Socket: env.Socket})
	h := hello("a")
	h.Cwd = t.TempDir()
	h.Capabilities = append(h.Capabilities, proto.CapFileUpload)
	a.send(h)
	id := a.welcome().SessionID
	client := env.Dial(t)
	content := []byte("image")
	sum := sha256.Sum256(content)
	inbox := filepath.Join(h.Cwd, ".teskatl", "inbox")
	prompt := func(command string) (*proto.Prompt, func() proto.CommandAck) {
		t.Helper()
		f, err := client.Upload(context.Background(), id, bytes.NewReader(content), proto.FileInfo{Name: command + ".png", Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:]), MimeType: "image/png"})
		if err != nil {
			t.Fatal(err)
		}
		acks, err := client.Prompt(proto.Prompt{CommandID: command, SessionID: id, Content: []proto.Content{{Type: proto.ContentFile, File: &proto.FileInfo{ID: f.ID}}}})
		if err != nil {
			t.Fatal(err)
		}
		last := func() (k proto.CommandAck) {
			for k = range acks {
			}
			return k
		}
		if command == "impossible" {
			return nil, last
		}
		return a.expect("instruction", func(m proto.Message) bool { p, ok := m.(*proto.Prompt); return ok && p.CommandID == command }).(*proto.Prompt), last
	}

	p, last := prompt("oui")
	path := p.Content[0].File.Path
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, content) || !filepath.IsAbs(path) {
		t.Fatalf("fichier déposé %s : %q %v", path, got, err)
	}
	a.send(&proto.CommandAck{CommandID: "oui", Status: proto.AckAccepted})
	if k := last(); k.Status != proto.AckAccepted {
		t.Errorf("accusé %+v", k)
	}
	recs := journal(t, env, id, has(proto.EventFileReceived))
	if f := recs[len(recs)-1].Event.File; f.Path != filepath.Join(".teskatl", "inbox", "oui.png") || f.MimeType != "image/png" {
		t.Errorf("annonce %+v", f)
	}

	p, last = prompt("non")
	a.send(&proto.CommandAck{CommandID: "non", Status: proto.AckRejected, Code: proto.CodeAgentRejected})
	last()
	if _, err := os.Stat(p.Content[0].File.Path); !os.IsNotExist(err) {
		t.Errorf("fichier d'une instruction refusée : %v", err)
	}

	// La conversation change avant l'accusé.
	p, _ = prompt("quitté")
	a.send(&proto.Bye{Reason: proto.EndNew})
	h.AgentSessionID = "b"
	a.send(h)
	id = a.welcome().SessionID
	if _, err := os.Stat(p.Content[0].File.Path); !os.IsNotExist(err) {
		t.Errorf("fichier d'une conversation quittée : %v", err)
	}

	// Une boîte de réception remplacée par un lien : l'adaptateur ne voit rien.
	if err := os.Rename(inbox, inbox+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), inbox); err != nil {
		t.Fatal(err)
	}
	_, last = prompt("impossible")
	if k := last(); k.Status != proto.AckRejected {
		t.Errorf("accusé %+v", k)
	}
}
