package session

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

type fakeAdapter struct {
	mu     sync.Mutex
	sent   []proto.Message
	fail   bool
	closed bool
}

func (f *fakeAdapter) Send(m proto.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("coupé")
	}
	f.sent = append(f.sent, m)
	return nil
}

func (f *fakeAdapter) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeAdapter) prompts() []*proto.Prompt {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*proto.Prompt
	for _, m := range f.sent {
		if p, ok := m.(*proto.Prompt); ok {
			out = append(out, p)
		}
	}
	return out
}

func hello(agentSession string) proto.Hello {
	return proto.Hello{
		Versions: []int{1}, Agent: proto.Agent{Name: "agent-a", Version: "1"},
		Capabilities: []string{proto.CapStreaming, proto.CapFollowUp}, Cwd: "/w", AgentSessionID: agentSession,
	}
}

func newRegistry(t *testing.T, opts Options) *Registry {
	t.Helper()
	r, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

func kinds(recs []proto.Record) []string {
	var out []string
	for _, r := range recs {
		k := r.Event.Kind
		if k == proto.EventStateChanged {
			k += ":" + r.Event.State
		}
		out = append(out, k)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestOpenAndStateFromTurns(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	info, resumed, err := r.Open(hello("x"), a)
	if err != nil || resumed {
		t.Fatalf("open : %v %v", err, resumed)
	}
	if info.State != proto.StateIdle {
		t.Fatalf("état initial %s", info.State)
	}
	must(t, r.Publish(info.ID, a, proto.Event{Kind: proto.EventTurnStarted, TurnID: "t1"}))
	if got, _ := r.Get(info.ID); got.State != proto.StateRunning {
		t.Fatalf("état %s", got.State)
	}
	must(t, r.Publish(info.ID, a, proto.Event{Kind: proto.EventTurnEnded, TurnID: "t1", StopReason: proto.StopEndTurn}))
	sub, err := r.Subscribe(info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"state_changed:idle", "turn_started", "state_changed:running", "turn_ended", "state_changed:idle"}
	if got := kinds(backlog(t, sub)); !equal(got, want) {
		t.Fatalf("journal %v, attendu %v", got, want)
	}
	for i, rec := range backlog(t, sub) {
		if rec.Seq != uint64(i+1) {
			t.Fatalf("numéro %d à la position %d", rec.Seq, i)
		}
	}
}

func TestReservedKindsRefused(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	info, _, _ := r.Open(hello("x"), a)
	if err := r.Publish(info.ID, a, proto.Event{Kind: proto.EventSessionEnded}); err == nil {
		t.Fatal("événement réservé accepté")
	}
	if err := r.Publish(info.ID, &fakeAdapter{}, proto.Event{Kind: proto.EventTurnStarted}); err == nil {
		t.Fatal("événement d'un autre adaptateur accepté")
	}
}

func TestOpenValidation(t *testing.T) {
	r := newRegistry(t, Options{})
	for _, h := range []proto.Hello{
		{AgentSessionID: "x", Cwd: "/w"},
		{Agent: proto.Agent{Name: "a"}, Cwd: "/w"},
		{Agent: proto.Agent{Name: "a"}, AgentSessionID: "x"},
	} {
		if _, _, err := r.Open(h, &fakeAdapter{}); err == nil {
			t.Errorf("annonce incomplète acceptée : %+v", h)
		}
	}
}

func TestSameCwdTwoSessions(t *testing.T) {
	r := newRegistry(t, Options{})
	a1, a2 := &fakeAdapter{}, &fakeAdapter{}
	s1, _, _ := r.Open(hello("x"), a1)
	s2, _, _ := r.Open(hello("y"), a2)
	if s1.ID == s2.ID {
		t.Fatal("deux sessions confondues")
	}
	acks := collect()
	r.Submit(proto.Prompt{CommandID: "c1", SessionID: s1.ID, Content: proto.TextContent("pour 1")}, proto.Origin{Kind: proto.OriginClient}, acks.notify)
	if len(a1.prompts()) != 1 || len(a2.prompts()) != 0 {
		t.Fatal("instruction mal routée")
	}
}

func TestReconnectReattaches(t *testing.T) {
	r := newRegistry(t, Options{})
	a1 := &fakeAdapter{}
	s1, _, _ := r.Open(hello("x"), a1)
	r.Detach(s1.ID, a1)
	if got, _ := r.Get(s1.ID); got.State != proto.StateUnavailable {
		t.Fatalf("état après perte %s", got.State)
	}
	a2 := &fakeAdapter{}
	h := hello("x")
	h.State = proto.StateRunning
	s2, resumed, err := r.Open(h, a2)
	if err != nil || !resumed || s2.ID != s1.ID {
		t.Fatalf("rattachement : %v %v %s/%s", err, resumed, s1.ID, s2.ID)
	}
	if s2.State != proto.StateRunning {
		t.Fatalf("état après rattachement %s", s2.State)
	}
	if len(r.List()) != 1 {
		t.Fatal("une reconnexion a créé une session")
	}
	// L'ancienne connexion n'a plus la parole.
	if err := r.Publish(s1.ID, a1, proto.Event{Kind: proto.EventTurnEnded}); err == nil {
		t.Fatal("ancien adaptateur accepté")
	}
}

func TestReplacingAdapterClosesOld(t *testing.T) {
	r := newRegistry(t, Options{})
	a1, a2 := &fakeAdapter{}, &fakeAdapter{}
	r.Open(hello("x"), a1)
	r.Open(hello("x"), a2)
	deadline := time.Now().Add(time.Second)
	for {
		a1.mu.Lock()
		closed := a1.closed
		a1.mu.Unlock()
		if closed {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("ancienne connexion non fermée")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestEndThenNewSessionLinked(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s1, _, _ := r.Open(hello("x"), a)
	r.End(s1.ID, a, proto.EndNew)
	got, _ := r.Get(s1.ID)
	if got.State != proto.StateEnded || got.EndReason != proto.EndNew {
		t.Fatalf("fin : %s %s", got.State, got.EndReason)
	}
	h := hello("y")
	h.Link = &proto.Link{Relation: proto.RelationFollows, AgentSessionID: "x"}
	s2, _, _ := r.Open(h, &fakeAdapter{})
	if s2.Link == nil || s2.Link.SessionID != s1.ID {
		t.Fatalf("lien absent : %+v", s2.Link)
	}
	// Une session terminée refuse les instructions.
	acks := collect()
	r.Submit(proto.Prompt{CommandID: "c", SessionID: s1.ID, Content: proto.TextContent("x")}, proto.Origin{}, acks.notify)
	if a := acks.last(); a.Status != proto.AckRejected || a.Code != proto.CodeSessionEnded {
		t.Fatalf("accusé %+v", a)
	}
	// Le même identifiant d'agent rouvre une nouvelle session.
	s3, resumed, _ := r.Open(hello("x"), &fakeAdapter{})
	if resumed || s3.ID == s1.ID {
		t.Fatal("session terminée rouverte")
	}
	// La nouvelle session reprend la conversation de la session terminée.
	if s3.Link == nil || s3.Link.Relation != proto.RelationResumes || s3.Link.SessionID != s1.ID {
		t.Fatalf("lien %+v", s3.Link)
	}
}

func TestUnavailableTimeout(t *testing.T) {
	r := newRegistry(t, Options{UnavailableTimeout: 20 * time.Millisecond})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	r.Detach(s.ID, a)
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, _ := r.Get(s.ID)
		if got.State == proto.StateEnded {
			if got.EndReason != proto.EndAdapterLost {
				t.Fatalf("motif %s", got.EndReason)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("session jamais expirée")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type ackLog struct {
	mu   sync.Mutex
	acks []proto.CommandAck
}

func collect() *ackLog { return &ackLog{} }

func (l *ackLog) notify(a proto.CommandAck) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.acks = append(l.acks, a)
}

func (l *ackLog) statuses() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, a := range l.acks {
		out = append(out, a.Status)
	}
	return out
}

func (l *ackLog) last() proto.CommandAck {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.acks) == 0 {
		return proto.CommandAck{}
	}
	return l.acks[len(l.acks)-1]
}

func TestCommandAcksAndIdempotence(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	p := proto.Prompt{CommandID: "c1", SessionID: s.ID, Content: proto.TextContent("bonjour")}
	l1 := collect()
	r.Submit(p, proto.Origin{Kind: proto.OriginClient, Client: "test"}, l1.notify)
	l2 := collect()
	r.Submit(p, proto.Origin{Kind: proto.OriginClient}, l2.notify)
	if n := len(a.prompts()); n != 1 {
		t.Fatalf("%d transmissions pour une commande", n)
	}
	sent := a.prompts()[0]
	if sent.SessionID != "" || sent.Origin == nil || sent.Origin.Client != "test" {
		t.Fatalf("instruction transmise : %+v", sent)
	}
	must(t, r.Ack(s.ID, a, proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted}))
	if got := l1.statuses(); !equal(got, []string{"received", "accepted"}) {
		t.Fatalf("accusés 1 : %v", got)
	}
	if got := l2.statuses(); !equal(got, []string{"received", "accepted"}) {
		t.Fatalf("accusés 2 : %v", got)
	}
	// Après coup, le doublon reçoit directement l'état final.
	l3 := collect()
	r.Submit(p, proto.Origin{}, l3.notify)
	if got := l3.statuses(); !equal(got, []string{"accepted"}) {
		t.Fatalf("accusés 3 : %v", got)
	}
	// Un second accusé ne change rien.
	must(t, r.Ack(s.ID, a, proto.CommandAck{CommandID: "c1", Status: proto.AckRejected}))
	if got := l1.statuses(); len(got) != 2 {
		t.Fatalf("accusés 1 après doublon : %v", got)
	}
}

func TestAdapterRejection(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	l := collect()
	r.Submit(proto.Prompt{CommandID: "c1", SessionID: s.ID, Content: proto.TextContent("x")}, proto.Origin{}, l.notify)
	must(t, r.Ack(s.ID, a, proto.CommandAck{CommandID: "c1", Status: proto.AckRejected, Message: "non"}))
	last := l.last()
	if last.Status != proto.AckRejected || last.Code != proto.CodeAgentRejected || last.Message != "non" {
		t.Fatalf("rejet %+v", last)
	}
}

func TestPromptChecks(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	cases := []struct {
		p    proto.Prompt
		code string
	}{
		{proto.Prompt{CommandID: "", Content: proto.TextContent("x")}, proto.CodeBadRequest},
		{proto.Prompt{CommandID: "a", Content: proto.TextContent("  \n ")}, proto.CodeBadRequest},
		{proto.Prompt{CommandID: "b", Content: proto.TextContent("x"), Delivery: proto.DeliverySteer}, proto.CodeCapabilityMissing},
		{proto.Prompt{CommandID: "c", Content: []proto.Content{{Type: proto.ContentImage, Data: "AA==", MimeType: "image/png"}}}, proto.CodeCapabilityMissing},
		{proto.Prompt{CommandID: "d", Content: proto.TextContent("x"), Delivery: "teleport"}, proto.CodeBadRequest},
		{proto.Prompt{CommandID: "e", Content: []proto.Content{{Type: "video"}}}, proto.CodeBadRequest},
	}
	for _, c := range cases {
		c.p.SessionID = s.ID
		l := collect()
		r.Submit(c.p, proto.Origin{}, l.notify)
		if got := l.last(); got.Status != proto.AckRejected || got.Code != c.code {
			t.Errorf("%+v : accusé %+v, code attendu %s", c.p, got, c.code)
		}
	}
	if n := len(a.prompts()); n != 0 {
		t.Fatalf("%d instructions transmises", n)
	}
	// La mise à la suite est déclarée : acceptée.
	l := collect()
	r.Submit(proto.Prompt{CommandID: "f", SessionID: s.ID, Content: proto.TextContent("x"), Delivery: proto.DeliveryFollowUp}, proto.Origin{}, l.notify)
	if got := l.last(); got.Status != proto.AckReceived {
		t.Fatalf("accusé %+v", got)
	}
}

func TestSendFailureRejects(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{fail: true}
	s, _, _ := r.Open(hello("x"), a)
	l := collect()
	r.Submit(proto.Prompt{CommandID: "c", SessionID: s.ID, Content: proto.TextContent("x")}, proto.Origin{}, l.notify)
	if got := l.statuses(); !equal(got, []string{"received", "rejected"}) {
		t.Fatalf("accusés %v", got)
	}
}

func TestSubscribeCursorAndLive(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	for i := 0; i < 5; i++ {
		must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: "x"}))
	}
	sub, err := r.Subscribe(s.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(backlog(t, sub)) != 3 || backlog(t, sub)[0].Seq != 4 {
		t.Fatalf("rattrapage %+v", backlog(t, sub))
	}
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Text: "y"}))
	select {
	case rec := <-sub.C():
		if rec.Seq != 7 || rec.Event.Text != "y" {
			t.Fatalf("direct %+v", rec)
		}
	case <-time.After(time.Second):
		t.Fatal("direct absent")
	}
	r.Unsubscribe(sub)
	if _, ok := <-sub.C(); ok {
		t.Fatal("canal ouvert après désabonnement")
	}
	if sub.Err() != nil {
		t.Fatal("cause inattendue")
	}
	if sub, _ := r.Subscribe(s.ID, ^uint64(0)); len(backlog(t, sub)) != 0 {
		t.Fatal("rattrapage après un curseur futur")
	}
	if _, err := r.Subscribe("nope", 0); err == nil {
		t.Fatal("abonnement à une session inconnue")
	}
}

func TestSlowSubscriberDropped(t *testing.T) {
	r := newRegistry(t, Options{SubscriberBuffer: 2})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	sub, _ := r.Subscribe(s.ID, 0)
	for i := 0; i < 5; i++ {
		must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventMessageDelta}))
	}
	n := 0
	for range sub.C() {
		n++
	}
	if n != 2 {
		t.Fatalf("%d événements reçus avant la coupure", n)
	}
	var e *Error
	if !errors.As(sub.Err(), &e) || e.Code != proto.CodeLagging {
		t.Fatalf("cause %v", sub.Err())
	}
}

func TestResolve(t *testing.T) {
	ids := []string{"abc111", "abc222", "def333"}
	i := 0
	r := newRegistry(t, Options{NewID: func() string { i++; return ids[i-1] }})
	for _, x := range []string{"1", "2", "3"} {
		r.Open(hello(x), &fakeAdapter{})
	}
	if id, err := r.Resolve("def"); err != nil || id != "def333" {
		t.Fatalf("%s %v", id, err)
	}
	if _, err := r.Resolve("abc"); err == nil {
		t.Fatal("préfixe ambigu accepté")
	}
	if _, err := r.Resolve("zzz"); err == nil {
		t.Fatal("préfixe inconnu accepté")
	}
}

func TestReloadFromStore(t *testing.T) {
	st := NewMemoryStore()
	r1, _ := New(Options{Store: st})
	a := &fakeAdapter{}
	s, _, _ := r1.Open(hello("x"), a)
	r1.Close()
	r2 := newRegistry(t, Options{Store: st})
	got, ok := r2.Get(s.ID)
	if !ok || got.State != proto.StateUnavailable {
		t.Fatalf("session rechargée : %+v", got)
	}
	again, resumed, _ := r2.Open(hello("x"), &fakeAdapter{})
	if !resumed || again.ID != s.ID {
		t.Fatal("rattachement après rechargement impossible")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func backlog(t testing.TB, sub *Subscription) []proto.Record {
	t.Helper()
	recs, err := sub.Backlog()
	if err != nil {
		t.Fatal(err)
	}
	return recs
}
