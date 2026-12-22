package conformance

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/proto"
)

// Scénarios d'approbation et d'interruption (F-11, F-09). Ils ne supposent
// de l'agent que le modèle commun : une instruction qui déclenche un appel
// d'outil soumis à approbation (Options.ApprovalPrompt), une autre dont la
// demande expire (Options.ExpiryPrompt), une autre qui donne un tour assez
// long pour être interrompu (Options.CancelPrompt).

// clientName est le nom sous lequel la suite se présente au démon.
const clientName = "conformance"

// scenario porte ce que partagent les scénarios d'une session.
type scenario struct {
	env    *Env
	client *local.Client
	col    *collector
	info   proto.SessionInfo
	opts   Options
}

func newCommandID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

// until lit le journal jusqu'au premier événement qui satisfait match.
func (c *collector) until(t *testing.T, timeout time.Duration, what string, match func(proto.Record) bool) proto.Record {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case rec, ok := <-c.sub.Records():
			if !ok {
				t.Fatalf("abonnement coupé en attendant %s : %v", what, c.sub.Err())
			}
			c.all = append(c.all, rec)
			if match(rec) {
				return rec
			}
		case <-timer.C:
			t.Fatalf("pas de %s après %s", what, timeout)
		}
	}
}

func kindIs(kind string) func(proto.Record) bool {
	return func(r proto.Record) bool { return r.Event.Kind == kind }
}

// finalAck attend l'accusé final d'une commande.
func finalAck(t *testing.T, acks <-chan proto.CommandAck, timeout time.Duration) proto.CommandAck {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var last proto.CommandAck
	for {
		select {
		case a, ok := <-acks:
			if !ok {
				if last.Status == "" || last.Status == proto.AckReceived {
					t.Fatalf("pas d'accusé final : %+v", last)
				}
				return last
			}
			last = a
		case <-timer.C:
			t.Fatalf("accusé final absent après %s : %+v", timeout, last)
		}
	}
}

// prompt envoie une instruction et attend qu'elle soit acceptée.
func (s *scenario) prompt(t *testing.T, text string) {
	t.Helper()
	acks, err := s.client.Prompt(proto.Prompt{CommandID: newCommandID("conf"), SessionID: s.info.ID, Content: proto.TextContent(text)})
	if err != nil {
		t.Fatal(err)
	}
	checkAcks(t, acks, s.opts.Timeout, proto.AckAccepted)
}

// request envoie l'instruction qui déclenche une demande et attend celle-ci.
func (s *scenario) request(t *testing.T, text string) proto.Approval {
	t.Helper()
	start := len(s.col.all)
	s.prompt(t, text)
	rec := s.col.until(t, s.opts.Timeout, "demande d'approbation", kindIs(proto.EventApprovalRequested))
	ap := rec.Event.Approval
	if ap == nil || ap.ID == "" || rec.Event.Key != ap.ID {
		t.Fatalf("demande mal formée : %+v", rec.Event)
	}
	if ap.ToolCall == nil || ap.ToolCall.ID == "" || ap.ToolCall.Name == "" {
		t.Fatalf("demande sans appel d'outil : %+v", ap)
	}
	if ap.Source != proto.ApprovalSourceAgent && ap.Source != proto.ApprovalSourcePolicy {
		t.Errorf("origine de la demande : %q", ap.Source)
	}
	// Avant toute décision, l'appel n'est pas annoncé en cours (13.6).
	for _, r := range s.col.all[start:] {
		if tc := r.Event.ToolCall; tc != nil && tc.ID == ap.ToolCall.ID && tc.Status != "" && tc.Status != proto.ToolPending {
			t.Errorf("appel %s à l'état %s avant la décision", tc.ID, tc.Status)
		}
	}
	// La demande se retrouve dans la description de la session (F11-18).
	s.awaiting(t, ap.ID)
	return *ap
}

// awaiting vérifie qu'un client voit la demande en attente.
func (s *scenario) awaiting(t *testing.T, id string) {
	t.Helper()
	deadline := time.Now().Add(s.opts.Timeout)
	for {
		list, err := s.client.Sessions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, info := range list {
			if info.ID != s.info.ID || info.State != proto.StateAwaitingApproval {
				continue
			}
			for _, ap := range info.Approvals {
				if ap.ID == id {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("la demande %s n'apparaît pas en attente dans la liste des sessions", id)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// resolved attend l'issue journalisée d'une demande.
func (s *scenario) resolved(t *testing.T, id string) proto.Resolution {
	t.Helper()
	rec := s.col.until(t, s.opts.Timeout, "issue de "+id, func(r proto.Record) bool {
		return r.Event.Kind == proto.EventApprovalResolved && r.Event.Approval != nil && r.Event.Approval.ID == id
	})
	res := rec.Event.Approval.Resolution
	if res == nil {
		t.Fatalf("issue vide : %+v", rec.Event)
	}
	return *res
}

func (s *scenario) reply(t *testing.T, c *local.Client, id, decision string) <-chan proto.CommandAck {
	t.Helper()
	acks, err := c.Reply(proto.ApprovalReply{CommandID: newCommandID("reply"), SessionID: s.info.ID, ApprovalID: id, Decision: decision})
	if err != nil {
		t.Fatal(err)
	}
	return acks
}

// endTurn attend la fin du tour et vérifie le sort de l'appel soumis.
func (s *scenario) endTurn(t *testing.T, ap proto.Approval, res proto.Resolution) proto.Record {
	t.Helper()
	start := len(s.col.all)
	end := s.col.until(t, s.opts.Timeout, "fin du tour", kindIs(proto.EventTurnEnded))
	ended := false
	for _, r := range s.col.all[start:] {
		tc := r.Event.ToolCall
		if tc == nil || tc.ID != ap.ToolCall.ID {
			continue
		}
		if r.Event.Kind == proto.EventToolCallEnded {
			ended = true
		}
		if res.Outcome != proto.OutcomeAccepted && (tc.Status == proto.ToolInProgress || tc.Status == proto.ToolCompleted) {
			t.Errorf("appel %s à l'état %s malgré l'issue %s", tc.ID, tc.Status, res.Outcome)
		}
		if res.Outcome != proto.OutcomeAccepted && r.Event.Kind == proto.EventToolCallEnded && tc.Status != proto.ToolRefused {
			t.Errorf("appel %s terminé à l'état %s, attendu %s", tc.ID, tc.Status, proto.ToolRefused)
		}
		if res.Outcome == proto.OutcomeAccepted && tc.Status == proto.ToolRefused {
			t.Errorf("appel %s refusé malgré l'acceptation", tc.ID)
		}
	}
	// Un appel refusé se termine dans le journal avant la fin du tour : il
	// ne reste jamais en attente.
	if res.Outcome != proto.OutcomeAccepted && !ended {
		t.Errorf("appel %s refusé (%s) sans fin d'appel journalisée avant la fin du tour", ap.ToolCall.ID, res.Outcome)
	}
	s.col.drain(100 * time.Millisecond)
	return end
}

// decide joue une décision d'un client : accusé, issue, fin du tour.
func (s *scenario) decide(t *testing.T, decision, outcome string) {
	ap := s.request(t, s.opts.ApprovalPrompt)
	ack := finalAck(t, s.reply(t, s.client, ap.ID, decision), s.opts.Timeout)
	if ack.Status != proto.AckAccepted {
		t.Fatalf("décision rejetée : %+v", ack)
	}
	res := s.resolved(t, ap.ID)
	if res.Outcome != outcome || res.DecidedBy.Kind != proto.DeciderClient || res.DecidedBy.Client != clientName {
		t.Fatalf("issue %+v, attendu %s par %s", res, outcome, clientName)
	}
	if ack.Resolution == nil || *ack.Resolution != res {
		t.Errorf("l'accusé porte %+v, le journal %+v", ack.Resolution, res)
	}
	s.endTurn(t, ap, res)
	// Une décision tardive est rejetée avec l'issue (ERR-05).
	late := finalAck(t, s.reply(t, s.client, ap.ID, proto.DecisionAccept), s.opts.Timeout)
	if late.Status != proto.AckRejected || late.Code != proto.CodeApprovalResolved || late.Resolution == nil || *late.Resolution != res {
		t.Errorf("décision tardive : %+v", late)
	}
}

// concurrent fait décider deux clients en même temps : une seule décision
// est effective et les deux voient la même issue (CA-F11-03).
func (s *scenario) concurrent(t *testing.T, round int) {
	ap := s.request(t, s.opts.ApprovalPrompt)
	other := s.env.Dial(t)
	defer other.Close()
	var wg sync.WaitGroup
	acks := make([]proto.CommandAck, 2)
	for i, c := range []struct {
		client   *local.Client
		decision string
	}{{s.client, proto.DecisionAccept}, {other, proto.DecisionDeny}} {
		ch := s.reply(t, c.client, ap.ID, c.decision)
		wg.Add(1)
		go func() {
			defer wg.Done()
			acks[i] = finalAck(t, ch, s.opts.Timeout)
		}()
	}
	wg.Wait()
	res := s.resolved(t, ap.ID)
	accepted := 0
	for _, a := range acks {
		if a.Resolution == nil || *a.Resolution != res {
			t.Errorf("tour %d : accusé %+v, issue journalisée %+v", round, a, res)
		}
		switch {
		case a.Status == proto.AckAccepted:
			accepted++
		case a.Code != proto.CodeApprovalResolved:
			t.Errorf("tour %d : rejet inattendu %+v", round, a)
		}
	}
	if accepted != 1 {
		t.Errorf("tour %d : %d décisions effectives", round, accepted)
	}
	s.endTurn(t, ap, res)
}

// expiry laisse expirer une demande : refus, puis décision rejetée.
func (s *scenario) expiry(t *testing.T) {
	ap := s.request(t, s.opts.ExpiryPrompt)
	if ap.Deadline == nil {
		t.Error("demande expirable sans échéance")
	}
	res := s.resolved(t, ap.ID)
	if res.Outcome != proto.OutcomeExpired || res.DecidedBy.Kind != proto.DeciderExpiry {
		t.Fatalf("issue %+v, expiration attendue", res)
	}
	late := finalAck(t, s.reply(t, s.client, ap.ID, proto.DecisionAccept), s.opts.Timeout)
	if late.Status != proto.AckRejected || late.Resolution == nil || late.Resolution.Outcome != proto.OutcomeExpired {
		t.Errorf("décision après l'expiration : %+v", late)
	}
	s.endTurn(t, ap, res)
}

// clientLost coupe un client qui voyait la demande : rien n'est accepté, la
// demande reste traitable (CA-F11-05).
func (s *scenario) clientLost(t *testing.T) {
	ap := s.request(t, s.opts.ApprovalPrompt)
	other := s.env.Dial(t)
	sub, err := other.Subscribe(context.Background(), s.info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	(&collector{sub: sub}).until(t, s.opts.Timeout, "demande vue du second client", func(r proto.Record) bool {
		return r.Event.Kind == proto.EventApprovalRequested && r.Event.Approval != nil && r.Event.Approval.ID == ap.ID
	})
	other.Close()
	for _, r := range s.col.drain(time.Second) {
		if r.Event.Kind == proto.EventApprovalResolved {
			t.Fatalf("issue après la perte d'un client : %+v", r.Event.Approval.Resolution)
		}
	}
	s.awaiting(t, ap.ID)
	ack := finalAck(t, s.reply(t, s.client, ap.ID, proto.DecisionDeny), s.opts.Timeout)
	if ack.Status != proto.AckAccepted {
		t.Fatalf("décision après la perte d'un client : %+v", ack)
	}
	s.endTurn(t, ap, s.resolved(t, ap.ID))
}

func (s *scenario) cancel(t *testing.T, turnID string) proto.CommandAck {
	t.Helper()
	acks, err := s.client.Cancel(proto.Cancel{CommandID: newCommandID("cancel"), SessionID: s.info.ID, TurnID: turnID})
	if err != nil {
		t.Fatal(err)
	}
	return finalAck(t, acks, s.opts.Timeout)
}

// checkIdle vérifie qu'après une interruption la session reste ouverte.
func (s *scenario) checkIdle(t *testing.T) {
	t.Helper()
	got := waitState(t, s.env.Registry, s.info.ID, s.opts.Timeout, proto.StateIdle)
	if got.EndReason != "" {
		t.Fatalf("session terminée : %s", got.EndReason)
	}
}

// interrupt interrompt un tour, puis vérifie qu'une interruption tardive
// n'interrompt rien et que la session reste utilisable (F09-10, F09-11).
func (s *scenario) interrupt(t *testing.T) {
	s.prompt(t, s.opts.CancelPrompt)
	started := s.col.until(t, s.opts.Timeout, "début du tour", kindIs(proto.EventTurnStarted))
	turn := started.Event.TurnID
	ack := s.cancel(t, turn)
	if ack.Status != proto.AckAccepted {
		t.Fatalf("interruption rejetée : %+v", ack)
	}
	end := s.col.until(t, s.opts.Timeout, "fin du tour interrompu", kindIs(proto.EventTurnEnded))
	if end.Event.TurnID != turn || end.Event.StopReason != proto.StopCancelled {
		t.Errorf("fin du tour %q au motif %q, attendu %q cancelled", end.Event.TurnID, end.Event.StopReason, turn)
	}
	s.checkIdle(t)
	late := s.cancel(t, turn)
	if late.Status != proto.AckRejected || late.Code != proto.CodeTurnEnded {
		t.Errorf("interruption tardive : %+v", late)
	}
	// La session reprend une instruction.
	s.prompt(t, s.opts.Prompt)
	s.col.untilTurnEnded(t, s.opts.Timeout)
}

// cancelDuringApproval interrompt un tour qui attend une décision : la
// demande est annulée, l'appel refusé.
func (s *scenario) cancelDuringApproval(t *testing.T) {
	ap := s.request(t, s.opts.ApprovalPrompt)
	turn := ap.TurnID
	if turn == "" {
		for i := len(s.col.all) - 1; i >= 0; i-- {
			if s.col.all[i].Event.Kind == proto.EventTurnStarted {
				turn = s.col.all[i].Event.TurnID
				break
			}
		}
	}
	ack := s.cancel(t, turn)
	if ack.Status != proto.AckAccepted {
		t.Fatalf("interruption rejetée : %+v", ack)
	}
	res := s.resolved(t, ap.ID)
	if res.Outcome != proto.OutcomeCancelled || res.DecidedBy.Kind != proto.DeciderCancellation {
		t.Errorf("issue %+v, annulation attendue", res)
	}
	end := s.endTurn(t, ap, res)
	if end.Event.StopReason != proto.StopCancelled {
		t.Errorf("fin du tour au motif %q", end.Event.StopReason)
	}
	s.checkIdle(t)
}

// runApprovals joue les scénarios que les capacités et les options
// permettent.
func runApprovals(t *testing.T, s *scenario) {
	approvals := s.info.HasCapability(proto.CapApprovals) && s.opts.ApprovalPrompt != ""
	cancel := s.info.HasCapability(proto.CapCancel) && s.opts.CancelPrompt != ""
	if approvals {
		t.Run("approval_accepted", func(t *testing.T) { s.decide(t, proto.DecisionAccept, proto.OutcomeAccepted) })
		t.Run("approval_denied", func(t *testing.T) { s.decide(t, proto.DecisionDeny, proto.OutcomeDenied) })
		t.Run("approval_concurrent", func(t *testing.T) {
			for i := range max(s.opts.Repeat, 1) {
				s.concurrent(t, i)
			}
		})
		t.Run("approval_client_lost", s.clientLost)
		if s.opts.ExpiryPrompt != "" {
			t.Run("approval_expired", s.expiry)
		}
	}
	if cancel {
		t.Run("cancel_turn", s.interrupt)
	}
	if approvals && s.info.HasCapability(proto.CapCancel) {
		t.Run("cancel_during_approval", s.cancelDuringApproval)
	}
}

// approvalAfterRestart vérifie qu'une demande en attente survit au
// redémarrage du démon quand l'adaptateur la maintient (F11-18). Il rend le
// client et le collecteur ouverts sur le nouveau démon.
func approvalAfterRestart(t *testing.T, top *testing.T, s *scenario) {
	ap := s.request(t, s.opts.ApprovalPrompt)
	s.env.Restart(top)
	s.client = s.env.Dial(top)
	waitState(t, s.env.Registry, s.info.ID, s.opts.Timeout, proto.StateAwaitingApproval)
	s.awaiting(t, ap.ID)
	sub, err := s.client.Subscribe(context.Background(), s.info.ID, s.col.last())
	if err != nil {
		t.Fatal(err)
	}
	s.col.sub = sub
	ack := finalAck(t, s.reply(t, s.client, ap.ID, proto.DecisionDeny), s.opts.Timeout)
	if ack.Status != proto.AckAccepted {
		t.Fatalf("décision après le redémarrage : %+v", ack)
	}
	res := s.resolved(t, ap.ID)
	if res.Outcome != proto.OutcomeDenied {
		t.Errorf("issue %+v", res)
	}
	s.endTurn(t, ap, res)
}

// last rend le dernier numéro reçu.
func (c *collector) last() uint64 {
	if len(c.all) == 0 {
		return 0
	}
	return c.all[len(c.all)-1].Seq
}
