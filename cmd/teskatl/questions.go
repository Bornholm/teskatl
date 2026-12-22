package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/bornholm/teskatl/proto"
)

// parseAnswers lit une réponse saisie : une partie par question, séparées
// par " ; ". Une partie donne des numéros de choix séparés par des virgules,
// un texte libre, ou les deux séparés par " + ". Un "=" en tête force le
// texte libre.
func parseAnswers(q proto.Questionnaire, in string) ([]proto.QuestionAnswer, error) {
	parts := []string{in}
	if len(q.Questions) > 1 {
		parts = strings.Split(in, ";")
	}
	if len(parts) != len(q.Questions) {
		return nil, fmt.Errorf("%d questions, %d réponses : séparez-les par des points-virgules", len(q.Questions), len(parts))
	}
	var out []proto.QuestionAnswer
	for i, part := range parts {
		a := proto.QuestionAnswer{Question: i}
		part = strings.TrimSpace(part)
		if text, ok := strings.CutPrefix(part, "="); ok {
			a.Text = strings.TrimSpace(text)
		} else {
			head, text, _ := strings.Cut(part, " + ")
			if picked, ok := parseNumbers(head); ok {
				a.Options, a.Text = picked, strings.TrimSpace(text)
			} else {
				a.Text = part
			}
		}
		out = append(out, a)
	}
	return out, q.Check(out, false)
}

func parseNumbers(s string) ([]int, bool) {
	var out []int
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil {
			return nil, false
		}
		out = append(out, n-1)
	}
	return out, true
}

// trackQuestions met à jour les questionnaires ouverts d'après un événement.
func trackQuestions(open []proto.Questionnaire, ev proto.Event) []proto.Questionnaire {
	if ev.Questionnaire == nil {
		return open
	}
	open = slices.DeleteFunc(slices.Clone(open), func(q proto.Questionnaire) bool { return q.ID == ev.Questionnaire.ID })
	if ev.Kind == proto.EventQuestionAsked {
		open = append(open, *ev.Questionnaire)
	}
	return open
}

// questionnaire affiche les questions de l'agent et comment y répondre.
func (r *renderer) questionnaire(q proto.Questionnaire) {
	for i, qu := range q.Questions {
		many := ""
		if qu.Multiple {
			many = " (plusieurs choix)"
		}
		r.line(ansiBold+ansiYellow, "? %d. %s%s", i+1, indent(qu.Text), many)
		for j, o := range qu.Options {
			desc := ""
			if o.Description != "" {
				desc = " : " + firstLine(o.Description)
			}
			r.line(ansiYellow, "     %d) %s%s", j+1, o.Label, desc)
		}
	}
	r.line(ansiYellow, "  /answer <choix ou texte>, une réponse par question séparée par ; · /decline")
}

func (r *renderer) questionClosed(q proto.Questionnaire) {
	res := q.Resolution
	switch res.Outcome {
	case proto.QuestionAnswered:
		var parts []string
		for _, a := range res.Answers {
			if a.Question < 0 || a.Question >= len(q.Questions) {
				continue
			}
			var picked []string
			for _, o := range a.Options {
				if opts := q.Questions[a.Question].Options; o >= 0 && o < len(opts) {
					picked = append(picked, opts[o].Label)
				}
			}
			if a.Text != "" {
				picked = append(picked, a.Text)
			}
			parts = append(parts, strings.Join(picked, ", "))
		}
		r.line(ansiGreen, "✓ répondu par %s : %s", deciderLabel(res.DecidedBy), strings.Join(parts, " ; "))
	case proto.QuestionDeclined:
		r.line(ansiYellow, "⊘ réponse refusée par %s", deciderLabel(res.DecidedBy))
	default:
		r.line(ansiYellow, "⊘ questions fermées sans réponse")
	}
}

func (r *renderer) tasks(l proto.TaskList) {
	done := 0
	for _, t := range l.Items {
		if t.Status == proto.TaskCompleted {
			done++
		}
	}
	r.line(ansiCyan, "☰ tâches : %d sur %d", done, len(l.Items))
	for _, t := range l.Items {
		mark, note := "○", ""
		switch t.Status {
		case proto.TaskInProgress:
			mark = "◐"
			if t.Activity != "" {
				note = " (" + t.Activity + ")"
			}
		case proto.TaskCompleted:
			mark = "✓"
		}
		r.line(ansiDim, "   %s %s%s", mark, firstLine(t.Title), note)
	}
}
