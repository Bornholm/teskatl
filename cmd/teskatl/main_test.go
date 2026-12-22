package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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
	// Un dépassement de capacité est refusé, pas lu comme « sans limite ».
	for _, in := range []string{"9223372036854775807GiB", "8589934592GiB", "99999999999999999999"} {
		if got, err := parseSize(in); err == nil {
			t.Errorf("%s : %d accepté", in, got)
		}
	}
	if got, err := parseSize("8589934591GiB"); err != nil || got != 8589934591<<30 {
		t.Errorf("plus grande taille en Gio : %d %v", got, err)
	}
}

// records relit la sortie JSONL d'attach et rend les événements.
func records(t *testing.T, out string) []proto.Record {
	t.Helper()
	var recs []proto.Record
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l == "" {
			continue
		}
		m, err := proto.Unmarshal([]byte(l))
		if err != nil {
			t.Fatalf("ligne illisible %q : %v", l, err)
		}
		if r, ok := m.(*proto.RecordMsg); ok {
			recs = append(recs, r.Record)
		}
	}
	return recs
}

func contiguous(t *testing.T, recs []proto.Record, after uint64) {
	t.Helper()
	for i, r := range recs {
		if r.Seq != after+uint64(i)+1 {
			t.Fatalf("position %d : numéro %d après %d, trou ou doublon", i, r.Seq, after)
		}
	}
}

// attach --from rejoue la suite du curseur, sans ce qui précède ; --resume
// reprend après le dernier événement affiché.
func TestAttachFromCursor(t *testing.T) {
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

	out, code := capture(t, "un\n", "attach", "--socket", env.Socket, "--json", a.SessionID)
	if code != exitOK {
		t.Fatalf("attach : %d", code)
	}
	first := records(t, out)
	contiguous(t, first, 0)
	cut := first[len(first)/2].Seq

	out, code = capture(t, "deux\n", "attach", "--socket", env.Socket, "--json", "--from", fmt.Sprint(cut), a.SessionID)
	if code != exitOK {
		t.Fatalf("attach --from : %d", code)
	}
	second := records(t, out)
	contiguous(t, second, cut)
	if len(second) <= len(first)-len(first)/2 {
		t.Fatalf("le second tour manque : %d événements", len(second))
	}

	// --resume : rien n'est rejoué deux fois.
	last := second[len(second)-1].Seq
	out, code = capture(t, "trois\n", "attach", "--socket", env.Socket, "--json", "--resume", a.SessionID)
	if code != exitOK {
		t.Fatalf("attach --resume : %d", code)
	}
	third := records(t, out)
	contiguous(t, third, last)
	if len(third) == 0 {
		t.Fatal("rien après la reprise")
	}
}

// Un redémarrage du démon pendant un tour ne coupe pas attach : il se
// réabonne avec son curseur et affiche la suite sans trou ni doublon.
func TestAttachSurvivesDaemonRestart(t *testing.T) {
	env := conformance.NewEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	ready := make(chan *testadapter.Adapter, 4)
	go func() {
		defer close(done)
		testadapter.Serve(ctx, testadapter.Config{Socket: env.Socket, Cwd: "/w", Step: 20 * time.Millisecond}, func(a *testadapter.Adapter) { ready <- a })
	}()
	defer func() { cancel(); <-done }()
	a := <-ready

	type result struct {
		out  string
		code int
	}
	res := make(chan result, 1)
	go func() {
		out, code := capture(t, "slow bonjour\n", "attach", "--socket", env.Socket, "--json", a.SessionID)
		res <- result{out, code}
	}()
	// Le tour lent dure plus d'une seconde : le démon redémarre en plein tour.
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, _ := env.Registry.Get(a.SessionID)
		if info.State == proto.StateRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("le tour ne commence pas")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	env.Restart(t)

	var r result
	select {
	case r = <-res:
	case <-time.After(15 * time.Second):
		t.Fatal("attach ne se termine pas après le redémarrage")
	}
	if r.code != exitOK {
		t.Fatalf("attach : %d\n%s", r.code, r.out)
	}
	recs := records(t, r.out)
	contiguous(t, recs, 0)
	ended, restarted := false, false
	for _, rec := range recs {
		if rec.Event.Kind == proto.EventTurnEnded {
			ended = true
		}
		if rec.Event.State == proto.StateUnavailable && !ended {
			restarted = true
		}
	}
	if !restarted {
		t.Fatalf("le redémarrage n'a pas eu lieu pendant le tour :\n%s", r.out)
	}
	if !ended {
		t.Fatalf("fin du tour absente après le redémarrage :\n%s", r.out)
	}
}

// Les liens entre sessions survivent au redémarrage du démon et sortent
// dans sessions --json (F05-09).
func TestSessionsJSONShowsLinksAfterRestart(t *testing.T) {
	env := conformance.NewEnv(t)
	ctx := context.Background()
	first, err := testadapter.Connect(ctx, testadapter.Config{Socket: env.Socket, Cwd: "/w", AgentSessionID: "conv-a"})
	if err != nil {
		t.Fatal(err)
	}
	first.Bye(proto.EndFork)
	second, err := testadapter.Connect(ctx, testadapter.Config{Socket: env.Socket, Cwd: "/w", AgentSessionID: "conv-b",
		Link: &proto.Link{Relation: proto.RelationForks, AgentSessionID: "conv-a"}})
	if err != nil {
		t.Fatal(err)
	}
	second.Close()
	env.Restart(t)

	out, code := capture(t, "", "sessions", "--socket", env.Socket, "--all", "--json")
	if code != exitOK {
		t.Fatalf("sessions : %d", code)
	}
	var list []proto.SessionInfo
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	byID := map[string]proto.SessionInfo{}
	for _, s := range list {
		byID[s.ID] = s
	}
	a, b := byID[first.SessionID], byID[second.SessionID]
	if a.State != proto.StateEnded || a.EndReason != proto.EndFork {
		t.Errorf("session d'origine : %+v", a)
	}
	if b.State != proto.StateUnavailable {
		t.Errorf("session dérivée après redémarrage : %s, indisponible attendu", b.State)
	}
	if b.Link == nil || b.Link.Relation != proto.RelationForks || b.Link.SessionID != first.SessionID || b.Link.AgentSessionID != "conv-a" {
		t.Errorf("lien : %+v", b.Link)
	}
}
