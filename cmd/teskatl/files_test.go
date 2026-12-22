package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

func serveIn(t *testing.T, env *conformance.Env, cwd string) *testadapter.Adapter {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	ready := make(chan *testadapter.Adapter, 4)
	go func() {
		defer close(done)
		testadapter.Serve(ctx, testadapter.Config{Socket: env.Socket, Cwd: cwd}, func(a *testadapter.Adapter) { ready <- a })
	}()
	t.Cleanup(func() { cancel(); <-done })
	return <-ready
}

// attach envoie un fichier à l'agent, affiche les fichiers offerts et les
// récupère sans rien écraser.
func TestAttachFiles(t *testing.T) {
	env := conformance.NewEnv(t)
	cwd := t.TempDir()
	a := serveIn(t, env, cwd)
	local := t.TempDir()
	note := filepath.Join(local, "note.txt")
	os.WriteFile(note, []byte("contenu de la note\n"), 0o600)
	os.WriteFile(filepath.Join(cwd, "rapport.md"), []byte("# Rapport\n"), 0o600)

	s := interactive(t, "attach", "--socket", env.Socket, a.SessionID)
	s.waitFor(t, "Session "+a.SessionID, 1)

	s.send(t, "/file")
	s.waitFor(t, "/file attend un chemin", 1)
	s.send(t, "/file "+filepath.Join(local, "absent.txt")+" read")
	s.waitFor(t, "fichier non envoyé", 1)

	s.send(t, "/file "+note+" read ceci")
	s.waitFor(t, "fichier note.txt envoyé et vérifié", 1)
	s.waitFor(t, "fichier déposé pour l'agent : .teskatl/inbox/note.txt", 1)
	s.waitFor(t, "inbox/note.txt : contenu de la note", 1)
	s.waitFor(t, "fin du tour", 1)
	if b, err := os.ReadFile(filepath.Join(cwd, ".teskatl", "inbox", "note.txt")); err != nil || string(b) != "contenu de la note\n" {
		t.Fatalf("boîte de réception : %q %v", b, err)
	}

	s.send(t, "/save")
	s.waitFor(t, "aucun fichier offert", 1)
	s.send(t, "offer rapport.md")
	s.waitFor(t, "fichier offert par l'agent : rapport.md", 1)
	s.waitFor(t, "fin du tour", 2)
	dest := t.TempDir()
	s.send(t, "/save f- "+dest)
	s.waitFor(t, "enregistré", 1)
	s.send(t, "/save f- "+dest)
	s.waitFor(t, "enregistré", 2)
	if b, err := os.ReadFile(filepath.Join(dest, "rapport.md")); err != nil || string(b) != "# Rapport\n" {
		t.Fatalf("fichier récupéré : %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "rapport (1).md")); err != nil {
		t.Fatalf("second enregistrement : %v", err)
	}
	s.send(t, "/save f- "+filepath.Join(dest, "rapport.md"))
	s.waitFor(t, "rien n'est écrasé", 1)
	s.send(t, "/save zz")
	s.waitFor(t, "aucun fichier offert ne correspond à zz", 1)
}

// teskatl send offre un fichier de la machine aux clients, ou l'envoie à
// l'agent avec --to-agent.
func TestSend(t *testing.T) {
	env := conformance.NewEnv(t)
	cwd := t.TempDir()
	a := serveIn(t, env, cwd)
	f := filepath.Join(t.TempDir(), "journal.log")
	os.WriteFile(f, []byte("ligne 1\n"), 0o600)

	out, code := capture(t, "", "send", "--socket", env.Socket, a.SessionID, f, "--caption", "le journal")
	if code != exitOK || !strings.Contains(out, "offert aux clients") {
		t.Fatalf("send : %d %q", code, out)
	}
	sub, _ := env.Registry.Subscribe(a.SessionID, 0)
	recs, _ := sub.Backlog()
	env.Registry.Unsubscribe(sub)
	var offered *proto.Event
	for i := range recs {
		if recs[i].Event.Kind == proto.EventFileOffered {
			offered = &recs[i].Event
		}
	}
	if offered == nil || offered.File.Caption != "le journal" || offered.Origin.Kind != proto.OriginClient {
		t.Fatalf("offre de la machine : %+v", offered)
	}

	out, code = capture(t, "", "send", "--socket", env.Socket, "--to-agent", "--text", "read", a.SessionID, f)
	if code != exitOK || !strings.Contains(out, "remis à l'agent") {
		t.Fatalf("send --to-agent : %d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(cwd, ".teskatl", "inbox", "journal.log")); err != nil {
		t.Fatalf("fichier non déposé : %v", err)
	}
	if _, code := capture(t, "", "send", "--socket", env.Socket, a.SessionID, filepath.Join(cwd, "absent")); code != exitFailure {
		t.Fatalf("fichier absent : %d", code)
	}
	if _, code := capture(t, "", "send", "--socket", env.Socket, a.SessionID); code != exitUsage {
		t.Fatalf("sans fichier : %d", code)
	}
}

func TestFileSetTarget(t *testing.T) {
	s := newFileSet()
	if _, err := s.target(""); err == nil {
		t.Fatal("cible sans fichier")
	}
	s.add(proto.FileInfo{ID: "f-aa11", Name: "a", Direction: proto.DirectionToClient})
	s.add(proto.FileInfo{ID: "f-ab22", Name: "b", Direction: proto.DirectionToClient})
	s.add(proto.FileInfo{ID: "f-ff00", Name: "à l'agent", Direction: proto.DirectionToAgent})
	if f, _ := s.target(""); f.ID != "f-ab22" {
		t.Fatalf("dernier : %s", f.ID)
	}
	if f, _ := s.target("aa"); f.ID != "f-aa11" {
		t.Fatalf("préfixe : %s", f.ID)
	}
	if _, err := s.target("a"); err == nil || !strings.Contains(err.Error(), "ambigu") {
		t.Fatalf("préfixe ambigu : %v", err)
	}
	if _, err := s.target("ff"); err == nil {
		t.Fatal("fichier destiné à l'agent proposé à /save")
	}
}

func TestParseFileCommands(t *testing.T) {
	act, err := parseInput("/file ./a b.txt regarde ça")
	if err != nil || act.kind != actionFile || act.arg != "./a" || act.text != "b.txt regarde ça" {
		t.Fatalf("/file : %+v %v", act, err)
	}
	act, _ = parseInput("/save 3c9a /tmp/x")
	if act.kind != actionSave || act.arg != "3c9a" || act.text != "/tmp/x" {
		t.Fatalf("/save : %+v", act)
	}
	act, _ = parseInput("/save")
	if act.kind != actionSave || act.arg != "" {
		t.Fatalf("/save seul : %+v", act)
	}
}
