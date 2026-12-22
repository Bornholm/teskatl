package session

import (
	"slices"
	"strings"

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
	// Avant la recherche : la fin de la session a clos ses questionnaires, et
	// c'est elle qu'il faut dire.
	if code, msg := checkLive(e); code != "" {
		return code, msg
	}
	i := e.question(p.QuestionnaireID)
	if i < 0 {
		known, err := r.opts.Store.HasKeys(e.info.ID, []EventKey{{proto.EventQuestionClosed, p.QuestionnaireID}})
		if err == nil && known[0] {
			return proto.CodeQuestionClosed, "le questionnaire " + p.QuestionnaireID + " est déjà clos"
		}
		return proto.CodeUnknownQuestion, "aucun questionnaire " + p.QuestionnaireID + " dans la session"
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
