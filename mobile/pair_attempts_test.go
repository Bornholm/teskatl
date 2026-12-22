package mobile

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/proto"
)

// Une machine introuvable ne coûte aucun essai : la machine ne voit
// rien. L'essai qui réussit compte, lui : remaining vaut alors
// Attempts - 1 sans aucun échec auparavant.
func TestPairNotFoundCostsNothing(t *testing.T) {
	d := newDaemon(t)
	c := openCore(t, t.TempDir(), newRecorder())
	p, err := d.node.StartPairing(time.Minute, 0)
	if err != nil {
		t.Fatal(err)
	}
	js, err := c.Pair(p.Offer().Code)
	if err != nil {
		t.Fatal(err)
	}
	if res := decode[pairResult](t, js); res.Failure == nil || res.Failure.Code != CodeMachineNotFound {
		t.Fatalf("code seul sans découverte : %s", js)
	}
	select {
	case u := <-p.Updates():
		t.Fatalf("la machine a vu un essai : %+v", u)
	case <-time.After(200 * time.Millisecond):
	}
	js, _ = c.Pair(p.Offer().Invite)
	if res := decode[pairResult](t, js); res.Outcome != PairSucceeded {
		t.Fatalf("appairage : %s", js)
	}
	var last proto.PairUpdate
	for u := range p.Updates() {
		last = u
	}
	if last.State != proto.PairSucceeded || last.Remaining != p.Offer().Attempts-1 {
		t.Fatalf("fin : %+v (essais %d)", last, p.Offer().Attempts)
	}
}

// Le QR code d'une machine qui ne répond pas rend machine_not_found :
// rien ne lui a été présenté.
func TestPairUnreachableInvite(t *testing.T) {
	tr, err := libp2p.New(libp2p.Options{KeyFile: filepath.Join(t.TempDir(), "id.key"), ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}})
	if err != nil {
		t.Fatal(err)
	}
	inv := pairing.Invite{Machine: pairing.Descriptor{PeerID: string(tr.LocalPeer()), Name: "éteinte", Addrs: tr.Addrs()}, Code: "227-panier-elephant-tresor"}
	tr.Close()
	c := openCore(t, t.TempDir(), newRecorder())
	js, err := c.Pair(inv.String())
	if err != nil {
		t.Fatal(err)
	}
	if res := decode[pairResult](t, js); res.Failure == nil || res.Failure.Code != CodeMachineNotFound {
		t.Fatalf("machine éteinte : %s", js)
	}
}

// Une adresse de relais invalide est refusée à l'ouverture.
func TestOpenBadRelay(t *testing.T) {
	_, err := Open(t.TempDir(), "Pixel", `{"relays":["pas une adresse"],"mdns":false}`, nil)
	if CodeOf(errText(err)) != CodeBadRequest {
		t.Fatalf("relais invalide : %v", err)
	}
}
