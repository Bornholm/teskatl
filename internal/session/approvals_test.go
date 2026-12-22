package session

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

func approvalHello(agentSession, stream string) proto.Hello {
	h := hello(agentSession)
	h.Capabilities = []string{proto.CapApprovals, proto.CapCancel}
	h.Stream = stream
	return h
}

func approval(id string) proto.Approval {
	return proto.Approval{ID: id, TurnID: "t1", Source: proto.ApprovalSourcePolicy, ToolCall: &proto.ToolCall{ID: "call-" + id, Name: "bash"}}
}

func (f *fakeAdapter) replies() []*proto.ApprovalReply {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*proto.ApprovalReply
	for _, m := range f.sent {
		if p, ok := m.(*proto.ApprovalReply); ok {
			out = append(out, p)
		}
	}
	return out
}

func (f *fakeAdapter) cancels() []*proto.Cancel {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*proto.Cancel
	for _, m := range f.sent {
		if p, ok := m.(*proto.Cancel); ok {
			out = append(out, p)
		}
	}
	return out
}

func reply(r *Registry, sessionID, cmd, approvalID, decision, client string) *ackLog {
	l := collect()
	r.Reply(proto.ApprovalReply{CommandID: cmd, SessionID: sessionID, ApprovalID: approvalID, Decision: decision},
		proto.Origin{Kind: proto.OriginClient, Client: client}, l.notify)
	return l
}

// startTurn ouvre une session avec une demande en attente dans le tour t1.
func startTurn(t *testing.T, r *Registry, a *fakeAdapter, stream string) proto.SessionInfo {
	t.Helper()
	s, _, err := r.Open(approvalHello("x", stream), a)
	must(t, err)
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventTurnStarted, TurnID: "t1"}))
	must(t, r.RequestApproval(s.ID, a, approval("ap1"), 0))
	return s
}

func clientResolution(cmd, client, outcome string) proto.Resolution {
	return proto.Resolution{Outcome: outcome, DecidedBy: proto.Decider{Kind: proto.DeciderClient, Client: client, CommandID: cmd}}
}

func TestApprovalRequestedAndAccepted(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s := startTurn(t, r, a, "")
	got, _ := r.Get(s.ID)
	if got.State != proto.StateAwaitingApproval || len(got.Approvals) != 1 || got.Approvals[0].ID != "ap1" || got.Approvals[0].RequestedAt == nil {
		t.Fatalf("session %+v", got)
	}
	l := reply(r, s.ID, "c1", "ap1", proto.DecisionAccept, "tel")
	rs := a.replies()
	if len(rs) != 1 || rs[0].Decision != proto.DecisionAccept || rs[0].Origin.Client != "tel" || rs[0].SessionID != "" {
		t.Fatalf("transmis %+v", rs)
	}
	if got := l.statuses(); !equal(got, []string{"received"}) {
		t.Fatalf("accusés %v : une décision n'est effective qu'à la confirmation de l'adaptateur", got)
	}
	must(t, r.ResolveApproval(s.ID, a, "ap1", clientResolution("c1", "tel", proto.OutcomeAccepted), 0))
	if last := l.last(); last.Status != proto.AckAccepted || last.Resolution == nil || last.Resolution.Outcome != proto.OutcomeAccepted {
		t.Fatalf("accusé %+v", last)
	}
	got, _ = r.Get(s.ID)
	if got.State != proto.StateRunning || len(got.Approvals) != 0 {
		t.Fatalf("session après décision %+v", got)
	}
	sub, _ := r.Subscribe(s.ID, 0)
	recs := backlog(t, sub)
	want := []string{"state_changed:idle", "turn_started", "state_changed:running", "approval_requested", "state_changed:awaiting_approval", "approval_resolved", "state_changed:running"}
	if !equal(kinds(recs), want) {
		t.Fatalf("journal %v", kinds(recs))
	}
	res := recs[5].Event.Approval
	if res == nil || res.Resolution == nil || res.Resolution.DecidedBy.Client != "tel" || recs[5].Event.Key != "ap1" {
		t.Fatalf("issue journalisée %+v", recs[5].Event)
	}
}

// Deux clients décident en même temps : une seule décision part vers
// l'adaptateur, l'autre reçoit l'issue effective (RG-013, ERR-04).
func TestConcurrentRepliesSingleEffective(t *testing.T) {
	for i := range 100 {
		r := newRegistry(t, Options{})
		a := &fakeAdapter{}
		s := startTurn(t, r, a, "")
		var wg sync.WaitGroup
		logs := make([]*ackLog, 2)
		for j, d := range []string{proto.DecisionAccept, proto.DecisionDeny} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				logs[j] = reply(r, s.ID, fmt.Sprintf("c%d", j), "ap1", d, fmt.Sprintf("tel%d", j))
			}()
		}
		wg.Wait()
		rs := a.replies()
		if len(rs) != 1 {
			t.Fatalf("essai %d : %d décisions transmises", i, len(rs))
		}
		outcome := proto.OutcomeDenied
		if rs[0].Decision == proto.DecisionAccept {
			outcome = proto.OutcomeAccepted
		}
		res := clientResolution(rs[0].CommandID, rs[0].Origin.Client, outcome)
		must(t, r.ResolveApproval(s.ID, a, "ap1", res, 0))
		accepted := 0
		for _, l := range logs {
			last := l.last()
			if last.Resolution == nil || *last.Resolution != res {
				t.Fatalf("essai %d : issue %+v, attendu %+v", i, last.Resolution, res)
			}
			switch {
			case last.Status == proto.AckAccepted:
				accepted++
			case last.Code != proto.CodeApprovalResolved:
				t.Fatalf("essai %d : rejet %+v", i, last)
			}
		}
		if accepted != 1 {
			t.Fatalf("essai %d : %d décisions effectives", i, accepted)
		}
	}
}

// La décision locale l'emporte sur une décision distante en vol.
func TestLocalDecisionWinsOverInflightReply(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s := startTurn(t, r, a, "")
	l := reply(r, s.ID, "c1", "ap1", proto.DecisionAccept, "tel")
	local := proto.Resolution{Outcome: proto.OutcomeDenied, DecidedBy: proto.Decider{Kind: proto.DeciderLocalUI}}
	must(t, r.ResolveApproval(s.ID, a, "ap1", local, 0))
	if last := l.last(); last.Status != proto.AckRejected || last.Code != proto.CodeApprovalResolved || last.Resolution.DecidedBy.Kind != proto.DeciderLocalUI {
		t.Fatalf("accusé %+v", last)
	}
	// Décision tardive : rejetée avec l'issue, sans rien transmettre.
	late := reply(r, s.ID, "c2", "ap1", proto.DecisionAccept, "tel")
	if last := late.last(); last.Status != proto.AckRejected || last.Code != proto.CodeApprovalResolved || last.Resolution.Outcome != proto.OutcomeDenied {
		t.Fatalf("décision tardive %+v", last)
	}
	if n := len(a.replies()); n != 1 {
		t.Fatalf("%d décisions transmises", n)
	}
	// Une seconde issue est ignorée : la première est immuable (RG-014).
	must(t, r.ResolveApproval(s.ID, a, "ap1", clientResolution("c1", "tel", proto.OutcomeAccepted), 0))
	sub, _ := r.Subscribe(s.ID, 0)
	n := 0
	for _, rec := range backlog(t, sub) {
		if rec.Event.Kind == proto.EventApprovalResolved {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d issues journalisées", n)
	}
}

// Un adaptateur qui n'applique pas la décision transmise la rejette ; les
// décisions qui attendaient derrière sont rejetées avec elle et la demande
// reste en attente.
func TestRejectedReplyReleasesWaiters(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s := startTurn(t, r, a, "")
	l1 := reply(r, s.ID, "c1", "ap1", proto.DecisionAccept, "tel1")
	l2 := reply(r, s.ID, "c2", "ap1", proto.DecisionDeny, "tel2")
	must(t, r.Ack(s.ID, a, proto.CommandAck{CommandID: "c1", Status: proto.AckRejected, Code: proto.CodeBadRequest, Message: "non"}))
	for _, l := range []*ackLog{l1, l2} {
		if last := l.last(); last.Status != proto.AckRejected || last.Code != proto.CodeBadRequest {
			t.Fatalf("accusé %+v", last)
		}
	}
	// Une nouvelle décision part.
	reply(r, s.ID, "c3", "ap1", proto.DecisionDeny, "tel2")
	if n := len(a.replies()); n != 2 {
		t.Fatalf("%d décisions transmises", n)
	}
}

// Aucune issue invalide n'est prise pour une décision (PF-08).
func TestInvalidResolutionRefused(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s := startTurn(t, r, a, "")
	for _, res := range []proto.Resolution{
		{Outcome: "maybe", DecidedBy: proto.Decider{Kind: proto.DeciderClient}},
		{Outcome: proto.OutcomeAccepted, DecidedBy: proto.Decider{Kind: proto.DeciderExpiry}},
		{Outcome: proto.OutcomeAccepted, DecidedBy: proto.Decider{Kind: "robot"}},
	} {
		if err := r.ResolveApproval(s.ID, a, "ap1", res, 0); err == nil {
			t.Fatalf("issue %+v acceptée", res)
		}
	}
	if err := r.ResolveApproval(s.ID, a, "nope", clientResolution("c", "x", proto.OutcomeDenied), 0); err == nil {
		t.Fatal("issue d'une demande inconnue acceptée")
	}
	got, _ := r.Get(s.ID)
	if got.State != proto.StateAwaitingApproval {
		t.Fatalf("état %s", got.State)
	}
	if err := r.RequestApproval(s.ID, a, proto.Approval{ID: "x", Source: "magic", ToolCall: &proto.ToolCall{ID: "c", Name: "n"}}, 0); err == nil {
		t.Fatal("origine inconnue acceptée")
	}
	if err := r.Publish(s.ID, a, proto.Event{Kind: proto.EventApprovalResolved}); err == nil {
		t.Fatal("événement réservé accepté")
	}
}

func TestReplyChecks(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s := startTurn(t, r, a, "")
	cases := []struct {
		approval, decision, code string
	}{
		{"ap1", "maybe", proto.CodeBadRequest},
		{"", proto.DecisionAccept, proto.CodeBadRequest},
		{"zz", proto.DecisionAccept, proto.CodeUnknownApproval},
	}
	for i, c := range cases {
		l := reply(r, s.ID, fmt.Sprintf("k%d", i), c.approval, c.decision, "tel")
		if last := l.last(); last.Status != proto.AckRejected || last.Code != c.code {
			t.Fatalf("%+v : accusé %+v", c, last)
		}
	}
	// Une session sans la capacité refuse décisions et demandes.
	b := &fakeAdapter{}
	plain, _, _ := r.Open(hello("plain"), b)
	if l := reply(r, plain.ID, "k9", "ap1", proto.DecisionAccept, "tel"); l.last().Code != proto.CodeCapabilityMissing {
		t.Fatalf("accusé %+v", l.last())
	}
	if err := r.RequestApproval(plain.ID, b, approval("ap1"), 0); err == nil {
		t.Fatal("demande d'une session sans la capacité acceptée")
	}
	l := collect()
	r.Cancel(proto.Cancel{CommandID: "k10", SessionID: plain.ID, TurnID: "t1"}, proto.Origin{}, l.notify)
	if l.last().Code != proto.CodeCapabilityMissing {
		t.Fatalf("interruption %+v", l.last())
	}
}

// La perte de l'adaptateur n'accepte rien : la demande reste en attente,
// la décision en vol est close au résultat inconnu, et l'adaptateur revenu
// sur son flux la maintient.
func TestDetachKeepsApprovalPending(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s := startTurn(t, r, a, "flux-1")
	l := reply(r, s.ID, "c1", "ap1", proto.DecisionAccept, "tel")
	r.Detach(s.ID, a)
	if last := l.last(); last.Status != proto.AckRejected || last.Code != proto.CodeSessionUnavailable {
		t.Fatalf("accusé %+v", last)
	}
	got, _ := r.Get(s.ID)
	if got.State != proto.StateUnavailable || len(got.Approvals) != 1 {
		t.Fatalf("session %+v", got)
	}
	if l := reply(r, s.ID, "c2", "ap1", proto.DecisionAccept, "tel"); l.last().Code != proto.CodeSessionUnavailable {
		t.Fatalf("décision pendant la coupure %+v", l.last())
	}
	b := &fakeAdapter{}
	h := approvalHello("x", "flux-1")
	h.State, h.TurnID = proto.StateRunning, "t1"
	_, _, err := r.Open(h, b)
	must(t, err)
	got, _ = r.Get(s.ID)
	if got.State != proto.StateAwaitingApproval || len(got.Approvals) != 1 {
		t.Fatalf("session reprise %+v", got)
	}
	// Un autre flux : une autre instance, qui ne maintient pas la demande.
	c := &fakeAdapter{}
	h.Stream = "flux-2"
	_, _, err = r.Open(h, c)
	must(t, err)
	got, _ = r.Get(s.ID)
	if got.State != proto.StateRunning || len(got.Approvals) != 0 {
		t.Fatalf("session relancée %+v", got)
	}
	if l := reply(r, s.ID, "c3", "ap1", proto.DecisionAccept, "tel"); l.last().Resolution == nil || l.last().Resolution.Outcome != proto.OutcomeCancelled {
		t.Fatalf("décision après annulation %+v", l.last())
	}
}

// Les demandes en attente survivent au redémarrage du démon.
func TestApprovalSurvivesRestart(t *testing.T) {
	st := NewMemoryStore()
	r1, _ := New(Options{Store: st})
	a := &fakeAdapter{}
	s := startTurn(t, r1, a, "flux-1")
	r1.Close()
	r2 := newRegistry(t, Options{Store: st})
	got, _ := r2.Get(s.ID)
	if got.State != proto.StateUnavailable || len(got.Approvals) != 1 {
		t.Fatalf("session rechargée %+v", got)
	}
	b := &fakeAdapter{}
	h := approvalHello("x", "flux-1")
	h.State, h.TurnID = proto.StateRunning, "t1"
	_, _, err := r2.Open(h, b)
	must(t, err)
	got, _ = r2.Get(s.ID)
	if got.State != proto.StateAwaitingApproval {
		t.Fatalf("état %s", got.State)
	}
	l := reply(r2, s.ID, "c1", "ap1", proto.DecisionDeny, "tel")
	must(t, r2.ResolveApproval(s.ID, b, "ap1", clientResolution("c1", "tel", proto.OutcomeDenied), 0))
	if l.last().Status != proto.AckAccepted {
		t.Fatalf("accusé %+v", l.last())
	}
	// Une demande renvoyée après son issue n'est pas rouverte.
	must(t, r2.RequestApproval(s.ID, b, approval("ap1"), 0))
	if got, _ := r2.Get(s.ID); len(got.Approvals) != 0 {
		t.Fatal("demande tranchée rouverte")
	}
}

func TestEndCancelsApprovals(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s := startTurn(t, r, a, "")
	r.End(s.ID, a, proto.EndClosed)
	sub, _ := r.Subscribe(s.ID, 0)
	var res *proto.Resolution
	for _, rec := range backlog(t, sub) {
		if rec.Event.Kind == proto.EventApprovalResolved {
			res = rec.Event.Approval.Resolution
		}
	}
	if res == nil || res.Outcome != proto.OutcomeCancelled || res.DecidedBy.Kind != proto.DeciderCancellation {
		t.Fatalf("issue %+v", res)
	}
}

func cancel(r *Registry, sessionID, cmd, turn string) *ackLog {
	l := collect()
	r.Cancel(proto.Cancel{CommandID: cmd, SessionID: sessionID, TurnID: turn}, proto.Origin{Kind: proto.OriginClient, Client: "tel"}, l.notify)
	return l
}

// Une interruption vise un tour : après sa fin, elle n'interrompt rien
// (F09-11, ERR-06).
func TestCancelTargetsTurn(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s, _, _ := r.Open(approvalHello("x", ""), a)
	if l := cancel(r, s.ID, "k1", "t1"); l.last().Code != proto.CodeTurnEnded {
		t.Fatalf("sans tour : %+v", l.last())
	}
	if l := cancel(r, s.ID, "k2", ""); l.last().Code != proto.CodeBadRequest {
		t.Fatalf("sans tour visé : %+v", l.last())
	}
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventTurnStarted, TurnID: "t2"}))
	if l := cancel(r, s.ID, "k3", "t1"); l.last().Code != proto.CodeTurnEnded {
		t.Fatalf("autre tour : %+v", l.last())
	}
	l := cancel(r, s.ID, "k4", "t2")
	cs := a.cancels()
	if len(cs) != 1 || cs[0].TurnID != "t2" || cs[0].SessionID != "" || cs[0].Origin.Client != "tel" {
		t.Fatalf("transmis %+v", cs)
	}
	must(t, r.Ack(s.ID, a, proto.CommandAck{CommandID: "k4", Status: proto.AckAccepted}))
	if l.last().Status != proto.AckAccepted {
		t.Fatalf("accusé %+v", l.last())
	}
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventTurnEnded, TurnID: "t2", StopReason: proto.StopCancelled}))
	got, _ := r.Get(s.ID)
	if got.State != proto.StateIdle {
		t.Fatalf("l'interruption a fermé la session : %s", got.State)
	}
	if l := cancel(r, s.ID, "k5", "t2"); l.last().Code != proto.CodeTurnEnded {
		t.Fatalf("interruption tardive %+v", l.last())
	}
	if n := len(a.cancels()); n != 1 {
		t.Fatalf("%d interruptions transmises", n)
	}
}

// Après un redémarrage, le tour est inconnu tant que l'adaptateur ne l'a pas
// dit : l'adaptateur tranche.
func TestCancelUnknownTurnForwarded(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	h := approvalHello("x", "")
	h.State = proto.StateRunning
	s, _, _ := r.Open(h, a)
	cancel(r, s.ID, "k1", "t9")
	if n := len(a.cancels()); n != 1 {
		t.Fatalf("%d interruptions transmises", n)
	}
}

// failingAppend fait échouer la journalisation d'un type d'événement.
type failingAppend struct {
	Store
	mu   sync.Mutex
	kind string
}

func (f *failingAppend) Append(sessionID string, at time.Time, ev proto.Event, src *Source) (proto.Record, error) {
	f.mu.Lock()
	kind := f.kind
	f.mu.Unlock()
	if ev.Kind == kind {
		return proto.Record{}, fmt.Errorf("disque plein")
	}
	return f.Store.Append(sessionID, at, ev, src)
}

// Une demande que le journal n'a pas reçue n'existe pas : ni la
// description de la session ni un client ne la voient, et elle reste
// recevable une fois le journal rétabli.
func TestApprovalNotKeptWhenJournalFails(t *testing.T) {
	st := &failingAppend{Store: NewMemoryStore(), kind: proto.EventApprovalRequested}
	r := newRegistry(t, Options{Store: st})
	a := &fakeAdapter{}
	s, _, err := r.Open(approvalHello("x", "flux-1"), a)
	must(t, err)
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventTurnStarted, TurnID: "t1"}))
	if err := r.RequestApproval(s.ID, a, approval("ap1"), 0); err == nil {
		t.Fatal("journalisation en échec acceptée")
	}
	got, _ := r.Get(s.ID)
	if len(got.Approvals) != 0 || got.State == proto.StateAwaitingApproval {
		t.Fatalf("demande non journalisée visible : %+v", got)
	}
	if l := reply(r, s.ID, "c1", "ap1", proto.DecisionAccept, "tel"); l.last().Status != proto.AckRejected {
		t.Fatalf("décision sur une demande non journalisée : %+v", l.last())
	}
	st.mu.Lock()
	st.kind = ""
	st.mu.Unlock()
	must(t, r.RequestApproval(s.ID, a, approval("ap1"), 0))
	if got, _ := r.Get(s.ID); len(got.Approvals) != 1 {
		t.Fatalf("demande renvoyée non enregistrée : %+v", got)
	}
}
