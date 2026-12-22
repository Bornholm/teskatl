package session

import (
	"strings"
	"unicode"

	"github.com/bornholm/teskatl/proto"
)

// Dialogues, questions, tâches et noms d'extension viennent d'extensions
// tierces de l'agent ; ils sont gardés, puis diffusés aux appareils. Un
// texte trop long est coupé et perd ses caractères de contrôle, une valeur
// inconnue prend celle qui engage le moins ; ce qui changerait le sens d'une
// réponse (nombre de questions ou de choix) est refusé.
const (
	maxID            = 200  // identifiants et noms d'extension
	maxLine          = 1000 // titres, étiquettes, intitulés
	maxText          = 8000 // questions, descriptions, réponses libres
	maxOpenQuestions = 32   // questionnaires ouverts dans une session
	maxQuestions     = 32   // questions d'un questionnaire
	maxOptions       = 64   // choix d'une question
	maxTasks         = 500
	maxDependencies  = 100
)

// clip coupe s à n caractères et retire les caractères de contrôle ; un
// texte de plusieurs lignes garde sauts de ligne et tabulations.
func clip(s string, n int, multiline bool) string {
	s = strings.Map(func(c rune) rune {
		switch {
		case multiline && (c == '\n' || c == '\t'):
			return c
		case c == '\n' || c == '\t':
			return ' '
		case unicode.IsControl(c):
			return -1
		}
		return c
	}, s)
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

func line(s string) string { return clip(s, maxLine, false) }
func text(s string) string { return clip(s, maxText, true) }

func validID(id string) bool { return id != "" && len(id) <= maxID && clip(id, maxID, false) == id }

// cleanEvent contrôle un événement qu'un adaptateur veut journaliser et le
// rend nettoyé.
func cleanEvent(ev proto.Event) (proto.Event, error) {
	if ev.Kind == "" {
		return ev, errorf(proto.CodeBadRequest, "événement sans type")
	}
	if reservedKinds[ev.Kind] {
		return ev, errorf(proto.CodeBadRequest, "l'événement %s est réservé au démon", ev.Kind)
	}
	if ev.Origin != nil && ev.Origin.Name != "" {
		o := *ev.Origin
		o.Name = clip(o.Name, maxID, false)
		ev.Origin = &o
	}
	switch ev.Kind {
	case proto.EventSessionUpdated:
		ev.Model, ev.Title = line(ev.Model), line(ev.Title)
		if ev.Reasoning != nil {
			if ev.Reasoning = cleanReasoning(ev.Reasoning); ev.Reasoning == nil {
				ev.Reasoning = &proto.Reasoning{Levels: []string{}}
			}
		}
		if len(ev.Capabilities) > 0 {
			ev.Capabilities = normCaps(ev.Capabilities)
		}
	case proto.EventLocalPromptOpened:
		if ev.LocalPrompt = cleanLocalPrompt(ev.LocalPrompt); ev.LocalPrompt == nil {
			return ev, errorf(proto.CodeBadRequest, "dialogue local sans description")
		}
	case proto.EventTasksUpdated:
		if ev.Tasks = cleanTasks(ev.Tasks); ev.Tasks == nil {
			return ev, errorf(proto.CodeBadRequest, "changement de tâches sans liste")
		}
	case proto.EventQuestionAsked, proto.EventQuestionClosed:
		if ev.Questionnaire == nil || ev.Key != ev.Questionnaire.ID {
			return ev, errorf(proto.CodeBadRequest, "questionnaire absent, ou de clé différente")
		}
		q, err := cleanQuestionnaire(*ev.Questionnaire)
		if err != nil {
			return ev, err
		}
		if ev.Kind == proto.EventQuestionClosed {
			if q.Resolution, err = cleanResolution(q); err != nil {
				return ev, err
			}
		}
		ev.Questionnaire = &q
	}
	return ev, nil
}

func cleanLocalPrompt(p *proto.LocalPrompt) *proto.LocalPrompt {
	if p == nil {
		return nil
	}
	cp := proto.LocalPrompt{Kind: p.Kind, Title: line(p.Title)}
	switch p.Kind {
	case proto.PromptConfirm, proto.PromptSelect, proto.PromptInput:
	default:
		cp.Kind = proto.PromptOther
	}
	return &cp
}

func cleanQuestionnaire(q proto.Questionnaire) (proto.Questionnaire, error) {
	bad := func(format string, args ...any) (proto.Questionnaire, error) {
		return q, errorf(proto.CodeBadRequest, "questionnaire : "+format, args...)
	}
	if !validID(q.ID) {
		return bad("identifiant absent ou invalide")
	}
	if n := len(q.Questions); n == 0 || n > maxQuestions {
		return bad("%d questions, de 1 à %d attendues", n, maxQuestions)
	}
	q.AskedAt = nil
	if !validID(q.ToolCallID) {
		q.ToolCallID = ""
	}
	questions := make([]proto.Question, len(q.Questions))
	for i, qu := range q.Questions {
		qu.Header, qu.Text = line(qu.Header), text(qu.Text)
		if strings.TrimSpace(qu.Text) == "" {
			return bad("question %d sans texte", i)
		}
		if len(qu.Options) > maxOptions {
			return bad("%d choix à la question %d, au plus %d", len(qu.Options), i, maxOptions)
		}
		if len(qu.Options) == 0 && !qu.FreeText {
			return bad("question %d sans réponse possible", i)
		}
		var options []proto.QuestionOption
		for _, o := range qu.Options {
			o.Label, o.Description = line(o.Label), text(o.Description)
			options = append(options, o)
		}
		qu.Options = options
		questions[i] = qu
	}
	q.Questions = questions
	return q, nil
}

// cleanResolution contrôle l'issue d'un questionnaire. Une réponse qui ne
// désigne rien dans les questions est écartée : l'issue reste.
func cleanResolution(q proto.Questionnaire) (*proto.QuestionResolution, error) {
	if q.Resolution == nil {
		return nil, errorf(proto.CodeBadRequest, "questionnaire clos sans issue")
	}
	res := *q.Resolution
	switch res.Outcome {
	case proto.QuestionAnswered, proto.QuestionDeclined, proto.QuestionClosed:
	default:
		return nil, errorf(proto.CodeBadRequest, "issue de questionnaire inconnue : %q", line(res.Outcome))
	}
	switch res.DecidedBy.Kind {
	case proto.DeciderLocalUI, proto.DeciderClient, proto.DeciderExpiry, proto.DeciderCancellation:
	default:
		return nil, errorf(proto.CodeBadRequest, "décideur inconnu : %q", line(res.DecidedBy.Kind))
	}
	res.Note = text(res.Note)
	var answers []proto.QuestionAnswer
	for _, a := range res.Answers {
		if a.Question < 0 || a.Question >= len(q.Questions) || len(answers) == len(q.Questions) {
			continue
		}
		var options []int
		for _, o := range a.Options {
			if n := len(q.Questions[a.Question].Options); o >= 0 && o < n && len(options) < n {
				options = append(options, o)
			}
		}
		a.Options, a.Text, a.Note = options, text(a.Text), text(a.Note)
		answers = append(answers, a)
	}
	res.Answers = answers
	return &res, nil
}

func cleanTasks(l *proto.TaskList) *proto.TaskList {
	if l == nil {
		return nil
	}
	out := &proto.TaskList{Items: []proto.Task{}}
	for _, t := range l.Items {
		if !validID(t.ID) {
			continue
		}
		if len(out.Items) == maxTasks {
			break
		}
		switch t.Status {
		case proto.TaskPending, proto.TaskInProgress, proto.TaskCompleted:
		default:
			t.Status = proto.TaskPending
		}
		t.Title, t.Activity = line(t.Title), line(t.Activity)
		var deps []string
		for _, id := range t.DependsOn {
			if validID(id) && len(deps) < maxDependencies {
				deps = append(deps, id)
			}
		}
		t.DependsOn = deps
		out.Items = append(out.Items, t)
	}
	return out
}
