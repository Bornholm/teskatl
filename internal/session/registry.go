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
	"errors"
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

// ErrorCode rend le code du contrat.
func (e *Error) ErrorCode() string { return e.Code }

// codeOf rend le code du contrat d'une erreur qui en porte un.
func codeOf(err error, fallback string) string {
	var c interface{ ErrorCode() string }
	if errors.As(err, &c) {
		return c.ErrorCode()
	}
	return fallback
}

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
	// Retention borne la conservation des journaux et des sessions
	// terminées. Les valeurs nulles prennent les valeurs par défaut.
	Retention Retention
	// ReplayPage est le nombre d'événements lus à la fois pendant un rejeu.
	// Par défaut 256.
	ReplayPage int
	// Files donne les pièces jointes des instructions. Sans lui, une
	// instruction qui joint un fichier est rejetée.
	Files FileSource
	// Version est celle du démon, à laquelle se compare celle des adaptateurs.
	Version string
	Now     func() time.Time
	NewID   func() string
	Logger  *slog.Logger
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
	// modelsN numérote les demandes de modèles aux adaptateurs.
	modelsN uint64
	stop    chan struct{}
	// purging évite deux purges ou rangements simultanés.
	purging sync.Mutex
	// packs nomme les sessions dont le journal est à ranger.
	packs chan string
}

type agentKey struct{ agent, agentSessionID string }

type entry struct {
	info    proto.SessionInfo
	adapter Adapter
	// source est la position du flux de l'adaptateur courant : le dernier
	// message numéroté journalisé.
	source   Source
	commands map[string]*command
	order    []string
	// tombs garde l'accusé final des commandes évincées, pour l'idempotence.
	tombs     map[string]proto.CommandAck
	tombOrder []string
	subs      map[*Subscription]struct{}
	timer     *time.Timer
	timerGen  int

	// announced est l'état annoncé par l'adaptateur à sa dernière connexion
	// sur le même flux, gardé au cas où il signale des messages perdus.
	announced *announced
	// unpacked compte les événements journalisés depuis la dernière demande de
	// rangement.
	unpacked int
	// models est la demande de liste de modèles en cours.
	models *modelsCall
	// running : un tour est en cours, d'après les événements de
	// l'adaptateur. turn est ce tour ; turnKnown dit si le démon le connaît
	// (pas après un redémarrage, tant que l'adaptateur ne l'a pas dit).
	running   bool
	turn      string
	turnKnown bool
	// approvals sont les demandes en attente, dans l'ordre approvalOrder.
	approvals     map[string]*pendingApproval
	approvalOrder []string
	// resolved garde les dernières issues, pour les décisions tardives.
	resolved      map[string]proto.Resolution
	resolvedOrder []string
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
	if opts.ReplayPage <= 0 {
		opts.ReplayPage = 256
	}
	opts.Retention.defaults()
	r := &Registry{opts: opts, sessions: map[string]*entry{}, active: map[agentKey]string{}, stop: make(chan struct{}), packs: make(chan string, 64)}
	stored, err := opts.Store.LoadSessions()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, st := range stored {
		e := newEntry(st.Info)
		e.source = st.Source
		r.sessions[st.Info.ID] = e
		r.loadCommands(e, st.Commands)
		if st.Info.State != proto.StateEnded {
			// La session survit au redémarrage, indisponible jusqu'au retour
			// de son adaptateur (F01-08, F06-09).
			r.active[agentKey{st.Info.Agent.Name, st.Info.AgentSessionID}] = st.Info.ID
			r.setState(e, proto.StateUnavailable)
			r.armTimer(e)
		}
	}
	if opts.Retention.Interval > 0 {
		go r.retentionLoop()
	}
	return r, nil
}

func newEntry(info proto.SessionInfo) *entry {
	e := &entry{
		info: info, commands: map[string]*command{}, tombs: map[string]proto.CommandAck{}, subs: map[*Subscription]struct{}{},
		approvals: map[string]*pendingApproval{}, resolved: map[string]proto.Resolution{},
	}
	// Les demandes en attente survivent au redémarrage du démon : leur
	// adaptateur les maintient et revient sur le même flux.
	for _, ap := range info.Approvals {
		if _, dup := e.approvals[ap.ID]; dup || ap.ID == "" {
			continue
		}
		e.approvals[ap.ID] = &pendingApproval{approval: ap}
		e.approvalOrder = append(e.approvalOrder, ap.ID)
	}
	e.syncApprovals()
	return e
}

// setTurn note le tour en cours. Un tour en cours sans identifiant reste
// inconnu du démon : l'adaptateur tranche alors les interruptions.
func (e *entry) setTurn(running bool, turn string) {
	if !running {
		turn = ""
	}
	e.running, e.turn, e.turnKnown = running, turn, !running || turn != ""
	e.info.TurnID = turn
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Close arrête les minuteries, la purge et les abonnés. Le stockage reste
// ouvert : il appartient à l'appelant.
func (r *Registry) Close() {
	r.mu.Lock()
	if !r.closed {
		close(r.stop)
	}
	r.closed = true
	for _, e := range r.sessions {
		if e.timer != nil {
			e.timer.Stop()
		}
		e.endModels(e.models, nil, errorf(proto.CodeSessionUnavailable, "le démon s'arrête"))
		for s := range e.subs {
			r.dropSub(e, s, nil)
		}
	}
	r.mu.Unlock()
	// Une purge en cours se termine avant que l'appelant ferme le stockage.
	r.purging.Lock()
	r.purging.Unlock()
}

// Opened décrit le raccordement d'un adaptateur à sa session.
type Opened struct {
	Info proto.SessionInfo
	// Resumed : la session existait déjà et l'adaptateur s'y rattache.
	Resumed bool
	// Received est le dernier numéro journalisé du flux annoncé, 0 si le
	// démon ne connaît pas ce flux.
	Received uint64
}

// Open enregistre la session annoncée par un adaptateur, ou l'y rattache si
// elle existe et n'est pas terminée (reconnexion, rechargement). Resumed
// vaut alors vrai.
func (r *Registry) Open(h proto.Hello, a Adapter) (info proto.SessionInfo, resumed bool, err error) {
	o, err := r.Attach(h, a)
	return o.Info, o.Resumed, err
}

// Attach est Open, avec la position du flux de l'adaptateur.
func (r *Registry) Attach(h proto.Hello, a Adapter) (o Opened, err error) {
	var info proto.SessionInfo
	if strings.TrimSpace(h.Agent.Name) == "" {
		return o, errorf(proto.CodeBadRequest, "annonce sans nom d'agent")
	}
	if strings.TrimSpace(h.AgentSessionID) == "" {
		return o, errorf(proto.CodeBadRequest, "annonce sans identifiant de session de l'agent")
	}
	if strings.TrimSpace(h.Cwd) == "" {
		return o, errorf(proto.CodeBadRequest, "annonce sans répertoire de travail")
	}
	h.Model, h.Title = line(h.Model), line(h.Title)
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
		return o, errorf(proto.CodeInternal, "registre fermé")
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
		if h.Stream == "" || h.Stream != e.source.Stream {
			// Une autre instance de l'adaptateur : elle ne maintient pas
			// les demandes de la précédente, devenues sans objet.
			failed = append(failed, r.cancelApprovals(e, "l'adaptateur a été relancé et ne maintient plus la demande")...)
		}
		e.endModels(e.models, nil, errorf(proto.CodeSessionUnavailable, "l'adaptateur de la session a été remplacé"))
		was := e.info
		e.info.Agent = h.Agent
		e.info.Capabilities = normCaps(h.Capabilities)
		e.info.Outdated = outdated(r.opts.Version, h)
		e.info.Reasoning = cleanReasoning(h.Reasoning)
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
		replay := h.Stream != "" && h.Stream == e.source.Stream
		received := r.useStream(e, h.Stream)
		if state := announcedBy(h); replay {
			e.announced = state
		} else {
			r.logSettings(e, was)
			r.adopt(e, state)
		}
		r.save(e)
		e.setTurn(initial == proto.StateRunning, h.TurnID)
		r.save(e)
		r.refreshState(e)
		return Opened{Info: e.info, Resumed: true, Received: received}, nil
	}

	info = proto.SessionInfo{
		ID:             r.uniqueID(),
		Agent:          h.Agent,
		Capabilities:   normCaps(h.Capabilities),
		Cwd:            h.Cwd,
		AgentSessionID: h.AgentSessionID,
		Model:          h.Model,
		Reasoning:      cleanReasoning(h.Reasoning),
		Title:          h.Title,
		Outdated:       outdated(r.opts.Version, h),
		State:          initial,
		StartedAt:      now,
		LastActivity:   now,
		Extra:          h.Extra,
	}
	if h.Link != nil {
		l := *h.Link
		l.SessionID = r.findByAgentSession(h.Agent.Name, l.AgentSessionID)
		info.Link = &l
	} else if prev := r.findByAgentSession(h.Agent.Name, h.AgentSessionID); prev != "" {
		// La conversation a déjà été suivie sous une session terminée :
		// l'agent la reprend (relancé sur la même conversation), même sans
		// le dire (F05-09).
		//
		// Limite : le lien n'existe que tant que la session précédente est
		// conservée. Une fois effacée par la rétention (EndedTTL), aucune
		// trace n'en reste et la nouvelle session n'a pas de lien. Garder
		// une pierre tombale par conversation pour un lien vers une session
		// qu'on ne peut plus ouvrir n'apporterait rien au client.
		info.Link = &proto.Link{Relation: proto.RelationResumes, AgentSessionID: h.AgentSessionID, SessionID: prev}
	}
	e := newEntry(info)
	r.sessions[info.ID] = e
	r.active[key] = info.ID
	e.adapter = a
	e.setTurn(initial == proto.StateRunning, h.TurnID)
	r.save(e)
	r.useStream(e, h.Stream)
	r.append(e, proto.Event{Kind: proto.EventStateChanged, State: initial, Origin: &proto.Origin{Kind: proto.OriginDaemon}}, nil)
	if info.Link != nil {
		r.append(e, proto.Event{Kind: proto.EventSessionLinked, Link: info.Link, Origin: &proto.Origin{Kind: proto.OriginDaemon}}, nil)
	}
	r.adopt(e, announcedBy(h))
	r.save(e)
	return Opened{Info: e.info}, nil
}

// useStream adopte le flux annoncé par l'adaptateur et rend le dernier
// numéro journalisé de ce flux. Un flux nouveau repart de zéro.
func (r *Registry) useStream(e *entry, stream string) uint64 {
	if stream != "" && e.source.Stream == stream {
		return e.source.Seq
	}
	if e.source == (Source{Stream: stream}) {
		return 0
	}
	e.source = Source{Stream: stream}
	if err := r.opts.Store.SetSource(e.info.ID, e.source); err != nil {
		r.opts.Logger.Error("enregistrement du flux impossible", "session", e.info.ID, "err", err)
	}
	return 0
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

// reservedKinds sont les événements que seul le démon émet. Les demandes
// d'approbation et leurs issues ont leurs propres messages, que le démon
// journalise lui-même.
var reservedKinds = map[string]bool{
	proto.EventStateChanged:      true,
	proto.EventSessionEnded:      true,
	proto.EventSessionLinked:     true,
	proto.EventApprovalRequested: true,
	proto.EventApprovalResolved:  true,
	proto.EventFileOffered:       true,
}

// Publish journalise un événement envoyé par l'adaptateur de la session.
func (r *Registry) Publish(sessionID string, a Adapter, ev proto.Event) error {
	return r.PublishSeq(sessionID, a, ev, 0)
}

// numbered rend la position d'un message numéroté du flux de l'adaptateur,
// nil pour un message sans numéro, et dup pour un numéro déjà journalisé.
//
// Invariant du contrat : dans un flux (Hello.Stream), un numéro ne désigne
// qu'un seul contenu. Un message qui revient avec un numéro déjà journalisé
// est un renvoi à l'identique et il est ignoré en bloc, sans examen. Un
// adaptateur qui réutiliserait un numéro pour un autre contenu le perdrait
// sans signal : il doit changer de flux (useStream repart alors de zéro).
func (e *entry) numbered(seq uint64) (src *Source, dup bool) {
	if seq == 0 || e.source.Stream == "" {
		return nil, false
	}
	if seq <= e.source.Seq {
		return nil, true
	}
	return &Source{Stream: e.source.Stream, Seq: seq}, false
}

// traceDup trace un message dont le numéro est déjà journalisé. Un renvoi
// à l'identique est ignoré à juste titre ; mais l'adaptateur ne renvoie que
// ce qui suit Welcome.Received, et un numéro qui revient peut trahir un
// adaptateur qui réutilise un numéro pour un autre contenu, contenu alors
// perdu sans signal. La trace le rend visible.
func (r *Registry) traceDup(e *entry, seq uint64) {
	r.opts.Logger.Info("message d'adaptateur ignoré : numéro déjà journalisé dans le flux",
		"session", e.info.ID, "stream", e.source.Stream, "seq", seq, "received", e.source.Seq)
}

// skip avance la position du flux sans rien journaliser.
func (r *Registry) skip(e *entry, src *Source) {
	if src == nil {
		return
	}
	e.source = *src
	if err := r.opts.Store.SetSource(e.info.ID, e.source); err != nil {
		r.opts.Logger.Error("enregistrement du flux impossible", "session", e.info.ID, "err", err)
	}
}

// PublishSeq journalise un événement numéroté seq dans le flux de
// l'adaptateur (0 : sans numéro). Un numéro déjà journalisé est ignoré
// sans erreur : c'est un renvoi après reconnexion.
func (r *Registry) PublishSeq(sessionID string, a Adapter, ev proto.Event, seq uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.current(sessionID, a)
	if err != nil {
		return err
	}
	src, dup := e.numbered(seq)
	if dup {
		r.traceDup(e, seq)
		return nil
	}
	// Une lacune ouvre le renvoi : l'annonce ne sert plus après lui.
	announced := e.announced
	e.announced = nil
	ev, err = cleanEvent(ev)
	if err == nil && ev.Kind == proto.EventQuestionAsked && len(e.info.Questions) >= maxOpenQuestions && e.question(ev.Key) < 0 {
		err = errorf(proto.CodeBadRequest, "plus de %d questionnaires ouverts", maxOpenQuestions)
	}
	if err != nil {
		// Le message est consommé : il ne sera pas renvoyé.
		r.skip(e, src)
		return err
	}
	if r.unchanged(e, ev) {
		r.skip(e, src)
		return nil
	}
	ev = r.dated(ev)
	if _, err := r.append(e, ev, src); err != nil {
		return errorf(proto.CodeInternal, "journalisation impossible : %v", err)
	}
	if e.apply(ev) {
		r.save(e)
		return nil
	}
	switch ev.Kind {
	case proto.EventHistoryGap:
		// Des messages du flux sont perdus : l'annonce dit où en est
		// l'agent.
		if announced != nil {
			r.adopt(e, announced)
			r.save(e)
		}
	case proto.EventTurnStarted:
		e.setTurn(true, ev.TurnID)
		r.refreshState(e)
		r.save(e)
	case proto.EventTurnEnded:
		e.setTurn(false, "")
		r.refreshState(e)
		r.save(e)
	case proto.EventSessionUpdated:
		if ev.Model != "" {
			e.info.Model = ev.Model
		}
		if ev.Reasoning != nil {
			e.info.Reasoning = cleanReasoning(ev.Reasoning)
		}
		if len(ev.Capabilities) > 0 {
			e.info.Capabilities = ev.Capabilities
		}
		if ev.Title != "" {
			e.info.Title = ev.Title
		}
		r.save(e)
	}
	return nil
}

// History importe des événements antérieurs au raccordement, numérotés seq
// dans le flux de l'adaptateur. Un événement dont le couple (type, clé) est
// déjà journalisé est ignoré (F12-06) ; les événements d'historique ne
// changent pas l'état de la session. Rend le nombre d'événements importés.
//
// Un événement d'historique sans clé est refusé : l'historique est renvoyé
// à chaque raccordement et seule la clé évite de le journaliser à nouveau.
// Les autres événements du message sont importés ; l'erreur rendue signale
// le refus.
func (r *Registry) History(sessionID string, a Adapter, events []proto.Event, seq uint64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.current(sessionID, a)
	if err != nil {
		return 0, err
	}
	src, dup := e.numbered(seq)
	if dup {
		r.traceDup(e, seq)
		return 0, nil
	}
	var bad error
	var valid []proto.Event
	var keys []EventKey
	keyless := 0
	for _, ev := range events {
		ev, err := cleanEvent(ev)
		if err != nil {
			bad = err
			continue
		}
		if ev.Key == "" {
			keyless++
			continue
		}
		// L'événement date de sa première fois, pas de l'import.
		if ev.At != nil && ev.Kind == proto.EventQuestionAsked {
			ev.Questionnaire.AskedAt = ev.At
		}
		if ev.At != nil && ev.Kind == proto.EventLocalPromptOpened {
			ev.LocalPrompt.OpenedAt = ev.At
		}
		valid = append(valid, ev)
		keys = append(keys, EventKey{ev.Kind, ev.Key})
	}
	if keyless > 0 {
		bad = errorf(proto.CodeBadRequest, "%d événements d'historique sans clé ignorés : chaque événement d'historique doit porter une clé", keyless)
	}
	// Une seule lecture des clés pour tout le message.
	var known []bool
	if len(keys) > 0 {
		if known, err = r.opts.Store.HasKeys(e.info.ID, keys); err != nil {
			return 0, errorf(proto.CodeInternal, "lecture du journal impossible : %v", err)
		}
	}
	var keep []proto.Event
	seen := map[EventKey]bool{}
	for i, ev := range valid {
		// Un même couple répété dans le message n'est importé qu'une fois.
		if known[i] || seen[keys[i]] {
			continue
		}
		seen[keys[i]] = true
		keep = append(keep, ev)
	}
	for i, ev := range keep {
		// La position du flux accompagne le dernier événement : un arrêt
		// au milieu fait renvoyer tout le message, et les clés évitent les
		// doublons.
		var s *Source
		if i == len(keep)-1 {
			s = src
		}
		if _, err := r.append(e, ev, s); err != nil {
			return i, errorf(proto.CodeInternal, "journalisation impossible : %v", err)
		}
	}
	if len(keep) == 0 {
		r.skip(e, src)
	}
	return len(keep), bad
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
	e.endModels(e.models, nil, errorf(proto.CodeSessionUnavailable, "l'adaptateur s'est déconnecté"))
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
	failed = append(failed, r.cancelApprovals(e, "la session s'est terminée")...)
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
	e.endModels(e.models, nil, errorf(proto.CodeSessionEnded, "la session s'est terminée"))
	r.release(e)
	e.info.EndReason = reason
	r.append(e, proto.Event{Kind: proto.EventSessionEnded, Reason: reason, Origin: &proto.Origin{Kind: proto.OriginDaemon}}, nil)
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
	r.append(e, proto.Event{Kind: proto.EventStateChanged, State: state, Origin: &proto.Origin{Kind: proto.OriginDaemon}}, nil)
	r.save(e)
}

// append journalise un événement et le diffuse aux abonnés. Les bornes du
// journal et la dernière activité ne sont pas enregistrées à chaque
// événement : le stockage les recalcule au démarrage.
func (r *Registry) append(e *entry, ev proto.Event, src *Source) (proto.Record, error) {
	now := r.opts.Now()
	rec, err := r.opts.Store.Append(e.info.ID, now, ev, src)
	if err != nil {
		r.opts.Logger.Error("journalisation impossible", "session", e.info.ID, "err", err)
		return rec, err
	}
	if src != nil {
		e.source = *src
	}
	if e.info.FirstSeq == 0 || e.info.FirstSeq > rec.Seq {
		e.info.FirstSeq = rec.Seq
	}
	e.info.LastSeq = rec.Seq
	e.info.LastActivity = now
	r.askPack(e, ev.Kind)
	for s := range e.subs {
		select {
		case s.c <- rec:
		default:
			r.dropSub(e, s, errorf(proto.CodeLagging, "abonné trop lent, réabonnement nécessaire depuis %d", rec.Seq-1))
		}
	}
	return rec, nil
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
