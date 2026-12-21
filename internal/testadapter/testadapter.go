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
//   - "slow" : les fragments arrivent lentement, pour tester la réorientation.
package testadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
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
	Step   time.Duration
	Logger *slog.Logger
}

func (c *Config) defaults() {
	if c.Agent.Name == "" {
		c.Agent = proto.Agent{Name: Name, Version: "0.1.0"}
	}
	if c.Capabilities == nil {
		c.Capabilities = []string{
			proto.CapStreaming, proto.CapSteer, proto.CapFollowUp,
			proto.CapToolDetails, proto.CapSessionLinks,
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
}

// Connect ouvre la connexion et annonce la session.
func Connect(ctx context.Context, cfg Config) (*Adapter, error) {
	cfg.defaults()
	return connect(ctx, cfg, &sessionState{}, "")
}

func connect(ctx context.Context, cfg Config, st *sessionState, state string) (*Adapter, error) {
	var d net.Dialer
	nc, err := d.DialContext(ctx, "unix", cfg.Socket)
	if err != nil {
		return nil, err
	}
	a := &Adapter{cfg: cfg, nc: nc, w: proto.NewWriter(nc), r: proto.NewReader(nc), state: st}
	_ = nc.SetDeadline(time.Now().Add(10 * time.Second))
	err = a.w.Write(&proto.Hello{
		Versions: cfg.Versions, Agent: cfg.Agent, Capabilities: cfg.Capabilities,
		Cwd: cfg.Cwd, AgentSessionID: cfg.AgentSessionID, Link: cfg.Link, State: state,
		Model: "scripted/echo",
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
		a.SessionID, a.Resumed, a.Version = m.SessionID, m.Resumed, m.Version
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

// Emit envoie un événement.
func (a *Adapter) Emit(ev proto.Event) error {
	return a.w.Write(&proto.EventMsg{Event: ev})
}

// Run traite les instructions jusqu'à la fermeture de la connexion.
func (a *Adapter) Run(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() { a.nc.Close() })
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
	st.mu.Lock()
	turnID := a.next("t", &st.turnN)
	userID := a.next("m", &st.msgN)
	agentID := a.next("m", &st.msgN)
	st.mu.Unlock()
	text := promptText(p)
	step := a.cfg.Step
	if strings.Contains(text, "slow") {
		step *= 20
	}
	emit := func(ev proto.Event) bool {
		ev.TurnID = turnID
		return a.Emit(ev) == nil
	}
	origin := &proto.Origin{Kind: proto.OriginClient, CommandID: p.CommandID}
	if !emit(proto.Event{Kind: proto.EventTurnStarted}) ||
		!emit(proto.Event{Kind: proto.EventMessageStarted, MessageID: userID, Role: proto.RoleUser, Content: p.Content, Origin: origin}) ||
		!emit(proto.Event{Kind: proto.EventMessageEnded, MessageID: userID, Role: proto.RoleUser, Content: p.Content, Status: proto.MessageComplete, Origin: origin}) {
		return
	}
	if strings.Contains(text, "tool") {
		args, _ := json.Marshal(map[string]string{"text": text})
		call := proto.ToolCall{ID: "call-" + turnID, Name: "echo", Status: proto.ToolInProgress, Arguments: args}
		emit(proto.Event{Kind: proto.EventToolCallStarted, ToolCall: &call})
		time.Sleep(step)
		emit(proto.Event{Kind: proto.EventToolCallUpdated, ToolCall: &proto.ToolCall{ID: call.ID, Output: "en cours"}})
		emit(proto.Event{Kind: proto.EventToolCallEnded, ToolCall: &proto.ToolCall{ID: call.ID, Status: proto.ToolCompleted, Output: text}})
	}
	if strings.Contains(text, "unknown") {
		emit(proto.Event{Kind: "x_future_event", Extra: proto.Extra{a.cfg.Agent.Name: json.RawMessage(`{"note":"à ignorer"}`)}})
	}
	reply := "echo: " + text
	emit(proto.Event{Kind: proto.EventMessageStarted, MessageID: agentID, Role: proto.RoleAgent})
	emit(proto.Event{Kind: proto.EventMessageDelta, MessageID: agentID, Part: proto.PartThought, Text: "je répète"})
	for _, chunk := range chunks(reply, 3) {
		time.Sleep(step)
		if !emit(proto.Event{Kind: proto.EventMessageDelta, MessageID: agentID, Part: proto.PartText, Text: chunk}) {
			return
		}
	}
	if strings.Contains(text, "fail") {
		emit(proto.Event{Kind: proto.EventMessageEnded, MessageID: agentID, Role: proto.RoleAgent, Status: proto.MessageError, Error: "échec scénarisé", Content: proto.TextContent(reply)})
		emit(proto.Event{Kind: proto.EventTurnEnded, StopReason: proto.StopError, Error: "échec scénarisé"})
		return
	}
	emit(proto.Event{Kind: proto.EventMessageEnded, MessageID: agentID, Role: proto.RoleAgent, Status: proto.MessageComplete,
		Content: []proto.Content{{Type: proto.ContentThought, Text: "je répète"}, {Type: proto.ContentText, Text: reply}}})
	emit(proto.Event{Kind: proto.EventTurnEnded, StopReason: proto.StopEndTurn})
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
	st := &sessionState{}
	backoff := 50 * time.Millisecond
	for {
		st.mu.Lock()
		state := ""
		if st.busy {
			state = proto.StateRunning
		}
		st.mu.Unlock()
		a, err := connect(ctx, cfg, st, state)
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
