package conformance

import (
	"context"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

// Scénarios des questionnaires. Ils ne supposent de l'agent qu'une
// instruction qui lui fait poser une ou plusieurs questions
// (Options.QuestionPrompt).

// ask envoie l'instruction et attend le questionnaire, dans le journal et
// dans la description de la session.
func (s *scenario) ask(t *testing.T) proto.Questionnaire {
	t.Helper()
	s.prompt(t, s.opts.QuestionPrompt)
	rec := s.col.until(t, s.opts.Timeout, "questionnaire", kindIs(proto.EventQuestionAsked))
	q := rec.Event.Questionnaire
	if q == nil || q.ID == "" || rec.Event.Key != q.ID || len(q.Questions) == 0 || q.AskedAt == nil {
		t.Fatalf("questionnaire mal formé : %+v", rec.Event)
	}
	info, _ := s.env.Registry.Get(s.info.ID)
	for _, open := range info.Questions {
		if open.ID == q.ID {
			return *q
		}
	}
	t.Fatalf("le questionnaire %s n'est pas en attente dans la session : %+v", q.ID, info.Questions)
	return *q
}

func (s *scenario) answer(t *testing.T, p proto.QuestionReply) proto.CommandAck {
	t.Helper()
	p.SessionID = s.info.ID
	if p.CommandID == "" {
		p.CommandID = newCommandID("answer")
	}
	acks, err := s.client.AnswerQuestions(p)
	if err != nil {
		t.Fatal(err)
	}
	return finalAck(t, acks, s.opts.Timeout)
}

// firstOptions répond à chaque question par son premier choix, ou par un
// texte si elle n'en propose pas.
func firstOptions(q proto.Questionnaire) []proto.QuestionAnswer {
	var out []proto.QuestionAnswer
	for i, qu := range q.Questions {
		a := proto.QuestionAnswer{Question: i}
		if len(qu.Options) > 0 {
			a.Options = []int{0}
		} else {
			a.Text = "peu importe"
		}
		out = append(out, a)
	}
	return out
}

func (s *scenario) questionClosed(t *testing.T, id string) proto.QuestionResolution {
	t.Helper()
	rec := s.col.until(t, s.opts.Timeout, "clôture du questionnaire", func(r proto.Record) bool {
		return r.Event.Kind == proto.EventQuestionClosed && r.Event.Key == id
	})
	if rec.Event.Questionnaire == nil || rec.Event.Questionnaire.Resolution == nil {
		t.Fatalf("clôture sans issue : %+v", rec.Event)
	}
	if info, _ := s.env.Registry.Get(s.info.ID); len(info.Questions) != 0 {
		t.Errorf("questionnaires encore en attente : %+v", info.Questions)
	}
	return *rec.Event.Questionnaire.Resolution
}

func (s *scenario) questionAnswered(t *testing.T) {
	q := s.ask(t)
	// Une réponse qui ne convient pas ne ferme rien.
	bad := s.answer(t, proto.QuestionReply{QuestionnaireID: q.ID, Answers: []proto.QuestionAnswer{{Question: len(q.Questions), Text: "x"}}})
	if bad.Status != proto.AckRejected || bad.Code != proto.CodeBadRequest {
		t.Errorf("réponse invalide : %+v", bad)
	}
	reply := proto.QuestionReply{CommandID: newCommandID("answer"), QuestionnaireID: q.ID, Answers: firstOptions(q)}
	if ack := s.answer(t, reply); ack.Status != proto.AckAccepted {
		t.Fatalf("réponse rejetée : %+v", ack)
	}
	res := s.questionClosed(t, q.ID)
	if res.Outcome != proto.QuestionAnswered || res.DecidedBy.Kind != proto.DeciderClient || res.DecidedBy.Client != clientName || len(res.Answers) != len(q.Questions) {
		t.Errorf("issue : %+v", res)
	}
	// La même commande renvoyée rend le même accusé ; une autre arrive
	// trop tard.
	if ack := s.answer(t, reply); ack.Status != proto.AckAccepted {
		t.Errorf("commande renvoyée : %+v", ack)
	}
	if late := s.answer(t, proto.QuestionReply{QuestionnaireID: q.ID, Decline: true}); late.Status != proto.AckRejected || late.Code != proto.CodeQuestionClosed {
		t.Errorf("réponse tardive : %+v", late)
	}
	s.col.until(t, s.opts.Timeout, "fin du tour", kindIs(proto.EventTurnEnded))
}

func (s *scenario) questionDeclined(t *testing.T) {
	q := s.ask(t)
	if ack := s.answer(t, proto.QuestionReply{QuestionnaireID: q.ID, Decline: true}); ack.Status != proto.AckAccepted {
		t.Fatalf("refus de répondre rejeté : %+v", ack)
	}
	if res := s.questionClosed(t, q.ID); res.Outcome != proto.QuestionDeclined {
		t.Errorf("issue : %+v", res)
	}
	s.col.until(t, s.opts.Timeout, "fin du tour", kindIs(proto.EventTurnEnded))
}

func runQuestions(t *testing.T, s *scenario) {
	if !s.info.HasCapability(proto.CapQuestions) || s.opts.QuestionPrompt == "" {
		return
	}
	t.Run("question_answered", s.questionAnswered)
	t.Run("question_declined", s.questionDeclined)
}

// questionAfterRestart vérifie qu'un questionnaire ouvert survit au
// redémarrage du démon et accepte encore une réponse.
func questionAfterRestart(t *testing.T, top *testing.T, s *scenario) {
	q := s.ask(t)
	s.env.Restart(top)
	s.client = s.env.Dial(top)
	info := waitState(t, s.env.Registry, s.info.ID, s.opts.Timeout, proto.StateRunning)
	if len(info.Questions) != 1 || info.Questions[0].ID != q.ID {
		t.Fatalf("questionnaire perdu au redémarrage : %+v", info.Questions)
	}
	sub, err := s.client.Subscribe(context.Background(), s.info.ID, s.col.last())
	if err != nil {
		t.Fatal(err)
	}
	s.col.sub = sub
	if ack := s.answer(t, proto.QuestionReply{QuestionnaireID: q.ID, Answers: firstOptions(q)}); ack.Status != proto.AckAccepted {
		t.Fatalf("réponse après le redémarrage : %+v", ack)
	}
	s.questionClosed(t, q.ID)
	s.col.until(t, s.opts.Timeout, "fin du tour", kindIs(proto.EventTurnEnded))
}
