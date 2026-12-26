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
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/journal/journaltest"
	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/internal/store"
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
	// Relaunch, s'il est fourni, relance l'adaptateur sur la même
	// conversation de l'agent après son arrêt. La suite vérifie alors que
	// la nouvelle session reçoit l'historique (F12-05), si elle déclare la
	// capacité history.
	Relaunch Launcher
	// ApprovalPrompt est une instruction qui déclenche un appel d'outil
	// soumis à approbation. Sans elle, les scénarios d'approbation sont
	// sautés, même si la session déclare la capacité.
	ApprovalPrompt string
	// ExpiryPrompt déclenche une demande qui expire sans réponse. Sans elle,
	// le scénario d'expiration est sauté.
	ExpiryPrompt string
	// QuestionPrompt fait poser une ou plusieurs questions par l'agent. Sans
	// elle, les scénarios de questionnaires sont sautés.
	QuestionPrompt string
	// LocalPrompt ouvre un dialogue de l'interface locale, qui se ferme seul
	// avant la fin du tour. Sans elle, le scénario est sauté.
	LocalPrompt string
	// CancelPrompt donne un tour assez long pour être interrompu. Sans
	// elle, le scénario d'interruption est sauté.
	CancelPrompt string
	// Repeat est le nombre de tours du scénario de décisions concurrentes.
	// Par défaut 1.
	Repeat int
	// ReadPrompt accompagne un fichier joint et demande à l'agent de le
	// lire : sa réponse doit en citer le contenu. Sans elle, seul le dépôt
	// du fichier est vérifié.
	ReadPrompt string
	// OfferPrompt demande à l'agent d'offrir un fichier aux clients ; %s y
	// est remplacé par le nom du fichier, relatif au répertoire de travail.
	// Sans elle, le scénario d'offre est sauté.
	OfferPrompt string
}

// MaxFileSize est la taille maximale d'un fichier dans l'environnement de
// la suite : assez pour un vrai fichier, assez peu pour tester le refus.
const MaxFileSize = 1 << 20

// Env est l'environnement monté par la suite : un démon complet, avec son
// stockage persistant, sur un socket et un fichier d'état temporaires.
type Env struct {
	Socket string
	State  string
	// Options règle le registre à chaque démarrage ; son Store est
	// remplacé par le fichier d'état.
	Options session.Options
	// FileOptions règle le stockage des fichiers à chaque démarrage ; son
	// répertoire est remplacé par celui de l'environnement.
	FileOptions files.Options
	Registry    *session.Registry
	Server      *local.Server
	Files       *files.Store
	store       *store.Bolt

	mu      sync.Mutex
	refused map[string][]error // par type de message
}

// Refused rend les refus du démon pour un type de message d'adaptateur
// ("event", "history"...), depuis la création de l'environnement.
func (e *Env) Refused(messageType string) []error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]error(nil), e.refused[messageType]...)
}

func (e *Env) onRefused(_, messageType string, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.refused == nil {
		e.refused = map[string][]error{}
	}
	e.refused[messageType] = append(e.refused[messageType], err)
}

// NewEnv monte un démon sur un socket temporaire, fermé à la fin du test.
func NewEnv(t testing.TB) *Env {
	t.Helper()
	return NewEnvWith(t, session.Options{})
}

// NewEnvWith fait comme NewEnv avec des options de registre.
func NewEnvWith(t testing.TB, opts session.Options) *Env {
	t.Helper()
	// Un chemin de socket est borné à une centaine d'octets : répertoire court.
	dir, err := os.MkdirTemp("", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	e := &Env{Socket: filepath.Join(dir, "daemon.sock"), State: filepath.Join(dir, "state.db"), Options: opts, FileOptions: files.Options{MaxSize: MaxFileSize}}
	e.Start(t)
	t.Cleanup(e.Stop)
	return e
}

// Start relance le démon arrêté par Stop.
func (e *Env) Start(t testing.TB) {
	t.Helper()
	st, err := store.Open(e.State)
	if err != nil {
		t.Fatal(err)
	}
	fopts := e.FileOptions
	fopts.Dir = filepath.Join(filepath.Dir(e.State), "files")
	fst, err := files.Open(fopts)
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	opts := e.Options
	opts.Store = st
	opts.Files = fst
	reg, err := session.New(opts)
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	srv, err := local.Listen(local.Options{Path: e.Socket, Registry: reg, Files: fst, Version: "conformance", OnRefused: e.onRefused})
	if err != nil {
		reg.Close()
		st.Close()
		t.Fatal(err)
	}
	go srv.Serve()
	e.store, e.Registry, e.Server, e.Files = st, reg, srv, fst
}

// Stop arrête le démon, comme un arrêt brutal : les connexions tombent.
func (e *Env) Stop() {
	if e.Server == nil {
		return
	}
	e.Server.Close()
	e.Registry.Close()
	e.store.Close()
	e.Server = nil
}

// Restart arrête le démon et le relance sur le même socket et le même
// fichier d'état, comme un redémarrage du démon.
func (e *Env) Restart(t testing.TB) {
	t.Helper()
	e.Stop()
	e.Start(t)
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
	top := t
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
		if !info.HasCapability(proto.CapApprovals) {
			acks, err := client.Reply(proto.ApprovalReply{CommandID: newCommandID("cap-approvals"), SessionID: info.ID, ApprovalID: "ap-x", Decision: proto.DecisionAccept})
			if err != nil {
				t.Fatal(err)
			}
			checkRejected(t, acks, opts.Timeout, proto.CodeCapabilityMissing)
		}
		if !info.HasCapability(proto.CapQuestions) {
			acks, err := client.AnswerQuestions(proto.QuestionReply{CommandID: newCommandID("cap-questions"), SessionID: info.ID, QuestionnaireID: "q-x", Decline: true})
			if err != nil {
				t.Fatal(err)
			}
			checkRejected(t, acks, opts.Timeout, proto.CodeCapabilityMissing)
		}
		if !info.HasCapability(proto.CapModels) {
			var re *local.RemoteError
			if _, err := client.Models(context.Background(), proto.ListModels{SessionID: info.ID}); !errors.As(err, &re) || re.Code != proto.CodeCapabilityMissing {
				t.Errorf("liste de modèles sans la capacité : %v", err)
			}
		}
		if !info.HasCapability(proto.CapTitle) {
			acks, err := client.SetTitle(proto.SetTitle{CommandID: newCommandID("cap-title"), SessionID: info.ID, Title: "x"})
			if err != nil {
				t.Fatal(err)
			}
			checkRejected(t, acks, opts.Timeout, proto.CodeCapabilityMissing)
		}
		if !info.HasCapability(proto.CapCancel) {
			acks, err := client.Cancel(proto.Cancel{CommandID: newCommandID("cap-cancel"), SessionID: info.ID, TurnID: "t-x"})
			if err != nil {
				t.Fatal(err)
			}
			checkRejected(t, acks, opts.Timeout, proto.CodeCapabilityMissing)
		}
	})

	runApprovals(t, &scenario{env: env, client: client, col: col, info: info, opts: opts})
	if opts.LocalPrompt != "" {
		t.Run("local_prompt", func(t *testing.T) {
			localPrompt(t, &scenario{env: env, client: client, col: col, info: info, opts: opts})
		})
	}
	if info.HasCapability(proto.CapModels) {
		t.Run("models", (&scenario{env: env, client: client, col: col, info: info, opts: opts}).changeModel)
	}
	if info.HasCapability(proto.CapTitle) {
		t.Run("title", (&scenario{env: env, client: client, col: col, info: info, opts: opts}).changeTitle)
	}
	runQuestions(t, &scenario{env: env, client: client, col: col, info: info, opts: opts})
	runFiles(t, &scenario{env: env, client: client, col: col, info: info, opts: opts})

	t.Run("journal", func(t *testing.T) {
		checkJournal(t, col.all)
		checkKeys(t, col.all)
	})

	// Le démon redémarre : l'adaptateur retrouve sa session et son journal,
	// sans doublon, et la session se pilote comme avant (F05-10, F12-04).
	t.Run("daemon_restart", func(t *testing.T) {
		col.drain(200 * time.Millisecond)
		before := col.all
		env.Restart(top)
		// Le client sert aux étapes suivantes : il vit avec le test entier.
		client = env.Dial(top)
		got, ok := env.Registry.Get(info.ID)
		if !ok {
			t.Fatal("session perdue au redémarrage")
		}
		if got.LastSeq < before[len(before)-1].Seq {
			t.Fatalf("journal raccourci : %d < %d", got.LastSeq, before[len(before)-1].Seq)
		}
		again := waitState(t, env.Registry, info.ID, opts.Timeout, proto.StateIdle, proto.StateRunning)
		if again.ID != info.ID {
			t.Fatalf("nouvelle session %s au lieu de %s", again.ID, info.ID)
		}
		sub, err := client.Subscribe(context.Background(), info.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		col = &collector{sub: sub}
		cmd := fmt.Sprintf("conf-restart-%d", time.Now().UnixNano())
		acks, err := client.Prompt(proto.Prompt{CommandID: cmd, SessionID: info.ID, Content: proto.TextContent(opts.Prompt)})
		if err != nil {
			t.Fatal(err)
		}
		checkAcks(t, acks, opts.Timeout, proto.AckAccepted)
		col.untilTurnEnded(t, opts.Timeout)
		col.drain(300 * time.Millisecond)
		if err := journaltest.Same(before, col.all); err != nil {
			t.Fatalf("journal modifié au redémarrage : %v", err)
		}
		checkJournal(t, col.all)
		checkKeys(t, col.all)
	})

	if info.HasCapability(proto.CapApprovals) && opts.ApprovalPrompt != "" {
		t.Run("approval_daemon_restart", func(t *testing.T) {
			s := &scenario{env: env, client: client, col: col, info: info, opts: opts}
			approvalAfterRestart(t, top, s)
			client, col = s.client, s.col
		})
	}

	if info.HasCapability(proto.CapQuestions) && opts.QuestionPrompt != "" {
		t.Run("question_daemon_restart", func(t *testing.T) {
			s := &scenario{env: env, client: client, col: col, info: info, opts: opts}
			questionAfterRestart(t, top, s)
			client, col = s.client, s.col
		})
	}

	t.Run("disconnect", func(t *testing.T) {
		stop()
		stopped = true
		waitState(t, env.Registry, info.ID, opts.Timeout, proto.StateUnavailable, proto.StateEnded)
	})

	if opts.Relaunch == nil || !info.HasCapability(proto.CapHistory) {
		return
	}
	// L'adaptateur relancé sur la même conversation transmet l'historique :
	// une nouvelle session le reçoit (F12-05), une session retrouvée ne le
	// reçoit pas deux fois (F12-06).
	t.Run("history", func(t *testing.T) {
		stopAgain := opts.Relaunch(t, env.Socket)
		defer stopAgain()
		var next proto.SessionInfo
		deadline := time.Now().Add(opts.Timeout)
		for next.ID == "" {
			for _, s := range env.Registry.List() {
				if s.State == proto.StateIdle || s.State == proto.StateRunning {
					next = s
				}
			}
			if time.Now().After(deadline) {
				t.Fatal("aucune session connectée après la relance")
			}
			time.Sleep(50 * time.Millisecond)
		}
		sub, err := client.Subscribe(context.Background(), next.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		hc := &collector{sub: sub}
		for deadline := time.Now().Add(opts.Timeout); time.Now().Before(deadline) && !hasPrompt(hc.all, opts.Prompt); {
			hc.drain(300 * time.Millisecond)
		}
		// L'historique éventuel finit d'arriver.
		hc.drain(500 * time.Millisecond)
		if !hasPrompt(hc.all, opts.Prompt) {
			t.Fatalf("l'instruction de la conversation reprise n'est pas dans le journal de %s", next.ID)
		}
		if next.ID != info.ID {
			// Nouvelle session : tout vient de l'historique, sans tour.
			for _, r := range hc.all {
				if r.Event.Kind == proto.EventTurnStarted {
					t.Error("l'historique contient un début de tour")
				}
			}
		}
		if next.ID == info.ID {
			// La même session, par une autre instance de l'adaptateur : ses
			// nouveaux identifiants ne reprennent pas les anciens.
			acks, err := client.Prompt(proto.Prompt{CommandID: newCommandID("relaunch"), SessionID: next.ID, Content: proto.TextContent(opts.Prompt)})
			if err != nil {
				t.Fatal(err)
			}
			checkAcks(t, acks, opts.Timeout, proto.AckAccepted)
			hc.untilTurnEnded(t, opts.Timeout)
		}
		checkJournal(t, hc.all)
		checkKeys(t, hc.all)
		// Chaque événement d'historique porte une clé : le démon refuse
		// les autres, que le renvoi à chaque raccordement dupliquerait
		// (F12-06).
		for _, err := range env.Refused("history") {
			t.Errorf("historique refusé par le démon : %v", err)
		}
	})
}

// waitState attend que la session passe dans l'un des états donnés.
func waitState(t *testing.T, reg *session.Registry, id string, timeout time.Duration, states ...string) proto.SessionInfo {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		got, _ := reg.Get(id)
		for _, s := range states {
			if got.State == s {
				return got
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s toujours %s, attendu %v", id, got.State, states)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// hasPrompt indique un message utilisateur de l'historique, avec une clé,
// qui contient l'instruction.
func hasPrompt(recs []proto.Record, prompt string) bool {
	for _, r := range recs {
		ev := r.Event
		if ev.Role == proto.RoleUser && ev.Key != "" && strings.Contains(contentText(ev.Content), prompt) {
			return true
		}
	}
	return false
}

// checkIDs vérifie qu'un identifiant de tour, de message, d'appel d'outil, de
// questionnaire ou d'approbation ne sert qu'une fois dans la session : un client les prendrait
// pour la même entrée.
func checkIDs(t *testing.T, recs []proto.Record) {
	t.Helper()
	seen := map[string]uint64{}
	for _, r := range recs {
		ev, id := r.Event, ""
		switch {
		case ev.Kind == proto.EventTurnStarted:
			id = ev.TurnID
		case ev.Kind == proto.EventMessageStarted:
			id = ev.MessageID
		case ev.Kind == proto.EventToolCallStarted && ev.ToolCall != nil:
			id = ev.ToolCall.ID
		case ev.Kind == proto.EventQuestionAsked && ev.Questionnaire != nil:
			id = ev.Questionnaire.ID
		case ev.Kind == proto.EventApprovalRequested && ev.Approval != nil:
			id = ev.Approval.ID
		}
		if id == "" {
			continue
		}
		key := ev.Kind + " " + id
		if first, dup := seen[key]; dup {
			t.Errorf("identifiant réutilisé dans la session : %s, aux événements %d et %d", key, first, r.Seq)
		}
		seen[key] = r.Seq
	}
}

// checkKeys vérifie qu'aucun couple (type, clé) n'apparaît deux fois : ni un
// renvoi après reconnexion ni un historique ne dupliquent une entrée.
func checkKeys(t *testing.T, recs []proto.Record) {
	t.Helper()
	seen := map[string]uint64{}
	for _, r := range recs {
		if r.Event.Key == "" || r.Event.Kind == proto.EventMessageDelta || r.Event.Kind == proto.EventToolCallUpdated {
			continue
		}
		k := r.Event.Kind + "/" + r.Event.Key
		if prev, dup := seen[k]; dup {
			t.Errorf("entrée %s en double : événements %d et %d", k, prev, r.Seq)
		}
		seen[k] = r.Seq
	}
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
	checkIDs(t, recs)
	if err := journaltest.Holes(recs, 0); err != nil {
		t.Fatal(err)
	}
	open := map[string]bool{}
	ended := map[string]bool{}
	tools := map[string]bool{}
	requested := map[string]bool{}
	resolved := map[string]bool{}
	for _, r := range recs {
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
		case proto.EventApprovalRequested:
			if ev.Approval == nil || requested[ev.Approval.ID] {
				t.Errorf("demande d'approbation vide ou en double : %+v", ev.Approval)
				continue
			}
			requested[ev.Approval.ID] = true
		case proto.EventApprovalResolved:
			if ev.Approval == nil || ev.Approval.Resolution == nil {
				t.Error("issue d'approbation vide")
				continue
			}
			// RG-013 : une seule issue par demande, après la demande.
			if !requested[ev.Approval.ID] || resolved[ev.Approval.ID] {
				t.Errorf("issue de %s sans demande ou en double", ev.Approval.ID)
			}
			resolved[ev.Approval.ID] = true
		}
	}
}
