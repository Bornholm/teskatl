package main

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

func TestParseAnswers(t *testing.T) {
	one := proto.Questionnaire{Questions: []proto.Question{{Text: "?", FreeText: true, Options: []proto.QuestionOption{{Label: "a"}, {Label: "b"}}}}}
	two := proto.Questionnaire{Questions: []proto.Question{one.Questions[0], {Text: "?", Multiple: true, FreeText: true, Options: []proto.QuestionOption{{Label: "a"}, {Label: "b"}, {Label: "c"}}}}}
	for _, c := range []struct {
		q    proto.Questionnaire
		in   string
		want []proto.QuestionAnswer
	}{
		{one, "2", []proto.QuestionAnswer{{Options: []int{1}}}},
		{one, "ni l'un ; ni l'autre", []proto.QuestionAnswer{{Text: "ni l'un ; ni l'autre"}}},
		{one, "=2", []proto.QuestionAnswer{{Text: "2"}}},
		{two, "1 ; 1, 3 + et d", []proto.QuestionAnswer{{Options: []int{0}}, {Question: 1, Options: []int{0, 2}, Text: "et d"}}},
	} {
		got, err := parseAnswers(c.q, c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q : %+v %v", c.in, got, err)
		}
	}
	for _, in := range []string{"", "3", "1,2"} {
		if _, err := parseAnswers(one, in); err == nil {
			t.Errorf("%q accepté", in)
		}
	}
	if _, err := parseAnswers(two, "1"); err == nil {
		t.Error("réponse manquante acceptée")
	}
}

func TestAwaitedOnlyWhenAnswerable(t *testing.T) {
	info := proto.SessionInfo{
		State:       proto.StateRunning,
		LocalPrompt: &proto.LocalPrompt{Kind: proto.PromptConfirm, Title: "Lancer ?"},
		Questions:   []proto.Questionnaire{{ID: "q", Questions: []proto.Question{{Text: "Quoi ?", FreeText: true}}}},
	}
	for state, want := range map[string]bool{proto.StateRunning: true, proto.StateIdle: true, proto.StateUnavailable: false, proto.StateEnded: false} {
		var out bytes.Buffer
		info.State = state
		newRenderer(&out, false).awaited(info)
		if (out.Len() > 0) != want {
			t.Errorf("%s : %q", state, out.String())
		}
	}
}
