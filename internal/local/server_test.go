package local_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestSocketPermissionsAndLock(t *testing.T) {
	dir := shortDir(t)
	socket := filepath.Join(dir, "run", "daemon.sock")
	reg, _ := session.New(session.Options{})
	srv, err := local.Listen(local.Options{Path: socket, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Close()

	st, err := os.Stat(socket)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode du socket %o", st.Mode().Perm())
	}
	dst, _ := os.Stat(filepath.Dir(socket))
	if dst.Mode().Perm() != 0o700 {
		t.Errorf("mode du répertoire %o", dst.Mode().Perm())
	}
	// Une seconde instance est refusée, et ne casse pas la première.
	if _, err := local.Listen(local.Options{Path: socket, Registry: reg}); !errors.Is(err, local.ErrAlreadyRunning) {
		t.Fatalf("seconde instance : %v", err)
	}
	c, err := local.Dial(ctx(t), socket, "test", "")
	if err != nil {
		t.Fatalf("la première instance ne répond plus : %v", err)
	}
	c.Close()
}

func TestStaleSocketReplaced(t *testing.T) {
	dir := shortDir(t)
	socket := filepath.Join(dir, "daemon.sock")
	// Un socket laissé par un démon tué.
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	reg, _ := session.New(session.Options{})
	srv, err := local.Listen(local.Options{Path: socket, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Close()
	c, err := local.Dial(ctx(t), socket, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestDialWithoutDaemon(t *testing.T) {
	_, err := local.Dial(ctx(t), filepath.Join(shortDir(t), "none.sock"), "test", "")
	if !errors.Is(err, local.ErrDaemonUnreachable) {
		t.Fatalf("erreur %v", err)
	}
}

func rawLine(t *testing.T, socket string, lines ...string) proto.Message {
	t.Helper()
	nc, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	for _, l := range lines {
		if _, err := nc.Write([]byte(l + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	m, err := proto.NewReader(nc).Read()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRefusals(t *testing.T) {
	env := conformance.NewEnv(t)
	cases := []struct {
		name, line, code string
	}{
		{"version", `{"type":"hello","versions":[99],"agent":{"name":"a"},"cwd":"/w","agent_session_id":"x"}`, proto.CodeUnsupportedVersion},
		{"client_version", `{"type":"client_hello","versions":[0],"client":"c"}`, proto.CodeUnsupportedVersion},
		{"incomplete", `{"type":"hello","versions":[1],"agent":{"name":""},"cwd":"/w","agent_session_id":"x"}`, proto.CodeBadRequest},
		{"first_message", `{"type":"get_status","id":"1"}`, proto.CodeBadRequest},
		{"garbage", `nimporte quoi`, proto.CodeBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := rawLine(t, env.Socket, c.line)
			r, ok := m.(*proto.Refused)
			if !ok || r.Code != c.code {
				t.Fatalf("réponse %#v, refus %s attendu", m, c.code)
			}
			if c.code == proto.CodeUnsupportedVersion && len(r.Versions) == 0 {
				t.Fatal("refus de version sans les versions acceptées")
			}
		})
	}
	// Un refus ne crée pas de session.
	if n, _, _ := env.Registry.Counts(); n != 0 {
		t.Fatalf("%d sessions après des refus", n)
	}
}

func TestUnknownMessagesIgnored(t *testing.T) {
	env := conformance.NewEnv(t)
	nc, err := net.Dial("unix", env.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	w := proto.NewWriter(nc)
	r := proto.NewReader(nc)
	w.Write(&proto.Hello{Versions: []int{1}, Agent: proto.Agent{Name: "a", Version: "1"}, Cwd: "/w", AgentSessionID: "s"})
	welcome, _ := r.Read()
	id := welcome.(*proto.Welcome).SessionID
	nc.Write([]byte(`{"type":"teleport","to":"mars"}` + "\n"))
	nc.Write([]byte(`ligne cassée` + "\n"))
	w.Write(&proto.EventMsg{Event: proto.Event{Kind: "x_future", Extra: proto.Extra{"a": []byte(`1`)}}})
	w.Write(&proto.EventMsg{Event: proto.Event{Kind: proto.EventTurnStarted, TurnID: "t"}})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s, _ := env.Registry.Get(id); s.State == proto.StateRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("la connexion n'a pas survécu aux messages inconnus")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Le client reçoit l'événement inconnu tel quel, et peut l'ignorer.
	c := env.Dial(t)
	sub, err := c.Subscribe(ctx(t), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for rec := range sub.Records() {
		if rec.Event.Kind == "x_future" {
			found = true
		}
		if rec.Event.Kind == proto.EventStateChanged && rec.Event.State == proto.StateRunning {
			break
		}
	}
	if !found {
		t.Fatal("événement inconnu absent du journal")
	}
}

// Plusieurs adaptateurs et clients en même temps, dans le même répertoire :
// chaque instruction va à sa session.
func TestConcurrentSessions(t *testing.T) {
	env := conformance.NewEnv(t)
	const n = 5
	adapters := make([]*testadapter.Adapter, n)
	for i := range adapters {
		a, err := testadapter.Connect(ctx(t), testadapter.Config{Socket: env.Socket, Cwd: "/w", AgentSessionID: fmt.Sprintf("s%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		adapters[i] = a
		go a.Run(context.Background())
		t.Cleanup(func() { a.Close() })
	}
	var wg sync.WaitGroup
	for i, a := range adapters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := local.Dial(ctx(t), env.Socket, fmt.Sprintf("client-%d", i), "")
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			sub, err := c.Subscribe(ctx(t), a.SessionID, 0)
			if err != nil {
				t.Error(err)
				return
			}
			text := fmt.Sprintf("message %d", i)
			acks, err := c.Prompt(proto.Prompt{CommandID: fmt.Sprintf("c%d", i), SessionID: a.SessionID, Content: proto.TextContent(text)})
			if err != nil {
				t.Error(err)
				return
			}
			for range acks {
			}
			for rec := range sub.Records() {
				ev := rec.Event
				if ev.Kind == proto.EventMessageStarted && ev.Role == proto.RoleUser && ev.Content[0].Text != text {
					t.Errorf("session %d : instruction d'une autre session : %q", i, ev.Content[0].Text)
				}
				if ev.Kind == proto.EventTurnEnded {
					return
				}
			}
			t.Errorf("session %d : abonnement coupé : %v", i, sub.Err())
		}()
	}
	wg.Wait()
	st, err := env.Dial(t).Status(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	if st.Sessions != n || st.Adapters != n {
		t.Fatalf("état %+v", st)
	}
}

// Le démon redémarre : l'adaptateur se reconnecte et retrouve sa session,
// sans en créer une nouvelle.
func TestDaemonRestart(t *testing.T) {
	dir := shortDir(t)
	socket := filepath.Join(dir, "daemon.sock")
	reg, _ := session.New(session.Options{})
	defer reg.Close()
	srv, err := local.Listen(local.Options{Path: socket, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()

	connected := make(chan *testadapter.Adapter, 4)
	c, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		testadapter.Serve(c, testadapter.Config{Socket: socket, Cwd: "/w", AgentSessionID: "stable"}, func(a *testadapter.Adapter) { connected <- a })
	}()
	defer func() { cancel(); <-done }()

	first := <-connected
	srv.Close()
	// Pendant l'arrêt, la session est indisponible.
	if s, _ := reg.Get(first.SessionID); s.State != proto.StateUnavailable {
		t.Fatalf("état pendant l'arrêt : %s", s.State)
	}
	srv2, err := local.Listen(local.Options{Path: socket, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	go srv2.Serve()
	defer srv2.Close()
	select {
	case second := <-connected:
		if second.SessionID != first.SessionID || !second.Resumed {
			t.Fatalf("session %s puis %s (resumed=%v)", first.SessionID, second.SessionID, second.Resumed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pas de reconnexion")
	}
	if n, _, _ := reg.Counts(); n != 1 {
		t.Fatalf("%d sessions", n)
	}
}

func TestByeReasons(t *testing.T) {
	env := conformance.NewEnv(t)
	cfg := testadapter.Config{Socket: env.Socket, Cwd: "/w", AgentSessionID: "r"}
	a, err := testadapter.Connect(ctx(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	id := a.SessionID
	a.Bye(proto.EndReload)
	waitState(t, env.Registry, id, proto.StateUnavailable)

	a, err = testadapter.Connect(ctx(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if a.SessionID != id || !a.Resumed {
		t.Fatal("le rechargement a créé une session")
	}
	a.Bye(proto.EndNew)
	waitState(t, env.Registry, id, proto.StateEnded)
	if s, _ := env.Registry.Get(id); s.EndReason != proto.EndNew {
		t.Fatalf("motif %s", s.EndReason)
	}

	// La session suivante est liée à la précédente.
	next := cfg
	next.AgentSessionID = "r2"
	next.Link = &proto.Link{Relation: proto.RelationFollows, AgentSessionID: "r"}
	a, err = testadapter.Connect(ctx(t), next)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	s, _ := env.Registry.Get(a.SessionID)
	if s.Link == nil || s.Link.SessionID != id {
		t.Fatalf("lien %+v", s.Link)
	}
}

func waitState(t *testing.T, reg *session.Registry, id, state string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s, _ := reg.Get(id); s.State == state {
			return
		}
		if time.Now().After(deadline) {
			s, _ := reg.Get(id)
			t.Fatalf("état %s, attendu %s", s.State, state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSubscribeWithCursorAndErrors(t *testing.T) {
	env := conformance.NewEnv(t)
	a, err := testadapter.Connect(ctx(t), testadapter.Config{Socket: env.Socket, Cwd: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	go a.Run(context.Background())
	c := env.Dial(t)
	live, err := c.Subscribe(ctx(t), a.SessionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	acks, _ := c.Prompt(proto.Prompt{CommandID: "x", SessionID: a.SessionID[:4], Content: proto.TextContent("bonjour")})
	var last proto.CommandAck
	for ack := range acks {
		last = ack
	}
	if last.Status != proto.AckAccepted || last.SessionID != a.SessionID {
		t.Fatalf("accusé %+v", last)
	}
	for rec := range live.Records() {
		if rec.Event.Kind == proto.EventTurnEnded {
			break
		}
	}
	info, _ := env.Registry.Get(a.SessionID)
	if info.LastSeq < 3 {
		t.Fatalf("journal trop court : %d", info.LastSeq)
	}

	sub, err := c.Subscribe(ctx(t), a.SessionID, info.LastSeq-2)
	if err != nil {
		t.Fatal(err)
	}
	var seqs []uint64
	for len(seqs) < 2 {
		rec := <-sub.Records()
		seqs = append(seqs, rec.Seq)
	}
	if seqs[0] != info.LastSeq-1 || seqs[1] != info.LastSeq {
		t.Fatalf("numéros %v, dernier %d", seqs, info.LastSeq)
	}

	var re *local.RemoteError
	if _, err := c.Subscribe(ctx(t), "inconnue", 0); !errors.As(err, &re) || re.Code != proto.CodeUnknownSession {
		t.Fatalf("erreur %v", err)
	}
	acks, _ = c.Prompt(proto.Prompt{CommandID: "y", SessionID: "inconnue", Content: proto.TextContent("x")})
	if ack := <-acks; ack.Status != proto.AckRejected || ack.Code != proto.CodeUnknownSession {
		t.Fatalf("accusé %+v", ack)
	}
	// Rejet par l'agent.
	acks, _ = c.Prompt(proto.Prompt{CommandID: "z", SessionID: a.SessionID, Content: proto.TextContent("reject ceci")})
	for ack := range acks {
		last = ack
	}
	if last.Status != proto.AckRejected || last.Code != proto.CodeAgentRejected {
		t.Fatalf("accusé %+v", last)
	}
}
