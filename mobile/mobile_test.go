package mobile

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/journal/journaltest"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/remote"
	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

// Les tests font tourner un vrai démon dans le processus (registre,
// socket local et accès distant libp2p sur la boucle locale) avec
// l'adaptateur de test, sans mDNS ni rendez-vous. Tous les chemins sont
// temporaires.

// daemon est une machine de test.
type daemon struct {
	env     *conformance.Env
	devices *pairing.Devices
	key     string
	addr    string
	node    *remote.Node
	session string
	// cwd est le répertoire de travail de la session.
	cwd string
}

// freePort rend un port TCP libre de la boucle locale, pour qu'une machine
// redémarrée garde son adresse.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func newDaemon(t *testing.T) *daemon {
	t.Helper()
	return newDaemonWith(t, 0)
}

// newDaemonWith monte une machine dont les fichiers peuvent atteindre
// maxFile octets (0 : la borne de la suite de conformance).
func newDaemonWith(t *testing.T, maxFile int64) *daemon {
	t.Helper()
	env := conformance.NewEnv(t)
	if maxFile > 0 {
		env.FileOptions.MaxSize = maxFile
		env.Restart(t)
	}
	devices, err := pairing.NewDevices(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{
		env: env, devices: devices,
		key:  filepath.Join(t.TempDir(), "identity.key"),
		addr: fmt.Sprintf("/ip4/127.0.0.1/tcp/%d", freePort(t)),
		cwd:  t.TempDir(),
	}
	d.start(t)
	t.Cleanup(func() { d.stop() })
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan *testadapter.Adapter, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		testadapter.Serve(ctx, testadapter.Config{Socket: env.Socket, Cwd: d.cwd, Step: 20 * time.Millisecond}, func(a *testadapter.Adapter) { ready <- a })
	}()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case a := <-ready:
		d.session = a.SessionID
	case <-time.After(10 * time.Second):
		t.Fatal("adaptateur de test absent")
	}
	return d
}

// start démarre l'accès distant, avec la même identité et la même adresse
// à chaque fois.
func (d *daemon) start(t *testing.T) {
	t.Helper()
	n := remote.New(remote.Options{
		Registry: d.env.Registry, Files: d.env.Files, Devices: d.devices, Name: "poste",
		ListenAddrs: []string{d.addr}, PublicReachable: true, KeyFile: d.key,
	})
	var err error
	for range 50 {
		if err = n.Start(); err == nil {
			break
		}
		// Le port peut rester pris un instant après un arrêt.
		time.Sleep(100 * time.Millisecond)
		n = remote.New(remote.Options{
			Registry: d.env.Registry, Files: d.env.Files, Devices: d.devices, Name: "poste",
			ListenAddrs: []string{d.addr}, PublicReachable: true, KeyFile: d.key,
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	d.node = n
}

func (d *daemon) stop() {
	if d.node != nil {
		d.node.Close()
		d.node = nil
	}
}

// prompt envoie une instruction par le socket local et attend son issue.
func (d *daemon) prompt(t *testing.T, id, text string) {
	t.Helper()
	lc := d.env.Dial(t)
	ch, err := lc.Prompt(proto.Prompt{CommandID: id, SessionID: d.session, Content: proto.TextContent(text)})
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(10 * time.Second)
	for {
		select {
		case a, ok := <-ch:
			if !ok {
				t.Fatal("accusé absent")
			}
			if a.Status != proto.AckReceived {
				if a.Status != proto.AckAccepted {
					t.Fatalf("instruction %s : %+v", id, a)
				}
				d.waitStarted(t, id)
				return
			}
		case <-timeout:
			t.Fatal("accusé absent")
		}
	}
}

// waitIdle attend la fin du tour en cours de la session.
// waitStarted attend que le message de la commande id soit au journal :
// l'accusé précède le tour, et une session encore au repos à l'accusé
// ferait passer waitIdle avant le tour de l'instruction.
func (d *daemon) waitStarted(t *testing.T, id string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if info, _ := d.env.Registry.Get(d.session); info.LastSeq > 0 && userMessages(d.journal(t), id) > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("instruction %s jamais commencée", id)
		}
	}
}

func (d *daemon) waitIdle(t *testing.T) proto.SessionInfo {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if info, _ := d.env.Registry.Get(d.session); info.State == proto.StateIdle {
			return info
		}
		if time.Now().After(deadline) {
			t.Fatal("tour sans fin")
		}
	}
}

// journal lit le journal entier de la session auprès du démon.
func (d *daemon) journal(t *testing.T) []proto.Record {
	t.Helper()
	info, _ := d.env.Registry.Get(d.session)
	lc := d.env.Dial(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sub, err := lc.Subscribe(ctx, d.session, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []proto.Record
	for len(out) == 0 || out[len(out)-1].Seq < info.LastSeq {
		select {
		case r := <-sub.Records():
			out = append(out, r)
		case <-ctx.Done():
			t.Fatal("journal incomplet")
		}
	}
	return out
}

// userMessages compte les messages utilisateur d'une commande.
func userMessages(recs []proto.Record, commandID string) int {
	n := 0
	for _, r := range recs {
		e := r.Event
		if e.Kind == proto.EventMessageStarted && e.Role == proto.RoleUser && e.Origin != nil && e.Origin.CommandID == commandID {
			n++
		}
	}
	return n
}

// recorder est un Listener qui garde tout ce qu'il reçoit.
type recorder struct {
	mu           sync.Mutex
	machines     []machineView
	links        map[string][]string
	sessions     map[string][]sessionView
	events       map[string][]eventView
	ended        map[string]failure
	commands     map[string]commandView
	interrupting map[string]string
	steps        []string
}

func newRecorder() *recorder {
	return &recorder{
		links: map[string][]string{}, sessions: map[string][]sessionView{},
		events: map[string][]eventView{}, ended: map[string]failure{},
		commands: map[string]commandView{}, interrupting: map[string]string{},
	}
}

func decode[T any](t *testing.T, js string) T {
	var v T
	if err := json.Unmarshal([]byte(js), &v); err != nil {
		panic(fmt.Sprintf("%v : %s", err, js))
	}
	return v
}

func (r *recorder) OnMachines(js string) {
	var v []machineView
	_ = json.Unmarshal([]byte(js), &v)
	r.mu.Lock()
	r.machines = v
	r.mu.Unlock()
}

func (r *recorder) OnLinkState(machine, state, _ string) {
	r.mu.Lock()
	r.links[machine] = append(r.links[machine], state)
	r.mu.Unlock()
}

func (r *recorder) OnSessions(machine, js string) {
	var v []sessionView
	_ = json.Unmarshal([]byte(js), &v)
	r.mu.Lock()
	r.sessions[machine] = v
	r.mu.Unlock()
}

func (r *recorder) OnEvent(machine, session, js string) {
	var v eventView
	_ = json.Unmarshal([]byte(js), &v)
	r.mu.Lock()
	r.events[machine+"/"+session] = append(r.events[machine+"/"+session], v)
	r.mu.Unlock()
}

func (r *recorder) OnFollowEnded(machine, session, js string) {
	var v failure
	_ = json.Unmarshal([]byte(js), &v)
	r.mu.Lock()
	r.ended[machine+"/"+session] = v
	r.mu.Unlock()
}

func (r *recorder) OnCommand(js string) {
	var v commandView
	_ = json.Unmarshal([]byte(js), &v)
	r.mu.Lock()
	r.commands[v.ID] = v
	r.mu.Unlock()
}

func (r *recorder) OnInterrupting(machine, session, turn string) {
	r.mu.Lock()
	r.interrupting[machine+"/"+session] = turn
	r.mu.Unlock()
}

func (r *recorder) OnPairingStep(step string) {
	r.mu.Lock()
	r.steps = append(r.steps, step)
	r.mu.Unlock()
}

// wait attend que cond, appelée sous le verrou, soit vraie.
func (r *recorder) wait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		r.mu.Lock()
		ok := cond()
		r.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("attente trop longue : %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// lastSeq rend le dernier numéro livré pour une session.
func (r *recorder) lastSeq(key string) uint64 {
	evs := r.events[key]
	if len(evs) == 0 {
		return 0
	}
	return evs[len(evs)-1].Seq
}

const testOptions = `{"listen_addrs":["/ip4/127.0.0.1/tcp/0"],"mdns":false,"session_poll_ms":200,"command_timeout_ms":20000}`

func openCore(t *testing.T, dir string, l Listener) *Core {
	t.Helper()
	c, err := Open(dir, "Pixel", testOptions, l)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// pair appaire le cœur avec la machine par le contenu du QR code.
func pair(t *testing.T, c *Core, d *daemon) machineView {
	t.Helper()
	p, err := d.node.StartPairing(time.Minute, 0)
	if err != nil {
		t.Fatal(err)
	}
	js, err := c.Pair(p.Offer().Invite)
	if err != nil {
		t.Fatal(err)
	}
	res := decode[pairResult](t, js)
	if res.Outcome != PairSucceeded || res.Machine == nil || res.Machine.ID != d.node.PeerID() {
		t.Fatalf("appairage : %s", js)
	}
	// La machine répond juste avant de clore l'offre : une seconde procédure
	// ouverte dans l'intervalle serait refusée.
	waitFor(t, "clôture de l'offre", func() bool { return !d.node.RemoteStatus().Pairing })
	return *res.Machine
}

func connected(r *recorder, machine string) bool {
	for _, m := range r.machines {
		if m.ID == machine {
			return m.Link.State == LinkDirect || m.Link.State == LinkRelayed
		}
	}
	return false
}

func history(t *testing.T, c *Core, machine, session string) []eventView {
	t.Helper()
	var out []eventView
	var after int64
	for {
		js, err := c.History(machine, session, after, 7)
		if err != nil {
			t.Fatal(err)
		}
		page := decode[historyPage](t, js)
		out = append(out, page.Events...)
		if !page.More {
			return out
		}
		after = int64(page.Events[len(page.Events)-1].Seq)
	}
}

// checkContiguous vérifie un historique depuis 1, sans doublon ni autre trou
// que ceux que laisse le rangement du journal.
func checkContiguous(t *testing.T, what string, evs []eventView) {
	t.Helper()
	recs := make([]proto.Record, len(evs))
	for i, e := range evs {
		recs[i] = proto.Record{Seq: e.Seq, Event: e.Event}
	}
	if err := journaltest.Holes(recs, 0); err != nil {
		t.Fatalf("%s : %v", what, err)
	}
}

// Appairage par le QR code, liste des sessions, suivi, instruction et
// réponse de l'agent, historique lisible ; une même commande n'est créée
// qu'une fois.
func TestPairFollowAndInstruct(t *testing.T) {
	d := newDaemon(t)
	r := newRecorder()
	c := openCore(t, t.TempDir(), r)
	m := pair(t, c, d)
	if m.Name != "poste" || m.ProposedName != "poste" {
		t.Fatalf("machine : %+v", m)
	}
	r.wait(t, "étapes de l'appairage", func() bool { return len(r.steps) == 4 })
	if strings.Join(r.steps, ",") != "code_read,machine_found,secure_exchange,registration" {
		t.Fatalf("étapes : %v", r.steps)
	}
	if devs := d.node.Devices(); len(devs) != 1 || devs[0].Name != "Pixel" || devs[0].ID != c.DeviceID() {
		t.Fatalf("appareils : %+v", devs)
	}
	// Le même téléphone s'appaire de nouveau : pas de doublon.
	p, _ := d.node.StartPairing(time.Minute, 0)
	js, _ := c.Pair(p.Offer().Invite)
	if res := decode[pairResult](t, js); res.Outcome != PairAlreadyPaired {
		t.Fatalf("second appairage : %s", js)
	}
	r.wait(t, "connexion", func() bool { return connected(r, m.ID) })
	r.wait(t, "sessions", func() bool { return len(r.sessions[m.ID]) == 1 && r.sessions[m.ID][0].ID == d.session })
	list := decode[[]sessionView](t, must(c.Sessions(m.ID)))
	if len(list) != 1 || list[0].MachineID != m.ID || list[0].Agent.Name != testadapter.Name {
		t.Fatalf("sessions : %+v", list)
	}

	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	cmd := decode[commandView](t, must(c.SendInstruction(m.ID, d.session, "c1", "bonjour\nà toi", "", "")))
	if cmd.State != CommandQueued || cmd.Delivery != proto.DeliveryStandard {
		t.Fatalf("commande : %+v", cmd)
	}
	// Double activation : rien de plus.
	again := decode[commandView](t, must(c.SendInstruction(m.ID, d.session, "c1", "bonjour\nà toi", "", "")))
	if again.Order != cmd.Order {
		t.Fatalf("doublon : %+v", again)
	}
	r.wait(t, "commande acceptée", func() bool { return r.commands["c1"].State == CommandAccepted })
	d.waitStarted(t, "c1")
	info := d.waitIdle(t)
	key := m.ID + "/" + d.session
	r.wait(t, "événements", func() bool { return r.lastSeq(key) == info.LastSeq })
	r.mu.Lock()
	evs := append([]eventView(nil), r.events[key]...)
	r.mu.Unlock()
	checkContiguous(t, "direct", evs)
	var user, turnEnd bool
	for _, e := range evs {
		if e.Event.Kind == proto.EventMessageStarted && e.Event.Role == proto.RoleUser && e.Event.Origin != nil && e.Event.Origin.CommandID == "c1" {
			if e.Event.Origin.Client != "Pixel" || e.Event.Content[0].Text != "bonjour\nà toi" {
				t.Fatalf("message : %+v", e.Event)
			}
			user = true
		}
		turnEnd = turnEnd || e.Event.Kind == proto.EventTurnEnded
	}
	if !user || !turnEnd {
		t.Fatalf("événements : %+v", evs)
	}
	h := history(t, c, m.ID, d.session)
	if len(h) > len(evs) || h[len(h)-1].Seq != evs[len(evs)-1].Seq {
		t.Fatalf("historique : %d événements, %d livrés", len(h), len(evs))
	}
	checkContiguous(t, "historique", h)
	if n := must(c.LastSeq(m.ID, d.session)); n != int64(info.LastSeq) {
		t.Fatalf("dernier numéro : %d", n)
	}
	// Page précédente : les plus récents, dans l'ordre.
	before := decode[historyPage](t, must(c.HistoryBefore(m.ID, d.session, 0, 3)))
	if len(before.Events) != 3 || !before.More || before.Events[2].Seq != info.LastSeq {
		t.Fatalf("page précédente : %+v", before)
	}
	if n := userMessages(d.journal(t), "c1"); n != 1 {
		t.Fatalf("%d messages pour c1", n)
	}

	// Mise à la suite et réorientation, connectées.
	decode[commandView](t, must(c.SendInstruction(m.ID, d.session, "c2", "ensuite", proto.DeliveryFollowUp, "")))
	r.wait(t, "mise à la suite", func() bool { return r.commands["c2"].State == CommandAccepted })
	decode[commandView](t, must(c.SendInstruction(m.ID, d.session, "c3", "autrement", proto.DeliverySteer, "")))
	r.wait(t, "réorientation", func() bool { return r.commands["c3"].State == CommandAccepted })
	d.waitStarted(t, "c2")
	d.waitStarted(t, "c3")
	// Réorientation d'un tour fini : jamais transmise.
	d.waitIdle(t)
	decode[commandView](t, must(c.SendInstruction(m.ID, d.session, "c4", "trop tard", proto.DeliverySteer, "t-fini")))
	r.wait(t, "réorientation périmée", func() bool {
		x := r.commands["c4"]
		return x.State == CommandFailed && x.Failure != nil && x.Failure.Code == proto.CodeTurnEnded
	})
	if n := userMessages(d.journal(t), "c4"); n != 0 {
		t.Fatal("réorientation périmée transmise")
	}
	// Arguments refusés.
	if _, err := c.SendInstruction(m.ID, d.session, "c5", "  \n", "", ""); CodeOf(err.Error()) != CodeBadRequest {
		t.Fatalf("instruction vide : %v", err)
	}
	if _, err := c.SendInstruction("inconnue", d.session, "c6", "x", "", ""); CodeOf(err.Error()) != CodeUnknownMachine {
		t.Fatalf("machine inconnue : %v", err)
	}
	// Renommage local.
	mv := decode[machineView](t, must(c.RenameMachine(m.ID, "Bureau")))
	if mv.Name != "Bureau" || mv.ProposedName != "poste" {
		t.Fatalf("renommage : %+v", mv)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Code faux, code mal formé, code seul sans moyen de trouver la machine :
// des issues, pas des erreurs.
func TestPairingFailures(t *testing.T) {
	d := newDaemon(t)
	r := newRecorder()
	c := openCore(t, t.TempDir(), r)
	p, err := d.node.StartPairing(time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}
	inv, code, err := pairing.ParseInvite(p.Offer().Invite)
	if err != nil {
		t.Fatal(err)
	}
	bad := code
	bad.Words[0], bad.Words[1] = bad.Words[1], bad.Words[0]
	if bad == code {
		bad.Words[2] = "zebre"
	}
	inv.Code = bad.String()
	res := decode[pairResult](t, must(c.Pair(inv.String())))
	if res.Outcome != PairAttemptFailed || res.Remaining == nil || *res.Remaining != 2 || res.Code != bad.String() {
		t.Fatalf("code faux : %+v", res)
	}
	res = decode[pairResult](t, must(c.Pair("pas un code")))
	if res.Outcome != PairFailed || res.Failure.Code != CodeBadCode {
		t.Fatalf("code mal formé : %+v", res)
	}
	res = decode[pairResult](t, must(c.Pair(code.String())))
	if res.Outcome != PairFailed || res.Failure.Code != CodeMachineNotFound {
		t.Fatalf("code seul : %+v", res)
	}
	p.Cancel()
	res = decode[pairResult](t, must(c.Pair(p.Offer().Invite)))
	if res.Outcome != PairExpired {
		t.Fatalf("procédure close : %+v", res)
	}
	if len(d.node.Devices()) != 0 || len(c.cl.Machines()) != 0 {
		t.Fatal("appareil appairé sur un échec")
	}
}

// Approbation : la première décision l'emporte, une décision tardive
// rend l'issue effective. Interruption : le tour reste « en cours
// d'interruption » jusqu'à sa fin ; une seconde interruption est refusée.
func TestApprovalAndInterrupt(t *testing.T) {
	d := newDaemon(t)
	r := newRecorder()
	c := openCore(t, t.TempDir(), r)
	m := pair(t, c, d)
	r.wait(t, "connexion", func() bool { return connected(r, m.ID) })
	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	must(c.SendInstruction(m.ID, d.session, "a1", "approve", "", ""))
	var pending []pendingApproval
	r.wait(t, "demande en attente", func() bool {
		pending = decode[[]pendingApproval](t, must(c.PendingApprovals()))
		return len(pending) == 1
	})
	ap := pending[0]
	if ap.MachineID != m.ID || ap.SessionID != d.session || ap.Approval.ToolCall == nil || ap.CreatedAt == nil || time.Since(*ap.CreatedAt) > time.Minute {
		t.Fatalf("demande : %+v", ap)
	}
	r.wait(t, "compteur de la machine", func() bool { return len(r.machines) == 1 && r.machines[0].PendingApprovals == 1 })
	res := decode[approvalResult](t, must(c.ReplyApproval(m.ID, "", ap.Approval.ID, proto.DecisionAccept, "")))
	if res.Outcome != ApprovalApplied {
		t.Fatalf("décision : %+v", res)
	}
	late := decode[approvalResult](t, must(c.ReplyApproval(m.ID, d.session, ap.Approval.ID, proto.DecisionDeny, "")))
	if late.Outcome != ApprovalRejected || late.Resolution == nil || late.Resolution.Outcome != proto.OutcomeAccepted || late.Resolution.DecidedBy.Client != "Pixel" {
		t.Fatalf("décision tardive : %+v", late)
	}
	unknown := decode[approvalResult](t, must(c.ReplyApproval(m.ID, "", "inconnue", proto.DecisionAccept, "")))
	if unknown.Outcome != ApprovalFailed || unknown.Failure.Code != proto.CodeUnknownApproval {
		t.Fatalf("demande inconnue : %+v", unknown)
	}
	d.waitIdle(t)

	// Interruption d'un tour lent, désigné par son turn_started.
	key := m.ID + "/" + d.session
	r.mu.Lock()
	from := len(r.events[key])
	r.mu.Unlock()
	must(c.SendInstruction(m.ID, d.session, "s1", "slow, très lentement", "", ""))
	var turn string
	r.wait(t, "tour lent", func() bool {
		for _, e := range r.events[key][from:] {
			if e.Event.Kind == proto.EventTurnStarted {
				turn = e.Event.TurnID
			}
		}
		return turn != ""
	})
	ir := decode[interruptResult](t, must(c.Interrupt(m.ID, d.session, turn, "")))
	if ir.Outcome != InterruptRequested {
		t.Fatalf("interruption : %+v", ir)
	}
	if got := must(c.Interrupting(m.ID, d.session)); got != turn && got != "" {
		t.Fatalf("en cours d'interruption : %q", got)
	}
	r.wait(t, "fin du tour interrompu", func() bool {
		for _, e := range r.events[key][from:] {
			if e.Event.Kind == proto.EventTurnEnded && e.Event.StopReason == proto.StopCancelled {
				return r.interrupting[key] == ""
			}
		}
		return false
	})
	again := decode[interruptResult](t, must(c.Interrupt(m.ID, d.session, turn, "")))
	if again.Outcome != InterruptRefused || again.Failure.Code != proto.CodeTurnEnded {
		t.Fatalf("seconde interruption : %+v", again)
	}
}

// Modèles : l'appareil liste, cherche et change ; le changement paraît dans
// la session et le journal avec son nom. Hors ligne, rien n'est gardé.
func TestModels(t *testing.T) {
	d := newDaemon(t)
	r := newRecorder()
	c := openCore(t, t.TempDir(), r)
	m := pair(t, c, d)
	r.wait(t, "connexion", func() bool { return connected(r, m.ID) })
	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	all := decode[modelsPage](t, must(c.Models(m.ID, d.session, "", 0, 0)))
	if all.Total != 2 || !all.Models[0].Current || !all.Models[0].Favorite {
		t.Fatalf("modèles : %+v", all)
	}
	mini := decode[modelsPage](t, must(c.Models(m.ID, d.session, "MINI", 0, 0)))
	if mini.Total != 1 {
		t.Fatalf("recherche : %+v", mini)
	}
	if res := decode[changeResult](t, must(c.SetModel(m.ID, d.session, mini.Models[0].ID, ""))); res.Outcome != ChangeApplied {
		t.Fatalf("modèle : %+v", res)
	}
	for id, code := range map[string]string{"scripted/locked": proto.CodeModelUnavailable, "x/y": proto.CodeUnknownModel} {
		if res := decode[changeResult](t, must(c.SetModel(m.ID, d.session, id, ""))); res.Outcome != ChangeRefused || res.Failure.Code != code {
			t.Errorf("%s : %+v", id, res)
		}
	}
	if res := decode[changeResult](t, must(c.SetReasoning(m.ID, d.session, "high", ""))); res.Outcome != ChangeRefused || res.Failure.Code != proto.CodeUnknownLevel {
		t.Errorf("niveau sur un modèle qui n'en a pas : %+v", res)
	}
	if res := decode[changeResult](t, must(c.SetTitle(m.ID, d.session, " Refonte du menu ", ""))); res.Outcome != ChangeApplied {
		t.Errorf("titre : %+v", res)
	}
	key := m.ID + "/" + d.session
	r.wait(t, "changement vu", func() bool {
		seen := false
		for _, e := range r.events[key] {
			seen = seen || e.Event.Kind == proto.EventSessionUpdated && e.Event.Model == "scripted/mini" && e.Event.Origin.Client == "Pixel"
		}
		for _, s := range r.sessions[m.ID] {
			if s.ID == d.session {
				return seen && s.Title == "Refonte du menu" && s.Model == "scripted/mini" && s.Reasoning == nil && !s.HasCapability(proto.CapImages)
			}
		}
		return false
	})
	d.stop()
	r.wait(t, "hors ligne", func() bool { return !connected(r, m.ID) })
	if res := decode[changeResult](t, must(c.SetModel(m.ID, d.session, "scripted/echo", ""))); res.Outcome != ChangeRefused || res.Failure.Code != CodeMachineUnreachable {
		t.Errorf("hors ligne : %+v", res)
	}
	if _, err := c.Models(m.ID, d.session, "", 0, 0); err == nil || CodeOf(err.Error()) != CodeMachineUnreachable {
		t.Errorf("liste hors ligne : %v", err)
	}
}

// Un dialogue local se voit dans la session, puis en disparaît.
func TestLocalPrompt(t *testing.T) {
	d := newDaemon(t)
	r := newRecorder()
	c := openCore(t, t.TempDir(), r)
	m := pair(t, c, d)
	r.wait(t, "connexion", func() bool { return connected(r, m.ID) })
	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	session := func() sessionView {
		for _, s := range decode[[]sessionView](t, must(c.Sessions(m.ID))) {
			if s.ID == d.session {
				return s
			}
		}
		return sessionView{}
	}
	must(c.SendInstruction(m.ID, d.session, "a1", "slow local-prompt", "", ""))
	r.wait(t, "dialogue ouvert", func() bool {
		s := session()
		return s.LocalPrompt != nil && s.LocalPrompt.Title != "" && s.LocalPrompt.OpenedAt != nil && s.State == proto.StateRunning
	})
	r.wait(t, "dialogue fermé", func() bool { return session().LocalPrompt == nil })
	d.waitIdle(t)
}

// Questions de l'agent : l'appareil répond, une réponse tardive est
// rejetée, une réponse donnée au terminal ferme le questionnaire ici aussi.
// La liste de tâches suit.
func TestQuestionsAndTasks(t *testing.T) {
	d := newDaemon(t)
	r := newRecorder()
	c := openCore(t, t.TempDir(), r)
	m := pair(t, c, d)
	r.wait(t, "connexion", func() bool { return connected(r, m.ID) })
	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	session := func() sessionView {
		for _, s := range decode[[]sessionView](t, must(c.Sessions(m.ID))) {
			if s.ID == d.session {
				return s
			}
		}
		return sessionView{}
	}
	must(c.SendInstruction(m.ID, d.session, "a1", "ask tasks", "", ""))
	r.wait(t, "question en attente", func() bool { return len(session().Questions) == 1 })
	id := session().Questions[0].ID
	bad := decode[questionResult](t, must(c.AnswerQuestions(m.ID, d.session, id, `{"answers":[{"question":0,"options":[1]}]}`, "")))
	if bad.Outcome != QuestionFailed || bad.Failure.Code != proto.CodeBadRequest {
		t.Fatalf("réponse incomplète : %+v", bad)
	}
	good := `{"answers":[{"question":0,"options":[1]},{"question":1,"options":[0,2],"text":"et plus"}],"note":"vite"}`
	if res := decode[questionResult](t, must(c.AnswerQuestions(m.ID, d.session, id, good, ""))); res.Outcome != QuestionApplied {
		t.Fatalf("réponse : %+v", res)
	}
	if late := decode[questionResult](t, must(c.AnswerQuestions(m.ID, d.session, id, `{"decline":true}`, ""))); late.Outcome != QuestionRejected {
		t.Fatalf("réponse tardive : %+v", late)
	}
	r.wait(t, "tâches", func() bool { s := session(); return s.Tasks != nil && len(s.Tasks.Items) == 2 && len(s.Questions) == 0 })
	d.waitIdle(t)
	must(c.SendInstruction(m.ID, d.session, "a2", "ask local", "", ""))
	key := m.ID + "/" + d.session
	r.wait(t, "réponse au terminal", func() bool {
		for _, e := range r.events[key] {
			if e.Event.Kind == proto.EventQuestionClosed && e.Event.Questionnaire.Resolution.DecidedBy.Kind == proto.DeciderLocalUI {
				return true
			}
		}
		return false
	})
	d.waitIdle(t)
}

// Coupure de la machine pendant le suivi : hors ligne, l'historique se
// lit, une instruction est mise en file (et survit à la fermeture du
// cœur), une réorientation, une approbation et une interruption sont
// refusées sans être gardées. Au retour, le suivi reprend au dernier
// numéro gardé, sans perte ni doublon, et l'instruction part une seule
// fois.
func TestOfflineQueueAndResume(t *testing.T) {
	d := newDaemon(t)
	r := newRecorder()
	dir := t.TempDir()
	c := openCore(t, dir, r)
	m := pair(t, c, d)
	key := m.ID + "/" + d.session
	r.wait(t, "connexion", func() bool { return connected(r, m.ID) })
	r.wait(t, "sessions", func() bool { return len(r.sessions[m.ID]) == 1 })
	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	d.prompt(t, "p1", "premier")
	info := d.waitIdle(t)
	r.wait(t, "premier tour", func() bool { return r.lastSeq(key) == info.LastSeq })
	before := info.LastSeq

	// La machine disparaît ; la session continue sans elle.
	d.stop()
	r.wait(t, "hors ligne", func() bool { return !connected(r, m.ID) })
	d.prompt(t, "p2", "deuxième")
	d.waitIdle(t)
	d.prompt(t, "p3", "troisième")
	d.waitIdle(t)

	h := history(t, c, m.ID, d.session)
	if h[len(h)-1].Seq != before {
		t.Fatalf("historique hors ligne : %d événements", len(h))
	}
	checkContiguous(t, "historique hors ligne", h)
	cmd := decode[commandView](t, must(c.SendInstruction(m.ID, d.session, "q1", "hors ligne", "", "")))
	if cmd.State != CommandQueued {
		t.Fatalf("instruction hors ligne : %+v", cmd)
	}
	steer := decode[commandView](t, must(c.SendInstruction(m.ID, d.session, "q2", "réoriente", proto.DeliverySteer, "")))
	if steer.State != CommandFailed || steer.Failure.Code != CodeMachineUnreachable {
		t.Fatalf("réorientation hors ligne : %+v", steer)
	}
	ar := decode[approvalResult](t, must(c.ReplyApproval(m.ID, d.session, "x", proto.DecisionAccept, "")))
	if ar.Outcome != ApprovalFailed || ar.Failure.Code != CodeMachineUnreachable {
		t.Fatalf("approbation hors ligne : %+v", ar)
	}
	ir := decode[interruptResult](t, must(c.Interrupt(m.ID, d.session, "t1", "")))
	if ir.Outcome != InterruptRefused || ir.Failure.Code != CodeMachineUnreachable {
		t.Fatalf("interruption hors ligne : %+v", ir)
	}
	qr := decode[questionResult](t, must(c.AnswerQuestions(m.ID, d.session, "x", `{"decline":true}`, "")))
	if qr.Outcome != QuestionFailed || qr.Failure.Code != CodeMachineUnreachable {
		t.Fatalf("réponse hors ligne : %+v", qr)
	}
	outbox := decode[[]commandView](t, must(c.Outbox()))
	if len(outbox) != 1 || outbox[0].ID != "q1" {
		t.Fatalf("file d'envoi : %+v", outbox)
	}

	// Le cœur est fermé puis rouvert, toujours hors ligne : la file et
	// l'historique restent.
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	r2 := newRecorder()
	c2 := openCore(t, dir, r2)
	outbox = decode[[]commandView](t, must(c2.Outbox()))
	if len(outbox) != 1 || outbox[0].ID != "q1" || outbox[0].State != CommandQueued {
		t.Fatalf("file d'envoi rouverte : %+v", outbox)
	}
	if got := decode[[]sessionView](t, must(c2.Sessions(m.ID))); len(got) != 1 {
		t.Fatalf("sessions hors ligne : %+v", got)
	}
	if err := c2.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}

	// La machine revient ; le réseau du téléphone aussi.
	d.start(t)
	c2.SetNetworkAvailable(false)
	c2.SetNetworkAvailable(true)
	r2.wait(t, "instruction en file acceptée", func() bool { return r2.commands["q1"].State == CommandAccepted })
	d.waitStarted(t, "q1")
	final := d.waitIdle(t)
	r2.wait(t, "reprise", func() bool { return r2.lastSeq(key) == final.LastSeq })
	r2.mu.Lock()
	live := append([]eventView(nil), r2.events[key]...)
	q1 := r2.commands["q1"]
	r2.mu.Unlock()
	if len(live) == 0 || live[0].Seq != before+1 {
		t.Fatalf("reprise au curseur : %d événements, attendu à partir de %d", len(live), before+1)
	}
	h = history(t, c2, m.ID, d.session)
	checkContiguous(t, "historique repris", h)
	if h[len(h)-1].Seq != final.LastSeq {
		t.Fatalf("historique repris jusqu'à %d sur %d", h[len(h)-1].Seq, final.LastSeq)
	}
	if q1.Attempts != 1 {
		t.Fatalf("tentatives : %d", q1.Attempts)
	}
	j := d.journal(t)
	if userMessages(j, "q1") != 1 || userMessages(j, "q2") != 0 {
		t.Fatalf("instructions transmises : q1 %d, q2 %d", userMessages(j, "q1"), userMessages(j, "q2"))
	}
	if len(decode[[]commandView](t, must(c2.Outbox()))) != 0 {
		t.Fatal("file d'envoi non vide")
	}
	// Nouvel essai manuel de la réorientation refusée : nouvel
	// identifiant, puis suppression de la commande.
	retried := decode[commandView](t, must(c2.RetryCommand("q2", "q2b")))
	if retried.ID != "q2b" || retried.Text != "réoriente" {
		t.Fatalf("nouvel essai : %+v", retried)
	}
	r2.wait(t, "nouvel essai accepté", func() bool { return r2.commands["q2b"].State == CommandAccepted })
	if err := c2.DeleteCommand("q2b"); err != nil {
		t.Fatal(err)
	}
	if got := decode[[]commandView](t, must(c2.Commands(m.ID, d.session))); len(got) != 1 || got[0].ID != "q1" {
		t.Fatalf("commandes : %+v", got)
	}
	r2.mu.Lock()
	states := r2.links[m.ID]
	r2.mu.Unlock()
	t.Logf("états du lien : %v", states)
}

// Une commande dont l'accusé final s'est perdu dans une coupure est
// renvoyée avec le même identifiant : le démon ne l'applique pas deux
// fois et rend son issue.
func TestResendAfterCutIsIdempotent(t *testing.T) {
	d := newDaemon(t)
	r := newRecorder()
	c := openCore(t, t.TempDir(), r)
	m := pair(t, c, d)
	// La machine a déjà reçu et appliqué la commande ; le téléphone n'en
	// a pas vu l'issue.
	d.prompt(t, "lost-1", "déjà reçue")
	d.waitIdle(t)
	now := time.Now().UTC()
	c.cmdMu.Lock()
	err := c.st.putCommand(&commandView{
		ID: "lost-1", MachineID: m.ID, SessionID: d.session, Text: "déjà reçue",
		Delivery: proto.DeliveryStandard, State: CommandReceived, Attempts: 1,
		CreatedAt: now, UpdatedAt: now,
	})
	c.cmdMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Reconnect(m.ID); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "issue", func() bool { return r.commands["lost-1"].State == CommandAccepted })
	if n := userMessages(d.journal(t), "lost-1"); n != 1 {
		t.Fatalf("%d messages pour une commande renvoyée", n)
	}
	if r.commands["lost-1"].Attempts != 2 {
		t.Fatalf("tentatives : %+v", r.commands["lost-1"])
	}
}

// Purge : par machine et totale, la place occupée baisse, les machines et
// la file restent, et la session suivie se resynchronise. Oubli : tout ce
// qui concerne la machine disparaît.
func TestPurgeAndForget(t *testing.T) {
	d := newDaemon(t)
	r := newRecorder()
	c := openCore(t, t.TempDir(), r)
	m := pair(t, c, d)
	key := m.ID + "/" + d.session
	r.wait(t, "connexion", func() bool { return connected(r, m.ID) })
	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		d.prompt(t, fmt.Sprintf("p%d", i), "remplissage "+strings.Repeat("x", 2000))
		d.waitIdle(t)
	}
	info := d.waitIdle(t)
	r.wait(t, "événements", func() bool { return r.lastSeq(key) == info.LastSeq })
	full := decode[storageView](t, must(c.StorageUsage()))
	if full.Events == 0 || full.Events > int64(info.LastSeq) || full.HistoryBytes == 0 || full.DatabaseBytes == 0 {
		t.Fatalf("place occupée : %+v", full)
	}
	if err := c.Unfollow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	if err := c.PurgeMachineHistory(m.ID); err != nil {
		t.Fatal(err)
	}
	empty := decode[storageView](t, must(c.StorageUsage()))
	if empty.Events != 0 || empty.HistoryBytes != 0 || empty.DatabaseBytes > full.DatabaseBytes {
		t.Fatalf("après purge : %+v (avant %+v)", empty, full)
	}
	if h := history(t, c, m.ID, d.session); len(h) != 0 {
		t.Fatalf("historique purgé : %d", len(h))
	}
	// Suivie de nouveau, la session se resynchronise depuis le début.
	r.mu.Lock()
	r.events[key] = nil
	r.mu.Unlock()
	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "resynchronisation", func() bool { return r.lastSeq(key) == info.LastSeq })
	checkContiguous(t, "resynchronisé", history(t, c, m.ID, d.session))

	// Purge totale pendant le suivi : la session se resynchronise seule.
	must(c.SendInstruction(m.ID, d.session, "keep", "gardée", "", ""))
	r.wait(t, "commande", func() bool { return r.commands["keep"].State == CommandAccepted })
	d.waitStarted(t, "keep")
	info = d.waitIdle(t)
	if err := c.PurgeHistory(); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "resynchronisation après purge totale", func() bool {
		n, _ := c.LastSeq(m.ID, d.session)
		return n == int64(info.LastSeq)
	})
	checkContiguous(t, "après purge totale", history(t, c, m.ID, d.session))
	if got := decode[[]commandView](t, must(c.Commands(m.ID, d.session))); len(got) != 1 {
		t.Fatalf("commandes après purge : %+v", got)
	}

	if err := c.ForgetMachine(m.ID); err != nil {
		t.Fatal(err)
	}
	if got := decode[[]machineView](t, must(c.Machines())); len(got) != 0 {
		t.Fatalf("machines : %+v", got)
	}
	if _, err := c.Sessions(m.ID); CodeOf(err.Error()) != CodeUnknownMachine {
		t.Fatalf("sessions d'une machine oubliée : %v", err)
	}
	if got := decode[[]commandView](t, must(c.Commands(m.ID, d.session))); len(got) != 0 {
		t.Fatalf("commandes d'une machine oubliée : %+v", got)
	}
	if u := decode[storageView](t, must(c.StorageUsage())); u.Events != 0 {
		t.Fatalf("historique d'une machine oubliée : %+v", u)
	}
	// La machine n'en sait rien : ce n'est pas une révocation.
	if len(d.node.Devices()) != 1 {
		t.Fatal("appareil retiré de la machine")
	}
}

// Une lacune signalée à l'abonnement devient un événement history_gap
// local, rangé avant le premier numéro conservé ; la reprise repart après
// elle.
func TestGapIsRecorded(t *testing.T) {
	r := newRecorder()
	c := openCore(t, t.TempDir(), r)
	ml := &machineLink{c: c, id: "m", follows: map[string]*follow{}, interrupting: map[string]string{}}
	c.mu.Lock()
	c.links["m"] = ml
	c.mu.Unlock()
	// Ce lien n'a pas de connexion : il sort de la liste avant Close.
	t.Cleanup(func() {
		c.mu.Lock()
		delete(c.links, "m")
		c.mu.Unlock()
	})
	fo := &follow{ml: ml, session: "s"}
	sub := &followSub{fo: fo, cursor: 3}
	fo.sub = sub
	sub.OnSubscribed(proto.SessionInfo{ID: "s", FirstSeq: 10, LastSeq: 11, State: proto.StateIdle}, true)
	for _, n := range []uint64{9, 10, 11} {
		sub.OnRecord(proto.Record{SessionID: "s", Seq: n, Time: time.Now(), Event: proto.Event{Kind: proto.EventStateChanged, State: proto.StateIdle}})
	}
	c.wr.flush(c)
	h := history(t, c, "m", "s")
	if len(h) != 3 || h[0].Seq != 9 || h[0].Event.Kind != proto.EventHistoryGap || h[0].Gap == nil ||
		h[0].Gap.FromSeq != 4 || h[0].Gap.ToSeq != 9 || h[0].Event.Missing != 6 || h[1].Seq != 10 || h[2].Seq != 11 {
		t.Fatalf("historique : %+v", h)
	}
	if n := must(c.LastSeq("m", "s")); n != 11 {
		t.Fatalf("reprise : %d", n)
	}
	r.wait(t, "événements livrés", func() bool { return len(r.events["m/s"]) == 3 })
}

// Fichiers et révocation demandée par le téléphone : une erreur typée.
func TestNotSupported(t *testing.T) {
	c := openCore(t, t.TempDir(), nil)
	if err := c.RequestRevocation("m"); err == nil || CodeOf(err.Error()) != CodeUnknownMachine {
		t.Errorf("RequestRevocation : %v", err)
	}
	// Les fichiers sont pris en charge : leurs refus portent leur propre
	// code.
	calls := map[string]error{}
	_, calls["SendFile"] = c.SendFile("m", "s", "/tmp/x", "x", "text/plain")
	_, calls["DownloadFile"] = c.DownloadFile("m", "t", "/tmp")
	calls["CancelTransfer"] = c.CancelTransfer("t")
	want := map[string]string{"SendFile": CodeUnknownMachine, "DownloadFile": CodeUnknownTransfer, "CancelTransfer": CodeUnknownTransfer}
	for name, err := range calls {
		if err == nil || CodeOf(err.Error()) != want[name] {
			t.Errorf("%s : %v", name, err)
		}
	}
	if js, err := c.Transfers("m", "s"); err != nil || js != "[]" {
		t.Errorf("Transfers : %s %v", js, err)
	}
	st := decode[statusView](t, c.Status())
	if st.SchemaVersion != SchemaVersion || st.DeviceID != c.DeviceID() || st.DeviceName != "Pixel" || !st.NetworkAvailable {
		t.Fatalf("état : %+v", st)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Machines(); CodeOf(err.Error()) != CodeClosed {
		t.Fatalf("cœur fermé : %v", err)
	}
}

// Deux machines : chacune a son lien et ses sessions ; quand la première
// devient injoignable, la seconde reste connectée et pilotable.
func TestTwoMachines(t *testing.T) {
	d1, d2 := newDaemon(t), newDaemon(t)
	r := newRecorder()
	c := openCore(t, t.TempDir(), r)
	m1, m2 := pair(t, c, d1), pair(t, c, d2)
	if m1.ID == m2.ID {
		t.Fatal("même machine")
	}
	r.wait(t, "deux connexions", func() bool { return connected(r, m1.ID) && connected(r, m2.ID) })
	r.wait(t, "sessions des deux machines", func() bool {
		return len(r.sessions[m1.ID]) == 1 && r.sessions[m1.ID][0].ID == d1.session &&
			len(r.sessions[m2.ID]) == 1 && r.sessions[m2.ID][0].ID == d2.session
	})
	d1.stop()
	r.wait(t, "première machine hors ligne", func() bool { return !connected(r, m1.ID) })
	must(c.SendInstruction(m2.ID, d2.session, "two-1", "toujours là", "", ""))
	must(c.SendInstruction(m1.ID, d1.session, "one-1", "en attente", "", ""))
	r.wait(t, "instruction à la seconde machine", func() bool { return r.commands["two-1"].State == CommandAccepted })
	if !connected(r, m2.ID) || r.commands["one-1"].State != CommandQueued {
		t.Fatalf("états : %+v %+v", r.machines, r.commands["one-1"])
	}
	if n := userMessages(d2.journal(t), "two-1"); n != 1 {
		t.Fatalf("%d messages", n)
	}
	list := decode[[]machineView](t, must(c.Machines()))
	if len(list) != 2 || list[0].ID != m1.ID || list[1].ID != m2.ID {
		t.Fatalf("ordre d'appairage : %+v", list)
	}
}
