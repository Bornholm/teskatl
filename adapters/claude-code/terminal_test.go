package claudecode

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/local"
	coresession "github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

const timeout = 20 * time.Second

// dialogDelay : un dialogue ignore les touches juste après son ouverture.
const dialogDelay = 1500 * time.Millisecond

// session suit une session comme un client, à côté du terminal.
type session struct {
	*testing.T
	env    *conformance.Env
	client *local.Client
	term   *terminal
	id     string
	sub    *local.ClientSubscription
	// seen garde les événements lus depuis le dernier turn_started.
	seen []proto.Event
	n    int
}

func open(t *testing.T, m *machine, args ...string) *session {
	return openWith(t, m, coresession.Options{}, args...)
}

func openWith(t *testing.T, m *machine, opts coresession.Options, args ...string) *session {
	env := conformance.NewEnvWith(t, opts)
	s := &session{T: t, env: env, client: env.Dial(t), term: m.start(t, env.Socket, args...)}
	t.Cleanup(s.term.stop)
	s.follow(s.idle(""))
	return s
}

// idle attend une session prête, autre que celle donnée.
func (s *session) idle(not string) string {
	s.Helper()
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		for _, i := range s.env.Registry.List() {
			if i.State == proto.StateIdle && i.ID != not {
				return i.ID
			}
		}
	}
	s.Fatal("aucune session prête")
	return ""
}

func (s *session) follow(id string) {
	s.Helper()
	sub, err := s.client.Subscribe(context.Background(), id, 0)
	if err != nil {
		s.Fatal(err)
	}
	s.id, s.sub = id, sub
}

func (s *session) until(kind string) proto.Event {
	s.Helper()
	timer := time.After(timeout)
	for {
		select {
		case r := <-s.sub.Records():
			if r.Event.Kind == proto.EventTurnStarted {
				s.seen = nil
			}
			s.seen = append(s.seen, r.Event)
			if r.Event.Kind == kind {
				return r.Event
			}
		case <-timer:
			s.Fatalf("pas de %s ; reçu : %s", kind, s.summary())
		}
	}
}

// summary résume les événements lus : messages terminés, appels et issues.
func (s *session) summary() string {
	var out []string
	for _, ev := range s.seen {
		switch ev.Kind {
		case proto.EventMessageEnded:
			who := ev.Role
			if ev.Origin != nil {
				who += "/" + ev.Origin.Kind
			}
			for _, c := range ev.Content {
				out = append(out, fmt.Sprintf("%s:%s=%s", who, c.Type, strings.TrimSpace(c.Text)))
			}
		case proto.EventToolCallEnded:
			out = append(out, "outil="+ev.ToolCall.Status)
		case proto.EventApprovalResolved:
			out = append(out, ev.Approval.Resolution.Outcome+"/"+ev.Approval.Resolution.DecidedBy.Kind)
		case proto.EventQuestionClosed:
			r := ev.Questionnaire.Resolution
			out = append(out, fmt.Sprintf("question %s/%s%s", r.Outcome, r.DecidedBy.Kind, answers(r.Answers)))
		case proto.EventLocalPromptOpened:
			out = append(out, "dialogue="+ev.LocalPrompt.Kind+":"+ev.LocalPrompt.Title)
		case proto.EventLocalPromptClosed:
			out = append(out, "dialogue fermé")
		case proto.EventTurnEnded:
			out = append(out, "fin="+ev.StopReason)
		}
	}
	return strings.Join(out, " | ")
}

func answers(list []proto.QuestionAnswer) string {
	var b strings.Builder
	for _, a := range list {
		fmt.Fprintf(&b, " %d:%v%s", a.Question, a.Options, a.Text)
	}
	return b.String()
}

func (s *session) want(want string) {
	s.Helper()
	if got := s.summary(); got != want {
		s.Errorf("\nreçu    %s\nattendu %s", got, want)
	}
}

func (s *session) keys(k string) {
	s.Helper()
	if _, err := s.term.Write([]byte(k)); err != nil {
		s.Fatal(err)
	}
}

// line tape une ligne et la valide.
func (s *session) line(l string) {
	s.Helper()
	s.keys(l)
	time.Sleep(300 * time.Millisecond)
	s.keys("\r")
}

func (s *session) send(text, delivery string) {
	s.Helper()
	s.n++
	acks, err := s.client.Prompt(proto.Prompt{CommandID: fmt.Sprintf("p%d", s.n), SessionID: s.id, Content: proto.TextContent(text), Delivery: delivery})
	if err != nil {
		s.Fatal(err)
	}
	s.accepted(acks)
}

func (s *session) accepted(acks <-chan proto.CommandAck) {
	s.Helper()
	var last proto.CommandAck
	for a := range acks {
		last = a
	}
	if last.Status != proto.AckAccepted {
		s.Fatalf("accusé %+v", last)
	}
}

func (s *session) accept(ap *proto.Approval) {
	s.Helper()
	acks, err := s.client.Reply(proto.ApprovalReply{CommandID: "r" + ap.ID, SessionID: s.id, ApprovalID: ap.ID, Decision: proto.DecisionAccept})
	if err != nil {
		s.Fatal(err)
	}
	s.accepted(acks)
}

func TestTerminal(t *testing.T) {
	m := newMachine(t)
	s := open(t, m)

	s.line("bonjour")
	s.until(proto.EventTurnEnded)
	s.want("user/local_ui:text=bonjour | agent:thought=Je salue. | agent:text=Bonjour. | fin=end_turn")

	// Approbations tranchées au terminal.
	s.line("OUTIL")
	s.until(proto.EventApprovalRequested)
	time.Sleep(dialogDelay)
	s.keys("\r")
	s.until(proto.EventTurnEnded)
	s.want("user/local_ui:text=OUTIL | agent:text=Je lance. | accepted/local_ui | outil=completed | agent:text=Fini. | fin=end_turn")

	s.send("OUTIL", "")
	s.until(proto.EventApprovalRequested)
	time.Sleep(dialogDelay)
	s.keys("\x1b")
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=OUTIL | agent:text=Je lance. | denied/local_ui | outil=refused | fin=cancelled")

	// Consigne donnée pendant un tour, depuis un client puis au clavier.
	s.send("OUTIL", "")
	ap := s.until(proto.EventApprovalRequested)
	s.send("consigne du téléphone", proto.DeliverySteer)
	s.accept(ap.Approval)
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=OUTIL | agent:text=Je lance. | accepted/client | outil=completed | user/client:text=consigne du téléphone | agent:text=Lu : [consigne du téléphone] | fin=end_turn")

	// À la suite : elle ouvre son propre tour.
	s.send("OUTIL", "")
	ap = s.until(proto.EventApprovalRequested)
	s.send("après", proto.DeliveryFollowUp)
	s.accept(ap.Approval)
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=OUTIL | agent:text=Je lance. | accepted/client | outil=completed | agent:text=Fini. | fin=end_turn")
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=après | agent:thought=Je salue. | agent:text=Bonjour. | fin=end_turn")

	s.line("LONG")
	s.until(proto.EventMessageDelta)
	s.line("au clavier")
	time.Sleep(300 * time.Millisecond)
	s.keys("\x1b")
	if end := s.until(proto.EventTurnEnded); end.StopReason != proto.StopCancelled {
		t.Errorf("fin %+v", end)
	}
	s.until(proto.EventTurnEnded)
	s.want("user/local_ui:text=au clavier | agent:thought=Je salue. | agent:text=Bonjour. | fin=end_turn")

	// Après une interruption au terminal, Claude Code attend une saisie locale.
	s.line("LONG")
	s.until(proto.EventMessageDelta)
	s.keys("\x1b")
	s.until(proto.EventTurnEnded)
	acks, err := s.client.Prompt(proto.Prompt{CommandID: "refusé", SessionID: s.id, Content: proto.TextContent("trop tôt")})
	if err != nil {
		t.Fatal(err)
	}
	var last proto.CommandAck
	for a := range acks {
		last = a
	}
	if last.Code != proto.CodeTerminalInput || !strings.Contains(last.Message, "terminal") {
		t.Errorf("accusé %+v", last)
	}
	s.line("bonjour")
	s.until(proto.EventTurnEnded)

	// Un fichier de l'agent, une fois l'appel accepté au terminal.
	if err := os.WriteFile(filepath.Join(m.work, "rapport.txt"), []byte("rapport"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.send("ENVOI rapport.txt", "")
	s.until(proto.EventApprovalRequested)
	time.Sleep(dialogDelay)
	s.keys("\r")
	if f := s.until(proto.EventFileOffered).File; f.Name != "rapport.txt" || f.Caption != "Le fichier" {
		t.Errorf("fichier %+v", f)
	}
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=ENVOI rapport.txt | accepted/local_ui | outil=completed | agent:text=Fini. | fin=end_turn")

	s.send("PANNE", "")
	if end := s.until(proto.EventTurnEnded); end.StopReason != proto.StopError || !strings.Contains(end.Error, "panne factice") {
		t.Errorf("fin %+v", end)
	}
}

// Les commandes de shell d'un client.
func TestShell(t *testing.T) {
	m := newMachine(t)
	s := open(t, m)
	output := func() string {
		for _, ev := range s.seen {
			if ev.Kind == proto.EventToolCallEnded {
				return ev.ToolCall.Output
			}
		}
		return ""
	}

	s.send("!pwd; echo raté >&2; exit 3", "")
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=!pwd; echo raté >&2; exit 3 | outil=failed | fin=end_turn")
	if got := output(); !strings.Contains(got, m.work) || !strings.Contains(got, "raté") || !strings.HasSuffix(got, "[code de sortie 3]") {
		t.Errorf("sortie %q", got)
	}
	s.send("!!echo discret", "")
	s.until(proto.EventTurnEnded)

	// L'agent lit la sortie à la demande suivante, sans la voir comme telle.
	s.send("bonjour", "")
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=bonjour | agent:thought=Je salue. | agent:text=Bonjour. | fin=end_turn")
	if body, _ := m.fake.body.Load().(string); !strings.Contains(body, "code de sortie 3") || strings.Contains(body, "discret") {
		t.Errorf("requête %s", body)
	}

	// Une commande sans fin s'interrompt, avec ce qu'elle a lancé.
	pid := filepath.Join(m.work, "pid")
	s.send("!echo prêt; sh -c 'echo $$ > pid; sleep 300'; true", "")
	if up := s.until(proto.EventToolCallUpdated); up.ToolCall.Output != "prêt" {
		t.Errorf("sortie partielle %+v", up.ToolCall)
	}
	acks, err := s.client.Cancel(proto.Cancel{CommandID: "stop", SessionID: s.id, TurnID: s.info(s.id).TurnID})
	if err != nil {
		t.Fatal(err)
	}
	s.accepted(acks)
	if end := s.until(proto.EventTurnEnded); end.StopReason != proto.StopCancelled {
		t.Errorf("fin %+v", end)
	}
	b, _ := os.ReadFile(pid)
	time.Sleep(300 * time.Millisecond)
	if n := strings.TrimSpace(string(b)); n == "" || exec.Command("kill", "-0", n).Run() == nil {
		t.Errorf("processus %q encore là", n)
	}

	// Pendant un tour, la commande n'attend pas l'agent.
	s.send("OUTIL", "")
	ap := s.until(proto.EventApprovalRequested)
	s.send("!echo à côté", proto.DeliverySteer)
	s.until(proto.EventToolCallEnded)
	if got := output(); got != "à côté" {
		t.Errorf("sortie %q", got)
	}
	s.accept(ap.Approval)
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=OUTIL | agent:text=Je lance. | user/client:text=!echo à côté | outil=completed | accepted/client | outil=completed | agent:text=Fini. | fin=end_turn")

	// Un tour qui commence pendant une commande, et qui finit avant elle.
	s.send("!sleep 4; echo fini", "")
	s.send("bonjour", "")
	s.until(proto.EventTurnEnded)
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=bonjour | agent:thought=Je salue. | agent:text=Bonjour. | fin=end_turn")
	s.until(proto.EventTurnEnded)
	s.want("outil=completed | fin=end_turn")
}

// Les questions de l'agent, répondues au terminal ou depuis un client. La
// session tourne aussi en mode auto, où les demandes d'approbation sont rares.
func TestQuestions(t *testing.T) {
	for _, mode := range []string{"default", "auto"} {
		t.Run(mode, func(t *testing.T) {
			s := open(t, newMachine(t), "--permission-mode", mode)
			ask := func(text string) *proto.Questionnaire {
				t.Helper()
				s.send(text, "")
				q := s.until(proto.EventQuestionAsked).Questionnaire
				time.Sleep(dialogDelay)
				return q
			}
			// ended attend la fin du tour et vérifie ce que l'agent a lu.
			ended := func(want string, read ...string) {
				t.Helper()
				s.until(proto.EventTurnEnded)
				s.want(want)
				for _, ev := range s.seen {
					if ev.Kind != proto.EventToolCallEnded {
						continue
					}
					for _, r := range read {
						if !strings.Contains(ev.ToolCall.Output, r) {
							t.Errorf("l'agent a lu %q, sans %q", ev.ToolCall.Output, r)
						}
					}
				}
			}
			reply := func(r proto.QuestionReply) {
				t.Helper()
				s.n++
				r.CommandID, r.SessionID = fmt.Sprintf("q%d", s.n), s.id
				acks, err := s.client.AnswerQuestions(r)
				if err != nil {
					t.Fatal(err)
				}
				s.accepted(acks)
			}

			// Au terminal : le second choix.
			ask("QUESTION")
			s.keys("\x1b[B")
			time.Sleep(300 * time.Millisecond)
			s.keys("\r")
			ended("user/client:text=QUESTION | question answered/local_ui 0:[1] | outil=completed | agent:text=Fini. | fin=end_turn", `"Vert"`)

			q := ask("CHOIX")
			reply(proto.QuestionReply{QuestionnaireID: q.ID, Note: "sans hâte", Answers: []proto.QuestionAnswer{
				{Question: 0, Text: "Plutôt bleu", Note: "nuit"}, {Question: 1, Options: []int{0, 1}, Text: "et du café"}}})
			ended("user/client:text=CHOIX | question answered/client 0:[]Plutôt bleu 1:[0 1]et du café | outil=completed | agent:text=Fini. | fin=end_turn",
				"Plutôt bleu", "nuit", "Tests, Docs, en ligne, et du café", "sans hâte")

			q = ask("QUESTION")
			reply(proto.QuestionReply{QuestionnaireID: q.ID, Decline: true})
			ended("user/client:text=QUESTION | question declined/client | outil=refused | agent:text=Fini. | fin=end_turn", "ne veut pas répondre")

			ask("QUESTION")
			s.keys("\x1b")
			ended("user/client:text=QUESTION | question declined/local_ui | outil=refused | fin=cancelled")
		})
	}
}

// Le modèle et le niveau de raisonnement, changés depuis un client puis au
// terminal.
func TestModels(t *testing.T) {
	m := newMachine(t)
	s := open(t, m)
	updated := func(match func(proto.Event) bool) proto.Event {
		t.Helper()
		for {
			if ev := s.until(proto.EventSessionUpdated); match(ev) {
				return ev
			}
		}
	}
	// asked fait un tour et vérifie ce que Claude Code demande au modèle.
	asked := func(model, level string) {
		t.Helper()
		s.send("bonjour", "")
		s.until(proto.EventTurnEnded)
		if got, _ := m.fake.asked.Load().(string); !strings.HasPrefix(got, "claude-"+model) || !strings.HasSuffix(got, " "+level) {
			t.Errorf("requête %q, attendu %s %s", got, model, level)
		}
		if i := s.info(s.id); !strings.HasPrefix(i.Model, "claude-"+model) || i.Reasoning == nil || i.Reasoning.Level != level {
			t.Errorf("session %s %+v, attendu %s %s", i.Model, i.Reasoning, model, level)
		}
	}
	set := func(model string) {
		t.Helper()
		s.n++
		acks, err := s.client.SetModel(proto.SetModel{CommandID: fmt.Sprintf("m%d", s.n), SessionID: s.id, Model: model})
		if err != nil {
			t.Fatal(err)
		}
		s.accepted(acks)
	}
	asked("opus", "medium")
	set("sonnet")
	if ev := updated(func(ev proto.Event) bool { return ev.Model != "" }); ev.Origin.Kind != proto.OriginClient {
		t.Errorf("origine %+v", ev.Origin)
	}
	asked("sonnet", "medium")

	// Pendant un tour : le modèle sert dès la requête suivante, le niveau
	// attend la fin.
	s.send("OUTIL", "")
	ap := s.until(proto.EventApprovalRequested)
	set("haiku")
	acks, err := s.client.SetReasoning(proto.SetReasoning{CommandID: "niveau", SessionID: s.id, Level: "high"})
	if err != nil {
		t.Fatal(err)
	}
	s.accepted(acks)
	s.accept(ap.Approval)
	s.until(proto.EventTurnEnded)
	if got, _ := m.fake.asked.Load().(string); !strings.HasPrefix(got, "claude-haiku") {
		t.Errorf("fin du tour avec %q", got)
	}
	if ev := updated(func(ev proto.Event) bool { return ev.Reasoning != nil && ev.Reasoning.Level == "high" }); ev.Origin.Kind != proto.OriginClient {
		t.Errorf("origine %+v", ev.Origin)
	}
	asked("haiku", "high")

	s.line("/effort low")
	if ev := updated(func(ev proto.Event) bool { return ev.Reasoning != nil && ev.Reasoning.Level == "low" }); ev.Origin.Kind != proto.OriginLocalUI {
		t.Errorf("origine %+v", ev.Origin)
	}
	s.line("/model sonnet")
	time.Sleep(dialogDelay)
	s.keys("\r")
	updated(func(ev proto.Event) bool { return strings.HasPrefix(ev.Model, "claude-sonnet") })
	asked("sonnet", "low")
}

// Un niveau fixé par l'environnement l'emporte : le client l'apprend, même
// pendant un tour.
func TestFixedEffort(t *testing.T) {
	m := newMachine(t)
	m.env = []string{"CLAUDE_CODE_EFFORT_LEVEL=high"}
	s := open(t, m)
	refused := func(id string) {
		t.Helper()
		acks, err := s.client.SetReasoning(proto.SetReasoning{CommandID: id, SessionID: s.id, Level: "low"})
		if err != nil {
			t.Fatal(err)
		}
		ack := <-acks
		for ack.Status == proto.AckReceived {
			ack = <-acks
		}
		if ack.Status != proto.AckRejected || !strings.Contains(ack.Message, "CLAUDE_CODE_EFFORT_LEVEL") {
			t.Errorf("accusé %+v", ack)
		}
		if i := s.info(s.id); i.Reasoning == nil || i.Reasoning.Level != "high" {
			t.Errorf("niveau %+v", i.Reasoning)
		}
	}
	s.send("OUTIL", "")
	ap := s.until(proto.EventApprovalRequested)
	refused("pendant")
	s.accept(ap.Approval)
	s.until(proto.EventTurnEnded)
	refused("après")
}

// Une demande peut attendre plus longtemps que le budget d'un hook (40 s).
func TestLateApproval(t *testing.T) {
	s := open(t, newMachine(t))
	s.send("OUTIL", "")
	ap := s.until(proto.EventApprovalRequested)
	time.Sleep(50 * time.Second)
	s.accept(ap.Approval)
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=OUTIL | agent:text=Je lance. | accepted/client | outil=completed | agent:text=Fini. | fin=end_turn")
}

func (s *session) info(id string) proto.SessionInfo {
	i, _ := s.env.Registry.Get(id)
	return i
}

// next attend la conversation qui remplace la courante, et la suit.
func (s *session) next(reason, relation string) {
	s.Helper()
	old := s.id
	id := s.idle(old)
	if i := s.info(old); i.State != proto.StateEnded || i.EndReason != reason {
		s.Errorf("ancienne session %s, motif %q", i.State, i.EndReason)
	}
	i := s.info(id)
	if i.Link == nil || i.Link.Relation != relation {
		s.Errorf("lien %+v, attendu %s", i.Link, relation)
	} else if relation != proto.RelationResumes && i.Link.SessionID != old {
		s.Errorf("lien vers %s, attendu %s", i.Link.SessionID, old)
	}
	s.follow(id)
}

// titled attend un nouveau nom, et son origine.
func (s *session) titled(title, origin string) {
	s.Helper()
	ev := s.until(proto.EventSessionUpdated)
	if ev.Title != title || ev.Origin == nil || ev.Origin.Kind != origin {
		s.Errorf("nom %q, origine %+v ; attendu %q, %s", ev.Title, ev.Origin, title, origin)
	}
}

func TestConversations(t *testing.T) {
	s := open(t, newMachine(t))
	s.line("première")
	s.until(proto.EventTurnEnded)
	s.line("/rename Au clavier")
	s.titled("Au clavier", proto.OriginLocalUI)
	first := s.info(s.id)

	s.line("/clear")
	s.next(proto.EndNew, proto.RelationFollows)
	// Pendant un tour, depuis un client.
	s.send("OUTIL", "")
	ap := s.until(proto.EventApprovalRequested)
	if got := s.info(s.id).Title; got != "Au clavier" {
		t.Errorf("nom après /clear : %q", got)
	}
	acks, err := s.client.SetTitle(proto.SetTitle{CommandID: "nom", SessionID: s.id, Title: "Du téléphone"})
	if err != nil {
		t.Fatal(err)
	}
	// Claude Code la garde jusqu'à la fin du tour.
	s.accepted(acks)
	s.accept(ap.Approval)
	s.titled("Du téléphone", proto.OriginClient)
	s.send("seconde", "")
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=seconde | agent:thought=Je salue. | agent:text=Bonjour. | fin=end_turn")

	s.line("/resume " + first.AgentSessionID)
	s.next(proto.EndResume, proto.RelationResumes)
	if got := s.info(s.id); got.AgentSessionID != first.AgentSessionID {
		t.Errorf("conversation %s, attendue %s", got.AgentSessionID, first.AgentSessionID)
	}
	if got := s.info(s.id).Title; got != "Au clavier" {
		t.Errorf("nom de la conversation reprise : %q", got)
	}
	s.send("suite", "")
	s.until(proto.EventTurnEnded)
	var texts []string
	for _, r := range s.journal() {
		if r.Event.Kind == proto.EventMessageEnded && r.Event.Role == proto.RoleUser {
			texts = append(texts, r.Event.Content[0].Text)
		}
	}
	if got := strings.Join(texts, ","); got != "première,suite" {
		t.Errorf("messages de la conversation reprise : %s", got)
	}

	s.line("/branch")
	s.next(proto.EndFork, proto.RelationForks)

	// Une commande venue d'un client.
	s.send("/clear", "")
	s.next(proto.EndNew, proto.RelationFollows)
	s.send("/exit", "")
	for deadline := time.Now().Add(timeout); s.info(s.id).State != proto.StateEnded; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("session %s après /exit", s.info(s.id).State)
		}
	}
	if r := s.info(s.id).EndReason; r != proto.EndClosed {
		t.Errorf("motif %q", r)
	}
}

// journal relit la session depuis son début.
func (s *session) journal() (recs []proto.Record) {
	s.Helper()
	sub, err := s.env.Dial(s.T).Subscribe(context.Background(), s.id, 0)
	if err != nil {
		s.Fatal(err)
	}
	for last := s.info(s.id).LastSeq; ; {
		select {
		case r := <-sub.Records():
			if recs = append(recs, r); r.Seq >= last {
				return recs
			}
		case <-time.After(timeout):
			s.Fatal("journal incomplet")
		}
	}
}

// Sans démon ni commande teskatl, Claude Code travaille comme sans le mod.
func TestWithoutTeskatl(t *testing.T) {
	m := newMachine(t)
	real := m.teskatl
	for _, c := range []struct{ name, bin string }{{"daemon", real}, {"command", "/nonexistent/teskatl"}} {
		t.Run(c.name, func(t *testing.T) {
			m.teskatl = c.bin
			term := m.start(t, t.TempDir()+"/absent.sock")
			defer term.stop()
			time.Sleep(3 * time.Second)
			for _, k := range []string{"OUTIL", "\r"} {
				fmt.Fprint(term, k)
				time.Sleep(500 * time.Millisecond)
			}
			time.Sleep(2 * time.Second)
			fmt.Fprint(term, "\r")
			deadline := time.Now().Add(timeout)
			for {
				entries, _ := os.ReadDir(m.work)
				if len(entries) > 0 {
					os.Remove(m.work + "/" + entries[0].Name())
					return
				}
				if time.Now().After(deadline) {
					b, _ := os.ReadFile(term.screen)
					t.Fatalf("l'outil n'a pas tourné ; écran : %q", string(b[max(0, len(b)-1500):]))
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
}

// Une session garde le mod qu'elle a chargé quand un paquet le met à jour.
// /reload-plugins, venu d'un client, le remplace dans la même session.
func TestUpgrade(t *testing.T) {
	m := newMachine(t)
	market := filepath.Join(filepath.Dir(m.home), "teskatl-mod")
	for _, d := range []string{".claude-plugin", "hooks"} {
		if err := os.CopyFS(filepath.Join(market, d), os.DirFS(filepath.Join(m.plugin, d))); err != nil {
			t.Fatal(err)
		}
	}
	manifest := filepath.Join(market, ".claude-plugin", "plugin.json")
	release := func(version string) {
		b, err := os.ReadFile(filepath.Join(m.plugin, ".claude-plugin", "plugin.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(manifest, []byte(strings.Replace(string(b), "0.0.0-dev", version, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	release("1.0.0")
	for _, args := range [][]string{{"plugin", "marketplace", "add", market}, {"plugin", "install", "teskatl@teskatl"}} {
		cmd := exec.Command(m.claude, args...)
		cmd.Dir = m.work
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + m.home, "CLAUDE_CONFIG_DIR=" + m.config, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "DISABLE_TELEMETRY=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("claude %v : %v\n%s", args, err, out)
		}
	}
	installed := *m
	installed.plugin = ""
	s := openWith(t, &installed, coresession.Options{Version: "v2.0.0"})
	if !s.info(s.id).Outdated {
		t.Error("mod 1.0.0 non signalé")
	}

	release("2.0.0")
	s.line("/clear")
	s.next(proto.EndNew, proto.RelationFollows)
	if !s.info(s.id).Outdated {
		t.Error("mod 1.0.0 non signalé après /clear")
	}

	s.send("/reload-plugins", "")
	for deadline := time.Now().Add(timeout); s.info(s.id).Outdated; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("mod toujours ancien après /reload-plugins")
		}
	}
	s.send("suite", "")
	s.until(proto.EventTurnEnded)
	s.want("user/client:text=suite | agent:thought=Je salue. | agent:text=Bonjour. | fin=end_turn")
}
