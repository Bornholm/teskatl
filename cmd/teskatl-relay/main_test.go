package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/p2p/relayserver"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/relayurl"
	"github.com/bornholm/teskatl/internal/remote"
	"github.com/bornholm/teskatl/internal/remote/client"
)

// syncBuffer est un tampon partagé entre le relais et le test.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// startRelay lance la commande sur la boucle locale ; stop l'arrête comme
// SIGTERM et rend son code de sortie. Sans --http dans extra, pas de page.
func startRelay(t *testing.T, dataDir string, extra ...string) (srv *relayserver.Server, logs *syncBuffer, stop func() int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	logs = &syncBuffer{}
	ready := make(chan *relayserver.Server, 1)
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, append([]string{"--data", dataDir, "--listen", "/ip4/127.0.0.1/tcp/0", "--http", "none"}, extra...), logs, func(s *relayserver.Server) { ready <- s })
	}()
	select {
	case srv = <-ready:
	case code := <-done:
		cancel()
		t.Fatalf("relais arrêté au démarrage : %d\n%s", code, logs)
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("relais non démarré")
	}
	var once sync.Once
	code := -1
	stop = func() int {
		once.Do(func() { cancel(); code = <-done })
		return code
	}
	t.Cleanup(func() { stop() })
	return srv, logs, stop
}

// Le relais du dépôt sert un démon et un appareil Teskatl : la machine y
// réserve un circuit et s'inscrit au rendez-vous ; l'appareil, avec le seul
// code d'appairage, la trouve au rendez-vous et la joint par le circuit,
// sans autre chemin (ForceRelay). L'identité du relais survit à un
// redémarrage.
func TestRelayServesTeskatl(t *testing.T) {
	dataDir := t.TempDir()
	srv, logs, stop := startRelay(t, dataDir)
	addrs := srv.Addrs()
	if len(addrs) == 0 {
		t.Fatal("aucune adresse")
	}
	for _, a := range addrs {
		if !strings.HasSuffix(a, "/p2p/"+srv.ID()) || !strings.Contains(logs.String(), a) {
			t.Fatalf("adresse %q incomplète ou non affichée :\n%s", a, logs)
		}
	}
	relayAddr := addrs[:1]

	env := conformance.NewEnv(t)
	devices, err := pairing.NewDevices(nil)
	if err != nil {
		t.Fatal(err)
	}
	node := remote.New(remote.Options{
		Registry: env.Registry, Files: env.Files, Devices: devices, Name: "poste",
		ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, Relays: relayAddr, Rendezvous: relayAddr, ShareLocalAddrs: true,
		KeyFile: filepath.Join(t.TempDir(), "identity.key"),
	})
	if err := node.Start(); err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		st := node.RemoteStatus()
		if len(st.Relays) == 1 && st.Relays[0].Connected && len(st.RendezvousStatus) == 1 && st.RendezvousStatus[0].Registered {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("machine ni reliée au relais ni inscrite : %+v %+v", st.Relays, st.RendezvousStatus)
		}
	}

	c, err := client.New(client.Options{
		StateDir: t.TempDir(), DeviceName: "Pixel", ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"},
		Rendezvous: relayAddr, Relays: relayAddr, ForceRelay: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	p, err := node.StartPairing(time.Minute, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := c.Pair(ctx, p.Offer().Code)
	if err != nil {
		t.Fatalf("appairage par le rendez-vous et le circuit : %v", err)
	}
	conn, err := c.Dial(ctx, res.Machine.ID)
	if err != nil {
		t.Fatalf("connexion par le circuit : %v", err)
	}
	defer conn.Close()
	if path := conn.Path(); path != client.LinkRelayed {
		t.Fatalf("chemin %q, circuit attendu", path)
	}

	// Arrêt propre, puis même identité au redémarrage.
	id := srv.ID()
	if code := stop(); code != exitOK {
		t.Fatalf("arrêt : %d", code)
	}
	if !strings.Contains(logs.String(), "arrêt du relais") {
		t.Fatalf("arrêt non journalisé :\n%s", logs)
	}
	again, _, _ := startRelay(t, dataDir)
	if again.ID() != id {
		t.Fatalf("identité changée : %s puis %s", id, again.ID())
	}
}

// pageURL lit l'adresse de la page dans le journal.
func pageURL(t *testing.T, logs *syncBuffer) string {
	t.Helper()
	m := regexp.MustCompile(`http=(127\.0\.0\.1:\d+)`).FindStringSubmatch(logs.String())
	if m == nil {
		t.Fatalf("page non annoncée :\n%s", logs)
	}
	return "http://" + m[1]
}

func TestInfoPage(t *testing.T) {
	srv, logs, stop := startRelay(t, t.TempDir(), "--http", "127.0.0.1:0", "--announce", "/dns4/relay.example.org", "--public-url", "relay.example.org")
	url := pageURL(t, logs)
	// Le document servi est celui que le démon et le téléphone lisent. La
	// boucle locale, seule adresse d'écoute, n'y est pas.
	doc, err := (&relayurl.Resolver{}).Fetch(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Relays) != 1 || !slices.Equal(doc.Relays, doc.Rendezvous) ||
		!strings.HasPrefix(doc.Relays[0], "/dns4/relay.example.org/tcp/") || !strings.HasSuffix(doc.Relays[0], "/p2p/"+srv.ID()) {
		t.Fatalf("%+v", doc)
	}
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	page, _ := io.ReadAll(resp.Body)
	for _, want := range []string{"teskatl relay add https://relay.example.org<", "/libp2p/circuit/relay/0.2.0/hop", "/tianguis/rendezvous/1", doc.Relays[0]} {
		if !strings.Contains(string(page), want) {
			t.Errorf("page sans %q", want)
		}
	}

	// Port occupé : le second relais démarre quand même, et le dit.
	_, busy, stopBusy := startRelay(t, t.TempDir(), "--http", strings.TrimPrefix(url, "http://"))
	if !strings.Contains(busy.String(), "page d'information indisponible") {
		t.Fatalf("port occupé non signalé :\n%s", busy)
	}
	if code := stopBusy(); code != exitOK {
		t.Fatalf("arrêt : %d", code)
	}
	stop()
	if _, err := http.Get(url + "/healthz"); err == nil {
		t.Fatal("page encore servie après l'arrêt")
	}

	_, off, _ := startRelay(t, t.TempDir())
	if strings.Contains(off.String(), "page d'information") {
		t.Fatalf("page non désactivée :\n%s", off)
	}
}

func TestUsage(t *testing.T) {
	var out syncBuffer
	if code := run(context.Background(), []string{"--port", "x"}, &out, nil); code != exitUsage {
		t.Fatalf("option invalide : %d", code)
	}
	if code := run(context.Background(), []string{"en-trop"}, &out, nil); code != exitUsage {
		t.Fatalf("argument en trop : %d", code)
	}
	if code := run(context.Background(), []string{"--http", "4003"}, &out, nil); code != exitUsage {
		t.Fatalf("--http sans port : %d", code)
	}
	for _, u := range []string{"http://relay.example.org", "/dns4/relay.example.org/tcp/1/p2p/12D3KooWBysjcDyzknsx8AxBhxnngJCk5hPvSCMxnx7BKNbyevrK"} {
		if code := run(context.Background(), []string{"--public-url", u}, &out, nil); code != exitUsage {
			t.Fatalf("--public-url %s : %d", u, code)
		}
	}
	var noData syncBuffer
	if code := run(context.Background(), []string{"--data", ""}, &noData, nil); code != exitUsage || !strings.Contains(noData.String(), "--data") {
		t.Fatalf("sans répertoire : %d\n%s", code, noData.String())
	}
	var help syncBuffer
	if code := run(context.Background(), []string{"-h"}, &help, nil); code != exitOK || !strings.Contains(help.String(), "-listen") {
		t.Fatalf("aide : %d\n%s", code, help.String())
	}
}
