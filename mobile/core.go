package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/relayurl"
	"github.com/bornholm/teskatl/internal/remote/client"
	"github.com/bornholm/teskatl/proto"
)

// Version est la version du cœur mobile.
const Version = "0.1.0"

// Listener reçoit les changements du cœur. Kotlin l'implémente.
//
// Les rappels viennent d'un seul fil Go propre au cœur, dans l'ordre où
// les changements ont eu lieu. Ils ne doivent pas bloquer : un rappel lent
// retarde les suivants, jamais le réseau ni l'historique. Un rappel ne doit
// pas appeler Close. Les données sont en JSON (SCHEMA.md).
type Listener interface {
	// OnMachines donne la liste complète des machines (tableau de
	// machine) après chaque changement : appairage, renommage, oubli,
	// état du lien, compteurs de sessions.
	OnMachines(machinesJSON string)
	// OnLinkState signale un changement d'état du lien avec une machine :
	// connecting, direct, relayed, offline ou refused, et sa cause.
	OnLinkState(machineID, state, detail string)
	// OnSessions donne la liste complète des sessions connues d'une
	// machine (tableau de session) quand elle change.
	OnSessions(machineID, sessionsJSON string)
	// OnEvent livre un événement d'une session suivie (event), une fois
	// gardé dans l'historique local : numéros croissants, sans doublon.
	OnEvent(machineID, sessionID, eventJSON string)
	// OnFollowEnded signale la fin définitive du suivi d'une session
	// (failure : session inconnue de la machine, requête refusée).
	OnFollowEnded(machineID, sessionID, failureJSON string)
	// OnCommand signale un changement d'état d'une commande sortante
	// (command).
	OnCommand(commandJSON string)
	// OnInterrupting donne le tour dont l'interruption est demandée et pas
	// encore constatée, ou une chaîne vide quand ce tour est fini.
	OnInterrupting(machineID, sessionID, turnID string)
	// OnPairingStep signale l'étape en cours de l'appairage : code_read,
	// machine_found, secure_exchange, registration.
	OnPairingStep(step string)
}

// Core est le cœur mobile : une identité de téléphone, ses machines, un
// lien par machine, l'historique local et la file d'envoi. Ses méthodes
// sont sûres en accès concurrent ; celles qui parlent à une machine
// bloquent (au plus quelques dizaines de secondes) et s'appellent hors du
// fil principal.
type Core struct {
	opts  options
	dir   string
	name  string
	log   *slog.Logger
	cl    *client.Client
	st    *store
	disp  *dispatcher
	wr    *writer
	up    *upkeep
	poll  time.Duration
	cmdTO time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu         sync.Mutex
	closed     bool
	links      map[string]*machineLink
	network    bool
	foreground bool
	pairCancel context.CancelFunc
	// pairGen numérote les appairages et leurs annulations.
	pairGen atomic.Uint64

	// cmdMu sérialise les changements d'état des commandes. Pris avant
	// tmu quand il faut les deux.
	cmdMu sync.Mutex
	// tmu sérialise les changements d'état des transferts et protège
	// running.
	tmu     sync.Mutex
	running map[string]*runningTransfer
	// tclosed : Close a relevé les transferts à arrêter ; aucun ne
	// démarre plus. Protégé par tmu, pour que l'enregistrement d'un
	// transfert (et son wg.Add) précède toujours ce relevé ou n'ait pas
	// lieu.
	tclosed bool
}

// Open ouvre le cœur. stateDir est un répertoire privé de l'application,
// créé au besoin : il garde l'identité du téléphone, ses machines et
// l'historique local. deviceName est le nom proposé aux machines à
// l'appairage. optionsJSON est facultatif (chaîne vide ou objet options,
// SCHEMA.md). listener peut être nil.
//
// Un lien s'ouvre aussitôt vers chaque machine appairée.
func Open(stateDir, deviceName, optionsJSON string, listener Listener) (*Core, error) {
	var o options
	if strings.TrimSpace(optionsJSON) != "" {
		if err := json.Unmarshal([]byte(optionsJSON), &o); err != nil {
			return nil, errorf(CodeBadRequest, "options : %v", err)
		}
	}
	if stateDir == "" {
		return nil, errorf(CodeBadRequest, "répertoire d'état manquant")
	}
	for _, l := range []struct {
		what  string
		addrs []string
	}{{"relais", o.Relays}, {"rendez-vous", o.Rendezvous}} {
		if _, err := relayurl.ParseList(l.addrs); err != nil {
			return nil, errorf(CodeBadRequest, "options : %s : %v", l.what, err)
		}
	}
	if strings.TrimSpace(deviceName) == "" {
		return nil, errorf(CodeBadRequest, "nom d'appareil manquant")
	}
	level := slog.LevelWarn
	switch o.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "info":
		level = slog.LevelInfo
	case "error":
		level = slog.LevelError
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, errorf(CodeStorage, "%v", err)
	}
	st, err := openStore(filepath.Join(stateDir, "history.db"))
	if err != nil {
		return nil, err
	}
	mdns := o.MDNS == nil || *o.MDNS
	cl, err := client.New(client.Options{
		StateDir:     filepath.Join(stateDir, "client"),
		DeviceName:   deviceName,
		AnnounceName: true,
		ClientName:   "teskatl-mobile",
		Version:      strings.TrimSpace(Version + " " + o.AppVersion),
		ListenAddrs:  o.ListenAddrs,
		Rendezvous:   o.Rendezvous,
		Relays:       o.Relays,
		MDNS:         mdns,
		ForceRelay:   o.ForceRelay,
		Logger:       log,
	})
	if err != nil {
		st.close()
		return nil, coded(err)
	}
	c := &Core{
		opts: o, dir: stateDir, name: deviceName, log: log, cl: cl, st: st,
		running: map[string]*runningTransfer{},
		poll:    5 * time.Second, cmdTO: 60 * time.Second,
		links: map[string]*machineLink{}, network: true, foreground: true,
	}
	if o.SessionPollMillis > 0 {
		c.poll = time.Duration(o.SessionPollMillis) * time.Millisecond
	}
	if o.CommandTimeoutMillis > 0 {
		c.cmdTO = time.Duration(o.CommandTimeoutMillis) * time.Millisecond
	}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.disp = newDispatcher(listener)
	c.wr = &writer{wake: make(chan struct{}, 1)}
	c.up = &upkeep{wake: make(chan struct{}, 1), added: map[logKey]int{}}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.writeLoop()
	}()
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.upkeepLoop()
	}()
	for _, m := range cl.Machines() {
		c.ensureLink(m.ID)
	}
	c.resumeTransfers()
	return c, nil
}

// SetListener remplace le récepteur des changements (nil : aucun).
func (c *Core) SetListener(l Listener) { c.disp.setListener(l) }

// Close arrête les liens, enregistre l'historique en attente et ferme le
// cœur. Idempotent. Les commandes en file restent gardées pour la
// prochaine ouverture. Aucun rappel (Listener, TransferListener) ne
// s'exécute après le retour de Close : le rappel en cours est attendu, au
// plus 5 s. Close ne doit pas être appelé depuis un rappel (il attendrait
// ce délai).
func (c *Core) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	links := c.links
	c.links = map[string]*machineLink{}
	if c.pairCancel != nil {
		c.pairCancel()
	}
	c.mu.Unlock()
	// Les transferts s'arrêtent en gardant leur état : ils reprendront à
	// la prochaine ouverture.
	c.tmu.Lock()
	c.tclosed = true
	c.tmu.Unlock()
	c.stopTransfers(func(*transferView) bool { return true }, stopClosing)
	// Ce qui est reçu est gardé avant l'arrêt des suivis.
	c.wr.flush(c)
	for _, ml := range links {
		ml.close()
	}
	c.cancel()
	c.wg.Wait()
	c.disp.close()
	err := c.cl.Close()
	if serr := c.st.close(); err == nil {
		err = serr
	}
	return coded(err)
}

func (c *Core) checkOpen() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errorf(CodeClosed, "cœur fermé")
	}
	return nil
}

// DeviceID rend l'identité réseau du téléphone.
func (c *Core) DeviceID() string { return c.cl.PeerID() }

// SetDeviceName change le nom du téléphone, à chaud : il est proposé aux
// prochains appairages et annoncé aux machines appairées à la connexion
// suivante de chacune (la machine l'affiche dans teskatl devices list, sauf
// si son propriétaire a renommé l'appareil de son côté). Les connexions
// ouvertes gardent l'ancien nom jusqu'à leur coupure. Le nom n'est pas
// gardé par le cœur : l'application le repasse à Open. Un nom vide est
// refusé (bad_request).
func (c *Core) SetDeviceName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errorf(CodeBadRequest, "nom d'appareil vide")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errorf(CodeClosed, "cœur fermé")
	}
	c.name = name
	c.cl.SetDeviceName(name)
	return nil
}

// Status rend l'état du cœur (status).
func (c *Core) Status() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return mustJSON(statusView{
		SchemaVersion: SchemaVersion, Version: Version,
		DeviceID: c.cl.PeerID(), DeviceName: c.name,
		NetworkAvailable: c.network, Foreground: c.foreground,
		Machines: len(c.cl.Machines()),
	})
}

// SetNetworkAvailable signale l'état du réseau du téléphone. Une perte
// coupe les connexions établies, qui passaient par le réseau disparu ; un
// retour relance aussitôt la connexion à chaque machine (F19-08).
func (c *Core) SetNetworkAvailable(available bool) {
	c.mu.Lock()
	was := c.network
	c.network = available
	links := c.linkList()
	c.mu.Unlock()
	for _, ml := range links {
		switch {
		case !available && was:
			ml.link.Drop()
		case available:
			ml.link.Reconnect()
		}
	}
}

// SetForeground signale le passage de l'application au premier plan ou
// en arrière-plan. Au premier plan, chaque machine non connectée est
// réessayée aussitôt.
func (c *Core) SetForeground(foreground bool) {
	c.mu.Lock()
	c.foreground = foreground
	links := c.linkList()
	c.mu.Unlock()
	if !foreground {
		return
	}
	for _, ml := range links {
		if !ml.connected() {
			ml.link.Reconnect()
		}
	}
}

// Reconnect demande une tentative de connexion immédiate à une machine
// (F03-07), même après un refus.
func (c *Core) Reconnect(machineID string) error {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return err
	}
	ml.link.Reconnect()
	return nil
}

// linkList rend les liens ouverts ; c.mu est tenu.
func (c *Core) linkList() []*machineLink {
	out := make([]*machineLink, 0, len(c.links))
	for _, ml := range c.links {
		out = append(out, ml)
	}
	return out
}

func (c *Core) linkOf(machineID string) (*machineLink, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errorf(CodeClosed, "cœur fermé")
	}
	ml := c.links[machineID]
	if ml == nil {
		return nil, errorf(CodeUnknownMachine, "machine inconnue : %s", machineID)
	}
	return ml, nil
}

// ensureLink ouvre le lien d'une machine s'il ne l'est pas.
func (c *Core) ensureLink(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.links[id] != nil {
		return
	}
	ml, err := newMachineLink(c, id)
	if err != nil {
		c.log.Error("lien impossible", "machine", id, "err", err)
		return
	}
	c.links[id] = ml
}

// --- Machines ---------------------------------------------------------------

// Machines rend les machines appairées, dans l'ordre d'appairage, avec
// l'état de leur lien (tableau de machine). Fonctionne hors ligne.
func (c *Core) Machines() (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	return mustJSON(c.machineViews()), nil
}

func (c *Core) machineViews() []machineView {
	out := []machineView{}
	for _, m := range c.cl.Machines() {
		out = append(out, c.machineView(m))
	}
	return out
}

func (c *Core) machineView(m client.Machine) machineView {
	v := machineView{
		ID: m.ID, Name: m.Name, ProposedName: m.ProposedName,
		Addrs: nonNil(m.Addrs), Relays: nonNil(m.Relays), Rendezvous: nonNil(m.Rendezvous),
		PairedAt: m.PairedAt, LastSeen: m.LastSeen,
		Link: linkView{State: LinkOffline},
	}
	c.mu.Lock()
	ml := c.links[m.ID]
	c.mu.Unlock()
	if ml != nil {
		ml.fill(&v)
	}
	return v
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// emitMachines diffuse la liste des machines.
func (c *Core) emitMachines() {
	js := mustJSON(c.machineViews())
	c.disp.post(func(l Listener) { l.OnMachines(js) })
}

// RenameMachine change le nom local d'une machine, sans toucher à son
// identité (F03-06). Rend la machine (machine).
func (c *Core) RenameMachine(machineID, name string) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	if strings.TrimSpace(name) == "" {
		return "", errorf(CodeBadRequest, "nom vide")
	}
	if _, err := c.machineByID(machineID); err != nil {
		return "", err
	}
	m, err := c.cl.RenameMachine(machineID, name)
	if err != nil {
		return "", coded(err)
	}
	c.emitMachines()
	return mustJSON(c.machineView(m)), nil
}

// machineByID trouve une machine par son identité exacte.
func (c *Core) machineByID(id string) (client.Machine, error) {
	for _, m := range c.cl.Machines() {
		if m.ID == id {
			return m, nil
		}
	}
	return client.Machine{}, errorf(CodeUnknownMachine, "machine inconnue : %s", id)
}

// ForgetMachine oublie une machine : son lien est fermé, son historique,
// ses sessions et ses commandes (en file comprises) sont effacés (F03-10).
// La machine n'en est pas informée : ce n'est pas une révocation.
func (c *Core) ForgetMachine(machineID string) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	if _, err := c.machineByID(machineID); err != nil {
		return err
	}
	c.mu.Lock()
	ml := c.links[machineID]
	delete(c.links, machineID)
	c.mu.Unlock()
	c.stopTransfers(func(t *transferView) bool { return t.MachineID == machineID }, stopForgotten)
	if ml != nil {
		ml.close()
	}
	if err := c.cl.ForgetMachine(machineID); err != nil {
		return coded(err)
	}
	if err := c.st.forgetMachine(machineID); err != nil {
		return err
	}
	if err := c.st.compact(); err != nil {
		c.log.Warn("compaction impossible", "err", err)
	}
	c.emitMachines()
	return nil
}

// RequestRevocation demande à la machine de retirer l'appairage de ce
// téléphone (revoke_self), puis oublie la machine comme ForgetMachine
// (lien, historique, sessions, commandes, transferts). La machine doit
// être connectée : sinon machine_unreachable, et rien ne change. Une
// machine qui refuse déjà le téléphone (révoqué, ou appairage effacé) est
// oubliée aussi. Une réponse perdue rend result_unknown : la machine a pu
// révoquer le téléphone ; un nouvel appel, à la reconnexion, conclut
// (refus de la machine, donc oubli).
func (c *Core) RequestRevocation(machineID string) error {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return err
	}
	if !ml.connected() {
		if ml.refused() {
			return c.ForgetMachine(machineID)
		}
		return errorf(CodeMachineUnreachable, "machine hors ligne : la révocation demande une connexion")
	}
	ctx, cancel := context.WithTimeout(c.ctx, c.cmdTO)
	defer cancel()
	_, err = ml.link.RevokeSelf(ctx)
	switch {
	case err == nil, errors.Is(err, client.ErrUnauthorized):
		return c.ForgetMachine(machineID)
	case errors.Is(err, client.ErrNotConnected):
		return errorf(CodeMachineUnreachable, "machine hors ligne : la révocation demande une connexion")
	case errors.Is(err, client.ErrUnreachable), errors.Is(err, context.DeadlineExceeded):
		return errorf(CodeResultUnknown, "révocation sans réponse de la machine : %v", err)
	}
	return coded(err)
}

// --- Appairage --------------------------------------------------------------

// Pair s'appaire avec une machine à partir du contenu de son QR code ou du
// code affiché (pairResult). Bloque jusqu'à l'issue ; les étapes arrivent
// par OnPairingStep. Une seule procédure à la fois : CancelPairing
// l'abandonne. Un refus (code faux, essais épuisés…) est une issue, pas une
// erreur.
func (c *Core) Pair(input string) (string, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return "", errorf(CodeClosed, "cœur fermé")
	}
	if c.pairCancel != nil {
		c.mu.Unlock()
		return "", errorf(CodeBadRequest, "un appairage est déjà en cours")
	}
	ctx, cancel := context.WithTimeout(c.ctx, 2*time.Minute)
	c.pairCancel = cancel
	// Chaque appairage a son numéro : une étape n'est livrée que si son
	// appairage est toujours le dernier ouvert et n'a pas été annulé au
	// moment de la livraison. Celles d'un appairage annulé, encore en
	// file, sont abandonnées et ne se mêlent pas au suivant.
	gen := c.pairGen.Add(1)
	c.mu.Unlock()
	defer func() {
		cancel()
		c.mu.Lock()
		c.pairCancel = nil
		c.mu.Unlock()
	}()
	input = strings.TrimSpace(input)
	res, err := c.cl.PairProgress(ctx, input, func(step string) {
		c.disp.post(func(l Listener) {
			if c.pairGen.Load() == gen {
				l.OnPairingStep(step)
			}
		})
	})
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return mustJSON(pairResult{Outcome: PairCancelled}), nil
		}
		return mustJSON(pairOutcome(input, err)), nil
	}
	c.ensureLink(res.Machine.ID)
	c.emitMachines()
	mv := c.machineView(res.Machine)
	out := pairResult{Outcome: PairSucceeded, Machine: &mv}
	if res.Known {
		out.Outcome = PairAlreadyPaired
	}
	return mustJSON(out), nil
}

// pairOutcome traduit l'échec d'un appairage.
func pairOutcome(input string, err error) pairResult {
	code := ""
	if pairing.IsInvite(input) {
		if _, cd, perr := pairing.ParseInvite(input); perr == nil {
			code = cd.String()
		}
	} else if cd, perr := pairing.ParseCode(input); perr == nil {
		code = cd.String()
	}
	fail := func(c string) pairResult {
		return pairResult{Outcome: PairFailed, Failure: &failure{Code: c, Message: err.Error()}}
	}
	switch {
	case errors.Is(err, client.ErrWrongCode):
		n := client.Remaining(err)
		return pairResult{Outcome: PairAttemptFailed, Code: code, Remaining: &n}
	case errors.Is(err, client.ErrExhausted):
		return pairResult{Outcome: PairExhausted, Code: code}
	case errors.Is(err, client.ErrNoOffer), errors.Is(err, pairing.ErrExpired):
		return pairResult{Outcome: PairExpired, Code: code}
	case errors.Is(err, client.ErrBadCode), errors.Is(err, pairing.ErrBadInvite):
		return fail(CodeBadCode)
	case errors.Is(err, client.ErrNotFound), errors.Is(err, pairing.ErrUnreachable):
		// Rien n'a été présenté à une machine : aucun essai compté.
		return fail(CodeMachineNotFound)
	case errors.Is(err, pairing.ErrBusy):
		return fail(CodePairingBusy)
	case errors.Is(err, pairing.ErrRefused):
		return fail(CodePairingRefused)
	case errors.Is(err, pairing.ErrCanceled):
		return pairResult{Outcome: PairCancelled}
	}
	return fail(CodePairingFailed)
}

// CancelPairing abandonne l'appairage en cours, avant sa confirmation
// (F02-06). Sans effet s'il n'y en a pas.
func (c *Core) CancelPairing() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pairCancel != nil {
		c.pairCancel()
		// Les étapes encore en file ne sont plus livrées.
		c.pairGen.Add(1)
	}
}

// --- Sessions ---------------------------------------------------------------

// Sessions rend les sessions connues d'une machine (tableau de session) :
// la dernière liste obtenue, gardée sur le téléphone, lisible hors ligne.
func (c *Core) Sessions(machineID string) (string, error) {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return "", err
	}
	return mustJSON(ml.sessionList()), nil
}

// RefreshSessions relève tout de suite la liste des sessions d'une
// machine connectée ; la nouvelle liste arrive par OnSessions si elle a
// changé.
func (c *Core) RefreshSessions(machineID string) error {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return err
	}
	if !ml.connected() {
		return errorf(CodeMachineUnreachable, "machine hors ligne")
	}
	return ml.refreshSessions()
}

// PendingApprovals rend les demandes d'approbation en attente de toutes
// les machines, selon la dernière liste de sessions de chacune
// (tableau de pending_approval).
func (c *Core) PendingApprovals() (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	c.mu.Lock()
	links := c.linkList()
	c.mu.Unlock()
	out := []pendingApproval{}
	for _, m := range c.cl.Machines() {
		for _, ml := range links {
			if ml.id != m.ID {
				continue
			}
			for _, s := range ml.sessionList() {
				if s.Gone {
					continue
				}
				for _, a := range s.Approvals {
					out = append(out, pendingApproval{MachineID: ml.id, SessionID: s.ID, Cwd: s.Cwd, CreatedAt: a.RequestedAt, Approval: a})
				}
			}
		}
	}
	return mustJSON(out), nil
}

// Follow suit une session : ses événements sont relevés auprès de la
// machine à partir du dernier numéro gardé, gardés dans l'historique
// local, puis livrés par OnEvent ; le suivi reprend seul au curseur après
// chaque coupure. Hors ligne, le suivi attend la connexion. Idempotent.
func (c *Core) Follow(machineID, sessionID string) error {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return err
	}
	if sessionID == "" {
		return errorf(CodeBadRequest, "session manquante")
	}
	return ml.follow(sessionID)
}

// Unfollow arrête le suivi d'une session. Son historique local reste.
func (c *Core) Unfollow(machineID, sessionID string) error {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return err
	}
	ml.unfollow(sessionID)
	return nil
}

// History lit l'historique local d'une session, hors ligne : au plus limit
// événements (1 à 1000) de numéro strictement supérieur à afterSeq, dans
// l'ordre (history_page).
func (c *Core) History(machineID, sessionID string, afterSeq, limit int64) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	page, err := c.st.history(machineID, sessionID, uint64(max(afterSeq, 0)), clampLimit(limit))
	if err != nil {
		return "", err
	}
	return mustJSON(page), nil
}

// HistoryBefore lit la page qui précède beforeSeq (0 : les plus récents),
// dans l'ordre croissant (history_page) ; More signale des événements plus
// anciens.
func (c *Core) HistoryBefore(machineID, sessionID string, beforeSeq, limit int64) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	page, err := c.st.historyBefore(machineID, sessionID, uint64(max(beforeSeq, 0)), clampLimit(limit))
	if err != nil {
		return "", err
	}
	return mustJSON(page), nil
}

// HistoryContext rend ce qui est encore ouvert juste avant l'événement
// beforeSeq (history_page, More toujours faux) : début du tour en cours,
// demandes d'approbation sans issue, appels d'outils et messages sans fin.
// Replié avant une page de HistoryBefore qui commence à beforeSeq, il donne
// le même état que le journal entier, sans le lire. Ces événements restent
// dans leur page d'origine : lue ensuite, elle les remplace.
func (c *Core) HistoryContext(machineID, sessionID string, beforeSeq int64) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	page, err := c.st.openBefore(machineID, sessionID, uint64(max(beforeSeq, 0)))
	if err != nil {
		return "", err
	}
	return mustJSON(page), nil
}

// LastSeq rend le dernier numéro gardé pour une session, 0 sinon.
func (c *Core) LastSeq(machineID, sessionID string) (int64, error) {
	if err := c.checkOpen(); err != nil {
		return 0, err
	}
	n, err := c.st.lastSeq(machineID, sessionID)
	return int64(n), err
}

func clampLimit(n int64) int {
	switch {
	case n <= 0:
		return 100
	case n > 1000:
		return 1000
	}
	return int(n)
}

// --- Données locales ---------------------------------------------------------

// StorageUsage rend la place occupée sur le téléphone (storage).
func (c *Core) StorageUsage() (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	u, err := c.st.usage()
	if err != nil {
		return "", err
	}
	u.FilesBytes = c.filesBytes()
	return mustJSON(u), nil
}

// PurgeMachineHistory efface l'historique local d'une machine. Ses
// sessions suivies reprennent depuis le début du journal de la machine :
// l'historique d'une machine connectée se resynchronise.
func (c *Core) PurgeMachineHistory(machineID string) error {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return err
	}
	return c.purge(machineID, []*machineLink{ml})
}

// PurgeHistory efface tout l'historique local. Les machines restent
// appairées et la file d'envoi est conservée.
func (c *Core) PurgeHistory() error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	c.mu.Lock()
	links := c.linkList()
	c.mu.Unlock()
	return c.purge("", links)
}

func (c *Core) purge(machine string, links []*machineLink) error {
	for _, ml := range links {
		ml.pauseFollows()
	}
	// Les événements reçus avant la pause sont gardés avant l'effacement.
	c.wr.flush(c)
	err := c.st.purgeEvents(machine)
	if err == nil {
		if cerr := c.st.compact(); cerr != nil {
			c.log.Warn("compaction impossible", "err", cerr)
		}
	}
	for _, ml := range links {
		ml.resumeFollows()
	}
	return err
}

// --- Rappels -----------------------------------------------------------------

// dispatcher appelle le Listener et le TransferListener depuis une seule
// goroutine, dans l'ordre.
type dispatcher struct {
	mu       sync.Mutex
	listener Listener
	transfer TransferListener
	queue    []func()
	wake     chan struct{}
	stop     chan struct{}
	done     chan struct{}
}

func newDispatcher(l Listener) *dispatcher {
	d := &dispatcher{listener: l, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	go d.run()
	return d
}

func (d *dispatcher) setListener(l Listener) {
	d.mu.Lock()
	d.listener = l
	d.mu.Unlock()
}

func (d *dispatcher) setTransferListener(l TransferListener) {
	d.mu.Lock()
	d.transfer = l
	d.mu.Unlock()
}

// post met en file un rappel du Listener, ignoré s'il n'y en a pas.
func (d *dispatcher) post(f func(Listener)) {
	d.enqueue(func() {
		d.mu.Lock()
		l := d.listener
		d.mu.Unlock()
		if l != nil {
			f(l)
		}
	})
}

// postTransfer met en file un rappel du TransferListener.
func (d *dispatcher) postTransfer(f func(TransferListener)) {
	d.enqueue(func() {
		d.mu.Lock()
		l := d.transfer
		d.mu.Unlock()
		if l != nil {
			f(l)
		}
	})
}

func (d *dispatcher) enqueue(f func()) {
	d.mu.Lock()
	d.queue = append(d.queue, f)
	d.mu.Unlock()
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *dispatcher) run() {
	defer close(d.done)
	for {
		select {
		case <-d.stop:
			return
		case <-d.wake:
		}
		for {
			d.mu.Lock()
			if len(d.queue) == 0 {
				d.mu.Unlock()
				break
			}
			f := d.queue[0]
			d.queue[0] = nil
			d.queue = d.queue[1:]
			d.mu.Unlock()
			f()
			select {
			case <-d.stop:
				return
			default:
			}
		}
	}
}

// closeGuard borne l'attente du rappel en cours à la fermeture.
var closeGuard = 5 * time.Second

// close arrête la diffusion ; les rappels en attente sont abandonnés, et
// aucun ne commence ensuite. Le rappel en cours, s'il y en a un, est
// attendu, au plus closeGuard : un rappel qui bloque (ou Close appelé
// depuis un rappel) ne fige pas la fermeture.
func (d *dispatcher) close() {
	close(d.stop)
	select {
	case <-d.done:
	case <-time.After(closeGuard):
	}
}

// --- Écriture de l'historique ------------------------------------------------

// writer regroupe les événements reçus pour les garder par lots : une
// transaction, donc une synchronisation du fichier, par lot.
type writer struct {
	mu    sync.Mutex
	queue []pendingEvent
	wake  chan struct{}
	// busy sérialise les lots.
	busy sync.Mutex
}

func (w *writer) push(p pendingEvent) {
	w.mu.Lock()
	w.queue = append(w.queue, p)
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (c *Core) writeLoop() {
	for {
		select {
		case <-c.ctx.Done():
			c.wr.flush(c)
			return
		case <-c.wr.wake:
			c.wr.flush(c)
		}
	}
}

// flush garde les événements en attente et livre ceux qui sont nouveaux.
func (w *writer) flush(c *Core) {
	w.busy.Lock()
	defer w.busy.Unlock()
	w.mu.Lock()
	queued := w.queue
	w.queue = nil
	w.mu.Unlock()
	batch := queued[:0]
	for _, p := range queued {
		if p.sub == nil || !p.sub.isStopped() {
			batch = append(batch, p)
		}
	}
	if len(batch) == 0 {
		return
	}
	added, err := c.st.appendEvents(batch)
	if err != nil {
		// Rien n'est gardé : les suivis concernés reprennent au dernier
		// numéro gardé, pour ne rien perdre.
		c.log.Error("historique local", "err", err)
		c.restartFollowsOf(batch)
		return
	}
	c.up.note(added)
	for _, p := range added {
		ev := eventView{MachineID: p.machine, SessionID: p.session, Seq: p.ev.Seq, Time: p.ev.Time, Event: p.ev.Event, Gap: p.ev.Gap}
		js := mustJSON(ev)
		machine, session := p.machine, p.session
		c.disp.post(func(l Listener) { l.OnEvent(machine, session, js) })
		if ev.Event.Kind == proto.EventTurnEnded {
			if ml, err := c.linkOf(machine); err == nil {
				ml.turnEnded(session, ev.Event.TurnID)
			}
		}
	}
}

func (c *Core) restartFollowsOf(batch []pendingEvent) {
	seen := map[[2]string]bool{}
	for _, p := range batch {
		k := [2]string{p.machine, p.session}
		if seen[k] {
			continue
		}
		seen[k] = true
		if ml, err := c.linkOf(p.machine); err == nil {
			ml.restartFollow(p.session)
		}
	}
}
