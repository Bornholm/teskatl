package mobile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// cutJournal est un journal qui se coupe mal : message en flux, appels
// parallèles, approbation en attente, tour en cours, historique importé
// sans tour.
func cutJournal() []storedEvent {
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	var out []storedEvent
	add := func(e proto.Event) {
		n := uint64(len(out) + 1)
		out = append(out, storedEvent{Seq: n, Time: t0.Add(time.Duration(n) * time.Second), Event: e})
	}
	user := func(turn, id, text string) {
		add(proto.Event{Kind: proto.EventMessageStarted, TurnID: turn, MessageID: id, Role: proto.RoleUser, Content: proto.TextContent(text)})
		add(proto.Event{Kind: proto.EventMessageEnded, TurnID: turn, MessageID: id, Role: proto.RoleUser, Content: proto.TextContent(text), Status: proto.MessageComplete})
	}
	call := func(kind, turn, id, status, output string) {
		c := &proto.ToolCall{ID: id, Status: status, Output: output}
		if kind == proto.EventToolCallStarted {
			c.Name, c.Arguments = "bash", json.RawMessage(`{"command":"ls"}`)
		}
		add(proto.Event{Kind: kind, TurnID: turn, ToolCall: c})
	}
	// Historique importé, sans tour.
	user("", "h1", "avant")
	call(proto.EventToolCallStarted, "", "hc1", proto.ToolInProgress, "")
	call(proto.EventToolCallStarted, "", "hc2", proto.ToolInProgress, "")
	call(proto.EventToolCallEnded, "", "hc1", proto.ToolCompleted, "a")
	call(proto.EventToolCallEnded, "", "hc2", proto.ToolFailed, "b")
	// Un tour terminé, réponse en flux.
	add(proto.Event{Kind: proto.EventTurnStarted, TurnID: "t1"})
	user("t1", "u1", "première")
	// Une demande tranchée dans son tour : elle ne doit pas renaître.
	settled := &proto.Approval{ID: "ap0", TurnID: "t1", Source: proto.ApprovalSourceAgent, ToolCall: &proto.ToolCall{ID: "c0", Name: "bash"}}
	call(proto.EventToolCallStarted, "t1", "c0", proto.ToolPending, "")
	add(proto.Event{Kind: proto.EventApprovalRequested, TurnID: "t1", Approval: settled})
	add(proto.Event{Kind: proto.EventApprovalResolved, TurnID: "t1", Approval: &proto.Approval{ID: "ap0", Resolution: &proto.Resolution{Outcome: proto.OutcomeAccepted, DecidedBy: proto.Decider{Kind: proto.DeciderLocalUI}}}})
	call(proto.EventToolCallEnded, "t1", "c0", proto.ToolCompleted, "fait")
	add(proto.Event{Kind: proto.EventMessageStarted, TurnID: "t1", MessageID: "m1", Role: proto.RoleAgent})
	add(proto.Event{Kind: proto.EventMessageDelta, TurnID: "t1", MessageID: "m1", Part: proto.PartThought, Text: "hum \"turn_ended\""})
	// Un appel commence et finit pendant que le message s'écrit.
	for i := range 4 {
		add(proto.Event{Kind: proto.EventMessageDelta, TurnID: "t1", MessageID: "m1", Part: proto.PartText, Text: fmt.Sprintf("mot%d ", i)})
		switch i {
		case 1:
			call(proto.EventToolCallStarted, "t1", "cx", proto.ToolInProgress, "")
		case 2:
			call(proto.EventToolCallEnded, "t1", "cx", proto.ToolCompleted, "x")
		}
	}
	add(proto.Event{Kind: proto.EventMessageEnded, TurnID: "t1", MessageID: "m1", Role: proto.RoleAgent, Content: proto.TextContent("mot0 mot1 mot2 mot3 "), Status: proto.MessageComplete})
	add(proto.Event{Kind: proto.EventTurnEnded, TurnID: "t1", StopReason: proto.StopEndTurn})
	// Un tour en cours : appels parallèles, l'un attend une décision.
	add(proto.Event{Kind: proto.EventTurnStarted, TurnID: "t2"})
	user("t2", "u2", "seconde")
	call(proto.EventToolCallStarted, "t2", "c1", proto.ToolInProgress, "")
	call(proto.EventToolCallUpdated, "t2", "c1", "", "1")
	call(proto.EventToolCallStarted, "t2", "c2", proto.ToolPending, "")
	add(proto.Event{Kind: proto.EventApprovalRequested, TurnID: "t2", Approval: &proto.Approval{
		ID: "ap1", TurnID: "t2", Source: proto.ApprovalSourcePolicy, ToolCall: &proto.ToolCall{ID: "c2", Name: "bash", Arguments: json.RawMessage(`{"command":"rm x"}`)},
	}})
	call(proto.EventToolCallUpdated, "t2", "c1", "", "1 2")
	call(proto.EventToolCallEnded, "t2", "c1", proto.ToolCompleted, "1 2 3")
	// Un questionnaire répondu, puis un autre qui attend.
	ask := func(id, tool string) *proto.Questionnaire {
		return &proto.Questionnaire{ID: id, TurnID: "t2", ToolCallID: tool, Questions: []proto.Question{{Text: "Quelle base ?", Options: []proto.QuestionOption{{Label: "SQLite"}, {Label: "bbolt"}}}}}
	}
	call(proto.EventToolCallStarted, "t2", "c3", proto.ToolInProgress, "")
	add(proto.Event{Kind: proto.EventQuestionAsked, TurnID: "t2", Questionnaire: ask("q1", "c3")})
	answered := ask("q1", "c3")
	answered.Resolution = &proto.QuestionResolution{Outcome: proto.QuestionAnswered, Answers: []proto.QuestionAnswer{{Options: []int{1}}}, DecidedBy: proto.Decider{Kind: proto.DeciderLocalUI}}
	add(proto.Event{Kind: proto.EventQuestionClosed, TurnID: "t2", Questionnaire: answered})
	call(proto.EventToolCallEnded, "t2", "c3", proto.ToolCompleted, "bbolt")
	call(proto.EventToolCallStarted, "t2", "c4", proto.ToolInProgress, "")
	add(proto.Event{Kind: proto.EventQuestionAsked, TurnID: "t2", Questionnaire: ask("q2", "c4")})
	add(proto.Event{Kind: proto.EventMessageStarted, TurnID: "t2", MessageID: "m2", Role: proto.RoleAgent})
	for i := range 3 {
		add(proto.Event{Kind: proto.EventMessageDelta, TurnID: "t2", MessageID: "m2", Part: proto.PartText, Text: fmt.Sprintf("part%d ", i)})
	}
	return out
}

// cutStore garde le journal dans une base neuve.
func cutStore(t testing.TB, list []storedEvent) *store {
	t.Helper()
	st, err := openStore(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.close() })
	var pending []pendingEvent
	for _, e := range list {
		pending = append(pending, pendingEvent{machine: "m", session: "s", ev: e})
	}
	if _, err := st.appendEvents(pending); err != nil {
		t.Fatal(err)
	}
	return st
}

// Le contexte de chaque coupure possible est écrit dans un fichier de
// référence, que le test de l'application replie : contexte et page donnent
// le même fil que le journal entier.
func TestOpenBeforeEveryCut(t *testing.T) {
	journal := cutJournal()
	st := cutStore(t, journal)
	type cut struct {
		Before  uint64      `json:"before"`
		Context []eventView `json:"context"`
	}
	var golden struct {
		Events []eventView `json:"events"`
		Cuts   []cut       `json:"cuts"`
	}
	all, err := st.history("m", "s", 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	golden.Events = all.Events
	for _, e := range journal {
		page, err := st.openBefore("m", "s", e.Seq)
		if err != nil {
			t.Fatal(err)
		}
		last := uint64(0)
		for _, ev := range page.Events {
			if ev.Seq <= last || ev.Seq >= e.Seq {
				t.Fatalf("contexte de %d mal numéroté : %d après %d", e.Seq, ev.Seq, last)
			}
			last = ev.Seq
		}
		golden.Cuts = append(golden.Cuts, cut{e.Seq, page.Events})
	}
	kinds := func(before uint64) (out []string) {
		for _, ev := range golden.Cuts[before-1].Context {
			out = append(out, ev.Event.Kind)
		}
		return out
	}
	// Au dernier événement : tour, appel en attente, demande, message en
	// flux avec un seul fragment ; l'appel terminé n'y est plus.
	want := []string{proto.EventTurnStarted, proto.EventToolCallStarted, proto.EventApprovalRequested, proto.EventToolCallStarted, proto.EventQuestionAsked, proto.EventMessageStarted, proto.EventMessageDelta}
	if got := kinds(uint64(len(journal))); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("contexte final : %v", got)
	}
	// Au début du second tour, plus rien du premier n'est ouvert.
	for _, e := range journal {
		if e.Event.TurnID == "t2" && e.Event.Kind == proto.EventTurnStarted && len(kinds(e.Seq)) != 0 {
			t.Fatalf("contexte entre deux tours : %v", kinds(e.Seq))
		}
	}
	// Une demande tranchée ne renaît jamais : elle vient avec son issue, et
	// seulement tant que l'appel visé est ouvert.
	last := uint64(0)
	for _, c := range golden.Cuts {
		asked, settled := false, false
		for _, ev := range c.Context {
			if ev.Event.Approval != nil && ev.Event.Approval.ID == "ap0" {
				asked = asked || ev.Event.Kind == proto.EventApprovalRequested
				settled = settled || ev.Event.Kind == proto.EventApprovalResolved
				last = c.Before
			}
		}
		if resolvedAt := uint64(12); c.Before > resolvedAt && asked != settled {
			t.Fatalf("avant %d : demande tranchée rendue sans son issue", c.Before)
		}
	}
	if journal[11].Event.Kind != proto.EventApprovalResolved || last != 13 {
		t.Fatalf("demande tranchée rendue jusqu'à la coupure %d, après la fin de son appel", last)
	}
	writeGolden(t, "history_cuts.json", golden)

	// Le même journal une fois rangé : des fragments et des mises à jour en
	// moins, et un contexte qui se replie toujours pareil, même quand la
	// coupure tombe dans un trou.
	if err := st.pack(logKey{"m", "s"}); err != nil {
		t.Fatal(err)
	}
	packed, err := st.history("m", "s", 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(packed.Events) >= len(journal) {
		t.Fatal("rien de rangé")
	}
	golden.Events, golden.Cuts = packed.Events, nil
	for _, e := range journal {
		page, err := st.openBefore("m", "s", e.Seq)
		if err != nil {
			t.Fatal(err)
		}
		golden.Cuts = append(golden.Cuts, cut{e.Seq, page.Events})
	}
	writeGolden(t, "history_packed.json", golden)
}

// writeGolden compare une référence à ses deux copies. L'application lit la
// sienne dans ses ressources de test : les deux restent identiques.
func writeGolden(t *testing.T, name string, golden any) {
	t.Helper()
	js, err := json.MarshalIndent(golden, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	js = append(js, '\n')
	for _, file := range []string{
		filepath.Join("testdata", name),
		filepath.Join("..", "android", "app", "src", "test", "resources", "journal", name),
	} {
		if *update {
			if err := os.WriteFile(file, js, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if ref, err := os.ReadFile(file); err != nil || string(ref) != string(js) {
			t.Fatalf("%s à régénérer (go test ./mobile -update) : %v", file, err)
		}
	}
}

// kindOf lit la forme gardée sur le téléphone, écrite ici à la main : un
// champ placé avant le type, ou un type renommé, la ferait échouer.
func TestKindOfStoredRecord(t *testing.T) {
	for record, want := range map[string]string{
		`{"seq":3,"time":"2026-12-21T10:00:00Z","event":{"kind":"turn_started","turn_id":"t1"}}`:                               "turn_started",
		`{"seq":4,"time":"2026-12-21T10:00:00Z","event":{"kind":"message_delta","text":"\"event\":{\"kind\":\"turn_ended\""}}`: "message_delta",
		`{"seq":5}`: "",
	} {
		if got := kindOf([]byte(record)); got != want {
			t.Errorf("%s : %q, %q attendu", record, got, want)
		}
	}
	raw, err := json.Marshal(storedEvent{Seq: 1, Event: proto.Event{Kind: proto.EventTurnEnded, TurnID: "t"}})
	if err != nil || kindOf(raw) != proto.EventTurnEnded {
		t.Fatalf("enregistrement gardé : %s %v", raw, err)
	}
}

// importedJournal est un historique repris sans aucun tour, comme celui
// d'une conversation antérieure au raccordement.
func importedJournal(n int) []storedEvent {
	var out []storedEvent
	add := func(e proto.Event) {
		out = append(out, storedEvent{Seq: uint64(len(out) + 1), Time: time.Now(), Event: e})
	}
	output := strings.Repeat("ok  exemple.org/paquet 0.01s\n", 60)
	for i := 0; len(out) < n; i++ {
		id := fmt.Sprint(i)
		add(proto.Event{Kind: proto.EventMessageStarted, MessageID: "h" + id, Role: proto.RoleAgent, Key: "m" + id})
		add(proto.Event{Kind: proto.EventMessageEnded, MessageID: "h" + id, Role: proto.RoleAgent, Key: "m" + id, Status: proto.MessageComplete})
		add(proto.Event{Kind: proto.EventToolCallStarted, Key: "t" + id, ToolCall: &proto.ToolCall{ID: "c" + id, Name: "bash", Arguments: json.RawMessage(`{"command":"go test ./..."}`)}})
		add(proto.Event{Kind: proto.EventToolCallEnded, Key: "t" + id, ToolCall: &proto.ToolCall{ID: "c" + id, Status: proto.ToolCompleted, Output: output}})
	}
	return out
}

// Dans un historique importé, la remontée s'arrête à quelques événements :
// un tour commencé 5 000 événements plus haut n'est pas atteint, alors qu'un
// long tour véritable l'est toujours.
func TestOpenBeforeStopsInImportedHistory(t *testing.T) {
	list := append([]storedEvent{{Seq: 1, Event: proto.Event{Kind: proto.EventTurnStarted, TurnID: "vieux"}}}, importedJournal(5000)...)
	for i := range list {
		list[i].Seq = uint64(i + 1)
	}
	page, err := cutStore(t, list).openBefore("m", "s", uint64(len(list)))
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range page.Events {
		if ev.Event.Kind == proto.EventTurnStarted {
			t.Fatal("tout le journal importé a été relu")
		}
	}
	// Un vrai tour, dont les fragments ne nomment pas leur tour.
	live := []storedEvent{{Seq: 1, Event: proto.Event{Kind: proto.EventTurnStarted, TurnID: "t"}}, {Seq: 2, Event: proto.Event{Kind: proto.EventMessageStarted, TurnID: "t", MessageID: "m"}}}
	for i := range 3000 {
		live = append(live, storedEvent{Seq: uint64(i + 3), Event: proto.Event{Kind: proto.EventMessageDelta, MessageID: "m", Part: proto.PartText, Text: "x"}})
	}
	page, err = cutStore(t, live).openBefore("m", "s", 3000)
	if err != nil || len(page.Events) != 3 {
		t.Fatalf("contexte d'un long tour : %d événements, %v", len(page.Events), err)
	}
}

// Un historique importé peut nommer ses tours sans en donner les limites (le
// champ est libre) : la remontée est bornée dans tous les cas.
func TestOpenBeforeIsBounded(t *testing.T) {
	list := []storedEvent{{Seq: 1, Event: proto.Event{Kind: proto.EventTurnStarted, TurnID: "vieux"}}}
	for i := range maxTurnScan + 10 {
		list = append(list, storedEvent{Seq: uint64(i + 2), Event: proto.Event{Kind: proto.EventMessageEnded, TurnID: "ancien", MessageID: "h", Key: "k"}})
	}
	st := cutStore(t, list)
	started := func(before uint64) bool {
		page, err := st.openBefore("m", "s", before)
		if err != nil {
			t.Fatal(err)
		}
		return len(page.Events) > 0 && page.Events[0].Event.Kind == proto.EventTurnStarted
	}
	if started(uint64(len(list))) {
		t.Fatal("remontée sans borne")
	}
	if !started(maxTurnScan) {
		t.Fatal("début d'un tour long perdu sous la borne")
	}
}

func BenchmarkOpenBeforeImported(b *testing.B) {
	st := cutStore(b, importedJournal(10_000))
	for b.Loop() {
		if _, err := st.openBefore("m", "s", 9_800); err != nil {
			b.Fatal(err)
		}
	}
}

// Une page de fin et son contexte, sur un tour en cours de 20 000
// fragments : le pire cas de la remontée.
func BenchmarkOpenPage(b *testing.B) {
	var list []storedEvent
	add := func(e proto.Event) {
		list = append(list, storedEvent{Seq: uint64(len(list) + 1), Time: time.Now(), Event: e})
	}
	add(proto.Event{Kind: proto.EventTurnStarted, TurnID: "t"})
	add(proto.Event{Kind: proto.EventMessageStarted, TurnID: "t", MessageID: "m", Role: proto.RoleAgent})
	for range 20_000 {
		add(proto.Event{Kind: proto.EventMessageDelta, TurnID: "t", MessageID: "m", Part: proto.PartText, Text: "quelques mots "})
	}
	st := cutStore(b, list)
	for b.Loop() {
		page, err := st.historyBefore("m", "s", 0, 200)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := st.openBefore("m", "s", page.Events[0].Seq); err != nil {
			b.Fatal(err)
		}
	}
}

// Les exemples du schéma sont recopiés dans les ressources de test de
// l'application : une copie oubliée la ferait valider une forme périmée.
func TestAndroidCopies(t *testing.T) {
	res := filepath.Join("..", "android", "app", "src", "test", "resources")
	for _, dir := range []string{"facade", "journal"} {
		list, err := os.ReadDir(filepath.Join(res, dir))
		if err != nil || len(list) == 0 {
			t.Fatalf("%s : %v", dir, err)
		}
		for _, e := range list {
			ours, err1 := os.ReadFile(filepath.Join("testdata", e.Name()))
			theirs, err2 := os.ReadFile(filepath.Join(res, dir, e.Name()))
			if err1 != nil || err2 != nil || string(ours) != string(theirs) {
				t.Errorf("%s/%s diffère de mobile/testdata : à recopier (%v, %v)", dir, e.Name(), err1, err2)
			}
		}
	}
}
