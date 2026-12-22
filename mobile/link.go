package mobile

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/remote/client"
	"github.com/bornholm/teskatl/proto"
)

// machineLink tient la connexion à une machine (client.Link, qui se
// reconnecte seul avec un délai croissant) et ce qui en dépend : la liste
// des sessions, les suivis, la file d'envoi de la machine.
type machineLink struct {
	c    *Core
	id   string
	link *client.Link

	ctx    context.Context
	cancel context.CancelFunc
	kick   chan struct{}
	done   chan struct{}

	mu           sync.Mutex
	state        string
	detail       string
	since        time.Time
	sessions     []sessionView
	sessionsJSON string
	lastSync     *time.Time
	follows      map[string]*follow
	interrupting map[string]string
}

func newMachineLink(c *Core, id string) (*machineLink, error) {
	ml := &machineLink{
		c: c, id: id, kick: make(chan struct{}, 1), done: make(chan struct{}),
		state: LinkConnecting, since: time.Now().UTC(),
		follows: map[string]*follow{}, interrupting: map[string]string{},
	}
	cached, err := c.st.sessions(id)
	if err != nil {
		c.log.Warn("sessions gardées illisibles", "machine", id, "err", err)
	}
	ml.sessions = cached
	ml.sessionsJSON = mustJSON(cached)
	ml.ctx, ml.cancel = context.WithCancel(c.ctx)
	link, err := c.cl.Link(id, ml)
	if err != nil {
		ml.cancel()
		return nil, err
	}
	ml.link = link
	go ml.run()
	return ml, nil
}

// close ferme le lien et ses suivis.
func (ml *machineLink) close() {
	ml.cancel()
	ml.link.Close()
	<-ml.done
}

// OnLinkState reçoit les états de client.Link.
func (ml *machineLink) OnLinkState(state, detail string) {
	ml.mu.Lock()
	ml.state, ml.detail, ml.since = state, detail, time.Now().UTC()
	ml.mu.Unlock()
	id := ml.id
	ml.c.disp.post(func(l Listener) { l.OnLinkState(id, state, detail) })
	ml.c.emitMachines()
	if state == LinkDirect || state == LinkRelayed {
		ml.poke()
	}
}

func (ml *machineLink) connected() bool {
	ml.mu.Lock()
	defer ml.mu.Unlock()
	return ml.state == LinkDirect || ml.state == LinkRelayed
}

func (ml *machineLink) poke() {
	select {
	case ml.kick <- struct{}{}:
	default:
	}
}

// fill complète la vue d'une machine.
func (ml *machineLink) fill(v *machineView) {
	ml.mu.Lock()
	defer ml.mu.Unlock()
	v.Link = linkView{State: ml.state, Detail: ml.detail, Since: ml.since}
	v.LastSync = ml.lastSync
	for _, s := range ml.sessions {
		if s.Gone {
			continue
		}
		v.KnownSessions++
		if s.State != proto.StateEnded {
			v.ActiveSessions++
		}
		v.PendingApprovals += len(s.Approvals)
	}
}

// run relève la liste des sessions et vide la file d'envoi tant que la
// machine est connectée.
func (ml *machineLink) run() {
	defer close(ml.done)
	t := time.NewTicker(ml.c.poll)
	defer t.Stop()
	for {
		select {
		case <-ml.ctx.Done():
			return
		case <-ml.kick:
		case <-t.C:
		}
		if !ml.connected() {
			continue
		}
		if err := ml.refreshSessions(); err != nil {
			continue
		}
		ml.flushOutbox()
	}
}

func (ml *machineLink) sessionList() []sessionView {
	ml.mu.Lock()
	defer ml.mu.Unlock()
	return slices.Clone(ml.sessions)
}

func (ml *machineLink) session(id string) (sessionView, bool) {
	ml.mu.Lock()
	defer ml.mu.Unlock()
	for _, s := range ml.sessions {
		if s.ID == id {
			return s, true
		}
	}
	return sessionView{}, false
}

// refreshSessions relève la liste des sessions de la machine, la garde et
// la diffuse si elle a changé.
func (ml *machineLink) refreshSessions() error {
	ctx, cancel := context.WithTimeout(ml.ctx, 10*time.Second)
	defer cancel()
	list, err := ml.link.Sessions(ctx)
	if err != nil {
		return coded(err)
	}
	views := make([]sessionView, 0, len(list))
	for _, s := range list {
		views = append(views, sessionView{MachineID: ml.id, SessionInfo: s})
	}
	merged, err := ml.c.st.saveSessions(ml.id, views)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	ml.mu.Lock()
	ml.lastSync = &now
	ml.mu.Unlock()
	ml.setSessions(merged)
	return nil
}

// setSessions remplace la liste en mémoire et la diffuse si elle a
// changé. Une interruption demandée cesse quand son tour n'est plus en
// cours.
func (ml *machineLink) setSessions(list []sessionView) {
	slices.SortFunc(list, func(a, b sessionView) int { return strings.Compare(a.ID, b.ID) })
	js := mustJSON(list)
	ml.mu.Lock()
	changed := js != ml.sessionsJSON
	ml.sessions, ml.sessionsJSON = list, js
	var ended []string
	for sid, turn := range ml.interrupting {
		for _, s := range list {
			if s.ID == sid && (s.State != proto.StateRunning && s.State != proto.StateAwaitingApproval || s.TurnID != "" && s.TurnID != turn) {
				ended = append(ended, sid)
			}
		}
	}
	for _, sid := range ended {
		delete(ml.interrupting, sid)
	}
	ml.mu.Unlock()
	id := ml.id
	for _, sid := range ended {
		ml.c.disp.post(func(l Listener) { l.OnInterrupting(id, sid, "") })
	}
	if changed {
		ml.c.disp.post(func(l Listener) { l.OnSessions(id, js) })
		ml.c.emitMachines()
	}
}

// updateSession met à jour une session reçue à l'abonnement.
func (ml *machineLink) updateSession(info proto.SessionInfo) {
	sv := sessionView{MachineID: ml.id, SessionInfo: info}
	if err := ml.c.st.saveSession(sv); err != nil {
		ml.c.log.Warn("session non gardée", "err", err)
	}
	list := ml.sessionList()
	found := false
	for i := range list {
		if list[i].ID == info.ID {
			list[i], found = sv, true
		}
	}
	if !found {
		list = append(list, sv)
	}
	ml.setSessions(list)
}

// --- Interruptions -----------------------------------------------------------

func (ml *machineLink) setInterrupting(session, turn string) {
	ml.mu.Lock()
	ml.interrupting[session] = turn
	ml.mu.Unlock()
	id := ml.id
	ml.c.disp.post(func(l Listener) { l.OnInterrupting(id, session, turn) })
}

// turnEnded note la fin d'un tour vu dans le journal.
func (ml *machineLink) turnEnded(session, turn string) {
	ml.mu.Lock()
	cur, ok := ml.interrupting[session]
	if ok && (turn == "" || cur == turn) {
		delete(ml.interrupting, session)
	} else {
		ok = false
	}
	ml.mu.Unlock()
	if ok {
		id := ml.id
		ml.c.disp.post(func(l Listener) { l.OnInterrupting(id, session, "") })
	}
}

// interruptingTurn rend le tour dont l'interruption est demandée.
func (ml *machineLink) interruptingTurn(session string) string {
	ml.mu.Lock()
	defer ml.mu.Unlock()
	return ml.interrupting[session]
}

// --- Suivis ------------------------------------------------------------------

// follow suit une session pour le cœur : il garde chaque événement reçu
// et signale les lacunes.
type follow struct {
	ml      *machineLink
	session string

	mu      sync.Mutex
	f       *client.Follow
	cursor  uint64
	stopped bool
}

func (ml *machineLink) follow(session string) error {
	ml.mu.Lock()
	if ml.follows[session] != nil {
		ml.mu.Unlock()
		return nil
	}
	fo := &follow{ml: ml, session: session}
	ml.follows[session] = fo
	ml.mu.Unlock()
	return fo.start()
}

// start abonne le suivi après le dernier numéro gardé.
func (fo *follow) start() error {
	last, err := fo.ml.c.st.lastSeq(fo.ml.id, fo.session)
	if err != nil {
		return err
	}
	fo.mu.Lock()
	fo.cursor, fo.stopped = last, false
	fo.mu.Unlock()
	f := fo.ml.link.Follow(fo.session, last, fo)
	fo.mu.Lock()
	fo.f = f
	fo.mu.Unlock()
	return nil
}

// stop arrête l'abonnement, sans retirer le suivi.
func (fo *follow) stop() {
	fo.mu.Lock()
	f := fo.f
	fo.f, fo.stopped = nil, true
	fo.mu.Unlock()
	if f != nil {
		f.Stop()
	}
}

func (ml *machineLink) unfollow(session string) {
	ml.mu.Lock()
	fo := ml.follows[session]
	delete(ml.follows, session)
	ml.mu.Unlock()
	if fo != nil {
		fo.stop()
	}
}

func (ml *machineLink) followList() []*follow {
	ml.mu.Lock()
	defer ml.mu.Unlock()
	out := make([]*follow, 0, len(ml.follows))
	for _, fo := range ml.follows {
		out = append(out, fo)
	}
	return out
}

// pauseFollows arrête les abonnements, pour une purge.
func (ml *machineLink) pauseFollows() {
	for _, fo := range ml.followList() {
		fo.stop()
	}
}

// resumeFollows réabonne les suivis après le dernier numéro gardé.
func (ml *machineLink) resumeFollows() {
	for _, fo := range ml.followList() {
		if err := fo.start(); err != nil {
			ml.c.log.Warn("reprise du suivi impossible", "session", fo.session, "err", err)
		}
	}
}

// restartFollow reprend un suivi après le dernier numéro gardé.
func (ml *machineLink) restartFollow(session string) {
	ml.mu.Lock()
	fo := ml.follows[session]
	ml.mu.Unlock()
	if fo == nil {
		return
	}
	fo.stop()
	if err := fo.start(); err != nil {
		ml.c.log.Warn("reprise du suivi impossible", "session", session, "err", err)
	}
}

// OnSubscribed reçoit chaque (ré)abonnement.
func (fo *follow) OnSubscribed(info proto.SessionInfo, gap bool) {
	fo.ml.updateSession(info)
	if !gap {
		return
	}
	fo.mu.Lock()
	if fo.stopped {
		fo.mu.Unlock()
		return
	}
	from, to := fo.cursor+1, info.FirstSeq-1
	if info.FirstSeq == 0 || to < from {
		fo.mu.Unlock()
		return
	}
	fo.cursor = to
	fo.mu.Unlock()
	fo.ml.c.wr.push(pendingEvent{machine: fo.ml.id, session: fo.session, ev: storedEvent{
		Seq: to, Time: time.Now().UTC(),
		Event: proto.Event{Kind: proto.EventHistoryGap, Missing: int(to - from + 1)},
		Gap:   &gapView{FromSeq: from, ToSeq: to},
	}})
}

// OnRecord reçoit un événement, dans l'ordre, sans doublon.
func (fo *follow) OnRecord(rec proto.Record) {
	fo.mu.Lock()
	if fo.stopped || rec.Seq <= fo.cursor {
		fo.mu.Unlock()
		return
	}
	fo.cursor = rec.Seq
	fo.mu.Unlock()
	fo.ml.c.wr.push(pendingEvent{machine: fo.ml.id, session: fo.session, ev: storedEvent{Seq: rec.Seq, Time: rec.Time, Event: rec.Event}})
	switch rec.Event.Kind {
	case proto.EventStateChanged, proto.EventSessionEnded, proto.EventApprovalRequested,
		proto.EventApprovalResolved, proto.EventTurnStarted, proto.EventTurnEnded, proto.EventSessionUpdated:
		// La liste des sessions (état, tour, demandes en attente) a changé.
		fo.ml.poke()
	}
}

// OnEnd reçoit la fin du suivi.
func (fo *follow) OnEnd(err error) {
	fo.mu.Lock()
	stopped := fo.stopped
	fo.mu.Unlock()
	ml := fo.ml
	if err == nil || stopped || ml.ctx.Err() != nil {
		// Arrêt demandé, ou lien fermé.
		return
	}
	ml.mu.Lock()
	if ml.follows[fo.session] == fo {
		delete(ml.follows, fo.session)
	}
	ml.mu.Unlock()
	js := mustJSON(failureOf(err))
	id, session := ml.id, fo.session
	ml.c.disp.post(func(l Listener) { l.OnFollowEnded(id, session, js) })
}
