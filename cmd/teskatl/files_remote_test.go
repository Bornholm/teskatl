package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/remote"
)

// attach --remote envoie un fichier à l'agent et récupère un fichier
// offert par le flux de fichiers de la machine, comme en local.
func TestAttachRemoteFiles(t *testing.T) {
	env := conformance.NewEnv(t)
	cwd := t.TempDir()
	a := serveIn(t, env, cwd)
	devices, err := pairing.NewDevices(nil)
	if err != nil {
		t.Fatal(err)
	}
	node := remote.New(remote.Options{
		Registry: env.Registry, Files: env.Files, Devices: devices, Name: "poste",
		ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, PublicReachable: true,
		KeyFile: filepath.Join(t.TempDir(), "identity.key"),
	})
	if err := node.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { node.Close() })
	p, err := node.StartPairing(time.Minute, 0)
	if err != nil {
		t.Fatal(err)
	}
	clientState := t.TempDir()
	remoteArgs := []string{"--client-state", clientState, "--no-mdns"}
	out, code := capture(t, "", append(append([]string{"remote", "pair"}, remoteArgs...), p.Offer().Invite)...)
	if code != exitOK || !strings.Contains(out, "Machine appairée") {
		t.Fatalf("appairage : %d %q", code, out)
	}

	local := t.TempDir()
	note := filepath.Join(local, "note.txt")
	os.WriteFile(note, []byte("contenu distant\n"), 0o600)
	os.WriteFile(filepath.Join(cwd, "rapport.md"), []byte("# Rapport distant\n"), 0o600)

	s := interactive(t, append(append([]string{"attach", "--remote", "poste"}, remoteArgs...), a.SessionID)...)
	s.waitFor(t, "Session "+a.SessionID, 1)
	s.send(t, "/file "+note+" read ceci")
	s.waitFor(t, "fichier note.txt envoyé et vérifié", 1)
	s.waitFor(t, "inbox/note.txt : contenu distant", 1)
	s.waitFor(t, "fin du tour", 1)
	if b, err := os.ReadFile(filepath.Join(cwd, ".teskatl", "inbox", "note.txt")); err != nil || string(b) != "contenu distant\n" {
		t.Fatalf("boîte de réception : %q %v", b, err)
	}
	s.send(t, "offer rapport.md")
	s.waitFor(t, "fichier offert par l'agent : rapport.md", 1)
	s.waitFor(t, "fin du tour", 2)
	dest := t.TempDir()
	s.send(t, "/save f- "+dest)
	s.waitFor(t, "empreinte vérifiée", 1)
	if b, err := os.ReadFile(filepath.Join(dest, "rapport.md")); err != nil || string(b) != "# Rapport distant\n" {
		t.Fatalf("fichier récupéré : %q %v", b, err)
	}
	// Les deux fichiers sont dans le stockage de la machine.
	list := env.Files.List(a.SessionID)
	if len(list) != 2 {
		t.Fatalf("fichiers de la session : %+v", list)
	}
}
