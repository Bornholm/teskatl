// Package session tient le registre des sessions d'agent : leur description,
// leur journal d'événements numérotés, leurs abonnés et les commandes qui
// les visent.
//
// Le registre ne connaît que le modèle commun. Il ne traduit rien : il
// numérote, journalise, diffuse, et tire l'état d'une session des
// événements de tour et des connexions de son adaptateur.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// Error est une erreur du registre, avec un code stable du contrat.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Adapter est la connexion d'un adaptateur, vue du registre.
type Adapter interface {
	// Send transmet un message à l'adaptateur. L'appel ne doit pas bloquer
	// longtemps : le registre l'appelle hors de son verrou, mais dans le fil
	// du client qui a soumis la commande.
	Send(m proto.Message) error
	// Close coupe la connexion, quand un autre adaptateur la remplace.
	Close() error
}

// Options règle un registre.
type Options struct {
	// Store garde sessions et journaux. Par défaut, en mémoire.
	Store Store
	// UnavailableTimeout borne la durée pendant laquelle une session reste
	// indisponible avant d'être terminée. Par défaut, une heure.
	UnavailableTimeout time.Duration
	// SubscriberBuffer est la longueur de la file de chaque abonné. Un abonné
	// qui la remplit est coupé ; il se réabonne avec son curseur.
	SubscriberBuffer int
	// MaxCommands borne le nombre de commandes retenues par session pour
	// l'idempotence.
	MaxCommands int
	// CommandTimeout borne l'attente de l'accusé de l'adaptateur pour une
	// commande. Par défaut 30 s.
	CommandTimeout time.Duration
	// MaxTombstones borne le nombre d'identifiants finalisés gardés après
	// éviction. Par défaut 16 fois MaxCommands.
	MaxTombstones int
	Now           func() time.Time
	NewID         func() string
	Logger        *slog.Logger
}

// Registry est le registre des sessions. Il est sûr en accès concurrent.
type Registry struct {
	opts Options

	mu       sync.Mutex
	sessions map[string]*entry
	// active associe agent et identifiant propre à l'agent à la session
	// Teskatl non terminée correspondante.
	active map[agentKey]string
	closed bool
}

type agentKey struct{ agent, agentSessionID string }

type entry struct {
	info     proto.SessionInfo
	adapter  Adapter
	commands map[string]*command
	order    []string
	// tombs garde l'accusé final des commandes évincées, pour l'idempotence.
	tombs     map[string]proto.CommandAck
	tombOrder []string
	subs      map[*Subscription]struct{}
	timer     *time.Timer
	timerGen  int
}

// New crée un registre et y recharge les sessions du stockage. Une session
// qui n'était pas terminée devient indisponible : son adaptateur doit se
// reconnecter.
func New(opts Options) (*Registry, error) {
	if opts.Store == nil {
		opts.Store = NewMemoryStore()
	}
	if opts.UnavailableTimeout <= 0 {
		opts.UnavailableTimeout = time.Hour
	}
	if opts.SubscriberBuffer <= 0 {
		opts.SubscriberBuffer = 1024
	}
	if opts.MaxCommands <= 0 {
		opts.MaxCommands = 512
	}
	if opts.MaxTombstones <= 0 {
		opts.MaxTombstones = 16 * opts.MaxCommands
	}
	if opts.CommandTimeout <= 0 {
		opts.CommandTimeout = 30 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.NewID == nil {
		opts.NewID = newID
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	r := &Registry{opts: opts, sessions: map[string]*entry{}, active: map[agentKey]string{}}
	infos, err := opts.Store.LoadSessions()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, info := range infos {
		e := newEntry(info)
		r.sessions[info.ID] = e
		if info.State != proto.StateEnded {
			r.active[agentKey{info.Agent.Name, info.AgentSessionID}] = info.ID
			r.setState(e, proto.StateUnavailable)
			r.armTimer(e)
		}
	}
	return r, nil
}

func newEntry(info proto.SessionInfo) *entry {
	return &entry{info: info, commands: map[string]*command{}, tombs: map[string]proto.CommandAck{}, subs: map[*Subscription]struct{}{}}
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Close arrête les minuteries et coupe les abonnés.
func (r *Registry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for _, e := range r.sessions {
		if e.timer != nil {
			e.timer.Stop()
		}
		for s := range e.subs {
			r.dropSub(e, s, nil)
		}
	}
}

// Open enregistre la session annoncée par un adaptateur, ou l'y rattache si
// elle existe et n'est pas terminée (reconnexion, rechargement). Resumed
// vaut alors vrai.
func (r *Registry) Open(h proto.Hello, a Adapter) (info proto.SessionInfo, resumed bool, err error) {
	if strings.TrimSpace(h.Agent.Name) == "" {
		return info, false, errorf(proto.CodeBadRequest, "annonce sans nom d'agent")
	}
	if strings.TrimSpace(h.AgentSessionID) == "" {
		return info, false, errorf(proto.CodeBadRequest, "annonce sans identifiant de session de l'agent")
	}
	if strings.TrimSpace(h.Cwd) == "" {
		return info, false, errorf(proto.CodeBadRequest, "annonce sans répertoire de travail")
	}
	initial := proto.StateIdle
	if h.State == proto.StateRunning {
		initial = proto.StateRunning
	}
	key := agentKey{h.Agent.Name, h.AgentSessionID}

	var failed []*command
	defer func() { r.drainAll(failed) }()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return info, false, errorf(proto.CodeInternal, "registre fermé")
	}
	now := r.opts.Now()

	if id, ok := r.active[key]; ok {
		e := r.sessions[id]
		if old := e.adapter; old != nil && old != a {
			// Un adaptateur remplace l'autre : l'ancienne connexion est
			// sans doute à demi morte, et le nouveau ne connaît pas les
			// commandes transmises à l'ancien.
			go old.Close()
			failed = r.failPending(e, proto.CodeSessionUnavailable, "l'adaptateur a été remplacé avant d'accuser la commande : résultat inconnu")
		}
		e.adapter = a
		e.timerGen++
		if e.timer != nil {
			e.timer.Stop()
			e.timer = nil
		}
		e.info.Agent = h.Agent
		e.info.Capabilities = normCaps(h.Capabilities)
		e.info.Cwd = h.Cwd
		if h.Model != "" {
			e.info.Model = h.Model
		}
		if h.Title != "" {
			e.info.Title = h.Title
		}
		if h.Extra != nil {
			e.info.Extra = h.Extra
		}
		e.info.LastActivity = now
		r.save(e)
		r.setState(e, initial)
		return e.info, true, nil
	}

	info = proto.SessionInfo{
		ID:             r.uniqueID(),
		Agent:          h.Agent,
		Capabilities:   normCaps(h.Capabilities),
		Cwd:            h.Cwd,
		AgentSessionID: h.AgentSessionID,
		Model:          h.Model,
		Title:          h.Title,
		State:          initial,
		StartedAt:      now,
		LastActivity:   now,
		Extra:          h.Extra,
	}
	if h.Link != nil {
		l := *h.Link
		l.SessionID = r.findByAgentSession(h.Agent.Name, l.AgentSessionID)
		info.Link = &l
	}
	e := newEntry(info)
	r.sessions[info.ID] = e
	r.active[key] = info.ID
	e.adapter = a
	r.save(e)
	r.append(e, proto.Event{Kind: proto.EventStateChanged, State: initial, Origin: &proto.Origin{Kind: proto.OriginDaemon}})
	if info.Link != nil {
		r.append(e, proto.Event{Kind: proto.EventSessionLinked, Link: info.Link, Origin: &proto.Origin{Kind: proto.OriginDaemon}})
	}
	return e.info, false, nil
}

func (r *Registry) uniqueID() string {
	for {
		id := r.opts.NewID()
		if _, ok := r.sessions[id]; !ok {
			return id
		}
	}
}

// findByAgentSession rend la session la plus récente d'un agent qui porte cet
// identifiant propre à l'agent, ou "".
func (r *Registry) findByAgentSession(agent, agentSessionID string) string {
	if agentSessionID == "" {
		return ""
	}
	var best *entry
	for _, e := range r.sessions {
		if e.info.Agent.Name == agent && e.info.AgentSessionID == agentSessionID {
			if best == nil || e.info.StartedAt.After(best.info.StartedAt) {
				best = e
			}
		}
	}
	if best == nil {
		return ""
	}
	return best.info.ID
}

func normCaps(caps []string) []string {
	out := make([]string, 0, len(caps))
	seen := map[string]bool{}
	for _, c := range caps {
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// reservedKinds sont les événements que seul le démon émet.
var reservedKinds = map[string]bool{
	proto.EventStateChanged:  true,
	proto.EventSessionEnded:  true,
	proto.EventSessionLinked: true,
}

// Publish journalise un événement envoyé par l'adaptateur de la session.
func (r *Registry) Publish(sessionID string, a Adapter, ev proto.Event) error {
	if ev.Kind == "" {
		return errorf(proto.CodeBadRequest, "événement sans type")
	}
	if reservedKinds[ev.Kind] {
		return errorf(proto.CodeBadRequest, "l'événement %s est réservé au démon", ev.Kind)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.current(sessionID, a)
	if err != nil {
		return err
	}
	r.append(e, ev)
	switch ev.Kind {
	case proto.EventTurnStarted:
		r.setState(e, proto.StateRunning)
	case proto.EventTurnEnded:
		r.setState(e, proto.StateIdle)
	case proto.EventSessionUpdated:
		if ev.Model != "" {
			e.info.Model = ev.Model
		}
		if ev.Title != "" {
			e.info.Title = ev.Title
		}
		r.save(e)
	}
	return nil
}

// current rend la session si a en est l'adaptateur actuel.
func (r *Registry) current(sessionID string, a Adapter) (*entry, error) {
	e, ok := r.sessions[sessionID]
	if !ok {
		return nil, errorf(proto.CodeUnknownSession, "session inconnue : %s", sessionID)
	}
	if e.adapter != a || a == nil {
		return nil, errorf(proto.CodeSessionUnavailable, "la connexion n'est plus celle de la session %s", sessionID)
	}
	return e, nil
}

// Detach signale la perte de l'adaptateur. La session devient indisponible,
// et se termine si aucun adaptateur ne s'y rattache à temps.
func (r *Registry) Detach(sessionID string, a Adapter) {
	var failed []*command
	defer func() { r.drainAll(failed) }()
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.current(sessionID, a)
	if err != nil {
		return
	}
	e.adapter = nil
	failed = r.failPending(e, proto.CodeSessionUnavailable, "l'adaptateur s'est déconnecté avant d'accuser la commande : résultat inconnu")
	if e.info.State == proto.StateEnded {
		return
	}
	r.setState(e, proto.StateUnavailable)
	r.armTimer(e)
}

// End termine la session sur départ de son adaptateur, avec un motif.
// L'adaptateur qui se reconnecterait ensuite avec le même identifiant
// ouvrirait une nouvelle session.
func (r *Registry) End(sessionID string, a Adapter, reason string) {
	var failed []*command
	defer func() { r.drainAll(failed) }()
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.current(sessionID, a)
	if err != nil {
		return
	}
	e.adapter = nil
	failed = r.end(e, reason)
}

// end termine la session, sous le verrou. Il rend les commandes closes dont
// l'appelant livre les accusés une fois le verrou rendu.
func (r *Registry) end(e *entry, reason string) []*command {
	failed := r.failPending(e, proto.CodeSessionEnded, "la session s'est terminée avant l'accusé de la commande : résultat inconnu")
	if e.info.State == proto.StateEnded {
		return failed
	}
	if reason == "" {
		reason = proto.EndClosed
	}
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.timerGen++
	key := agentKey{e.info.Agent.Name, e.info.AgentSessionID}
	if r.active[key] == e.info.ID {
		delete(r.active, key)
	}
	e.info.EndReason = reason
	r.append(e, proto.Event{Kind: proto.EventSessionEnded, Reason: reason, Origin: &proto.Origin{Kind: proto.OriginDaemon}})
	r.setState(e, proto.StateEnded)
	return failed
}

func (r *Registry) armTimer(e *entry) {
	if e.timer != nil {
		e.timer.Stop()
	}
	e.timerGen++
	gen, id := e.timerGen, e.info.ID
	e.timer = time.AfterFunc(r.opts.UnavailableTimeout, func() {
		var failed []*command
		defer func() { r.drainAll(failed) }()
		r.mu.Lock()
		defer r.mu.Unlock()
		e, ok := r.sessions[id]
		if !ok || e.timerGen != gen || e.adapter != nil || r.closed {
			return
		}
		e.timer = nil
		r.opts.Logger.Info("session expirée faute d'adaptateur", "session", id)
		failed = r.end(e, proto.EndAdapterLost)
	})
}

func (r *Registry) setState(e *entry, state string) {
	if e.info.State == state {
		return
	}
	e.info.State = state
	r.append(e, proto.Event{Kind: proto.EventStateChanged, State: state, Origin: &proto.Origin{Kind: proto.OriginDaemon}})
}

// append journalise un événement et le diffuse aux abonnés.
func (r *Registry) append(e *entry, ev proto.Event) {
	now := r.opts.Now()
	rec, err := r.opts.Store.Append(e.info.ID, now, ev)
	if err != nil {
		r.opts.Logger.Error("journalisation impossible", "session", e.info.ID, "err", err)
		return
	}
	if e.info.FirstSeq == 0 {
		e.info.FirstSeq = rec.Seq
	}
	e.info.LastSeq = rec.Seq
	e.info.LastActivity = now
	r.save(e)
	for s := range e.subs {
		select {
		case s.c <- rec:
		default:
			r.dropSub(e, s, errorf(proto.CodeLagging, "abonné trop lent, réabonnement nécessaire depuis %d", rec.Seq-1))
		}
	}
}

func (r *Registry) save(e *entry) {
	if err := r.opts.Store.SaveSession(e.info); err != nil {
		r.opts.Logger.Error("enregistrement de session impossible", "session", e.info.ID, "err", err)
	}
}

// List rend les sessions, des plus anciennes aux plus récentes.
func (r *Registry) List() []proto.SessionInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]proto.SessionInfo, 0, len(r.sessions))
	for _, e := range r.sessions {
		out = append(out, e.info)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].StartedAt.Before(out[j].StartedAt)
	})
	return out
}

// Get rend une session par son identifiant exact.
func (r *Registry) Get(id string) (proto.SessionInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.sessions[id]
	if !ok {
		return proto.SessionInfo{}, false
	}
	return e.info, true
}

// Resolve trouve une session par son identifiant ou un préfixe non ambigu.
func (r *Registry) Resolve(ref string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.sessions[ref]; ok {
		return ref, nil
	}
	var found []string
	if ref != "" {
		for id := range r.sessions {
			if strings.HasPrefix(id, ref) {
				found = append(found, id)
			}
		}
	}
	switch len(found) {
	case 0:
		return "", errorf(proto.CodeUnknownSession, "session inconnue : %s", ref)
	case 1:
		return found[0], nil
	default:
		return "", errorf(proto.CodeAmbiguousSession, "préfixe ambigu : %s", ref)
	}
}

// Counts rend le nombre de sessions, de sessions non terminées et
// d'adaptateurs connectés.
func (r *Registry) Counts() (sessions, active, adapters int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.sessions {
		sessions++
		if e.info.State != proto.StateEnded {
			active++
		}
		if e.adapter != nil {
			adapters++
		}
	}
	return
}
