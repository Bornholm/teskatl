package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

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

func TestOffers(t *testing.T) {
	env := conformance.NewEnv(t)
	dir := t.TempDir()
	cwd := filepath.Join(dir, "projet")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path string) string {
		t.Helper()
		if err := os.WriteFile(path, []byte("contenu"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	in, out := write(filepath.Join(cwd, "dedans.png")), write(filepath.Join(dir, "dehors.txt"))
	link := func(target, name string) string {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
		return name
	}
	inner, outer := link(in, filepath.Join(cwd, "lien.png")), link(out, filepath.Join(cwd, "piège.txt"))
	far := link(out, filepath.Join(dir, "ailleurs.txt"))

	a := launch(t, Options{Socket: env.Socket})
	h := hello("a")
	h.Cwd, h.Capabilities = cwd, append(h.Capabilities, proto.CapFileOffer)
	a.send(h)
	id := a.welcome().SessionID
	offer := func(path string) *proto.FileOfferResult {
		t.Helper()
		a.send(&proto.FileOffer{OfferID: path, Path: path, Caption: "voici"})
		return a.expect("résultat", func(m proto.Message) bool { r, ok := m.(*proto.FileOfferResult); return ok && r.OfferID == path }).(*proto.FileOfferResult)
	}
	sum := sha256.Sum256([]byte("contenu"))
	digest := hex.EncodeToString(sum[:])
	for path, name := range map[string]string{in: "dedans.png", out: "dehors.txt", inner: "lien.png", far: "ailleurs.txt"} {
		r := offer(path)
		if r.Status != proto.AckAccepted || r.File == nil || r.File.Name != name || r.File.Size != 7 || r.File.Caption != "voici" || r.File.SHA256 != digest {
			t.Errorf("%s : %+v", path, r)
		}
	}
	for path, code := range map[string]string{outer: proto.CodePathRefused, filepath.Join(cwd, "absent"): proto.CodeUnknownFile, cwd: proto.CodeNotRegularFile, "relatif": proto.CodeBadRequest} {
		if r := offer(path); r.Status != proto.AckRejected || r.Code != code {
			t.Errorf("%s : %+v, attendu %s", path, r, code)
		}
	}
	n := 0
	journal(t, env, id, func(recs []proto.Record) bool {
		n = 0
		for _, r := range recs {
			if r.Event.Kind == proto.EventFileOffered {
				n++
			}
		}
		return n >= 4
	})
}

func TestOfferWithoutDaemon(t *testing.T) {
	a := launch(t, Options{Socket: filepath.Join(t.TempDir(), "absent.sock")})
	a.send(hello("a"))
	a.state(Unreachable)
	a.send(&proto.FileOffer{OfferID: "o", Path: "/etc/hostname"})
	r := a.expect("refus", func(m proto.Message) bool { _, ok := m.(*proto.FileOfferResult); return ok }).(*proto.FileOfferResult)
	if r.Status != proto.AckRejected || r.Code != proto.CodeSessionUnavailable {
		t.Errorf("%+v", r)
	}
}

// Une offre sans résultat repart sur la connexion suivante, et pas deux fois
// sur la même.
func TestOfferResent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	b := &bridge{o: Options{Out: out}}
	b.o.defaults()
	b.out = proto.NewWriter(b.o.Out)
	l := newLink(b, *hello("a"))
	l.welcome(&proto.Welcome{})
	l.offer(proto.FileOffer{OfferID: "o", Path: path})
	for i := range 2 {
		if line, _ := l.next(); !bytes.Contains(line, []byte(`"offer_id":"o"`)) {
			t.Fatalf("connexion %d : %s", i, line)
		}
		if line, _ := l.next(); line != nil {
			t.Fatalf("connexion %d, en trop : %s", i, line)
		}
		l.welcome(&proto.Welcome{})
	}
	l.offered("o")
	if line, _ := l.next(); line != nil {
		t.Fatalf("après le résultat : %s", line)
	}

	// L'adaptateur n'attend plus : l'offre ne repart pas.
	l.offer(proto.FileOffer{OfferID: "tard", Path: path})
	l.offers[0].expires = time.Now().Add(-time.Second)
	l.welcome(&proto.Welcome{})
	if line, _ := l.next(); line != nil || !bytes.Contains(out.Bytes(), []byte(`"offer_id":"tard","status":"rejected"`)) {
		t.Fatalf("offre périmée : %s ; %s", line, out.Bytes())
	}
}
