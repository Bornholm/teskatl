package testadapter

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// pendingApproval est une demande en attente d'issue. La première issue
// l'emporte : settle arbitre sous le verrou de l'état.
type pendingApproval struct {
	approval proto.Approval
	done     chan struct{}
	res      proto.Resolution
}

// approvalStep joue un appel d'outil soumis à approbation. Il rend faux si
// le tour a été interrompu pendant l'attente.
func (a *Adapter) approvalStep(ctx context.Context, turnID, text string, step time.Duration, emit func(proto.Event) bool) bool {
	st := a.state
	args, _ := json.Marshal(map[string]string{"text": text})
	callID := "call-ap-" + turnID
	key := st.keyPrefix + callID
	name := "write"
	emit(proto.Event{Kind: proto.EventToolCallStarted, Key: key, ToolCall: &proto.ToolCall{ID: callID, Name: name, Status: proto.ToolPending, Arguments: args}})

	source := proto.ApprovalSourcePolicy
	if strings.Contains(text, "agent-approval") {
		source = proto.ApprovalSourceAgent
	}
	timeout := a.cfg.ApprovalTimeout
	if timeout <= 0 && strings.Contains(text, "expire") {
		timeout = 300 * time.Millisecond
	}
	st.mu.Lock()
	st.approvalN++
	id := "ap-" + st.keyPrefix + strconv.Itoa(st.approvalN)
	st.mu.Unlock()
	ap := proto.Approval{ID: id, TurnID: turnID, Source: source, ToolCall: &proto.ToolCall{ID: callID, Name: name, Arguments: args}}
	var expiry <-chan time.Time
	if timeout > 0 {
		dl := time.Now().Add(timeout).UTC()
		ap.Deadline = &dl
		t := time.NewTimer(timeout)
		defer t.Stop()
		expiry = t.C
	}
	var local <-chan time.Time
	localAccept := strings.Contains(text, "local-accept")
	if localAccept || strings.Contains(text, "local-deny") {
		t := time.NewTimer(4 * step)
		defer t.Stop()
		local = t.C
	}

	p := &pendingApproval{approval: ap, done: make(chan struct{})}
	st.mu.Lock()
	st.approvals[id] = p
	st.mu.Unlock()
	_ = st.send(func(seq uint64) proto.Message { return &proto.ApprovalRequest{Seq: seq, Approval: ap} })

	select {
	case <-p.done:
	case <-expiry:
		a.settle(p, proto.Resolution{Outcome: proto.OutcomeExpired, DecidedBy: proto.Decider{Kind: proto.DeciderExpiry}})
	case <-local:
		outcome := proto.OutcomeDenied
		if localAccept {
			outcome = proto.OutcomeAccepted
		}
		a.settle(p, proto.Resolution{Outcome: outcome, DecidedBy: proto.Decider{Kind: proto.DeciderLocalUI}})
	case <-ctx.Done():
		a.settle(p, proto.Resolution{Outcome: proto.OutcomeCancelled, DecidedBy: proto.Decider{Kind: proto.DeciderCancellation}, Reason: "tour interrompu"})
	}
	<-p.done
	res := p.res
	if res.Outcome != proto.OutcomeAccepted {
		emit(proto.Event{Kind: proto.EventToolCallEnded, Key: key, ToolCall: &proto.ToolCall{ID: callID, Status: proto.ToolRefused, Output: "appel refusé : " + res.Outcome}})
		return ctx.Err() == nil
	}
	emit(proto.Event{Kind: proto.EventToolCallUpdated, ToolCall: &proto.ToolCall{ID: callID, Status: proto.ToolInProgress}})
	emit(proto.Event{Kind: proto.EventToolCallEnded, Key: key, ToolCall: &proto.ToolCall{ID: callID, Status: proto.ToolCompleted, Output: "écrit"}})
	return ctx.Err() == nil
}

// settle fixe l'issue d'une demande si elle n'en a pas encore, et l'envoie
// au démon. Il rend faux si une autre issue l'a précédée.
func (a *Adapter) settle(p *pendingApproval, res proto.Resolution) bool {
	st := a.state
	st.mu.Lock()
	if _, pending := st.approvals[p.approval.ID]; !pending {
		st.mu.Unlock()
		return false
	}
	delete(st.approvals, p.approval.ID)
	st.resolved[p.approval.ID] = res
	p.res = res
	// L'issue part avant que le tour reprenne : elle précède dans le flux
	// les événements de l'appel d'outil.
	_ = st.send(func(seq uint64) proto.Message {
		return &proto.ApprovalResult{Seq: seq, ApprovalID: p.approval.ID, Resolution: res}
	})
	st.mu.Unlock()
	close(p.done)
	return true
}

// onReply applique la décision d'un client, si la demande n'est pas déjà
// tranchée.
func (a *Adapter) onReply(m *proto.ApprovalReply) {
	st := a.state
	reject := func(code, msg string, res *proto.Resolution) {
		_ = a.w.Write(&proto.CommandAck{CommandID: m.CommandID, Status: proto.AckRejected, Code: code, Message: msg, Resolution: res})
	}
	var outcome string
	switch m.Decision {
	case proto.DecisionAccept:
		outcome = proto.OutcomeAccepted
	case proto.DecisionDeny:
		outcome = proto.OutcomeDenied
	default:
		reject(proto.CodeBadRequest, "décision inconnue : "+m.Decision, nil)
		return
	}
	st.mu.Lock()
	p := st.approvals[m.ApprovalID]
	st.mu.Unlock()
	if p != nil {
		d := proto.Decider{Kind: proto.DeciderClient, CommandID: m.CommandID}
		if m.Origin != nil {
			d.Client = m.Origin.Client
		}
		if a.settle(p, proto.Resolution{Outcome: outcome, DecidedBy: d}) {
			return
		}
	}
	st.mu.Lock()
	res, ok := st.resolved[m.ApprovalID]
	st.mu.Unlock()
	if ok {
		reject(proto.CodeApprovalResolved, "demande déjà tranchée : "+res.Outcome, &res)
		return
	}
	reject(proto.CodeUnknownApproval, "demande inconnue : "+m.ApprovalID, nil)
}

// onCancel interrompt le tour visé, s'il est en cours.
func (a *Adapter) onCancel(m *proto.Cancel) {
	st := a.state
	st.mu.Lock()
	cancel := st.cancel
	current := st.turnID
	st.mu.Unlock()
	if cancel == nil || current != m.TurnID {
		_ = a.w.Write(&proto.CommandAck{CommandID: m.CommandID, Status: proto.AckRejected, Code: proto.CodeTurnEnded, Message: "le tour " + m.TurnID + " n'est pas en cours"})
		return
	}
	cancel()
	_ = a.w.Write(&proto.CommandAck{CommandID: m.CommandID, Status: proto.AckAccepted})
}

// Pending rend les identifiants des demandes en attente.
func (a *Adapter) Pending() []string {
	st := a.state
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []string
	for id := range st.approvals {
		out = append(out, id)
	}
	return out
}

// DecideLocally tranche une demande comme le ferait l'interface locale de
// l'agent. Il rend faux si une autre issue l'a précédée.
func (a *Adapter) DecideLocally(approvalID string, accept bool) bool {
	st := a.state
	st.mu.Lock()
	p := st.approvals[approvalID]
	st.mu.Unlock()
	if p == nil {
		return false
	}
	outcome := proto.OutcomeDenied
	if accept {
		outcome = proto.OutcomeAccepted
	}
	return a.settle(p, proto.Resolution{Outcome: outcome, DecidedBy: proto.Decider{Kind: proto.DeciderLocalUI}})
}
