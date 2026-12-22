package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/relayurl"
	"github.com/bornholm/teskatl/internal/remote/client"
	"github.com/bornholm/teskatl/proto"
)

// relaySite est un site de relais dont le document change ; vide : 503.
type relaySite struct {
	*httptest.Server
	body atomic.Value
	hits atomic.Int32
}

func newRelaySite(t *testing.T, addrs []string) *relaySite {
	t.Helper()
	s := &relaySite{}
	s.publish(addrs)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.hits.Add(1)
		b := s.body.Load().([]byte)
		if len(b) == 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *relaySite) publish(addrs []string) {
	b, _ := json.Marshal(relayurl.Document{Version: relayurl.Version, Relays: addrs, Rendezvous: addrs})
	s.body.Store(b)
}

var fastWatch = watchTiming{tick: 50 * time.Millisecond, refresh: time.Hour, retry: 100 * time.Millisecond, maxRetry: 200 * time.Millisecond, down: 200 * time.Millisecond}

func waitStatus(t *testing.T, n *Node, what string, ok func(*proto.RemoteStatus) bool) *proto.RemoteStatus {
	t.Helper()
	for deadline := time.Now().Add(40 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		st := n.RemoteStatus()
		if ok(st) {
			return st
		}
		if time.Now().After(deadline) {
			b, _ := json.MarshalIndent(st, "", " ")
			t.Fatalf("%s :\n%s", what, b)
		}
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func using(addr string) func(*proto.RemoteStatus) bool {
	return func(st *proto.RemoteStatus) bool {
		return len(st.Relays) == 1 && st.Relays[0].Addr == addr && st.Relays[0].Connected &&
			len(st.RendezvousStatus) == 1 && st.RendezvousStatus[0].Addr == addr && st.RendezvousStatus[0].Registered
	}
}

// Le site change de relais pendant que la machine tourne. Un appareil qui ne
// connaît que l'ancien joint encore la machine, et apprend le nouveau.
func TestRelaySiteChanges(t *testing.T) {
	oldRelay, newRelay := startRelay(t), startRelay(t)
	site := newRelaySite(t, oldRelay)
	timing := fastWatch
	timing.refresh = 300 * time.Millisecond
	var logs lockedBuffer
	f := newFixture(t, Options{ListenAddrs: []string{freeTCP(t)}, Relays: []string{site.URL}, Rendezvous: []string{site.URL}, ShareLocalAddrs: true,
		RelayCache: filepath.Join(t.TempDir(), "relays.json"), watch: timing, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	waitStatus(t, f.node, "relais du site non utilisé", using(oldRelay[0]))
	c := newClient(t, "Pixel", client.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, ForceRelay: true})
	// AutoRelay ne réserve chez un relais arrivé après le démarrage qu'à sa
	// recherche suivante (10 s).
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		p, err := f.node.StartPairing(time.Minute, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Pair(t.Context(), p.Offer().Invite)
		p.Cancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}

	site.publish(newRelay)
	st := waitStatus(t, f.node, "nouveau relais non suivi", using(newRelay[0]))
	if s := st.RelaySites; len(s) != 1 || !slices.Equal(s[0].RetiredRelays, oldRelay) || s[0].FetchedAt == nil {
		t.Fatalf("%+v", s)
	}
	if l := logs.String(); !strings.Contains(l, "le site désigne un autre relais") {
		t.Fatalf("changement d'identité non journalisé :\n%s", l)
	}
	if !slices.Equal(st.ConfiguredRelays, []string{site.URL}) {
		t.Fatalf("%v", st.ConfiguredRelays)
	}
	if m, _ := c.Machine("poste"); !slices.Equal(m.Relays, oldRelay) {
		t.Fatalf("l'appareil connaît déjà %v : le test ne prouve rien", m.Relays)
	}
	dial(t, c, "poste").Close()
	if m, _ := c.Machine("poste"); !slices.Equal(m.Relays, newRelay) || !slices.Equal(m.Rendezvous, newRelay) {
		t.Fatalf("nouveau relais non appris : %+v", m)
	}
	// Un document vide ne remplace pas la bonne réponse.
	site.publish(nil)
	st = waitStatus(t, f.node, "échec non signalé", func(st *proto.RemoteStatus) bool { return st.RelaySites[0].Code != "" })
	if st.RelaySites[0].Code != relayurl.CodeInvalidDocument || !using(newRelay[0])(st) {
		t.Fatalf("%+v", st)
	}
}

// Démarrage sans le site : la dernière réponse sert. Puis le relais disparaît
// et le site, revenu, en désigne un autre : relu sans attendre l'intervalle.
func TestRelaySiteDownThenBack(t *testing.T) {
	first, second := startRelayServer(t), startRelay(t)
	addr := first.Addrs()[:1]
	site := newRelaySite(t, addr)
	f := newFixture(t, Options{ListenAddrs: []string{freeTCP(t)}, Relays: []string{site.URL}, Rendezvous: []string{site.URL}, ShareLocalAddrs: true,
		RelayCache: filepath.Join(t.TempDir(), "relays.json"), watch: fastWatch})
	waitStatus(t, f.node, "relais du site non utilisé", using(addr[0]))

	site.body.Store([]byte{})
	f.restart(t, func(*Options) {})
	st := waitStatus(t, f.node, "dernière réponse non reprise", using(addr[0]))
	if s := st.RelaySites[0]; s.FetchedAt == nil {
		t.Fatalf("%+v", s)
	}
	waitStatus(t, f.node, "panne non signalée", func(st *proto.RemoteStatus) bool { return st.RelaySites[0].Code == relayurl.CodeNoAnswer })

	site.publish(addr)
	waitStatus(t, f.node, "retour du site non vu", func(st *proto.RemoteStatus) bool { return st.RelaySites[0].Code == "" })
	first.Close()
	site.publish(second)
	waitStatus(t, f.node, "relais mort non remplacé", using(second[0]))
}

// Sans réponse connue, la machine démarre et prend le relais dès que le site
// répond.
func TestRelaySiteFirstStartOffline(t *testing.T) {
	relay := startRelay(t)
	site := newRelaySite(t, relay)
	site.body.Store([]byte{})
	f := newFixture(t, Options{ListenAddrs: []string{freeTCP(t)}, Relays: []string{site.URL}, Rendezvous: []string{site.URL}, ShareLocalAddrs: true, watch: fastWatch})
	waitStatus(t, f.node, "échec non signalé", func(st *proto.RemoteStatus) bool {
		return len(st.Relays) == 0 && len(st.RelaySites) == 1 && st.RelaySites[0].Code == relayurl.CodeNoAnswer
	})
	site.publish(relay)
	waitStatus(t, f.node, "relais non pris", using(relay[0]))
}

// Passé le délai, la machine quitte l'ancien relais sans redémarrer.
func TestRelaySiteRetentionEnds(t *testing.T) {
	oldRelay, newRelay := startRelay(t), startRelay(t)
	site := newRelaySite(t, oldRelay)
	var offset atomic.Int64
	timing := fastWatch
	timing.refresh = 200 * time.Millisecond
	f := newFixture(t, Options{ListenAddrs: []string{freeTCP(t)}, Relays: []string{site.URL}, Rendezvous: []string{site.URL}, ShareLocalAddrs: true, watch: timing,
		now: func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }})
	waitStatus(t, f.node, "relais du site non utilisé", using(oldRelay[0]))
	site.publish(newRelay)
	waitStatus(t, f.node, "nouveau relais non suivi", using(newRelay[0]))
	infos, _ := libp2p.PeerInfos(oldRelay)
	oldID := string(infos[0].ID)
	if !f.node.connectedTo(oldID) {
		t.Fatal("ancien relais quitté avant le délai")
	}
	offset.Store(int64(relayurl.Retention))
	waitStatus(t, f.node, "ancien relais jamais quitté", func(st *proto.RemoteStatus) bool {
		return len(st.RelaySites[0].RetiredRelays) == 0 && !f.node.connectedTo(oldID)
	})
	if st := f.node.RemoteStatus(); !using(newRelay[0])(st) {
		t.Fatalf("%+v", st)
	}
}

func TestBadRelayAddress(t *testing.T) {
	n := New(Options{ListenAddrs: loopback, Relays: []string{"http://relay.example.org"}})
	defer n.Close()
	if err := n.Start(); err == nil || !strings.Contains(err.Error(), "https obligatoire") {
		t.Fatalf("%v", err)
	}
	if st := n.RemoteStatus(); st.Error == "" {
		t.Fatalf("%+v", st)
	}
}

// Les circuits par un relais retiré ne sont pas donnés aux appareils.
func TestLastingAddrs(t *testing.T) {
	const idA, idB = "12D3KooWBysjcDyzknsx8AxBhxnngJCk5hPvSCMxnx7BKNbyevrK", "12D3KooWKWp3TjCyKGvTTvPCoFeuzK2zNe5n1d31c8CU4hMkCB9F"
	a, b := []string{"/dns4/r.example.org/tcp/1/p2p/" + idA}, []string{"/dns4/r.example.org/tcp/1/p2p/" + idB}
	site := newRelaySite(t, a)
	n := New(Options{Relays: []string{site.URL}})
	defer n.Close()
	if err := n.openSites(); err != nil {
		t.Fatal(err)
	}
	for _, addrs := range [][]string{a, b} {
		site.publish(addrs)
		if _, err := n.sites.Refresh(context.Background(), site.URL); err != nil {
			t.Fatal(err)
		}
	}
	direct := "/ip4/192.168.1.5/tcp/1"
	if got := n.lastingAddrs([]string{direct, a[0] + "/p2p-circuit", b[0] + "/p2p-circuit"}); !slices.Equal(got, []string{direct, b[0] + "/p2p-circuit"}) {
		t.Fatalf("%v", got)
	}
}

// Même avec quatre relais actuels, qui prennent toutes les places.
func TestLastingAddrsWithFullList(t *testing.T) {
	addr := func(i int) string {
		return fmt.Sprintf("/dns4/r%d.example.org/tcp/1/p2p/%s", i, testPeerID(t, i))
	}
	site := newRelaySite(t, []string{addr(0)})
	n := New(Options{Relays: []string{site.URL}})
	defer n.Close()
	if err := n.openSites(); err != nil {
		t.Fatal(err)
	}
	current := []string{addr(1), addr(2), addr(3), addr(4)}
	for _, addrs := range [][]string{{addr(0)}, current} {
		site.publish(addrs)
		if _, err := n.sites.Refresh(t.Context(), site.URL); err != nil {
			t.Fatal(err)
		}
	}
	if got := n.lastingAddrs([]string{addr(0) + "/p2p-circuit", addr(4) + "/p2p-circuit"}); !slices.Equal(got, []string{addr(4) + "/p2p-circuit"}) {
		t.Fatalf("%v", got)
	}
}

// Close attend la lecture en cours : rien n'écrit plus le cache ensuite.
func TestCloseWaitsForSites(t *testing.T) {
	started, ended := make(chan struct{}, 8), make(chan struct{}, 8)
	site := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
		ended <- struct{}{}
	}))
	defer site.Close()
	n := New(Options{ListenAddrs: loopback, Relays: []string{site.URL}, KeyFile: filepath.Join(t.TempDir(), "k"), watch: fastWatch})
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	<-started
	start := time.Now()
	n.Close()
	select {
	case <-n.watched:
	default:
		t.Fatal("suivi des sites encore actif après Close")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("arrêt en %s", d)
	}
	n.Close()
}

// Un site muet ne rallonge pas sans fin une recherche par code.
func TestPairSearchIsBounded(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer site.Close()
	c := newClient(t, "Pixel", client.Options{Relays: []string{site.URL}, Rendezvous: []string{site.URL, startRelay(t)[0]}})
	f := newFixture(t, Options{})
	p, err := f.node.StartPairing(time.Minute, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Cancel()
	start := time.Now()
	_, err = c.Pair(t.Context(), p.Offer().Code)
	if d := time.Since(start); !errors.Is(err, client.ErrNotFound) || d > 11*time.Second {
		t.Fatalf("%v en %s", err, d)
	}
}

// AutoRelay reçoit tous les relais actuels, pour se rabattre sur les suivants
// si les premiers sont morts. Les retirés prennent les places qui restent.
func TestAllCurrentRelaysAreTried(t *testing.T) {
	addr := func(i int, port int) string {
		return fmt.Sprintf("/dns4/r%d.example.org/tcp/%d/p2p/%s", i, port, testPeerID(t, i))
	}
	site := newRelaySite(t, []string{addr(1, 1), addr(2, 1), addr(3, 1)})
	n := New(Options{Relays: []string{addr(0, 1), addr(0, 2), site.URL}, Rendezvous: []string{site.URL}})
	defer n.Close()
	if err := n.openSites(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ published, want []string }{
		{[]string{addr(1, 1), addr(2, 1), addr(3, 1)}, []string{addr(0, 1), addr(0, 2), addr(1, 1), addr(2, 1), addr(3, 1)}},
		{[]string{addr(4, 1), addr(5, 1)}, []string{addr(0, 1), addr(0, 2), addr(4, 1), addr(5, 1), addr(1, 1)}},
		{[]string{addr(1, 1), addr(2, 1), addr(3, 1), addr(4, 1), addr(5, 1)}, []string{addr(0, 1), addr(0, 2), addr(1, 1), addr(2, 1), addr(3, 1), addr(4, 1), addr(5, 1)}},
	} {
		site.publish(tc.published)
		if _, err := n.sites.Refresh(t.Context(), site.URL); err != nil {
			t.Fatal(err)
		}
		if l := n.wantedRelays().relays; !slices.Equal(l, tc.want) {
			t.Fatalf("%v, attendu %v", l, tc.want)
		}
	}
}

// Les appareils reçoivent quatre relais au plus : ceux qui ont une
// réservation, puis ceux auxquels la machine est reliée, puis l'ordre de la
// configuration.
func TestDevicesGetWorkingRelays(t *testing.T) {
	var ids, relays []string
	for i := range 6 {
		ids = append(ids, testPeerID(t, i))
		relays = append(relays, fmt.Sprintf("/dns4/r%d.example.org/tcp/1/p2p/%s", i, ids[i]))
	}
	set := func(is ...int) func(string) bool {
		return func(id string) bool { return slices.ContainsFunc(is, func(i int) bool { return ids[i] == id }) }
	}
	for _, tc := range []struct {
		reserved, connected func(string) bool
		want                []int
	}{
		{set(), set(), []int{0, 1, 2, 3}},
		{set(5, 4), set(5, 4, 2), []int{4, 5, 2, 0}},
		{set(2, 3, 4, 5), set(0, 1, 2, 3, 4, 5), []int{2, 3, 4, 5}},
	} {
		var want []string
		for _, i := range tc.want {
			want = append(want, relays[i])
		}
		if got := workingRelays(relays, tc.reserved, tc.connected); !slices.Equal(got, want) {
			t.Errorf("%v, attendu %v", got, want)
		}
	}
}

// Les quatre premiers relais sont morts : la machine passe par le cinquième.
func TestFallbackPastDeadRelays(t *testing.T) {
	var relays []string
	for i := range 4 {
		relays = append(relays, "/ip4/127.0.0.1/tcp/1/p2p/"+testPeerID(t, i))
	}
	alive := startRelay(t)[0]
	f := newFixture(t, Options{ListenAddrs: []string{freeTCP(t)}, Relays: append(relays, alive), ShareLocalAddrs: true})
	waitStatus(t, f.node, "cinquième relais jamais essayé", func(st *proto.RemoteStatus) bool {
		return len(st.Relays) == 5 && st.Relays[4].Connected
	})
	if got := f.node.deviceRelays(); len(got) != 4 || got[0] != alive {
		t.Fatalf("%v", got)
	}
}

// Un changement se dit pour le rôle touché, et seulement si la machine se sert
// du site pour ce rôle.
func TestPeerChangeByRole(t *testing.T) {
	addr := func(i int) []string { return []string{"/dns4/r.example.org/tcp/1/p2p/" + testPeerID(t, i)} }
	entry := func(relay, rendezvous int) relayurl.Entry {
		return relayurl.Entry{URL: "https://relay.example.org", Relays: addr(relay), Rendezvous: addr(rendezvous)}
	}
	site := []string{"https://relay.example.org"}
	for name, tc := range map[string]struct {
		opts   Options
		before relayurl.Entry
		after  relayurl.Entry
		want   string
	}{
		"rien":                      {Options{Relays: site, Rendezvous: site}, entry(0, 0), entry(0, 0), ""},
		"relais":                    {Options{Relays: site, Rendezvous: site}, entry(0, 0), entry(1, 0), "un autre relais"},
		"rendez-vous":               {Options{Relays: site, Rendezvous: site}, entry(0, 0), entry(0, 1), "un autre rendez-vous"},
		"rendez-vous non configuré": {Options{Relays: site}, entry(0, 0), entry(0, 1), ""},
		"relais non configuré":      {Options{Rendezvous: site}, entry(0, 0), entry(1, 0), ""},
		"première réponse":          {Options{Relays: site}, relayurl.Entry{}, entry(0, 0), ""},
	} {
		var logs lockedBuffer
		tc.opts.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		n := New(tc.opts)
		n.logPeerChange(tc.before, tc.after)
		n.Close()
		if l := logs.String(); (tc.want == "") != (l == "") || !strings.Contains(l, tc.want) || strings.Count(l, "\n") > 1 {
			t.Errorf("%s : %q, attendu %q", name, l, tc.want)
		}
	}
	e := entry(0, 0)
	e.RetiredRelays, e.RetiredRendezvous = []relayurl.Retired{{Addr: "a"}}, []relayurl.Retired{{Addr: "b"}}
	n := New(Options{Relays: site})
	defer n.Close()
	if s := n.usedSite(e); len(s.RetiredRelays) != 1 || len(s.RetiredRendezvous) != 0 {
		t.Fatalf("%+v", s)
	}
}

func testPeerID(t *testing.T, i int) string {
	t.Helper()
	seed := make([]byte, 32)
	seed[0] = byte(i + 1)
	key, _, err := crypto.GenerateEd25519Key(bytes.NewReader(seed))
	if err != nil {
		t.Fatal(err)
	}
	id, err := peer.IDFromPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

// Un site muet ne retarde pas ce qu'un autre donne.
func TestSitesAreReadInParallel(t *testing.T) {
	relay := startRelay(t)
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer silent.Close()
	good := newRelaySite(t, relay)
	n := New(Options{ListenAddrs: loopback, Relays: []string{silent.URL, good.URL}, KeyFile: filepath.Join(t.TempDir(), "k"), watch: fastWatch})
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		if len(n.tr.RelayAddrs()) == 1 {
			break
		}
		if time.Since(start) > 3*time.Second {
			t.Fatal("le site qui répond attend l'autre")
		}
	}
}

// Chaque liste de la configuration ne prend d'un site que ce qui la concerne :
// un site donné comme relais seulement n'ajoute pas de rendez-vous.
func TestSiteFeedsOnlyItsList(t *testing.T) {
	site := newRelaySite(t, []string{"/dns4/r.example.org/tcp/1/p2p/" + testPeerID(t, 0)})
	for _, opts := range []Options{{Relays: []string{site.URL}}, {Rendezvous: []string{site.URL}}} {
		n := New(opts)
		if err := n.openSites(); err != nil {
			t.Fatal(err)
		}
		if _, err := n.sites.Refresh(t.Context(), site.URL); err != nil {
			t.Fatal(err)
		}
		relays, rendezvous := n.currentRelays()
		if len(relays) != len(opts.Relays) || len(rendezvous) != len(opts.Rendezvous) {
			t.Errorf("%v : %v %v", opts, relays, rendezvous)
		}
		n.Close()
	}
}
