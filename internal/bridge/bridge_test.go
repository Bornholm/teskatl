package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/proto"
)

const wait = 10 * time.Second

// adapter joue l'adaptateur au bout d'un pont.
type adapter struct {
	t    *testing.T
	in   *io.PipeWriter
	got  chan proto.Message
	done chan error
}

func launch(t *testing.T, o Options) *adapter {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	o.In, o.Out = inR, outW
	if o.MinBackoff == 0 {
		o.MinBackoff, o.MaxBackoff = 10*time.Millisecond, 50*time.Millisecond
	}
	a := &adapter{t: t, in: inW, got: make(chan proto.Message, 1000), done: make(chan error, 1)}
	go func() {
		err := Run(context.Background(), o)
		outW.Close()
		a.done <- err
	}()
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			var s struct {
				Type string
				Status
			}
			if json.Unmarshal(sc.Bytes(), &s) == nil && s.Type == "bridge" {
				a.got <- s.Status
				continue
			}
			if m, err := proto.Unmarshal(sc.Bytes()); err == nil {
				a.got <- m
			}
		}
		close(a.got)
	}()
	t.Cleanup(func() { inW.Close() })
	return a
}

func (a *adapter) send(ms ...proto.Message) {
	a.t.Helper()
	w := proto.NewWriter(a.in)
	for _, m := range ms {
		if err := w.Write(m); err != nil {
			a.t.Fatal(err)
		}
	}
}

func (a *adapter) event(ev proto.Event) { a.t.Helper(); a.send(&proto.EventMsg{Event: ev}) }

// expect attend un message qui satisfait match.
func (a *adapter) expect(what string, match func(proto.Message) bool) proto.Message {
	a.t.Helper()
	timer := time.After(wait)
	for {
		select {
		case m, ok := <-a.got:
			if !ok {
				a.t.Fatalf("sortie fermée en attendant %s", what)
			}
			if match(m) {
				return m
			}
		case <-timer:
			a.t.Fatalf("pas de %s", what)
		}
	}
}

func (a *adapter) state(s string) Status {
	a.t.Helper()
	return a.expect("état "+s, func(m proto.Message) bool { st, ok := m.(Status); return ok && st.State == s }).(Status)
}

func (a *adapter) welcome() *proto.Welcome {
	a.t.Helper()
	return a.expect("accueil", func(m proto.Message) bool { _, ok := m.(*proto.Welcome); return ok }).(*proto.Welcome)
}

// quit ferme l'entrée et attend la fin du pont.
func (a *adapter) quit() {
	a.t.Helper()
	a.in.Close()
	select {
	case err := <-a.done:
		if err != nil {
			a.t.Fatal(err)
		}
	case <-time.After(wait):
		a.t.Fatal("le pont ne s'arrête pas")
	}
}

func hello(id string) *proto.Hello {
	return &proto.Hello{Agent: proto.Agent{Name: "test", Version: "1"}, Cwd: "/tmp", AgentSessionID: id, Capabilities: []string{proto.CapStreaming, proto.CapFollowUp}}
}

func user(key string) []proto.Event {
	c := proto.TextContent(key)
	return []proto.Event{
		{Kind: proto.EventMessageStarted, MessageID: key, Role: proto.RoleUser, Content: c, Key: key},
		{Kind: proto.EventMessageEnded, MessageID: key, Role: proto.RoleUser, Content: c, Key: key, Status: proto.MessageComplete},
	}
}

// journal lit le journal d'une session jusqu'à ce qu'il satisfasse done.
func journal(t *testing.T, env *conformance.Env, id string, done func([]proto.Record) bool) []proto.Record {
	t.Helper()
	sub, err := env.Dial(t).Subscribe(context.Background(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	var recs []proto.Record
	timer := time.After(wait)
	for !done(recs) {
		select {
		case r := <-sub.Records():
			recs = append(recs, r)
		case <-timer:
			t.Fatalf("journal incomplet : %+v", recs)
		}
	}
	return recs
}

func count(recs []proto.Record, kind string) (n int) {
	for _, r := range recs {
		if r.Event.Kind == kind {
			n++
		}
	}
	return n
}

func has(kind string) func([]proto.Record) bool {
	return func(recs []proto.Record) bool { return count(recs, kind) > 0 }
}

func waitState(t *testing.T, env *conformance.Env, id, state string) proto.SessionInfo {
	t.Helper()
	for deadline := time.Now().Add(wait); ; time.Sleep(5 * time.Millisecond) {
		s, _ := env.Registry.Get(id)
		if s.State == state {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s, attendue %s", s.State, state)
		}
	}
}

func TestRelay(t *testing.T) {
	env := conformance.NewEnv(t)
	a := launch(t, Options{Socket: env.Socket, Window: time.Hour})
	a.send(hello("a"))
	id := a.welcome().SessionID
	a.event(proto.Event{Kind: proto.EventTurnStarted, TurnID: "t"})
	a.event(proto.Event{Kind: proto.EventMessageStarted, TurnID: "t", MessageID: "m", Role: proto.RoleAgent})
	for _, s := range []string{"bon", "jo", "ur"} {
		a.event(proto.Event{Kind: proto.EventMessageDelta, TurnID: "t", MessageID: "m", Part: proto.PartText, Text: s})
	}
	a.event(proto.Event{Kind: proto.EventMessageDelta, TurnID: "t", MessageID: "m", Part: proto.PartThought, Text: "hum"})
	a.event(proto.Event{Kind: proto.EventTurnEnded, TurnID: "t", StopReason: proto.StopEndTurn})
	recs := journal(t, env, id, has(proto.EventTurnEnded))
	var deltas []string
	for _, r := range recs {
		if r.Event.Kind == proto.EventMessageDelta {
			deltas = append(deltas, r.Event.Part+":"+r.Event.Text)
		}
	}
	if !slices.Equal(deltas, []string{"text:bonjour", "thought:hum"}) {
		t.Errorf("fragments : %q", deltas)
	}

	acks, err := env.Dial(t).Prompt(proto.Prompt{CommandID: "c", SessionID: id, Content: proto.TextContent("salut")})
	if err != nil {
		t.Fatal(err)
	}
	p := a.expect("instruction", func(m proto.Message) bool { _, ok := m.(*proto.Prompt); return ok }).(*proto.Prompt)
	a.send(&proto.CommandAck{CommandID: p.CommandID, Status: proto.AckAccepted})
	var last proto.CommandAck
	for k := range acks {
		last = k
	}
	if last.Status != proto.AckAccepted {
		t.Errorf("accusé %+v", last)
	}
	// Sans adieu, la session attend le retour de l'adaptateur.
	a.quit()
	waitState(t, env, id, proto.StateUnavailable)
}

// Le démon s'arrête au milieu d'un tour : rien ne se perd ni ne se répète, et
// l'annonce redit l'état courant.
// La liste des modèles, demandée par un client, passe par le pont.
func TestModels(t *testing.T) {
	env := conformance.NewEnv(t)
	a := launch(t, Options{Socket: env.Socket})
	h := hello("a")
	h.Capabilities = append(h.Capabilities, proto.CapModels)
	h.Model = "grand-2"
	a.send(h)
	a.welcome()
	go func() {
		ask := a.expect("demande", func(m proto.Message) bool { _, ok := m.(*proto.ListModels); return ok }).(*proto.ListModels)
		a.send(&proto.Models{ID: ask.ID, Models: []proto.ModelInfo{{ID: "grand-2"}, {ID: "rapide"}}, Total: 2})
	}()
	got, err := env.Dial(t).Models(context.Background(), proto.ListModels{SessionID: env.Registry.List()[0].ID})
	if err != nil || got.Total != 2 || !got.Models[0].Current {
		t.Fatalf("liste %+v %v", got, err)
	}
	a.quit()
}

func TestDaemonRestart(t *testing.T) {
	env := conformance.NewEnv(t)
	a := launch(t, Options{Socket: env.Socket})
	a.send(hello("a"))
	id := a.welcome().SessionID
	a.event(proto.Event{Kind: proto.EventTurnStarted, TurnID: "t"})
	a.event(user("m0")[0])
	a.event(user("m0")[1])
	journal(t, env, id, has(proto.EventMessageEnded))
	env.Stop()
	a.state(Unreachable)
	for i := 1; i < 20; i++ {
		for _, ev := range user(fmt.Sprintf("m%d", i)) {
			a.event(ev)
		}
	}
	a.event(proto.Event{Kind: proto.EventSessionUpdated, Model: "neuf"})
	env.Start(t)
	if w := a.welcome(); w.SessionID != id || !w.Resumed || w.Received != 3 {
		t.Errorf("accueil %+v", w)
	}
	if s := waitState(t, env, id, proto.StateRunning); s.TurnID != "t" || s.Model != "neuf" {
		t.Errorf("session %+v", s)
	}
	a.event(proto.Event{Kind: proto.EventTurnEnded, TurnID: "t", StopReason: proto.StopEndTurn})
	recs := journal(t, env, id, has(proto.EventTurnEnded))
	if n := count(recs, proto.EventMessageEnded); n != 20 {
		t.Errorf("%d messages, 20 attendus", n)
	}
	if n := count(recs, proto.EventHistoryGap); n != 0 {
		t.Errorf("%d lacunes", n)
	}
}

func TestQueueOverflow(t *testing.T) {
	env := conformance.NewEnv(t)
	env.Stop()
	a := launch(t, Options{Socket: env.Socket, MaxQueue: 4})
	a.send(hello("a"))
	a.state(Unreachable)
	for i := range 10 {
		a.event(user(fmt.Sprintf("m%d", i))[1])
	}
	a.event(proto.Event{Kind: proto.EventTurnEnded, TurnID: "t", StopReason: proto.StopEndTurn})
	env.Start(t)
	recs := journal(t, env, a.welcome().SessionID, has(proto.EventTurnEnded))
	missing := 0
	for _, r := range recs {
		missing += r.Event.Missing
	}
	if n := count(recs, proto.EventMessageEnded); n != 3 || missing != 7 {
		t.Errorf("%d messages gardés, %d signalés perdus", n, missing)
	}
}

// L'historique arrive à une session neuve, et pas à une session que le démon
// suivait déjà : son journal contient la suite.
func TestHistory(t *testing.T) {
	env := conformance.NewEnv(t)
	first := launch(t, Options{Socket: env.Socket})
	first.send(hello("a"), &proto.History{Events: user("ancien")})
	id := first.welcome().SessionID
	journal(t, env, id, has(proto.EventMessageEnded))
	first.quit()

	second := launch(t, Options{Socket: env.Socket})
	second.send(hello("a"), &proto.History{Events: user("autre-cle")})
	if w := second.welcome(); w.SessionID != id || !w.Resumed {
		t.Fatalf("accueil %+v", w)
	}
	// Une longue conversation se lit moins vite que le démon ne répond.
	second.send(&proto.History{Events: user("encore-une")})
	second.event(proto.Event{Kind: proto.EventTurnEnded, TurnID: "t", StopReason: proto.StopEndTurn})
	if n := count(journal(t, env, id, has(proto.EventTurnEnded)), proto.EventMessageEnded); n != 1 {
		t.Errorf("%d messages, 1 attendu", n)
	}
}

// Une conversation en remplace une autre sur le même pont.
func TestNextSession(t *testing.T) {
	env := conformance.NewEnv(t)
	a := launch(t, Options{Socket: env.Socket})
	a.send(hello("a"))
	one := a.welcome().SessionID
	next := hello("b")
	next.Link = &proto.Link{Relation: proto.RelationFollows, AgentSessionID: "a"}
	a.send(&proto.EventMsg{Event: user("fin")[1]}, &proto.Bye{Reason: proto.EndNew}, next)
	two := a.welcome().SessionID
	if s := waitState(t, env, one, proto.StateEnded); s.EndReason != proto.EndNew {
		t.Errorf("motif %q", s.EndReason)
	}
	journal(t, env, one, has(proto.EventMessageEnded))
	if s := waitState(t, env, two, proto.StateIdle); s.Link == nil || s.Link.SessionID != one {
		t.Errorf("lien %+v", s.Link)
	}
	a.send(&proto.Bye{Reason: proto.EndClosed})
	a.quit()
	waitState(t, env, two, proto.StateEnded)
}

// Sans démon, l'agent se ferme sans attendre.
func TestQuitWithoutDaemon(t *testing.T) {
	a := launch(t, Options{Socket: filepath.Join(t.TempDir(), "absent.sock"), MinBackoff: time.Hour, MaxBackoff: time.Hour})
	a.send(hello("a"))
	a.state(Unreachable)
	start := time.Now()
	a.send(&proto.Bye{Reason: proto.EndClosed})
	a.quit()
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("fermeture en %s", d)
	}
}

func TestStart(t *testing.T) {
	env := conformance.NewEnv(t)
	env.Stop()
	starts := 0
	a := launch(t, Options{Socket: env.Socket, StartInterval: time.Hour, Start: func(context.Context) (string, error) {
		starts++
		env.Start(t)
		return "", nil
	}})
	a.send(hello("a"))
	a.welcome()
	a.quit()
	if starts != 1 {
		t.Errorf("%d démarrages", starts)
	}
}

func TestStartHeld(t *testing.T) {
	a := launch(t, Options{Socket: filepath.Join(t.TempDir(), "absent.sock"), Start: func(context.Context) (string, error) { return "service arrêté", nil }})
	a.send(hello("a"))
	if s := a.state(Held); s.Message != "service arrêté" {
		t.Errorf("état %+v", s)
	}
}

func TestStarter(t *testing.T) {
	const loaded = "LoadState=loaded\nUnitFileState=%s\nActiveState=%s\n"
	for _, c := range []struct{ unit, active, want string }{
		{"enabled", "inactive", "service arrêté : systemctl --user start teskatl"},
		{"enabled", "failed", "service en échec : systemctl --user start teskatl"},
		{"enabled", "active", "service actif, mais il ne répond pas : systemctl --user restart teskatl"},
		{"disabled", "activating", "service en cours de démarrage ou d'arrêt"},
		{"disabled", "inactive", ""},
	} {
		if got := serviceHold(fmt.Sprintf(loaded, c.unit, c.active)); got != c.want {
			t.Errorf("%s %s : %q", c.unit, c.active, got)
		}
	}
	if got := serviceHold("LoadState=not-found\nUnitFileState=\nActiveState=inactive\n"); got != "" {
		t.Errorf("service absent : %q", got)
	}

	// Un socket propre à l'utilisateur ne concerne pas le service.
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(dir, "args")
	exe := filepath.Join(dir, "faux teskatl")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho \"$@\" > '"+mark+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "d.sock")
	s := Starter{Exe: exe, Socket: socket, Systemd: true, Systemctl: func(context.Context, ...string) (string, error) {
		t.Error("systemctl appelé")
		return "", nil
	}}
	if held, err := s.Start(context.Background()); held != "" || err != nil {
		t.Fatalf("%q %v", held, err)
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(5 * time.Millisecond) {
		if b, _ := os.ReadFile(mark); strings.TrimSpace(string(b)) == "daemon --socket "+socket {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("démon non lancé")
		}
	}
}
