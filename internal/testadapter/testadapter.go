// Package testadapter est un adaptateur d'agent de test. Il parle le contrat
// local comme un vrai adaptateur, mais joue un agent scénarisé : chaque
// instruction donne un tour où l'agent répond en écho, par fragments.
//
// Il sert aux tests du démon et de la suite de conformance, et prouve que le
// contrat local se suffit : aucun agent réel n'est nécessaire.
//
// Le scénario réagit à quelques mots de l'instruction :
//
//   - "reject" en tête : l'instruction est rejetée par l'agent ;
//   - "tool" : le tour contient un appel d'outil ;
//   - "fail" : le tour se termine en erreur ;
//   - "unknown" : le tour contient un événement d'un type inconnu ;
//   - "slow" : les fragments arrivent lentement, pour tester la réorientation
//     et l'interruption ;
//   - "approve" : le tour contient un appel d'outil soumis à approbation,
//     ajoutée par la politique de l'adaptateur ; "agent-approval" : la
//     demande vient du mécanisme de l'agent ;
//   - "expire" : la demande expire vite (Config.ApprovalTimeout, ou 300 ms) ;
//   - "ask" : l'agent pose deux questions et attend une réponse ; avec
//     "ask local", l'interface locale simulée répond après quelques pas ;
//   - "tasks" : l'agent publie une liste de tâches ;
//   - "local-prompt" : un dialogue de l'interface locale, que Teskatl ne
//     tranche pas, reste ouvert quelques pas ;
//   - "local-accept", "local-deny" : l'interface locale simulée décide
//     après quelques pas.
//
// Une demande d'approbation est arbitrée ici, comme dans un vrai
// adaptateur : la première issue l'emporte, qu'elle vienne d'un client, de
// l'interface locale simulée (DecideLocally), de l'échéance ou de
// l'interruption du tour. L'appel d'outil s'annonce « en attente », puis
// passe « en cours » ou « refusé ». Une interruption (cancel) vise un tour :
// l'adaptateur la rejette si ce tour est fini.
//
// Comme un vrai adaptateur, il numérote ses messages dans un flux (Serve),
// garde les derniers envoyés et renvoie à la reconnexion ce que le démon
// n'a pas journalisé (ERR-01). Il peut jouer un historique à l'ouverture
// (Config.History), renvoyé à chaque connexion : le démon le dédoublonne
// par clé.
package testadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// Name est le nom d'agent par défaut de l'adaptateur de test.
const Name = "test-agent"

// Config règle l'adaptateur.
type Config struct {
	Socket         string
	Agent          proto.Agent
	Capabilities   []string
	Cwd            string
	AgentSessionID string
	// Versions du contrat annoncées. Par défaut, celles de proto.
	Versions []int
	Link     *proto.Link
	// Step est le délai entre deux fragments. Par défaut 5 ms.
	Step time.Duration
	// History est l'historique antérieur au raccordement, envoyé à
	// l'ouverture. Chaque événement devrait porter une clé (Event.Key).
	History []proto.Event
	// Stream nomme le flux de messages numérotés. Serve en tire un au
	// hasard s'il est vide ; Connect n'en a pas sans lui.
	Stream string
	// Buffer est le nombre de messages numérotés gardés pour un renvoi.
	// Par défaut 5000.
	Buffer int
	// ByeOnStop : à l'arrêt de Serve, l'adaptateur annonce son départ
	// (fermeture de l'agent) au lieu de disparaître.
	ByeOnStop bool
	// ApprovalTimeout est l'échéance des demandes d'approbation ; 0 : sans
	// échéance, sauf pour le mot "expire".
	ApprovalTimeout time.Duration
	// Transcript est un fichier où l'agent garde sa conversation, comme un
	// agent réel garde ses sessions : chaque tour fini y est ajouté, et
	// une nouvelle instance le rejoue en historique à l'ouverture.
	Transcript string
	// MaxOffer borne la taille d'un fichier que l'agent offre ; par défaut
	// DefaultMaxOffer.
	MaxOffer int64
	Logger   *slog.Logger
}

func (c *Config) defaults() {
	if c.Agent.Name == "" {
		c.Agent = proto.Agent{Name: Name, Version: "0.1.0"}
	}
	if c.Capabilities == nil {
		c.Capabilities = []string{
			proto.CapStreaming, proto.CapSteer, proto.CapFollowUp,
			proto.CapToolDetails, proto.CapSessionLinks,
			proto.CapApprovals, proto.CapQuestions, proto.CapCancel,
			proto.CapModels, proto.CapReasoning, proto.CapTitle,
			proto.CapFileUpload, proto.CapFileOffer,
		}
		if c.Transcript != "" || len(c.History) > 0 {
			c.Capabilities = append(c.Capabilities, proto.CapHistory)
		}
	}
	if c.Versions == nil {
		c.Versions = proto.SupportedVersions
	}
	if c.AgentSessionID == "" {
		c.AgentSessionID = fmt.Sprintf("test-%d", time.Now().UnixNano())
	}
	if c.Cwd == "" {
		c.Cwd = "/tmp"
	}
	if c.Step <= 0 {
		c.Step = 5 * time.Millisecond
	}
	if c.Buffer <= 0 {
		c.Buffer = 5000
	}
	if c.Logger == nil {
		c.Logger = slog.New(slog.DiscardHandler)
	}
}

// RefusedError signale un refus du démon à l'annonce.
type RefusedError struct{ proto.Refused }

func (e *RefusedError) Error() string { return fmt.Sprintf("refusé : %s (%s)", e.Message, e.Code) }

// Adapter est une connexion de l'adaptateur de test au démon.
type Adapter struct {
	cfg       Config
	nc        net.Conn
	w         *proto.Writer
	r         *proto.Reader
	SessionID string
	Resumed   bool
	Version   int
	// Received est le dernier numéro du flux que le démon avait journalisé.
	Received uint64

	mu    sync.Mutex
	queue []*proto.Prompt
	state *sessionState
	// hookBeforeIdle est appelé à la fin de chaque tour, avant la décision
	// de s'arrêter, pour les tests.
	hookBeforeIdle func(*Adapter)
}

// sessionState survit aux reconnexions d'un même adaptateur (Serve).
type sessionState struct {
	mu    sync.Mutex
	busy  bool
	turnN int
	msgN  int
	// turnID est le tour en cours, cancel l'interrompt.
	turnID string
	cancel context.CancelFunc
	// approvals sont les demandes en attente ; resolved, les issues.
	approvals map[string]*pendingApproval
	resolved  map[string]proto.Resolution
	approvalN int
	// model et level sont le modèle courant et son niveau de raisonnement.
	model, level string
	// questions sont les questionnaires ouverts, closedQuestions les clos.
	questions       map[string]*pendingQuestion
	closedQuestions map[string]bool
	tasks           *proto.TaskList
	// localPrompt est le dialogue local ouvert.
	localPrompt *proto.LocalPrompt
	// offers attendent le résultat d'une offre de fichier ; placed garde
	// les pièces jointes déposées, par commande, jusqu'à leur tour.
	offers map[string]chan proto.FileOfferResult
	placed map[string][]placed

	// out sérialise les envois : numérotation, réserve, écriture.
	out    sync.Mutex
	stream string
	seq    uint64
	// sent garde les derniers messages numérotés, pour un renvoi.
	sent    []numbered
	max     int
	current *proto.Writer
	// keyPrefix rend uniques les identifiants et les clés de cette instance :
	// une autre peut reprendre la même session.
	keyPrefix string
	// history est l'historique d'un adaptateur sans flux numéroté.
	history []proto.Event
}

type numbered struct {
	seq uint64
	msg proto.Message
}

func newState(cfg Config) *sessionState {
	st := &sessionState{
		stream: cfg.Stream, max: cfg.Buffer, keyPrefix: fmt.Sprintf("k%d-", time.Now().UnixNano()),
		model: models[0].ID, level: "low",
		questions: map[string]*pendingQuestion{}, closedQuestions: map[string]bool{},
		approvals: map[string]*pendingApproval{}, resolved: map[string]proto.Resolution{},
		offers: map[string]chan proto.FileOfferResult{}, placed: map[string][]placed{},
	}
	if cfg.Transcript != "" {
		loaded, err := readTranscript(cfg.Transcript)
		if err != nil {
			cfg.Logger.Warn("transcription illisible", "err", err)
		}
		cfg.History = append(append([]proto.Event(nil), cfg.History...), loaded...)
	}
	if len(cfg.History) > 0 {
		if st.stream == "" {
			// Sans flux, l'historique part à chaque connexion.
			st.history = cfg.History
		} else {
			// L'historique ouvre le flux : il part en tête à chaque
			// connexion qui ne l'a pas encore journalisé.
			st.number(func(seq uint64) proto.Message { return &proto.History{Seq: seq, Events: cfg.History} })
		}
	}
	return st
}

// number numérote un message et le garde en réserve, sous st.out.
func (st *sessionState) number(build func(seq uint64) proto.Message) proto.Message {
	if st.stream == "" {
		return build(0)
	}
	st.seq++
	m := build(st.seq)
	st.sent = append(st.sent, numbered{st.seq, m})
	if len(st.sent) > st.max {
		st.sent = st.sent[len(st.sent)-st.max:]
	}
	return m
}

// send numérote et écrit un message sur la connexion courante. Un échec
// laisse le message en réserve.
func (st *sessionState) send(build func(seq uint64) proto.Message) error {
	st.out.Lock()
	defer st.out.Unlock()
	m := st.number(build)
	if st.current == nil {
		return errors.New("pas de connexion")
	}
	return st.current.Write(m)
}

// resume adopte une nouvelle connexion et renvoie ce que le démon n'a pas
// journalisé, après une lacune s'il manque des messages à la réserve.
func (st *sessionState) resume(w *proto.Writer, received uint64) error {
	st.out.Lock()
	defer st.out.Unlock()
	st.current = w
	if st.stream == "" {
		if len(st.history) > 0 {
			return w.Write(&proto.History{Events: st.history})
		}
		return nil
	}
	if received > st.seq {
		received = st.seq
	}
	oldest := st.seq + 1
	if len(st.sent) > 0 {
		oldest = st.sent[0].seq
	}
	if oldest > received+1 {
		// La lacune prend le dernier numéro perdu : renvoyée, elle n'est
		// journalisée qu'une fois.
		gap := &proto.EventMsg{Seq: oldest - 1, Event: proto.Event{Kind: proto.EventHistoryGap, Missing: int(oldest - 1 - received)}}
		if err := w.Write(gap); err != nil {
			return err
		}
	}
	for _, n := range st.sent {
		if n.seq <= received {
			continue
		}
		if err := w.Write(n.msg); err != nil {
			return err
		}
	}
	// Ce que le démon a journalisé n'a plus à être gardé.
	i := 0
	for i < len(st.sent) && st.sent[i].seq <= received {
		i++
	}
	st.sent = st.sent[i:]
	return nil
}

// Connect ouvre la connexion et annonce la session.
func Connect(ctx context.Context, cfg Config) (*Adapter, error) {
	cfg.defaults()
	return connect(ctx, cfg, newState(cfg), "", "")
}

func connect(ctx context.Context, cfg Config, st *sessionState, state, turnID string) (*Adapter, error) {
	var d net.Dialer
	nc, err := d.DialContext(ctx, "unix", cfg.Socket)
	if err != nil {
		return nil, err
	}
	a := &Adapter{cfg: cfg, nc: nc, w: proto.NewWriter(nc), r: proto.NewReader(nc), state: st}
	_ = nc.SetDeadline(time.Now().Add(10 * time.Second))
	st.mu.Lock()
	localPrompt, questions, tasks := st.localPrompt, st.openQuestions(), st.tasks
	model, reasoning, caps := st.model, st.reasoning(), st.caps(cfg.Capabilities)
	st.mu.Unlock()
	err = a.w.Write(&proto.Hello{
		LocalPrompt: localPrompt, Questions: questions, Tasks: tasks,
		Versions: cfg.Versions, Agent: cfg.Agent, Capabilities: caps, Reasoning: reasoning,
		Cwd: cfg.Cwd, AgentSessionID: cfg.AgentSessionID, Link: cfg.Link, State: state, TurnID: turnID,
		Model: model, Stream: st.stream,
		Extra: proto.Extra{cfg.Agent.Name: json.RawMessage(`{"scripted":true}`)},
	})
	if err != nil {
		nc.Close()
		return nil, err
	}
	m, err := a.r.Read()
	if err != nil {
		nc.Close()
		return nil, err
	}
	_ = nc.SetDeadline(time.Time{})
	switch m := m.(type) {
	case *proto.Welcome:
		a.SessionID, a.Resumed, a.Version, a.Received = m.SessionID, m.Resumed, m.Version, m.Received
		if err := st.resume(a.w, m.Received); err != nil {
			nc.Close()
			return nil, err
		}
		return a, nil
	case *proto.Refused:
		nc.Close()
		return nil, &RefusedError{*m}
	default:
		nc.Close()
		return nil, fmt.Errorf("réponse inattendue : %s", m.MessageType())
	}
}

// Close coupe la connexion sans prévenir, comme un adaptateur qui meurt.
func (a *Adapter) Close() error { return a.nc.Close() }

// Bye annonce le départ, puis ferme la connexion.
func (a *Adapter) Bye(reason string) error {
	err := a.w.Write(&proto.Bye{Reason: reason})
	a.nc.Close()
	return err
}

// Emit envoie un événement, numéroté dans le flux s'il y en a un.
func (a *Adapter) Emit(ev proto.Event) error {
	return a.state.send(func(seq uint64) proto.Message { return &proto.EventMsg{Seq: seq, Event: ev} })
}

// Run traite les instructions jusqu'à la fermeture de la connexion.
func (a *Adapter) Run(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() {
		if a.cfg.ByeOnStop {
			_ = a.w.Write(&proto.Bye{Reason: proto.EndClosed})
		}
		a.nc.Close()
	})
	defer stop()
	for {
		m, err := a.r.Read()
		if err != nil {
			if errors.Is(err, proto.ErrMalformed) {
				continue
			}
			return err
		}
		switch m := m.(type) {
		case *proto.Prompt:
			a.onPrompt(m)
		case *proto.ApprovalReply:
			a.onReply(m)
		case *proto.Cancel:
			a.onCancel(m)
		case *proto.ListModels:
			a.onListModels(m)
		case *proto.SetModel:
			a.onSetModel(m)
		case *proto.SetReasoning:
			a.onSetReasoning(m)
		case *proto.SetTitle:
			a.onSetTitle(m)
		case *proto.QuestionReply:
			a.onQuestionReply(m)
		case *proto.FileOfferResult:
			a.onOfferResult(m)
		case *proto.Error:
			a.cfg.Logger.Warn("erreur du démon", "code", m.Code, "message", m.Message)
		default:
			// Un type inconnu est ignoré.
		}
	}
}

func promptText(p *proto.Prompt) string {
	var parts []string
	for _, c := range p.Content {
		if c.Type == proto.ContentText {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func (a *Adapter) onPrompt(p *proto.Prompt) {
	text := promptText(p)
	if strings.HasPrefix(text, "reject") {
		_ = a.w.Write(&proto.CommandAck{CommandID: p.CommandID, Status: proto.AckRejected, Code: proto.CodeAgentRejected, Message: "refus scénarisé"})
		return
	}
	// Les pièces jointes sont déposées avant tout : l'instruction n'est
	// remise qu'avec des fichiers complets et vérifiés (F14-11).
	got, err := a.placeFiles(p)
	if err != nil {
		_ = a.w.Write(&proto.CommandAck{CommandID: p.CommandID, Status: proto.AckRejected, Code: proto.CodeAgentRejected, Message: err.Error()})
		return
	}
	if len(got) > 0 {
		// Le message de l'utilisateur cite les fichiers déposés, pas le
		// stockage du démon.
		content := append([]proto.Content(nil), p.Content...)
		j := 0
		for i, c := range content {
			if c.Type == proto.ContentFile && c.File != nil {
				info := got[j].info
				content[i] = proto.Content{Type: proto.ContentFile, File: &info}
				j++
			}
		}
		p.Content = content
		a.state.mu.Lock()
		a.state.placed[p.CommandID] = got
		a.state.mu.Unlock()
	}
	_ = a.w.Write(&proto.CommandAck{CommandID: p.CommandID, Status: proto.AckAccepted})
	st := a.state
	st.mu.Lock()
	if st.busy {
		// Pendant un tour, l'instruction attend la fin du tour, quel que
		// soit son mode : l'agent scénarisé n'en fait pas plus.
		a.mu.Lock()
		a.queue = append(a.queue, p)
		a.mu.Unlock()
		st.mu.Unlock()
		return
	}
	st.busy = true
	st.mu.Unlock()
	go a.play(p)
}

func (a *Adapter) next(prefix string, n *int) string {
	*n++
	return prefix + strconv.Itoa(*n)
}

// play joue un tour, puis les instructions mises en attente. La décision de
// s'arrêter est prise sous les deux verrous, dans le même ordre que
// onPrompt (état puis file) : une instruction ne peut pas arriver entre le
// constat d'une file vide et le retour à l'inactivité.
func (a *Adapter) play(p *proto.Prompt) {
	for {
		a.turn(p)
		if a.hookBeforeIdle != nil {
			a.hookBeforeIdle(a)
		}
		a.state.mu.Lock()
		a.mu.Lock()
		if len(a.queue) == 0 {
			a.state.busy = false
			a.mu.Unlock()
			a.state.mu.Unlock()
			return
		}
		p = a.queue[0]
		a.queue = a.queue[1:]
		a.mu.Unlock()
		a.state.mu.Unlock()
	}
}

func (a *Adapter) turn(p *proto.Prompt) {
	st := a.state
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st.mu.Lock()
	turnID := a.next(st.keyPrefix+"t", &st.turnN)
	userID := a.next(st.keyPrefix+"m", &st.msgN)
	agentID := a.next(st.keyPrefix+"m", &st.msgN)
	st.turnID, st.cancel = turnID, cancel
	got := st.placed[p.CommandID]
	delete(st.placed, p.CommandID)
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		st.turnID, st.cancel = "", nil
		st.mu.Unlock()
	}()
	text := promptText(p)
	step := a.cfg.Step
	if strings.Contains(text, "slow") {
		step *= 20
	}
	// sleep attend un pas ; faux si le tour est interrompu.
	sleep := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	// Un flux numéroté garde ce qui n'a pas pu partir : l'agent continue
	// sans le démon (ERR-01). Sans flux, le tour s'arrête à la coupure.
	numbered := st.stream != ""
	emit := func(ev proto.Event) bool {
		ev.TurnID = turnID
		return a.Emit(ev) == nil || numbered
	}
	userKey, agentKey := userID, agentID
	var entries []proto.Event
	defer func() { a.record(entries) }()
	origin := &proto.Origin{Kind: proto.OriginClient, CommandID: p.CommandID}
	if p.Origin != nil {
		// Le message garde le nom du client qui l'a envoyé.
		origin.Client = p.Origin.Client
	}
	userStart := proto.Event{Kind: proto.EventMessageStarted, MessageID: userID, Role: proto.RoleUser, Content: p.Content, Origin: origin, Key: userKey}
	userEnd := proto.Event{Kind: proto.EventMessageEnded, MessageID: userID, Role: proto.RoleUser, Content: p.Content, Status: proto.MessageComplete, Origin: origin, Key: userKey}
	if !emit(proto.Event{Kind: proto.EventTurnStarted}) || !emit(userStart) || !emit(userEnd) {
		return
	}
	entries = append(entries, userStart, userEnd)
	agentStart := proto.Event{Kind: proto.EventMessageStarted, MessageID: agentID, Role: proto.RoleAgent, Key: agentKey}
	agentOpen := false
	// interrupted clôt un tour interrompu : message ouvert annulé, fin du
	// tour au motif cancelled.
	interrupted := func() {
		if agentOpen {
			emit(proto.Event{Kind: proto.EventMessageEnded, MessageID: agentID, Role: proto.RoleAgent, Status: proto.MessageCancelled, Key: agentKey})
		}
		emit(proto.Event{Kind: proto.EventTurnEnded, StopReason: proto.StopCancelled})
	}
	if strings.Contains(text, "approve") || strings.Contains(text, "agent-approval") {
		if !a.approvalStep(ctx, turnID, text, step, emit) {
			interrupted()
			return
		}
	}
	if strings.Contains(text, "ask") && !a.questionStep(ctx, turnID, text, step) {
		interrupted()
		return
	}
	if strings.Contains(text, "tasks") {
		list := &proto.TaskList{Items: []proto.Task{{ID: "1", Title: "Lire", Status: proto.TaskCompleted}, {ID: "2", Title: "Écrire", Status: proto.TaskInProgress, Activity: "écrit", DependsOn: []string{"1"}}}}
		st.mu.Lock()
		st.tasks = list
		st.mu.Unlock()
		emit(proto.Event{Kind: proto.EventTasksUpdated, Tasks: list})
	}
	if strings.Contains(text, "local-prompt") {
		p := &proto.LocalPrompt{Kind: proto.PromptConfirm, Title: "Continuer ?"}
		a.setLocalPrompt(p)
		emit(proto.Event{Kind: proto.EventLocalPromptOpened, LocalPrompt: p})
		// Assez long pour qu'un test le voie ouvert, même sur une machine
		// chargée.
		ok := sleep(max(4*step, time.Second))
		a.setLocalPrompt(nil)
		emit(proto.Event{Kind: proto.EventLocalPromptClosed})
		if !ok {
			interrupted()
			return
		}
	}
	if strings.Contains(text, "tool") {
		args, _ := json.Marshal(map[string]string{"text": text})
		key := "call-" + turnID
		call := proto.ToolCall{ID: "call-" + turnID, Name: "echo", Status: proto.ToolInProgress, Arguments: args}
		started := proto.Event{Kind: proto.EventToolCallStarted, ToolCall: &call, Key: key}
		emit(started)
		if !sleep(step) {
			interrupted()
			return
		}
		emit(proto.Event{Kind: proto.EventToolCallUpdated, ToolCall: &proto.ToolCall{ID: call.ID, Output: "en cours"}})
		ended := proto.Event{Kind: proto.EventToolCallEnded, ToolCall: &proto.ToolCall{ID: call.ID, Status: proto.ToolCompleted, Output: text}, Key: key}
		emit(ended)
		entries = append(entries, started, ended)
	}
	reply := "echo: " + text
	if len(got) > 0 || offerArg(text) != "" {
		if extra := a.fileStep(turnID, text, got, emit); extra != "" {
			reply += "\n" + extra
		}
	}
	if strings.Contains(text, "unknown") {
		emit(proto.Event{Kind: "x_future_event", Extra: proto.Extra{a.cfg.Agent.Name: json.RawMessage(`{"note":"à ignorer"}`)}})
	}
	emit(agentStart)
	agentOpen = true
	emit(proto.Event{Kind: proto.EventMessageDelta, MessageID: agentID, Part: proto.PartThought, Text: "je répète"})
	n := 3
	if strings.Contains(text, "slow") {
		n = 10
	}
	for _, chunk := range chunks(reply, n) {
		if !sleep(step) {
			interrupted()
			return
		}
		if !emit(proto.Event{Kind: proto.EventMessageDelta, MessageID: agentID, Part: proto.PartText, Text: chunk}) {
			return
		}
	}
	if strings.Contains(text, "fail") {
		agentEnd := proto.Event{Kind: proto.EventMessageEnded, MessageID: agentID, Role: proto.RoleAgent, Status: proto.MessageError, Error: "échec scénarisé", Content: proto.TextContent(reply), Key: agentKey}
		emit(agentEnd)
		entries = append(entries, agentStart, agentEnd)
		emit(proto.Event{Kind: proto.EventTurnEnded, StopReason: proto.StopError, Error: "échec scénarisé"})
		return
	}
	agentEnd := proto.Event{Kind: proto.EventMessageEnded, MessageID: agentID, Role: proto.RoleAgent, Status: proto.MessageComplete,
		Content: []proto.Content{{Type: proto.ContentThought, Text: "je répète"}, {Type: proto.ContentText, Text: reply}}, Key: agentKey}
	emit(agentEnd)
	entries = append(entries, agentStart, agentEnd)
	emit(proto.Event{Kind: proto.EventTurnEnded, StopReason: proto.StopEndTurn})
}

func (a *Adapter) setLocalPrompt(p *proto.LocalPrompt) {
	a.state.mu.Lock()
	a.state.localPrompt = p
	a.state.mu.Unlock()
}

// record ajoute les entrées d'un tour à la transcription.
func (a *Adapter) record(entries []proto.Event) {
	if a.cfg.Transcript == "" || len(entries) == 0 {
		return
	}
	f, err := os.OpenFile(a.cfg.Transcript, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		a.cfg.Logger.Warn("transcription impossible", "err", err)
		return
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, ev := range entries {
		// L'historique ne porte ni tour ni origine de commande.
		ev.TurnID, ev.Origin = "", nil
		if err := enc.Encode(ev); err != nil {
			a.cfg.Logger.Warn("transcription impossible", "err", err)
			return
		}
	}
}

// readTranscript relit une transcription ; un fichier absent est vide.
func readTranscript(path string) ([]proto.Event, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var out []proto.Event
	dec := json.NewDecoder(f)
	for {
		var ev proto.Event
		if err := dec.Decode(&ev); err != nil {
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			return out, err
		}
		out = append(out, ev)
	}
}

// chunks coupe s en n morceaux environ égaux, sans couper un caractère.
func chunks(s string, n int) []string {
	r := []rune(s)
	if len(r) < n {
		return []string{s}
	}
	size := (len(r) + n - 1) / n
	var out []string
	for i := 0; i < len(r); i += size {
		end := min(i+size, len(r))
		out = append(out, string(r[i:end]))
	}
	return out
}

// Serve se connecte, traite les instructions, et se reconnecte avec un
// délai croissant quand le démon disparaît, jusqu'à l'annulation de ctx.
// La session reste la même d'une connexion à l'autre. onConnect, s'il est
// fourni, est appelé à chaque connexion.
func Serve(ctx context.Context, cfg Config, onConnect func(*Adapter)) error {
	cfg.defaults()
	if cfg.Stream == "" {
		cfg.Stream = fmt.Sprintf("ts-%d", time.Now().UnixNano())
	}
	st := newState(cfg)
	backoff := 50 * time.Millisecond
	for {
		st.mu.Lock()
		state, turnID := "", ""
		if st.busy {
			state, turnID = proto.StateRunning, st.turnID
		}
		st.mu.Unlock()
		a, err := connect(ctx, cfg, st, state, turnID)
		if err != nil {
			var refused *RefusedError
			if errors.As(err, &refused) {
				return err
			}
			cfg.Logger.Debug("démon injoignable", "err", err)
		} else {
			backoff = 50 * time.Millisecond
			if onConnect != nil {
				onConnect(a)
			}
			err = a.Run(ctx)
			cfg.Logger.Debug("connexion perdue", "err", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 2*time.Second)
	}
}
