package session

import (
	"reflect"
	"slices"

	"github.com/bornholm/teskatl/proto"
)

// Dialogue local, questionnaires et tâches : ce que l'adaptateur dit de
// l'agent, et que la session garde.
//
// Règle : cet état est celui que donne la lecture du journal. Tout
// changement a son événement, et les dates (opened_at, asked_at) sont les
// mêmes des deux côtés.
//
//   - Un événement de l'adaptateur est journalisé puis appliqué. S'il ne
//     change rien (renvoi d'un état déjà annoncé), il est ignoré.
//   - L'annonce ("hello") d'une session neuve ou d'une autre instance de
//     l'adaptateur fait foi : le démon journalise lui-même l'écart avec ce
//     qu'il savait.
//   - Sur le même flux, l'adaptateur renvoie ce que le démon a manqué, avec
//     la vraie issue des questions : l'annonce attend, et ne sert que s'il
//     signale des messages perdus.
//   - La fin de la session ferme ce qui est ouvert, avant session_ended. La
//     dernière liste de tâches reste.

// announced est la partie d'une annonce qui décrit cet état.
type announced struct {
	prompt    *proto.LocalPrompt
	questions []proto.Questionnaire
	tasks     *proto.TaskList
}

// announcedBy lit cet état dans une annonce, nettoyé. Un questionnaire
// invalide est écarté.
func announcedBy(h proto.Hello) *announced {
	a := &announced{prompt: cleanLocalPrompt(h.LocalPrompt), tasks: cleanTasks(h.Tasks)}
	for _, q := range h.Questions {
		if q, err := cleanQuestionnaire(q); err == nil && len(a.questions) < maxOpenQuestions {
			q.Resolution = nil
			a.questions = append(a.questions, q)
		}
	}
	return a
}

// adopt journalise l'écart entre l'état connu et l'état annoncé, puis
// l'applique. Une annonce sans liste de tâches n'en dit rien.
func (r *Registry) adopt(e *entry, a *announced) {
	e.announced = nil
	if a.prompt == nil {
		r.publishOwn(e, proto.Event{Kind: proto.EventLocalPromptClosed})
	} else {
		r.publishOwn(e, proto.Event{Kind: proto.EventLocalPromptOpened, LocalPrompt: a.prompt})
	}
	for _, q := range e.info.Questions {
		if !slices.ContainsFunc(a.questions, func(n proto.Questionnaire) bool { return n.ID == q.ID }) {
			r.abandonQuestion(e, q)
		}
	}
	for _, q := range a.questions {
		r.publishOwn(e, proto.Event{Kind: proto.EventQuestionAsked, TurnID: q.TurnID, Key: q.ID, Questionnaire: &q})
	}
	if a.tasks != nil {
		r.publishOwn(e, proto.Event{Kind: proto.EventTasksUpdated, Tasks: a.tasks})
	}
}

// logSettings journalise l'écart de modèle, de raisonnement, de capacités et de
// titre entre deux instances de l'adaptateur, ou le passage à une version à jour.
func (r *Registry) logSettings(e *entry, was proto.SessionInfo) {
	ev := proto.Event{Kind: proto.EventSessionUpdated, Origin: &proto.Origin{Kind: proto.OriginDaemon}}
	changed := false
	if e.info.Model != was.Model {
		ev.Model, changed = e.info.Model, true
	}
	if !reflect.DeepEqual(e.info.Reasoning, was.Reasoning) {
		if ev.Reasoning, changed = e.info.Reasoning, true; ev.Reasoning == nil {
			ev.Reasoning = &proto.Reasoning{Levels: []string{}}
		}
	}
	// Un client relit la session sur cet événement : il voit ainsi que
	// l'adaptateur a été rechargé, même à capacités égales.
	if !slices.Equal(e.info.Capabilities, was.Capabilities) || e.info.Outdated != was.Outdated {
		ev.Capabilities, changed = e.info.Capabilities, true
	}
	if e.info.Title != was.Title {
		ev.Title, changed = e.info.Title, true
	}
	if changed {
		r.append(e, ev, nil)
	}
}

// release ferme ce qui est ouvert, à la fin de la session.
func (r *Registry) release(e *entry) {
	for _, q := range e.info.Questions {
		r.abandonQuestion(e, q)
	}
	r.publishOwn(e, proto.Event{Kind: proto.EventLocalPromptClosed})
}

// publishOwn journalise et applique un changement constaté par le démon ;
// sans effet s'il ne change rien.
func (r *Registry) publishOwn(e *entry, ev proto.Event) {
	if r.unchanged(e, ev) {
		return
	}
	ev.Origin = &proto.Origin{Kind: proto.OriginDaemon}
	ev = r.dated(ev)
	if _, err := r.append(e, ev, nil); err == nil {
		e.apply(ev)
	}
}

// abandonQuestion clôt un questionnaire que plus personne ne peut trancher.
func (r *Registry) abandonQuestion(e *entry, q proto.Questionnaire) {
	q.Resolution = &proto.QuestionResolution{Outcome: proto.QuestionClosed, DecidedBy: proto.Decider{Kind: proto.DeciderCancellation}}
	r.publishOwn(e, proto.Event{Kind: proto.EventQuestionClosed, TurnID: q.TurnID, Key: q.ID, Questionnaire: &q})
}

// dated date l'ouverture d'un dialogue ou d'un questionnaire.
func (r *Registry) dated(ev proto.Event) proto.Event {
	now := r.opts.Now().UTC()
	switch ev.Kind {
	case proto.EventLocalPromptOpened:
		p := *ev.LocalPrompt
		p.OpenedAt = &now
		ev.LocalPrompt = &p
	case proto.EventQuestionAsked:
		q := *ev.Questionnaire
		q.AskedAt, q.Resolution = &now, nil
		ev.Questionnaire = &q
	}
	return ev
}

// unchanged dit qu'un événement répète ce que la session sait déjà.
func (r *Registry) unchanged(e *entry, ev proto.Event) bool {
	switch ev.Kind {
	case proto.EventLocalPromptOpened:
		p := e.info.LocalPrompt
		return p != nil && p.Kind == ev.LocalPrompt.Kind && p.Title == ev.LocalPrompt.Title
	case proto.EventLocalPromptClosed:
		return e.info.LocalPrompt == nil
	case proto.EventQuestionAsked, proto.EventQuestionClosed:
		if e.question(ev.Key) >= 0 {
			return ev.Kind == proto.EventQuestionAsked
		}
		// Un questionnaire clos ne se rouvre pas et ne se clôt qu'une fois.
		known, err := r.opts.Store.HasKeys(e.info.ID, []EventKey{{proto.EventQuestionClosed, ev.Key}})
		return err == nil && known[0]
	case proto.EventTasksUpdated:
		return reflect.DeepEqual(e.info.Tasks, ev.Tasks)
	}
	return false
}

// apply applique un événement journalisé à l'état ; faux s'il n'en change
// pas cette partie.
func (e *entry) apply(ev proto.Event) bool {
	switch ev.Kind {
	case proto.EventLocalPromptOpened:
		e.info.LocalPrompt = ev.LocalPrompt
	case proto.EventLocalPromptClosed:
		e.info.LocalPrompt = nil
	case proto.EventQuestionAsked:
		// Une tranche neuve : des descriptions déjà rendues partagent
		// l'ancienne.
		e.info.Questions = append(slices.Clone(e.info.Questions), *ev.Questionnaire)
	case proto.EventQuestionClosed:
		rest := slices.DeleteFunc(slices.Clone(e.info.Questions), func(q proto.Questionnaire) bool { return q.ID == ev.Key })
		if len(rest) == 0 {
			rest = nil
		}
		e.info.Questions = rest
	case proto.EventTasksUpdated:
		e.info.Tasks = ev.Tasks
	default:
		return false
	}
	return true
}
