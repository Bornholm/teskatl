package remote

import (
	"context"
	"errors"
	"fmt"
	"github.com/bornholm/teskatl/internal/session"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/remote/client"
	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

// Les tests tournent sur la boucle locale, sans réseau extérieur, sans
// mDNS ni rendez-vous.
var loopback = []string{"/ip4/127.0.0.1/tcp/0", "/ip4/127.0.0.1/udp/0/quic-v1"}

type fixture struct {
	env  *conformance.Env
	node *Node
	// session est la session de l'adaptateur de test.
	session string
	adapter *testadapter.Adapter
	// cwd est le répertoire de travail de la session.
	cwd string
}

func newFixture(t *testing.T, opts Options) *fixture {
	t.Helper()
	return newFixtureWith(t, opts, fixtureFiles{})
}

// fixtureFiles règle le stockage des fichiers d'une machine de test et le
// répertoire de travail de sa session.
type fixtureFiles struct {
	maxSize, quota int64
	cwd            string
	// retention, s'il est fourni, règle la rétention du registre.
	retention *session.Retention
}

func newFixtureWith(t *testing.T, opts Options, ff fixtureFiles) *fixture {
	t.Helper()
	env := conformance.NewEnv(t)
	if ff.maxSize != 0 || ff.quota != 0 || ff.retention != nil {
		if ff.maxSize != 0 || ff.quota != 0 {
			env.FileOptions.MaxSize, env.FileOptions.Quota = ff.maxSize, ff.quota
		}
		if ff.retention != nil {
			env.Options.Retention = *ff.retention
		}
		env.Restart(t)
	}
	if ff.cwd == "" {
		ff.cwd = "/w"
	}
	devices, err := pairing.NewDevices(nil)
	if err != nil {
		t.Fatal(err)
	}
	opts.Registry, opts.Devices, opts.Name = env.Registry, devices, "poste"
	opts.Files = env.Files
	if opts.ListenAddrs == nil {
		opts.ListenAddrs = loopback
		opts.PublicReachable = true
	}
	opts.KeyFile = filepath.Join(t.TempDir(), "identity.key")
	n := New(opts)
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	f := &fixture{env: env, node: n, cwd: ff.cwd}
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan *testadapter.Adapter, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		testadapter.Serve(ctx, testadapter.Config{Socket: env.Socket, Cwd: ff.cwd}, func(a *testadapter.Adapter) { ready <- a })
	}()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case f.adapter = <-ready:
		f.session = f.adapter.SessionID
	case <-time.After(10 * time.Second):
		t.Fatal("adaptateur de test absent")
	}
	return f
}

func newClient(t *testing.T, name string, opts client.Options) *client.Client {
	t.Helper()
	opts.StateDir = t.TempDir()
	opts.DeviceName = name
	if opts.ListenAddrs == nil {
		opts.ListenAddrs = loopback
	}
	c, err := client.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// pairClient ouvre une procédure et y appaire c ; il rend la machine et
// les mises à jour reçues côté machine.
func (f *fixture) pairClient(t *testing.T, c *client.Client) client.Machine {
	t.Helper()
	p, err := f.node.StartPairing(time.Minute, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := c.Pair(ctx, p.Offer().Invite)
	if err != nil {
		t.Fatal(err)
	}
	last := drain(t, p)
	if last.State != proto.PairSucceeded || last.Device == nil {
		t.Fatalf("issue côté machine : %+v", last)
	}
	return res.Machine
}

// drain lit les mises à jour d'une procédure jusqu'à la dernière.
func drain(t *testing.T, p interface {
	Updates() <-chan proto.PairUpdate
}) proto.PairUpdate {
	t.Helper()
	var last proto.PairUpdate
	timeout := time.After(20 * time.Second)
	for {
		select {
		case u, ok := <-p.Updates():
			if !ok {
				return last
			}
			last = u
		case <-timeout:
			t.Fatal("procédure toujours ouverte")
		}
	}
}

func dial(t *testing.T, c *client.Client, machine string) *client.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := c.Dial(ctx, machine)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func final(t *testing.T, ch <-chan proto.CommandAck) proto.CommandAck {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case a, ok := <-ch:
			if !ok {
				t.Fatal("connexion perdue avant l'accusé final")
			}
			if a.Status != proto.AckReceived {
				return a
			}
		case <-timeout:
			t.Fatal("accusé final absent")
		}
	}
}

// Appairage par le QR code, puis une instruction et sa réponse par
// /teskatl/session/1. La commande porte le nom de l'appareil.
func TestPairThenSession(t *testing.T) {
	f := newFixture(t, Options{})
	c := newClient(t, "Pixel", client.Options{})
	m := f.pairClient(t, c)
	if m.ID != f.node.PeerID() || m.Name != "poste" {
		t.Fatalf("machine enregistrée : %+v", m)
	}
	devs := f.node.Devices()
	if len(devs) != 1 || devs[0].Name != "Pixel" || devs[0].ID != c.PeerID() {
		t.Fatalf("appareils : %+v", devs)
	}
	// Le même appareil s'appaire une seconde fois : pas de doublon.
	again := f.pairClient(t, c)
	if again.ID != m.ID || len(c.Machines()) != 1 || len(f.node.Devices()) != 1 {
		t.Fatalf("doublon : %+v %+v", c.Machines(), f.node.Devices())
	}

	conn := dial(t, c, "poste")
	if p := conn.Path(); p != client.LinkDirect {
		t.Fatalf("chemin : %s", p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := conn.Sessions(ctx)
	if err != nil || len(list) != 1 || list[0].ID != f.session {
		t.Fatalf("sessions : %+v %v", list, err)
	}
	sub, err := conn.Subscribe(ctx, f.session, 0)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := conn.Prompt(proto.Prompt{CommandID: "c1", SessionID: f.session, Content: proto.TextContent("bonjour")})
	if err != nil {
		t.Fatal(err)
	}
	if a := final(t, ch); a.Status != proto.AckAccepted {
		t.Fatalf("accusé : %+v", a)
	}
	var user, reply bool
	timeout := time.After(10 * time.Second)
	for !(user && reply) {
		select {
		case rec := <-sub.Records():
			ev := rec.Event
			if ev.Kind == proto.EventMessageEnded && ev.Role == proto.RoleUser {
				if ev.Origin == nil || ev.Origin.Client != "Pixel" || ev.Origin.CommandID != "c1" {
					t.Fatalf("origine de l'instruction : %+v", ev.Origin)
				}
				user = true
			}
			if ev.Kind == proto.EventTurnEnded {
				reply = true
			}
		case <-timeout:
			t.Fatal("réponse absente")
		}
	}
	// Le contrat distant n'administre rien.
	if _, err := conn.Request(ctx, func(id string) proto.Message { return &proto.ListDevices{ID: id} }); err == nil {
		t.Fatal("administration acceptée à distance")
	}
}

// Un code faux ne consomme pas l'offre ; la machine et l'appareil voient
// les essais restants ; le bon code sert ensuite.
func TestWrongCodeThenRightCode(t *testing.T) {
	f := newFixture(t, Options{})
	c := newClient(t, "Pixel", client.Options{})
	p, err := f.node.StartPairing(time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.node.StartPairing(time.Minute, 3); err == nil || clientapi.CodeOf(err) != proto.CodePairingBusy {
		t.Fatalf("seconde procédure : %v", err)
	}
	offer := p.Offer()
	inv, code, err := pairing.ParseInvite(offer.Invite)
	if err != nil {
		t.Fatal(err)
	}
	bad := code
	bad.Words[0], bad.Words[1] = bad.Words[1], bad.Words[0]
	if bad == code {
		bad.Words[2] = "zebre"
	}
	inv.Code = bad.String()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err = c.Pair(ctx, inv.String())
	if !errors.Is(err, client.ErrWrongCode) || client.Remaining(err) != 2 {
		t.Fatalf("code faux : %v (%d)", err, client.Remaining(err))
	}
	if len(f.node.Devices()) != 0 {
		t.Fatal("appareil autorisé sur un code faux")
	}
	if u := <-p.Updates(); u.State != proto.PairInProgress {
		t.Fatalf("%+v", u)
	}
	if u := <-p.Updates(); u.State != proto.PairAttemptFailed || u.Remaining != 2 {
		t.Fatalf("%+v", u)
	}
	if _, err := c.Pair(ctx, offer.Invite); err != nil {
		t.Fatal(err)
	}
	if u := drain(t, p); u.State != proto.PairSucceeded {
		t.Fatalf("%+v", u)
	}
}

func TestAttemptsExhaustedAndExpiry(t *testing.T) {
	f := newFixture(t, Options{})
	c := newClient(t, "Pixel", client.Options{})
	p, err := f.node.StartPairing(time.Minute, 1)
	if err != nil {
		t.Fatal(err)
	}
	inv, code, _ := pairing.ParseInvite(p.Offer().Invite)
	good := inv.String()
	code.Words[0], code.Words[1], code.Words[2] = code.Words[1], code.Words[2], code.Words[0]
	inv.Code = code.String()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := c.Pair(ctx, inv.String()); !errors.Is(err, client.ErrExhausted) {
		t.Fatalf("dernier essai : %v", err)
	}
	if u := drain(t, p); u.State != proto.PairFailed {
		t.Fatalf("%+v", u)
	}
	if _, err := c.Pair(ctx, good); !errors.Is(err, client.ErrNoOffer) {
		t.Fatalf("bon code après épuisement : %v", err)
	}

	// Offre expirée.
	p, err = f.node.StartPairing(200*time.Millisecond, 3)
	if err != nil {
		t.Fatal(err)
	}
	if u := drain(t, p); u.State != proto.PairExpired {
		t.Fatalf("%+v", u)
	}
	if _, err := c.Pair(ctx, p.Offer().Invite); !errors.Is(err, client.ErrNoOffer) {
		t.Fatalf("code expiré : %v", err)
	}
	if len(f.node.Devices()) != 0 {
		t.Fatal("appareil autorisé")
	}
}

// Un pair non appairé est refusé avant toute lecture, avec un refus
// distinct d'une panne réseau.
func TestUnpairedPeerRefused(t *testing.T) {
	f := newFixture(t, Options{})
	stranger, err := libp2p.New(libp2p.Options{ListenAddrs: loopback})
	if err != nil {
		t.Fatal(err)
	}
	defer stranger.Close()
	stranger.AddPeer(transport.PeerInfo{ID: transport.PeerID(f.node.PeerID()), Addrs: f.node.Transport().Addrs()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := stranger.OpenStream(ctx, transport.PeerID(f.node.PeerID()), proto.ProtocolSession)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// Rien n'est écrit : le refus arrive quand même.
	st.SetDeadline(time.Now().Add(5 * time.Second))
	m, err := proto.NewFrameReader(st).Read()
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := m.(*proto.Refused); !ok || r.Code != proto.CodeUnauthorized {
		t.Fatalf("%#v", m)
	}

	// Par le client : une machine connue mais qui ne connaît pas l'appareil.
	a := newClient(t, "A", client.Options{})
	f.pairClient(t, a)
	f.node.RevokeDevice("A")
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	_, err = a.Dial(ctx2, "poste")
	if !errors.Is(err, client.ErrUnauthorized) {
		t.Fatalf("appareil révoqué : %v", err)
	}
	// Le motif donné par la machine est gardé.
	if !strings.Contains(err.Error(), "non autorisé sur cette machine") {
		t.Fatalf("motif du refus perdu : %v", err)
	}
}

// Une révocation coupe aussitôt le flux de l'appareil, refuse les
// suivants et laisse les autres appareils connectés.
func TestRevokeDuringStream(t *testing.T) {
	f := newFixture(t, Options{})
	a := newClient(t, "A", client.Options{})
	b := newClient(t, "B", client.Options{})
	f.pairClient(t, a)
	f.pairClient(t, b)
	ca, cb := dial(t, a, "poste"), dial(t, b, "poste")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	subA, err := ca.Subscribe(ctx, f.session, 0)
	if err != nil {
		t.Fatal(err)
	}
	subB, err := cb.Subscribe(ctx, f.session, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st := f.node.RemoteStatus(); len(st.Connected) != 2 {
		t.Fatalf("connectés : %+v", st.Connected)
	}
	if _, err := f.node.RevokeDevice("A"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ca.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("flux de l'appareil révoqué toujours ouvert")
	}
	for range subA.Records() {
	}
	if !errors.Is(subA.Err(), clientapi.ErrUnreachable) {
		t.Fatalf("fin de l'abonnement : %v", subA.Err())
	}
	// L'autre appareil reçoit toujours les événements.
	lc := f.env.Dial(t)
	ch, err := lc.Prompt(proto.Prompt{CommandID: "p1", SessionID: f.session, Content: proto.TextContent("encore")})
	if err != nil {
		t.Fatal(err)
	}
	final(t, ch)
	select {
	case <-subB.Records():
	case <-time.After(5 * time.Second):
		t.Fatal("l'autre appareil ne reçoit plus rien")
	}
	if _, err := a.Dial(ctx, "poste"); !errors.Is(err, client.ErrUnauthorized) {
		t.Fatalf("reconnexion d'un appareil révoqué : %v", err)
	}
}

type recorder struct {
	mu      sync.Mutex
	seqs    []uint64
	subs    int
	ended   chan error
	changed chan struct{}
}

func newRecorder() *recorder {
	return &recorder{ended: make(chan error, 1), changed: make(chan struct{}, 1)}
}

func (r *recorder) OnSubscribed(proto.SessionInfo, bool) {
	r.mu.Lock()
	r.subs++
	r.mu.Unlock()
	r.poke()
}

func (r *recorder) OnRecord(rec proto.Record) {
	r.mu.Lock()
	r.seqs = append(r.seqs, rec.Seq)
	r.mu.Unlock()
	r.poke()
}

func (r *recorder) OnEnd(err error) { r.ended <- err }

func (r *recorder) poke() {
	select {
	case r.changed <- struct{}{}:
	default:
	}
}

func (r *recorder) snapshot() ([]uint64, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]uint64(nil), r.seqs...), r.subs
}

// wait attend que cond soit vraie.
func (r *recorder) wait(t *testing.T, what string, cond func(seqs []uint64, subs int) bool) {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		if cond(r.snapshot()) {
			return
		}
		select {
		case <-r.changed:
		case <-time.After(50 * time.Millisecond):
		case <-timeout:
			seqs, subs := r.snapshot()
			t.Fatalf("%s : %d événements, %d abonnements", what, len(seqs), subs)
		}
	}
}

type states struct {
	mu   sync.Mutex
	list []string
}

func (s *states) OnLinkState(state, _ string) {
	s.mu.Lock()
	s.list = append(s.list, state)
	s.mu.Unlock()
}

// Le lien reprend au curseur après une coupure du flux : les événements
// produits pendant la coupure arrivent, sans perte ni doublon.
func TestLinkResumesWithoutLossOrDuplicate(t *testing.T) {
	f := newFixture(t, Options{})
	c := newClient(t, "Pixel", client.Options{})
	f.pairClient(t, c)
	st := &states{}
	link, err := c.Link("poste", st)
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := link.WaitState(ctx, client.LinkDirect); err != nil {
		t.Fatal(err)
	}
	rec := newRecorder()
	link.Follow(f.session, 0, rec)
	lc := f.env.Dial(t)
	prompt := func(id string) {
		ch, err := lc.Prompt(proto.Prompt{CommandID: id, SessionID: f.session, Content: proto.TextContent("message " + id)})
		if err != nil {
			t.Fatal(err)
		}
		final(t, ch)
	}
	lastSeq := func() uint64 {
		info, _ := f.env.Registry.Get(f.session)
		return info.LastSeq
	}
	prompt("p1")
	want := lastSeq()
	rec.wait(t, "premier tour", func(s []uint64, _ int) bool { return len(s) > 0 && s[len(s)-1] >= want })

	// Coupure côté machine, puis des événements pendant la coupure.
	f.node.mu.Lock()
	var streams []*deviceStream
	for ds := range f.node.streams[c.PeerID()] {
		streams = append(streams, ds)
	}
	f.node.mu.Unlock()
	for _, ds := range streams {
		ds.st.Reset()
	}
	prompt("p2")
	prompt("p3")
	want = lastSeq()
	rec.wait(t, "reprise", func(s []uint64, subs int) bool { return subs >= 2 && len(s) > 0 && s[len(s)-1] >= want })
	seqs, _ := rec.snapshot()
	for i, s := range seqs {
		if s != uint64(i+1) {
			t.Fatalf("trou ou doublon à %d : %v", i, seqs)
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.list) < 3 {
		t.Fatalf("états du lien : %v", st.list)
	}
	t.Logf("états du lien : %v", st.list)
}

// Deux appareils tranchent la même demande : la première décision
// l'emporte, l'autre reçoit l'issue effective, qui nomme le premier.
func TestTwoDevicesDecideSameApproval(t *testing.T) {
	f := newFixture(t, Options{})
	a := newClient(t, "A", client.Options{})
	b := newClient(t, "B", client.Options{})
	f.pairClient(t, a)
	f.pairClient(t, b)
	ca, cb := dial(t, a, "poste"), dial(t, b, "poste")
	for i := range 10 {
		ch, err := ca.Prompt(proto.Prompt{CommandID: fmt.Sprintf("p%d", i), SessionID: f.session, Content: proto.TextContent("approve")})
		if err != nil {
			t.Fatal(err)
		}
		final(t, ch)
		var approval string
		for deadline := time.Now().Add(5 * time.Second); approval == ""; time.Sleep(5 * time.Millisecond) {
			if info, _ := f.env.Registry.Get(f.session); len(info.Approvals) == 1 {
				approval = info.Approvals[0].ID
			}
			if time.Now().After(deadline) {
				t.Fatal("aucune demande en attente")
			}
		}
		acks := make([]proto.CommandAck, 2)
		var wg sync.WaitGroup
		for j, conn := range []*client.Conn{ca, cb} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ch, err := conn.Reply(proto.ApprovalReply{CommandID: fmt.Sprintf("d%d-%d", i, j), SessionID: f.session, ApprovalID: approval, Decision: proto.DecisionAccept})
				if err != nil {
					t.Error(err)
					return
				}
				acks[j] = final(t, ch)
			}()
		}
		wg.Wait()
		var won, lost *proto.CommandAck
		for j := range acks {
			switch acks[j].Status {
			case proto.AckAccepted:
				won = &acks[j]
			case proto.AckRejected:
				lost = &acks[j]
			}
		}
		if won == nil || lost == nil || lost.Code != proto.CodeApprovalResolved || lost.Resolution == nil {
			t.Fatalf("accusés : %+v", acks)
		}
		winner := "A"
		if won == &acks[1] {
			winner = "B"
		}
		if lost.Resolution.DecidedBy.Client != winner {
			t.Fatalf("issue effective : %+v, gagnant %s", lost.Resolution, winner)
		}
		// Le tour se termine avant le suivant.
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if info, _ := f.env.Registry.Get(f.session); info.State != proto.StateRunning && len(info.Approvals) == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("tour sans fin")
			}
		}
	}
}

// Par un relais seul : la machine réserve un circuit sur un relais de la
// boucle locale, le client ne connaît que le circuit.
func TestThroughRelay(t *testing.T) {
	relay, err := libp2p.New(libp2p.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, PublicReachable: true})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	if _, err := libp2p.StartRelayService(relay, libp2p.RelayLimits{}); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, Relays: relay.Addrs()[:1], ShareLocalAddrs: true})
	c := newClient(t, "Pixel", client.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, ForceRelay: true})
	f.pairClient(t, c)
	m, _ := c.Machine("poste")
	if len(m.Relays) != 1 {
		t.Fatalf("relais remis : %+v", m)
	}
	// La réservation se fait en arrière-plan : on réessaie.
	var conn *client.Conn
	start := time.Now()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(500 * time.Millisecond) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		conn, err = c.Dial(ctx, "poste")
		cancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("aucun circuit : %v", err)
		}
	}
	defer conn.Close()
	t.Logf("connecté en %s, chemin %s", time.Since(start).Round(time.Millisecond), conn.Path())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if list, err := conn.Sessions(ctx); err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	if st := f.node.RemoteStatus(); len(st.Relays) != 1 || !st.Relays[0].Connected {
		t.Fatalf("état du relais : %+v", st.Relays)
	}
}

func TestRankAddrs(t *testing.T) {
	addrs := []string{
		"/ip4/127.0.0.1/tcp/1/p2p/12D3KooWHhp1f7UoXcvbZ14RNSZms68AhVGZcMp7FbyLc6byVW9u",
		"/ip4/172.17.0.1/tcp/1/p2p/12D3KooWHhp1f7UoXcvbZ14RNSZms68AhVGZcMp7FbyLc6byVW9u",
		"/ip4/192.168.1.19/tcp/1/p2p/12D3KooWHhp1f7UoXcvbZ14RNSZms68AhVGZcMp7FbyLc6byVW9u",
		"/ip4/93.184.216.34/udp/1/quic-v1/p2p/12D3KooWHhp1f7UoXcvbZ14RNSZms68AhVGZcMp7FbyLc6byVW9u",
		"/ip4/198.51.100.1/tcp/2/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB/p2p-circuit/p2p/12D3KooWHhp1f7UoXcvbZ14RNSZms68AhVGZcMp7FbyLc6byVW9u",
	}
	got := rankAddrs(addrs, map[string]bool{"192.168.1.19": true}, 3)
	want := []string{addrs[4], addrs[2], addrs[3]}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%v", got)
	}
	if got := rankAddrs(addrs[:1], nil, 3); len(got) != 1 {
		t.Fatalf("boucle locale seule : %v", got)
	}
}

// Un suivi dont l'abonnement finit sur une erreur définitive, connexion
// vivante (session effacée), se termine : OnEnd reçoit l'erreur et le lien
// l'oublie, au lieu de laisser l'appelant attendre.
func TestFollowEndsOnDefinitiveError(t *testing.T) {
	f := newFixtureWith(t, Options{}, fixtureFiles{retention: &session.Retention{EndedTTL: time.Nanosecond, Interval: -1}})
	c := newClient(t, "Pixel", client.Options{})
	f.pairClient(t, c)
	link, err := c.Link("poste", &states{})
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := link.WaitState(ctx, client.LinkDirect); err != nil {
		t.Fatal(err)
	}
	rec := newRecorder()
	link.Follow(f.session, 0, rec)
	rec.wait(t, "abonnement", func(_ []uint64, subs int) bool { return subs > 0 })
	if err := f.adapter.Bye(proto.EndClosed); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if info, ok := f.env.Registry.Get(f.session); ok && info.State == proto.StateEnded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("session non terminée")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(5 * time.Millisecond)
	f.env.Registry.Purge()
	select {
	case err := <-rec.ended:
		var re *clientapi.RemoteError
		if !errors.As(err, &re) || re.Code != proto.CodeUnknownSession {
			t.Fatalf("fin du suivi : %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("suivi jamais terminé après l'effacement de la session")
	}
}

// Follow.Stop désabonne la session sur la machine : le démon cesse d'en
// émettre les événements.
func TestFollowStopUnsubscribes(t *testing.T) {
	f := newFixture(t, Options{})
	c := newClient(t, "Pixel", client.Options{})
	f.pairClient(t, c)
	link, err := c.Link("poste", &states{})
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := link.WaitState(ctx, client.LinkDirect); err != nil {
		t.Fatal(err)
	}
	rec := newRecorder()
	fo := link.Follow(f.session, 0, rec)
	rec.wait(t, "abonnement", func(_ []uint64, subs int) bool { return subs > 0 })
	if n := f.env.Registry.Subscribers(f.session); n != 1 {
		t.Fatalf("%d abonnés pendant le suivi", n)
	}
	fo.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for f.env.Registry.Subscribers(f.session) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("abonnement toujours actif sur la machine après Stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// L'annonce d'appairage cesse dès la fin de l'offre, même si personne ne
// lit plus la progression et que son envoi bloque.
func TestPairingAdvertStopsWithStalledReader(t *testing.T) {
	f := newFixture(t, Options{})
	lp, err := f.node.StartPairing(200*time.Millisecond, 1)
	if err != nil {
		t.Fatal(err)
	}
	p := lp.(*procedure)
	// La file est pleine : l'état final ne peut pas partir.
	for len(p.updates) < cap(p.updates) {
		p.updates <- proto.PairUpdate{State: proto.PairInProgress}
	}
	select {
	case <-p.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("annonce d'appairage toujours active après la fin de l'offre")
	}
	for range p.updates {
	}
}

// Un hôte démarré sans service d'appairage (échec de son enregistrement)
// ne fait paniquer ni l'état ni l'ouverture d'un appairage.
func TestNoPairingServiceGuarded(t *testing.T) {
	devices, _ := pairing.NewDevices(nil)
	n := New(Options{Devices: devices, Name: "poste"})
	tr, err := libp2p.New(libp2p.Options{ListenAddrs: loopback, PublicReachable: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	n.tr = tr
	if st := n.RemoteStatus(); st.Pairing {
		t.Fatal("appairage annoncé sans service")
	}
	if _, err := n.StartPairing(time.Minute, 3); err == nil {
		t.Fatal("appairage ouvert sans service")
	}
}
