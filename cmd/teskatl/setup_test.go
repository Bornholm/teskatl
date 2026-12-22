package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/rendezvous"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/remote"
)

// init écrit la configuration que le démon lit ; doctor constate le
// relais, l'inscription au rendez-vous et l'absence d'appareil, puis une
// configuration non appliquée et un démon arrêté.
func TestInitThenDoctor(t *testing.T) {
	hub, err := libp2p.New(libp2p.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, PublicReachable: true})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	if _, err := libp2p.StartRelayService(hub, libp2p.RelayLimits{}); err != nil {
		t.Fatal(err)
	}
	if _, err := rendezvous.Serve(hub); err != nil {
		t.Fatal(err)
	}
	hubAddr := hub.Addrs()[0]

	dir := t.TempDir()
	state := filepath.Join(dir, "state.db")
	out, code := capture(t, "", "init", "--yes", "--state", state, "--name", "poste", "--relay", hubAddr, "--rendezvous", hubAddr)
	if code != exitOK {
		t.Fatalf("init : %d %s", code, out)
	}
	cfgPath := filepath.Join(dir, "config.json")
	cfg, err := loadConfig(cfgPath, true)
	if err != nil || cfg.Name != "poste" || len(cfg.Relays) != 1 || len(cfg.Rendezvous) != 1 {
		t.Fatalf("configuration : %+v %v", cfg, err)
	}
	if st, _ := os.Stat(cfgPath); st.Mode().Perm() != 0o600 {
		t.Fatalf("droits : %v", st.Mode())
	}
	if _, code := capture(t, "", "init", "--yes", "--state", state, "--relay", "/ip4/1.2.3.4/tcp/1"); code != exitUsage {
		t.Fatalf("relais sans identité accepté : %d", code)
	}

	// Démon : registre, accès distant réglé par la configuration, socket.
	env := conformance.NewEnv(t)
	devices, err := pairing.NewDevices(nil)
	if err != nil {
		t.Fatal(err)
	}
	node := remote.New(remote.Options{
		Registry: env.Registry, Files: env.Files, Devices: devices, Name: cfg.Name,
		ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, Relays: cfg.Relays, Rendezvous: cfg.Rendezvous,
		KeyFile: filepath.Join(dir, "identity.key"), Version: version,
	})
	if err := node.Start(); err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	socket := filepath.Join(dir, "d.sock")
	srv, err := local.Listen(local.Options{Path: socket, Registry: env.Registry, Admin: node, Version: version, StatePath: state, ConfigPath: cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Close()

	var report string
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		report, code = capture(t, "", "doctor", "--socket", socket, "--state", state)
		// Un relais sur la boucle locale ne donne jamais de circuit annoncé
		// (libp2p écarte ces adresses) : la connexion au relais suffit ici.
		if strings.Contains(report, "connecté, sans réservation") && strings.Contains(report, "inscrite") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("diagnostic : %d\n%s", code, report)
		}
	}
	for _, want := range []string{"démon en marche", "état : " + state, "aucun appareil appairé", "relais " + hubAddr + " : adresse en boucle locale, injoignable depuis un téléphone"} {
		if !strings.Contains(report, want) {
			t.Errorf("diagnostic sans %q :\n%s", want, report)
		}
	}
	if code != exitOK || strings.Contains(report, "ÉCHEC") {
		t.Fatalf("diagnostic : %d\n%s", code, report)
	}
	t.Log("\n" + report)

	// Un relais injoignable est un échec, dit en clair.
	b, _ := json.Marshal(daemonConfig{Relays: []string{"/ip4/127.0.0.1/tcp/1/p2p/" + node.PeerID()}})
	os.WriteFile(cfgPath, b, 0o600)
	report, _ = capture(t, "", "doctor", "--socket", socket, "--state", state)
	if !strings.Contains(report, "redémarrer le démon pour appliquer la configuration") {
		t.Fatalf("configuration non appliquée non signalée :\n%s", report)
	}

	// Démon arrêté : échec, avec la commande pour le démarrer.
	srv.Close()
	report, code = capture(t, "", "doctor", "--socket", socket, "--state", state)
	if code != exitFailure || !strings.Contains(report, "démon injoignable") {
		t.Fatalf("démon arrêté : %d\n%s", code, report)
	}
}
