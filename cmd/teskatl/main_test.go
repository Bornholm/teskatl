package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

// capture exécute la commande en capturant sa sortie standard et en lui
// donnant stdin comme entrée.
func capture(t *testing.T, stdin string, args ...string) (string, int) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldIn := os.Stdout, os.Stdin
	os.Stdout, os.Stdin = outW, inR
	defer func() { os.Stdout, os.Stdin = oldOut, oldIn }()
	go func() {
		io.WriteString(inW, stdin)
		inW.Close()
	}()
	var buf bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		io.Copy(&buf, outR)
	}()
	code := run(args)
	outW.Close()
	wg.Wait()
	inR.Close()
	return buf.String(), code
}

func TestUsageAndUnknownCommand(t *testing.T) {
	if _, code := capture(t, "", "nimporte"); code != exitUsage {
		t.Fatalf("code %d", code)
	}
	if _, code := capture(t, ""); code != exitUsage {
		t.Fatalf("code %d", code)
	}
	if out, code := capture(t, "", "--help"); code != exitOK || strings.Contains(out, "testadapter") {
		t.Fatalf("aide : %d %q", code, out)
	}
	if _, code := capture(t, "", "attach"); code != exitUsage {
		t.Fatalf("attach sans session : %d", code)
	}
}

func TestDaemonUnreachable(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "none.sock")
	for _, cmd := range []string{"status", "sessions"} {
		if _, code := capture(t, "", cmd, "--socket", socket); code != exitUnreachable {
			t.Errorf("%s : code %d", cmd, code)
		}
	}
	if _, code := capture(t, "", "attach", "--socket", socket, "x"); code != exitUnreachable {
		t.Errorf("attach : code %d", code)
	}
}

func TestSessionsStatusAttach(t *testing.T) {
	env := conformance.NewEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	ready := make(chan *testadapter.Adapter, 1)
	go func() {
		defer close(done)
		testadapter.Serve(ctx, testadapter.Config{Socket: env.Socket, Cwd: "/w"}, func(a *testadapter.Adapter) { ready <- a })
	}()
	defer func() { cancel(); <-done }()
	a := <-ready

	out, code := capture(t, "", "sessions", "--socket", env.Socket, "--json")
	if code != exitOK {
		t.Fatalf("sessions : %d", code)
	}
	var list []proto.SessionInfo
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 1 || list[0].ID != a.SessionID {
		t.Fatalf("sessions --json : %v %q", err, out)
	}

	out, code = capture(t, "", "status", "--socket", env.Socket, "--json")
	var st proto.Status
	if code != exitOK || json.Unmarshal([]byte(out), &st) != nil || st.Sessions != 1 {
		t.Fatalf("status --json : %d %q", code, out)
	}

	out, code = capture(t, "bonjour\n", "attach", "--socket", env.Socket, a.SessionID[:6])
	if code != exitOK {
		t.Fatalf("attach : %d", code)
	}
	for _, want := range []string{"› bonjour", "echo: bonjour", "instruction acceptée", "fin du tour (end_turn)"} {
		if !strings.Contains(out, want) {
			t.Errorf("attach : %q absent de\n%s", want, out)
		}
	}

	// Sortie JSONL : chaque ligne se décode.
	out, code = capture(t, "", "attach", "--socket", env.Socket, "--json", a.SessionID)
	if code != exitOK {
		t.Fatalf("attach --json : %d", code)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 5 {
		t.Fatalf("attach --json : %d lignes", len(lines))
	}
	for _, l := range lines {
		if _, err := proto.Unmarshal([]byte(l)); err != nil {
			t.Fatalf("ligne illisible %q : %v", l, err)
		}
	}

	// Session inconnue : échec.
	if _, code := capture(t, "", "attach", "--socket", env.Socket, "zzzz"); code != exitFailure {
		t.Fatalf("session inconnue : %d", code)
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"32MiB": 32 << 20, "512KiB": 512 << 10, "1GiB": 1 << 30, "1000": 1000, "10B": 10, "0": -1, "-5MiB": -1} {
		got, err := parseSize(in)
		if err != nil || got != want {
			t.Errorf("%s : %d %v, attendu %d", in, got, err, want)
		}
	}
	if _, err := parseSize("beaucoup"); err == nil {
		t.Error("taille illisible acceptée")
	}
}
