package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/p2p/relayserver"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/relayurl"
	"github.com/bornholm/teskatl/internal/remote/client"
)

// startRelay démarre sur la boucle locale le relais de teskatl-relay
// (Circuit v2 et rendez-vous) ; il rend son adresse.
func startRelay(t *testing.T) []string {
	t.Helper()
	return startRelayServer(t).Addrs()[:1]
}

func startRelayServer(t *testing.T) *relayserver.Server {
	t.Helper()
	srv, err := relayserver.Start(relayserver.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, Limits: relayserver.DefaultLimits()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv
}

func freeTCP(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return fmt.Sprintf("/ip4/127.0.0.1/tcp/%d", l.Addr().(*net.TCPAddr).Port)
}

// restart remplace l'accès distant de la fixture par un autre, de même
// identité, réglé par change.
func (f *fixture) restart(t *testing.T, change func(*Options)) {
	t.Helper()
	opts := f.node.opts
	f.node.Close()
	change(&opts)
	var n *Node
	for range 50 {
		n = New(opts)
		if err := n.Start(); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if n.Err() != nil {
		t.Fatal(n.Err())
	}
	t.Cleanup(func() { n.Close() })
	f.node = n
}

// Une machine reconfigurée après l'appairage (relais et rendez-vous
// ajoutés) le fait savoir à l'appareil à sa connexion suivante ; l'appareil
// le garde et s'en sert ensuite pour la retrouver hors de ses adresses
// connues : circuit du relais, ou rendez-vous.
func TestReachLearnedAndReused(t *testing.T) {
	hubAddr := startRelay(t)

	f := newFixture(t, Options{ListenAddrs: []string{freeTCP(t)}, PublicReachable: true})
	c := newClient(t, "Pixel", client.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}})
	f.pairClient(t, c)
	if m, _ := c.Machine("poste"); len(m.Relays)+len(m.Rendezvous) != 0 {
		t.Fatalf("machine à l'appairage : %+v", m)
	}

	// La machine gagne un relais et un rendez-vous, à la même adresse.
	f.restart(t, func(o *Options) {
		o.Relays, o.Rendezvous, o.PublicReachable, o.ShareLocalAddrs = hubAddr, hubAddr, false, true
	})
	conn := dial(t, c, "poste")
	conn.Close()
	m, _ := c.Machine("poste")
	if !slices.Equal(m.Relays, hubAddr) || !slices.Equal(m.Rendezvous, hubAddr) {
		t.Fatalf("relais et rendez-vous non appris : %+v", m)
	}

	// L'inscription au rendez-vous se voit dans l'état de la machine.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		rs := f.node.RemoteStatus().RendezvousStatus
		if len(rs) == 1 && rs[0].Registered && rs[0].At != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("inscription au rendez-vous : %+v", rs)
		}
	}

	// La machine change d'adresse : l'appareil la retrouve par ce qu'il a
	// appris (rendez-vous, circuit), sans nouvel appairage.
	f.restart(t, func(o *Options) { o.ListenAddrs = []string{freeTCP(t)} })
	start := time.Now()
	var err error
	for deadline := time.Now().Add(40 * time.Second); ; time.Sleep(500 * time.Millisecond) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		conn, err = c.Dial(ctx, "poste")
		cancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("machine introuvable après son changement d'adresse : %v", err)
		}
	}
	defer conn.Close()
	t.Logf("retrouvée en %s, chemin %s", time.Since(start).Round(time.Millisecond), conn.Path())

	// Le QR code d'un nouvel appairage porte le relais.
	p, err := f.node.StartPairing(time.Minute, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Cancel()
	inv, _, err := pairing.ParseInvite(p.Offer().Invite)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(inv.Machine.Relays, hubAddr) {
		t.Fatalf("QR code : %+v", inv.Machine)
	}
}

// closePairing annule la procédure et attend sa clôture : la machine répond
// à l'appareil juste avant de clore l'offre, et une seconde procédure ouverte
// dans l'intervalle serait refusée (pairing_busy).
func closePairing(t *testing.T, p local.Pairing) {
	t.Helper()
	p.Cancel()
	select {
	case <-p.(*procedure).offer.Done():
	case <-time.After(10 * time.Second):
		t.Error("offre toujours ouverte après son annulation")
	}
}

// Avec le seul code, hors du réseau local, l'appareil trouve la machine
// au rendez-vous et la joint par le relais qu'il connaît d'avance
// (Options.Relays) : le rendez-vous ne donne que les adresses directes
// de la machine, injoignables ici (ForceRelay).
func TestPairByCodeThroughConfiguredRelay(t *testing.T) {
	hubAddr := startRelay(t)
	f := newFixture(t, Options{ListenAddrs: []string{freeTCP(t)}, Relays: hubAddr, Rendezvous: hubAddr, ShareLocalAddrs: true})
	try := func(relays []string) error {
		c := newClient(t, "Pixel", client.Options{Rendezvous: hubAddr, Relays: relays, ForceRelay: true})
		p, err := f.node.StartPairing(time.Minute, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer closePairing(t, p)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err = c.Pair(ctx, p.Offer().Code)
		return err
	}
	if err := try(nil); err == nil {
		t.Fatal("appairage sans relais connu : le test ne prouve rien")
	}
	if err := try(hubAddr); err != nil {
		t.Fatalf("appairage par le relais configuré : %v", err)
	}
}

// Le même appairage avec l'adresse du site du relais, qui change ensuite de
// relais : l'appareil suit sans nouveau réglage.
func TestPairByCodeThroughRelaySite(t *testing.T) {
	hubAddr := startRelay(t)
	var body atomic.Value
	publish := func(addrs []string) {
		b, _ := json.Marshal(relayurl.Document{Version: relayurl.Version, Relays: addrs, Rendezvous: addrs})
		body.Store(b)
	}
	publish(hubAddr)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body.Load().([]byte)) }))
	defer site.Close()
	f := newFixture(t, Options{ListenAddrs: []string{freeTCP(t)}, Relays: hubAddr, Rendezvous: hubAddr, ShareLocalAddrs: true})
	c := newClient(t, "Pixel", client.Options{ForceRelay: true})
	pair := func() error {
		p, err := f.node.StartPairing(time.Minute, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer closePairing(t, p)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err = c.Pair(ctx, p.Offer().Code)
		return err
	}
	if err := pair(); err == nil {
		t.Fatal("appairage sans relais connu : le test ne prouve rien")
	}
	if err := c.SetRelays([]string{site.URL}, []string{site.URL}); err != nil {
		t.Fatal(err)
	}
	if err := pair(); err != nil {
		t.Fatalf("appairage par le site du relais : %v", err)
	}
	// Site en panne : la dernière réponse sert encore.
	site.Close()
	if err := pair(); err != nil {
		t.Fatalf("site en panne : %v", err)
	}
	if err := c.SetRelays([]string{"http://relay.example.org"}, nil); !errors.Is(err, client.ErrBadOption) {
		t.Fatalf("http accepté : %v", err)
	}
}
