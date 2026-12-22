package testadapter

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// pendingQuestion est un questionnaire ouvert ; la première réponse
// l'emporte.
type pendingQuestion struct {
	q    proto.Questionnaire
	done chan struct{}
}

// questionStep pose deux questions et attend la réponse d'un client, celle
// de l'interface locale simulée ("ask local") ou l'interruption. Il rend
// faux si le tour a été interrompu.
func (a *Adapter) questionStep(ctx context.Context, turnID, text string, step time.Duration) bool {
	st := a.state
	st.mu.Lock()
	st.approvalN++
	q := proto.Questionnaire{
		ID: "q-" + st.keyPrefix + strconv.Itoa(st.approvalN), TurnID: turnID,
		Questions: []proto.Question{
			{Header: "Base", Text: "Quelle base ?", FreeText: true, Options: []proto.QuestionOption{{Label: "SQLite"}, {Label: "bbolt"}}},
			{Header: "Options", Text: "Quoi d'autre ?", Multiple: true, FreeText: true, Options: []proto.QuestionOption{{Label: "Tests"}, {Label: "Docs"}, {Label: "CI"}}},
		},
	}
	p := &pendingQuestion{q: q, done: make(chan struct{})}
	st.questions[q.ID] = p
	st.mu.Unlock()
	_ = a.Emit(proto.Event{Kind: proto.EventQuestionAsked, TurnID: turnID, Key: q.ID, Questionnaire: &q})
	var local <-chan time.Time
	if strings.Contains(text, "ask local") {
		t := time.NewTimer(4 * step)
		defer t.Stop()
		local = t.C
	}
	select {
	case <-p.done:
	case <-local:
		a.closeQuestion(q.ID, proto.QuestionResolution{
			Outcome:   proto.QuestionAnswered,
			Answers:   []proto.QuestionAnswer{{Question: 0, Options: []int{0}}, {Question: 1, Options: []int{1}}},
			DecidedBy: proto.Decider{Kind: proto.DeciderLocalUI},
		})
	case <-ctx.Done():
		a.closeQuestion(q.ID, proto.QuestionResolution{Outcome: proto.QuestionClosed, DecidedBy: proto.Decider{Kind: proto.DeciderCancellation}})
	}
	return ctx.Err() == nil
}

// closeQuestion clôt un questionnaire. Il rend faux s'il l'était déjà.
func (a *Adapter) closeQuestion(id string, res proto.QuestionResolution) bool {
	st := a.state
	st.mu.Lock()
	defer st.mu.Unlock()
	p := st.questions[id]
	if p == nil {
		return false
	}
	delete(st.questions, id)
	st.closedQuestions[id] = true
	q := p.q
	q.Resolution = &res
	_ = a.Emit(proto.Event{Kind: proto.EventQuestionClosed, TurnID: q.TurnID, Key: id, Questionnaire: &q})
	close(p.done)
	return true
}

func (a *Adapter) onQuestionReply(m *proto.QuestionReply) {
	res := proto.QuestionResolution{Outcome: proto.QuestionAnswered, Answers: m.Answers, Note: m.Note, DecidedBy: proto.Decider{Kind: proto.DeciderClient, CommandID: m.CommandID}}
	if m.Decline {
		res.Outcome = proto.QuestionDeclined
	}
	if m.Origin != nil {
		res.DecidedBy.Client = m.Origin.Client
	}
	if a.closeQuestion(m.QuestionnaireID, res) {
		_ = a.w.Write(&proto.CommandAck{CommandID: m.CommandID, Status: proto.AckAccepted})
		return
	}
	code := proto.CodeUnknownQuestion
	a.state.mu.Lock()
	if a.state.closedQuestions[m.QuestionnaireID] {
		code = proto.CodeQuestionClosed
	}
	a.state.mu.Unlock()
	_ = a.w.Write(&proto.CommandAck{CommandID: m.CommandID, Status: proto.AckRejected, Code: code, Message: "questionnaire " + m.QuestionnaireID + " fermé ou inconnu"})
}

// openQuestions rend les questionnaires ouverts, pour l'annonce.
func (st *sessionState) openQuestions() []proto.Questionnaire {
	var out []proto.Questionnaire
	for _, p := range st.questions {
		out = append(out, p.q)
	}
	return out
}
