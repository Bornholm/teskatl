package session

import (
	"slices"
	"strings"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// Questionnaires de l'agent. Le registre les garde tant qu'ils sont ouverts
// et transmet les réponses des clients ; l'adaptateur seul dit laquelle est
// appliquée.

// AnswerQuestions soumet la réponse d'un client à un questionnaire. Les
// accusés passent par notify, comme pour Submit : "accepted" si l'agent a
// pris la réponse.
func (r *Registry) AnswerQuestions(p proto.QuestionReply, origin proto.Origin, notify Notify) {
	out := p
	out.SessionID, out.Origin = "", &origin
	r.submit(submission{
		sessionID: p.SessionID,
		commandID: p.CommandID,
		notify:    notify,
		check: func(e *entry) (string, string, *proto.Resolution) {
			code, msg := r.checkAnswer(e, p)
			return code, msg, nil
		},
		out: &out,
	})
}

func (r *Registry) checkAnswer(e *entry, p proto.QuestionReply) (code, msg string) {
	if strings.TrimSpace(p.QuestionnaireID) == "" {
		return proto.CodeBadRequest, "réponse sans questionnaire"
	}
	if !e.info.HasCapability(proto.CapQuestions) {
		return proto.CodeCapabilityMissing, "la session ne déclare pas la capacité " + proto.CapQuestions
	}
	i := e.question(p.QuestionnaireID)
	if i < 0 {
		known, err := r.opts.Store.HasKeys(e.info.ID, []EventKey{{proto.EventQuestionClosed, p.QuestionnaireID}})
		if err == nil && known[0] {
			return proto.CodeQuestionClosed, "le questionnaire " + p.QuestionnaireID + " est déjà clos"
		}
		return proto.CodeUnknownQuestion, "aucun questionnaire " + p.QuestionnaireID + " dans la session"
	}
	if code, msg := checkLive(e); code != "" {
		return code, msg
	}
	if err := e.info.Questions[i].Check(p.Answers, p.Decline); err != nil {
		return proto.CodeBadRequest, err.Error()
	}
	return "", ""
}

// question rend le rang d'un questionnaire ouvert, ou -1.
func (e *entry) question(id string) int {
	return slices.IndexFunc(e.info.Questions, func(q proto.Questionnaire) bool { return q.ID == id })
}

// setQuestions remplace les questionnaires ouverts, sans toucher à la
// tranche précédente : des descriptions déjà rendues la partagent.
func (e *entry) setQuestions(qs []proto.Questionnaire) {
	if len(qs) == 0 {
		qs = nil
	}
	e.info.Questions = qs
}

func (e *entry) openQuestion(q proto.Questionnaire) {
	q.Resolution = nil
	qs := slices.Clone(e.info.Questions)
	if i := e.question(q.ID); i >= 0 {
		qs[i] = q
	} else {
		qs = append(qs, q)
	}
	e.setQuestions(qs)
}

func (e *entry) closeQuestion(id string) {
	e.setQuestions(slices.DeleteFunc(slices.Clone(e.info.Questions), func(q proto.Questionnaire) bool { return q.ID == id }))
}

func checkQuestionnaire(ev proto.Event) error {
	q := ev.Questionnaire
	if q == nil || q.ID == "" || ev.Key != q.ID {
		return errorf(proto.CodeBadRequest, "questionnaire sans identifiant, ou de clé différente")
	}
	if ev.Kind == proto.EventQuestionAsked && len(q.Questions) == 0 {
		return errorf(proto.CodeBadRequest, "questionnaire sans question")
	}
	if ev.Kind == proto.EventQuestionClosed && q.Resolution == nil {
		return errorf(proto.CodeBadRequest, "questionnaire clos sans issue")
	}
	return nil
}

// asked rend l'événement d'ouverture d'un questionnaire daté par le démon.
func asked(ev proto.Event, now time.Time) proto.Event {
	q := *ev.Questionnaire
	now = now.UTC()
	q.AskedAt, q.Resolution = &now, nil
	ev.Questionnaire = &q
	return ev
}

// adoptQuestions reprend les questionnaires annoncés à une reconnexion. Une
// autre instance de l'adaptateur (pas de replay) ne répond plus de ceux
// qu'elle ne redit pas : ils sont clos.
func (r *Registry) adoptQuestions(e *entry, qs []proto.Questionnaire, replay bool) {
	old := e.info.Questions
	if !replay {
		for _, q := range old {
			if !slices.ContainsFunc(qs, func(n proto.Questionnaire) bool { return n.ID == q.ID }) {
				r.abandonQuestion(e, q)
			}
		}
	}
	now := r.opts.Now().UTC()
	kept := make([]proto.Questionnaire, 0, len(qs))
	for _, q := range qs {
		if q.ID == "" || len(q.Questions) == 0 {
			continue
		}
		q.Resolution, q.AskedAt = nil, &now
		if i := slices.IndexFunc(old, func(o proto.Questionnaire) bool { return o.ID == q.ID }); i >= 0 {
			q.AskedAt = old[i].AskedAt
		}
		kept = append(kept, q)
	}
	e.setQuestions(kept)
}

// abandonQuestion journalise la clôture d'un questionnaire que plus personne
// ne peut trancher.
func (r *Registry) abandonQuestion(e *entry, q proto.Questionnaire) {
	q.Resolution = &proto.QuestionResolution{Outcome: proto.QuestionClosed, DecidedBy: proto.Decider{Kind: proto.DeciderCancellation}}
	r.append(e, proto.Event{Kind: proto.EventQuestionClosed, TurnID: q.TurnID, Key: q.ID, Questionnaire: &q, Origin: &proto.Origin{Kind: proto.OriginDaemon}}, nil)
}

// abandonQuestions clôt tous les questionnaires ouverts, à la fin de la
// session.
func (r *Registry) abandonQuestions(e *entry) {
	for _, q := range e.info.Questions {
		r.abandonQuestion(e, q)
	}
	e.setQuestions(nil)
}
