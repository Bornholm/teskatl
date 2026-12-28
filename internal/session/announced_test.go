package session

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

func question(id string) proto.Questionnaire {
	return proto.Questionnaire{ID: id, Questions: []proto.Question{{Text: "Quoi ?", FreeText: true}}}
}

func attach(t *testing.T, r *Registry, stream string, edit func(*proto.Hello)) (proto.SessionInfo, *fakeAdapter) {
	t.Helper()
	h := hello("x")
	h.Stream = stream
	h.Capabilities = append(h.Capabilities, proto.CapQuestions)
	if edit != nil {
		edit(&h)
	}
	a := &fakeAdapter{}
	s, _, err := r.Open(h, a)
	must(t, err)
	return s, a
}

// checkFold vérifie la règle : l'état d'une session est celui que donne la
// lecture de son journal, dates comprises. Il rend les types journalisés.
func checkFold(t *testing.T, r *Registry, id string) []string {
	t.Helper()
	recs, err := r.opts.Store.Read(id, 0, 1000)
	must(t, err)
	var prompt *proto.LocalPrompt
	var tasks *proto.TaskList
	var open []proto.Questionnaire
	var kinds []string
	for _, rec := range recs {
		ev := rec.Event
		switch ev.Kind {
		case proto.EventLocalPromptOpened:
			prompt = ev.LocalPrompt
		case proto.EventLocalPromptClosed:
			if prompt == nil {
				t.Error("fermeture sans ouverture")
			}
			prompt = nil
		case proto.EventTasksUpdated:
			tasks = ev.Tasks
		case proto.EventQuestionAsked:
			open = append(open, *ev.Questionnaire)
		case proto.EventQuestionClosed:
			var rest []proto.Questionnaire
			for _, q := range open {
				if q.ID != ev.Key {
					rest = append(rest, q)
				}
			}
			open = rest
		default:
			continue
		}
		kinds = append(kinds, ev.Kind)
	}
	got, _ := r.Get(id)
	if !reflect.DeepEqual(got.LocalPrompt, prompt) || !reflect.DeepEqual(got.Tasks, tasks) || !reflect.DeepEqual(got.Questions, open) {
		t.Errorf("l'état s'écarte du journal\nétat    : %+v %+v %+v\njournal : %+v %+v %+v", got.LocalPrompt, got.Tasks, got.Questions, prompt, tasks, open)
	}
	return kinds
}

func wantKinds(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("journal %v, attendu %v", got, want)
	}
}

var oneTask = &proto.TaskList{Items: []proto.Task{{ID: "1", Title: "Lire", Status: proto.TaskPending}}}

func announce(h *proto.Hello) {
	h.LocalPrompt = &proto.LocalPrompt{Kind: proto.PromptConfirm, Title: "A"}
	h.Questions = []proto.Questionnaire{question("q1")}
	h.Tasks = oneTask
}

// Une session neuve annoncée avec un dialogue, des questions et des tâches :
// le journal les dit aussi, et le renvoi du flux ne les répète pas.
func TestAnnouncedStateIsJournaled(t *testing.T) {
	r := newRegistry(t, Options{})
	s, a := attach(t, r, "s1", announce)
	want := []string{proto.EventLocalPromptOpened, proto.EventQuestionAsked, proto.EventTasksUpdated}
	wantKinds(t, checkFold(t, r, s.ID), want...)
	q := question("q1")
	for i, ev := range []proto.Event{
		{Kind: proto.EventLocalPromptOpened, LocalPrompt: &proto.LocalPrompt{Kind: proto.PromptConfirm, Title: "A"}},
		{Kind: proto.EventQuestionAsked, Key: "q1", Questionnaire: &q},
		{Kind: proto.EventTasksUpdated, Tasks: oneTask},
	} {
		must(t, r.PublishSeq(s.ID, a, ev, uint64(i+1)))
	}
	wantKinds(t, checkFold(t, r, s.ID), want...)
	// La fin de la session ferme ce qui était ouvert, avant session_ended.
	r.End(s.ID, a, proto.EndClosed)
	wantKinds(t, checkFold(t, r, s.ID), append(want, proto.EventQuestionClosed, proto.EventLocalPromptClosed)...)
	recs, _ := r.opts.Store.Read(s.ID, 0, 1000)
	if n := len(recs); recs[n-2].Event.Kind != proto.EventSessionEnded {
		t.Errorf("fin du journal : %s", recs[n-2].Event.Kind)
	}
}

// Une autre instance annonce d'autres dialogues et questions : ils
// remplacent les anciens, dans l'état et dans le journal.
func TestAnotherInstanceReplacesState(t *testing.T) {
	r := newRegistry(t, Options{})
	s, _ := attach(t, r, "s1", announce)
	before, _ := r.Get(s.ID)
	// La même annonce ne change rien, heure d'ouverture comprise.
	attach(t, r, "s2", announce)
	if got, _ := r.Get(s.ID); !reflect.DeepEqual(got.LocalPrompt, before.LocalPrompt) {
		t.Errorf("dialogue redaté : %+v", got.LocalPrompt)
	}
	attach(t, r, "s3", func(h *proto.Hello) {
		h.LocalPrompt = &proto.LocalPrompt{Kind: proto.PromptSelect, Title: "B"}
		h.Questions = []proto.Questionnaire{question("q2")}
	})
	got, _ := r.Get(s.ID)
	if got.LocalPrompt == nil || got.LocalPrompt.Title != "B" || len(got.Questions) != 1 || got.Questions[0].ID != "q2" {
		t.Errorf("session %+v", got)
	}
	wantKinds(t, checkFold(t, r, s.ID), proto.EventLocalPromptOpened, proto.EventQuestionAsked, proto.EventTasksUpdated,
		proto.EventLocalPromptOpened, proto.EventQuestionClosed, proto.EventQuestionAsked)
}

// Sur le même flux, l'adaptateur renvoie lui-même ce que le démon a manqué,
// avec sa vraie issue ; l'annonce ne le devance que si des messages sont
// perdus.
func TestSameStreamWaitsForReplay(t *testing.T) {
	r := newRegistry(t, Options{})
	s, a := attach(t, r, "s1", nil)
	q := question("q1")
	must(t, r.PublishSeq(s.ID, a, proto.Event{Kind: proto.EventQuestionAsked, Key: "q1", Questionnaire: &q}, 1))
	_, b := attach(t, r, "s1", nil)
	q.Resolution = &proto.QuestionResolution{Outcome: proto.QuestionAnswered, Answers: []proto.QuestionAnswer{{Text: "ceci"}}, DecidedBy: proto.Decider{Kind: proto.DeciderLocalUI}}
	must(t, r.PublishSeq(s.ID, b, proto.Event{Kind: proto.EventQuestionClosed, Key: "q1", Questionnaire: &q}, 2))
	wantKinds(t, checkFold(t, r, s.ID), proto.EventQuestionAsked, proto.EventQuestionClosed)
	recs, _ := r.opts.Store.Read(s.ID, 0, 1000)
	if res := recs[len(recs)-1].Event.Questionnaire; res == nil || res.Resolution.Outcome != proto.QuestionAnswered {
		t.Errorf("issue perdue : %+v", res)
	}
	// Des messages perdus : l'annonce fait foi.
	_, c := attach(t, r, "s1", announce)
	must(t, r.PublishSeq(s.ID, c, proto.Event{Kind: proto.EventHistoryGap, Missing: 3}, 5))
	if got, _ := r.Get(s.ID); got.LocalPrompt == nil || got.Tasks == nil {
		t.Errorf("annonce ignorée après une lacune : %+v", got)
	}
	checkFold(t, r, s.ID)
}

// Ce que des extensions tierces font transmettre est borné et nettoyé avant
// d'être gardé et diffusé, dans une annonce comme dans un événement.
func TestThirdPartyDataIsBounded(t *testing.T) {
	r := newRegistry(t, Options{})
	long := strings.Repeat("é", 20000)
	s, a := attach(t, r, "s1", func(h *proto.Hello) {
		h.LocalPrompt = &proto.LocalPrompt{Kind: "x", Title: "\x1b[1m" + long}
	})
	got, _ := r.Get(s.ID)
	if p := got.LocalPrompt; p.Kind != proto.PromptOther || len([]rune(p.Title)) > 1000 || strings.ContainsRune(p.Title, '\x1b') {
		t.Errorf("dialogue : %s, %d caractères", p.Kind, len([]rune(p.Title)))
	}
	q := proto.Questionnaire{ID: "q1", Questions: []proto.Question{{Text: "a\nb" + long, Header: long, Options: []proto.QuestionOption{{Label: long, Description: long}}}}}
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventQuestionAsked, Key: "q1", Questionnaire: &q}))
	got, _ = r.Get(s.ID)
	qu := got.Questions[0].Questions[0]
	for name, v := range map[string]string{"question": qu.Text, "étiquette": qu.Header, "choix": qu.Options[0].Label, "description": qu.Options[0].Description} {
		if n := len([]rune(v)); n > 10000 {
			t.Errorf("%s de %d caractères", name, n)
		}
	}
	if !strings.HasPrefix(qu.Text, "a\nb") {
		t.Error("saut de ligne perdu dans une question")
	}
	many := proto.Questionnaire{ID: "q2", Questions: make([]proto.Question, 1000)}
	noText := proto.Questionnaire{ID: "q3", Questions: []proto.Question{{}}}
	badEnd := question("q1")
	badEnd.Resolution = &proto.QuestionResolution{Outcome: "?", DecidedBy: proto.Decider{Kind: proto.DeciderLocalUI}}
	for _, ev := range []proto.Event{
		{Kind: proto.EventQuestionAsked, Key: "q2", Questionnaire: &many},
		{Kind: proto.EventQuestionAsked, Key: "q3", Questionnaire: &noText},
		{Kind: proto.EventQuestionClosed, Key: "q1", Questionnaire: &badEnd},
	} {
		if r.Publish(s.ID, a, ev) == nil {
			t.Errorf("%s %s accepté", ev.Kind, ev.Key)
		}
	}
	tasks := &proto.TaskList{Items: []proto.Task{{ID: "1", Title: long, Status: "?"}, {Title: "sans identifiant"}}}
	for range 5000 {
		tasks.Items = append(tasks.Items, proto.Task{ID: "n", Title: "t", Status: proto.TaskPending})
	}
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventTasksUpdated, Tasks: tasks}))
	got, _ = r.Get(s.ID)
	if l := got.Tasks.Items; len(l) > 500 || len([]rune(l[0].Title)) > 1000 || l[0].Status != proto.TaskPending || l[1].ID == "" {
		t.Errorf("tâches : %d, %+v", len(l), l[1])
	}
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventMessageStarted, Origin: &proto.Origin{Kind: proto.OriginExtension, Name: long}}))
	recs, _ := r.opts.Store.Read(s.ID, 0, 1000)
	if n := len([]rune(recs[len(recs)-1].Event.Origin.Name)); n > 200 {
		t.Errorf("nom d'extension de %d caractères", n)
	}
	checkFold(t, r, s.ID)
}

// Le modèle et le titre sont bornés comme les autres textes, dans une
// annonce comme dans un événement.
func TestModelAndTitleAreBounded(t *testing.T) {
	r := newRegistry(t, Options{})
	long := "\x1b]0;" + strings.Repeat("é", 5000)
	check := func(what, v string) {
		t.Helper()
		if n := len([]rune(v)); n == 0 || n > maxLine || strings.ContainsRune(v, '\x1b') {
			t.Errorf("%s : %d caractères", what, n)
		}
	}
	s, a := attach(t, r, "s1", func(h *proto.Hello) { h.Model, h.Title = long, long })
	check("modèle annoncé", s.Model)
	check("titre annoncé", s.Title)
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventSessionUpdated, Model: "b" + long, Title: "b" + long}))
	got, _ := r.Get(s.ID)
	check("modèle", got.Model)
	check("titre", got.Title)
	recs, _ := r.opts.Store.Read(s.ID, 0, 1000)
	check("modèle au journal", recs[len(recs)-1].Event.Model)
}

// Une réponse à une session finie dit que la session est finie, pas que la
// question est close.
func TestAnswerAfterSessionEnded(t *testing.T) {
	r := newRegistry(t, Options{})
	s, a := attach(t, r, "s1", announce)
	r.End(s.ID, a, proto.EndClosed)
	l := collect()
	r.AnswerQuestions(proto.QuestionReply{CommandID: "c1", SessionID: s.ID, QuestionnaireID: "q1", Decline: true}, proto.Origin{Kind: proto.OriginClient}, l.notify)
	if code := l.last().Code; code != proto.CodeSessionEnded {
		t.Errorf("code %s", code)
	}
}

// Une question ou un dialogue de l'historique garde sa date d'origine, et ne
// se rouvre pas : l'historique ne change pas l'état.
func TestHistoryKeepsQuestionDate(t *testing.T) {
	r := newRegistry(t, Options{})
	s, a := attach(t, r, "s1", nil)
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	q := question("q1")
	_, err := r.History(s.ID, a, []proto.Event{
		{Kind: proto.EventQuestionAsked, Key: "q1", Questionnaire: &q, At: &at},
		{Kind: proto.EventLocalPromptOpened, Key: "p1", LocalPrompt: &proto.LocalPrompt{Kind: proto.PromptConfirm}, At: &at},
	}, 1)
	must(t, err)
	recs, _ := r.opts.Store.Read(s.ID, 0, 1000)
	ask, prompt := recs[len(recs)-2].Event.Questionnaire, recs[len(recs)-1].Event.LocalPrompt
	if ask.AskedAt == nil || !ask.AskedAt.Equal(at) {
		t.Errorf("date de la question : %v", ask.AskedAt)
	}
	if prompt.OpenedAt == nil || !prompt.OpenedAt.Equal(at) {
		t.Errorf("date du dialogue : %v", prompt.OpenedAt)
	}
	if got, _ := r.Get(s.ID); got.Questions != nil || got.LocalPrompt != nil {
		t.Errorf("état changé par l'historique : %+v", got)
	}
}

// Un titre changé entre deux instances se lit dans le journal.
func TestAnnouncedTitleIsJournaled(t *testing.T) {
	r := newRegistry(t, Options{})
	attach(t, r, "s1", func(h *proto.Hello) { h.Title = "Menu" })
	s, _ := attach(t, r, "s2", func(h *proto.Hello) { h.Title = "Refonte" })
	sub, err := r.Subscribe(s.ID, 0)
	must(t, err)
	var titles []string
	must(t, sub.Replay(func(rec proto.Record) error {
		if rec.Event.Title != "" {
			titles = append(titles, rec.Event.Title)
		}
		return nil
	}))
	if s.Title != "Refonte" || !slices.Equal(titles, []string{"Refonte"}) {
		t.Errorf("session %q, journal %q", s.Title, titles)
	}
}

// Recharger l'adaptateur d'une session se voit, même à capacités égales.
func TestOutdatedAdapterIsJournaled(t *testing.T) {
	r := newRegistry(t, Options{Version: "v0.5.0"})
	old, _ := attach(t, r, "s1", func(h *proto.Hello) { h.AdapterVersion = "0.4.0" })
	s, _ := attach(t, r, "s2", func(h *proto.Hello) { h.AdapterVersion = "0.5.0" })
	if !old.Outdated || s.Outdated || s.ID != old.ID {
		t.Fatalf("avant %v, après %v", old.Outdated, s.Outdated)
	}
	sub, err := r.Subscribe(s.ID, 0)
	must(t, err)
	updates := 0
	must(t, sub.Replay(func(rec proto.Record) error {
		if rec.Event.Kind == proto.EventSessionUpdated {
			updates++
		}
		return nil
	}))
	if updates != 1 {
		t.Errorf("%d session_updated", updates)
	}
}
