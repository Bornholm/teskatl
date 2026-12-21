// Package conformance valide un adaptateur d'agent contre le contrat local,
// sans téléphone (F20-14).
//
// La suite monte un démon sur un socket temporaire, lance l'adaptateur par
// une fonction fournie, puis joue le rôle d'un client : elle attend la
// session, vérifie l'annonce, envoie une instruction et contrôle les
// accusés et les événements du tour qui suit. Elle ne suppose rien de
// l'agent au-delà du modèle commun.
package conformance

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// Launcher démarre l'adaptateur à tester, relié au socket donné, et rend une
// fonction qui l'arrête. L'adaptateur doit ouvrir une session et attendre
// des instructions.
type Launcher func(t testing.TB, socket string) (stop func())

// Options règle la suite.
type Options struct {
	// Timeout borne chaque attente. Par défaut 30 s : un agent réel répond
	// lentement.
	Timeout time.Duration
	// Prompt est l'instruction envoyée. Par défaut une demande courte.
	Prompt string
}

// Env est l'environnement monté par la suite.
type Env struct {
	Socket   string
	Registry *session.Registry
	Server   *local.Server
}

// NewEnv monte un démon sur un socket temporaire, fermé à la fin du test.
func NewEnv(t testing.TB) *Env {
	t.Helper()
	// Un chemin de socket est borné à une centaine d'octets : répertoire court.
	dir, err := os.MkdirTemp("", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	reg, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "daemon.sock")
	srv, err := local.Listen(local.Options{Path: socket, Registry: reg, Version: "conformance"})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	t.Cleanup(func() {
		srv.Close()
		reg.Close()
	})
	return &Env{Socket: socket, Registry: reg, Server: srv}
}

// Dial ouvre un client sur l'environnement.
func (e *Env) Dial(t testing.TB) *local.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := local.Dial(ctx, e.Socket, "conformance", "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// Run exécute la suite contre un adaptateur.
func Run(t *testing.T, launch Launcher, opts Options) {
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}
	if opts.Prompt == "" {
		opts.Prompt = "Réponds seulement : bonjour"
	}
	env := NewEnv(t)
	stop := launch(t, env.Socket)
	stopped := false
	defer func() {
		if !stopped {
			stop()
		}
	}()
	client := env.Dial(t)

	var info proto.SessionInfo
	t.Run("announce", func(t *testing.T) {
		info = waitSession(t, client, opts.Timeout)
		checkAnnounce(t, info)
	})
	if info.ID == "" {
		t.Fatal("aucune session annoncée")
	}

	sub, err := client.Subscribe(context.Background(), info.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	col := &collector{sub: sub}

	t.Run("prompt", func(t *testing.T) {
		cmd := fmt.Sprintf("conf-%d", time.Now().UnixNano())
		acks, err := client.Prompt(proto.Prompt{CommandID: cmd, SessionID: info.ID, Content: proto.TextContent(opts.Prompt)})
		if err != nil {
			t.Fatal(err)
		}
		checkAcks(t, acks, opts.Timeout, proto.AckAccepted)
		turn := col.untilTurnEnded(t, opts.Timeout)
		checkTurn(t, turn, opts.Prompt)

		// La même commande renvoyée n'est pas appliquée une seconde fois.
		acks, err = client.Prompt(proto.Prompt{CommandID: cmd, SessionID: info.ID, Content: proto.TextContent(opts.Prompt)})
		if err != nil {
			t.Fatal(err)
		}
		checkAcks(t, acks, opts.Timeout, proto.AckAccepted)
		if extra := col.drain(500 * time.Millisecond); hasKind(extra, proto.EventTurnStarted) {
			t.Error("une commande en double a produit un nouveau tour")
		}
	})

	t.Run("undeclared_capability", func(t *testing.T) {
		for _, c := range []struct{ cap, delivery string }{
			{proto.CapSteer, proto.DeliverySteer},
			{proto.CapFollowUp, proto.DeliveryFollowUp},
		} {
			if info.HasCapability(c.cap) {
				continue
			}
			acks, err := client.Prompt(proto.Prompt{CommandID: fmt.Sprintf("cap-%s-%d", c.cap, time.Now().UnixNano()), SessionID: info.ID, Content: proto.TextContent("x"), Delivery: c.delivery})
			if err != nil {
				t.Fatal(err)
			}
			checkRejected(t, acks, opts.Timeout, proto.CodeCapabilityMissing)
		}
	})

	t.Run("journal", func(t *testing.T) {
		checkJournal(t, col.all)
	})

	t.Run("disconnect", func(t *testing.T) {
		stop()
		stopped = true
		deadline := time.Now().Add(opts.Timeout)
		for {
			got, _ := env.Registry.Get(info.ID)
			if got.State == proto.StateUnavailable || got.State == proto.StateEnded {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("session toujours %s après l'arrêt de l'adaptateur", got.State)
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

func waitSession(t *testing.T, c *local.Client, timeout time.Duration) proto.SessionInfo {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		list, err := c.Sessions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range list {
			if s.State == proto.StateIdle || s.State == proto.StateRunning {
				return s
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("aucune session connectée après %s", timeout)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func checkAnnounce(t *testing.T, s proto.SessionInfo) {
	if s.Agent.Name == "" {
		t.Error("agent sans nom")
	}
	if s.Agent.Version == "" {
		t.Error("agent sans version")
	}
	if !filepath.IsAbs(s.Cwd) {
		t.Errorf("répertoire de travail non absolu : %q", s.Cwd)
	}
	if s.AgentSessionID == "" {
		t.Error("identifiant de session de l'agent absent")
	}
	for _, c := range s.Capabilities {
		if c == "" || strings.TrimSpace(c) != c {
			t.Errorf("capacité mal formée : %q", c)
		}
	}
}

func checkAcks(t *testing.T, acks <-chan proto.CommandAck, timeout time.Duration, final string) {
	t.Helper()
	var got []string
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case a, ok := <-acks:
			if !ok {
				if len(got) == 0 || got[len(got)-1] != final {
					t.Fatalf("accusés %v, état final attendu %s", got, final)
				}
				return
			}
			if a.Status == proto.AckRejected {
				t.Fatalf("commande rejetée : %s (%s)", a.Message, a.Code)
			}
			got = append(got, a.Status)
		case <-timer.C:
			t.Fatalf("accusés incomplets après %s : %v", timeout, got)
		}
	}
}

func checkRejected(t *testing.T, acks <-chan proto.CommandAck, timeout time.Duration, code string) {
	t.Helper()
	select {
	case a := <-acks:
		if a.Status != proto.AckRejected || a.Code != code {
			t.Fatalf("accusé %+v, rejet %s attendu", a, code)
		}
	case <-time.After(timeout):
		t.Fatal("aucun accusé")
	}
}

type collector struct {
	sub *local.ClientSubscription
	all []proto.Record
}

func (c *collector) untilTurnEnded(t *testing.T, timeout time.Duration) []proto.Record {
	t.Helper()
	start := len(c.all)
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	started := false
	for {
		select {
		case rec, ok := <-c.sub.Records():
			if !ok {
				t.Fatalf("abonnement coupé : %v", c.sub.Err())
			}
			c.all = append(c.all, rec)
			switch rec.Event.Kind {
			case proto.EventTurnStarted:
				started = true
			case proto.EventTurnEnded:
				if started {
					return c.all[start:]
				}
			}
		case <-timer.C:
			t.Fatalf("pas de fin de tour après %s", timeout)
		}
	}
}

func (c *collector) drain(d time.Duration) []proto.Record {
	start := len(c.all)
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case rec, ok := <-c.sub.Records():
			if !ok {
				return c.all[start:]
			}
			c.all = append(c.all, rec)
		case <-timer.C:
			return c.all[start:]
		}
	}
}

func hasKind(recs []proto.Record, kind string) bool {
	for _, r := range recs {
		if r.Event.Kind == kind {
			return true
		}
	}
	return false
}

// checkTurn contrôle un tour : bornes, message utilisateur, réponse.
func checkTurn(t *testing.T, recs []proto.Record, prompt string) {
	t.Helper()
	var turnID string
	userSeen, agentEnded, running := false, false, false
	for _, r := range recs {
		ev := r.Event
		switch ev.Kind {
		case proto.EventTurnStarted:
			turnID = ev.TurnID
		case proto.EventTurnEnded:
			if ev.TurnID != turnID {
				t.Errorf("fin du tour %q, début du tour %q", ev.TurnID, turnID)
			}
			if ev.StopReason == "" {
				t.Error("fin de tour sans motif")
			}
		case proto.EventStateChanged:
			if ev.State == proto.StateRunning {
				running = true
			}
		case proto.EventMessageStarted, proto.EventMessageEnded:
			if ev.Role == proto.RoleUser && strings.Contains(contentText(ev.Content), prompt) {
				userSeen = true
			}
			if ev.Kind == proto.EventMessageEnded && ev.Role == proto.RoleAgent {
				agentEnded = true
			}
		}
	}
	if !userSeen {
		t.Error("le message utilisateur de l'instruction n'apparaît pas")
	}
	if !agentEnded {
		t.Error("aucune réponse de l'agent terminée")
	}
	if !running {
		t.Error("la session n'est pas passée en cours pendant le tour")
	}
}

func contentText(cs []proto.Content) string {
	var b strings.Builder
	for _, c := range cs {
		if c.Type == proto.ContentText {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// checkJournal contrôle la cohérence de tout le journal reçu.
func checkJournal(t *testing.T, recs []proto.Record) {
	t.Helper()
	open := map[string]bool{}
	ended := map[string]bool{}
	tools := map[string]bool{}
	for i, r := range recs {
		if r.Seq != uint64(i+1) {
			t.Fatalf("numéro %d à la position %d : trou ou doublon", r.Seq, i)
		}
		ev := r.Event
		switch ev.Kind {
		case proto.EventMessageStarted:
			if ev.MessageID == "" {
				t.Error("message sans identifiant")
			}
			if ev.Role != proto.RoleUser && ev.Role != proto.RoleAgent {
				t.Errorf("rôle inconnu : %q", ev.Role)
			}
			open[ev.MessageID] = true
		case proto.EventMessageDelta:
			if !open[ev.MessageID] || ended[ev.MessageID] {
				t.Errorf("fragment hors d'un message ouvert : %q", ev.MessageID)
			}
		case proto.EventMessageEnded:
			if ended[ev.MessageID] {
				t.Errorf("message terminé deux fois : %q", ev.MessageID)
			}
			ended[ev.MessageID] = true
		case proto.EventToolCallStarted:
			if ev.ToolCall == nil || ev.ToolCall.ID == "" || ev.ToolCall.Name == "" {
				t.Error("appel d'outil sans identifiant ou sans nom")
				continue
			}
			tools[ev.ToolCall.ID] = true
		case proto.EventToolCallUpdated, proto.EventToolCallEnded:
			if ev.ToolCall == nil || !tools[ev.ToolCall.ID] {
				t.Error("suite d'un appel d'outil non commencé")
			}
		}
	}
}
