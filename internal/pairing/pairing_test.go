package pairing

import (
	"bufio"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/transport"
)

// pair crée une machine et un appareil reliés sur la boucle locale.
func pair(t *testing.T) (machine, device *libp2p.Transport, s *Service) {
	t.Helper()
	mk := func() *libp2p.Transport {
		tr, err := libp2p.New(libp2p.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, PublicReachable: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tr.Close() })
		return tr
	}
	machine, device = mk(), mk()
	device.AddPeer(transport.PeerInfo{ID: machine.LocalPeer(), Addrs: machine.Addrs()})
	s, err := NewService(machine)
	if err != nil {
		t.Fatal(err)
	}
	return machine, device, s
}

func info(name string) []byte {
	b, _ := MarshalDeviceInfo(DeviceInfo{Name: name})
	return b
}

// wrong rend un code du même canal, aux mots différents.
func wrong(c Code) Code {
	w := c
	for _, cand := range wordList {
		if cand != c.Words[0] {
			w.Words[0] = cand
			break
		}
	}
	return w
}

func TestPairingSucceeds(t *testing.T) {
	machine, device, s := pair(t)
	var accepted transport.PeerID
	o, err := s.Offer(OfferOptions{Payload: []byte("machine"), Accept: func(p transport.PeerID, i []byte) error {
		accepted = p
		if got := UnmarshalDeviceInfo(i).Name; got != "téléphone" {
			t.Errorf("nom reçu : %q", got)
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	// Une seule procédure à la fois.
	if _, err := s.Offer(OfferOptions{Payload: []byte("x")}); !errors.Is(err, ErrBusy) {
		t.Fatalf("seconde offre : %v", err)
	}
	typed, err := ParseCode(" " + strings.ToUpper(o.Code.String()) + " ")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Claim(context.Background(), device, machine.LocalPeer(), typed, info("téléphone"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "machine" {
		t.Fatalf("description reçue : %q", got)
	}
	<-o.Done()
	if r := o.Result(); r.Err != nil || r.Peer != device.LocalPeer() || accepted != device.LocalPeer() {
		t.Fatalf("issue : %+v", r)
	}
	// Le code sert jusqu'à sa première réussite.
	if _, err := Claim(context.Background(), device, machine.LocalPeer(), typed, nil); !errors.Is(err, ErrNoOffer) {
		t.Fatalf("après réussite : %v", err)
	}
}

// Un code faux ne consomme pas l'offre : le bon code sert ensuite, et
// l'appareil apprend les essais restants (F02-14, F02-16).
func TestWrongCodeThenRightCode(t *testing.T) {
	machine, device, s := pair(t)
	accepted := 0
	o, err := s.Offer(OfferOptions{Payload: []byte("machine"), Attempts: 3, Accept: func(transport.PeerID, []byte) error {
		accepted++
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Claim(context.Background(), device, machine.LocalPeer(), wrong(o.Code), info("a"))
	var wce *WrongCodeError
	if !errors.As(err, &wce) || wce.Remaining != 2 || errors.Is(err, ErrExhausted) {
		t.Fatalf("code faux : %v", err)
	}
	if accepted != 0 {
		t.Fatal("appareil enregistré sur un code faux")
	}
	ev := <-o.Events()
	if ev.Kind != EventAttempt {
		t.Fatalf("événement : %+v", ev)
	}
	if ev = <-o.Events(); ev.Kind != EventFailed || ev.Remaining != 2 {
		t.Fatalf("événement : %+v", ev)
	}
	got, err := Claim(context.Background(), device, machine.LocalPeer(), o.Code, info("a"))
	if err != nil || string(got) != "machine" {
		t.Fatalf("bon code : %q %v", got, err)
	}
	<-o.Done()
	if o.Result().Err != nil || accepted != 1 {
		t.Fatalf("issue : %+v, %d", o.Result(), accepted)
	}
}

// Les essais épuisés closent la procédure : même le bon code ne sert plus
// (F02-17, CA-F02-05).
func TestAttemptsExhausted(t *testing.T) {
	machine, device, s := pair(t)
	o, err := s.Offer(OfferOptions{Payload: []byte("machine"), Attempts: 2})
	if err != nil {
		t.Fatal(err)
	}
	bad := wrong(o.Code)
	_, err = Claim(context.Background(), device, machine.LocalPeer(), bad, nil)
	var wce *WrongCodeError
	if !errors.As(err, &wce) || wce.Remaining != 1 {
		t.Fatalf("premier essai : %v", err)
	}
	_, err = Claim(context.Background(), device, machine.LocalPeer(), bad, nil)
	if !errors.Is(err, ErrExhausted) || !errors.Is(err, ErrWrongCode) {
		t.Fatalf("dernier essai : %v", err)
	}
	select {
	case <-o.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("offre toujours ouverte")
	}
	if !errors.Is(o.Result().Err, ErrExhausted) {
		t.Fatalf("issue : %+v", o.Result())
	}
	if _, err := Claim(context.Background(), device, machine.LocalPeer(), o.Code, nil); !errors.Is(err, ErrNoOffer) {
		t.Fatalf("bon code après épuisement : %v", err)
	}
	// Une nouvelle procédure peut s'ouvrir.
	if _, err := s.Offer(OfferOptions{Payload: []byte("machine")}); err != nil {
		t.Fatal(err)
	}
}

func TestOfferExpires(t *testing.T) {
	machine, device, s := pair(t)
	o, err := s.Offer(OfferOptions{Payload: []byte("machine"), TTL: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	<-o.Done()
	if !errors.Is(o.Result().Err, ErrExpired) {
		t.Fatalf("issue : %+v", o.Result())
	}
	if _, err := Claim(context.Background(), device, machine.LocalPeer(), o.Code, nil); !errors.Is(err, ErrNoOffer) {
		t.Fatalf("code expiré : %v", err)
	}
}

func TestOfferCanceled(t *testing.T) {
	machine, device, s := pair(t)
	o, err := s.Offer(OfferOptions{Payload: []byte("machine")})
	if err != nil {
		t.Fatal(err)
	}
	o.Cancel()
	if !errors.Is(o.Result().Err, ErrCanceled) {
		t.Fatalf("issue : %+v", o.Result())
	}
	if _, err := Claim(context.Background(), device, machine.LocalPeer(), o.Code, nil); !errors.Is(err, ErrNoOffer) {
		t.Fatalf("code annulé : %v", err)
	}
}

// Un refus d'enregistrement ne remet pas la description à l'appareil.
func TestAcceptRefused(t *testing.T) {
	machine, device, s := pair(t)
	o, err := s.Offer(OfferOptions{Payload: []byte("machine"), Attempts: 1, Accept: func(transport.PeerID, []byte) error {
		return errors.New("disque plein")
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(context.Background(), device, machine.LocalPeer(), o.Code, nil); !errors.Is(err, ErrRefused) {
		t.Fatalf("refus : %v", err)
	}
}

func TestInviteRoundTrip(t *testing.T) {
	inv := Invite{Machine: Descriptor{PeerID: "12D3KooWabc", Name: "poste", Addrs: []string{"/ip4/192.0.2.1/udp/4242/quic-v1"}, Relays: []string{"/dns4/relais.example/tcp/4002/p2p/12D3KooWrelay"}}, Code: "482-abeille-acier-aigle"}
	s := inv.String()
	if !IsInvite(s) {
		t.Fatal(s)
	}
	got, code, err := ParseInvite(s)
	if err != nil {
		t.Fatal(err)
	}
	if got.Machine.Name != "poste" || code.Channel != 482 || got.Machine.Relays[0] != inv.Machine.Relays[0] {
		t.Fatalf("%+v %+v", got, code)
	}
	if _, _, err := ParseInvite("teskatl1:!!"); !errors.Is(err, ErrBadInvite) {
		t.Fatal(err)
	}
}

func TestDevices(t *testing.T) {
	store := &MemoryDevices{}
	d, err := NewDevices(store)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := d.Add("12D3KooWaaaaaa", "Pixel")
	b, _ := d.Add("12D3KooWbbbbbb", "pixel")
	if b.Name != "pixel (2)" {
		t.Fatalf("nom en double : %q", b.Name)
	}
	if _, err := d.Resolve("12D3KooW"); !errors.Is(err, ErrAmbiguousDevice) {
		t.Fatal(err)
	}
	if _, err := d.Revoke("aaaaaa"); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Authorized(a.ID); ok {
		t.Fatal("appareil révoqué autorisé")
	}
	// Persisté : une nouvelle liste le relit.
	d2, _ := NewDevices(store)
	if _, ok := d2.Authorized(a.ID); ok {
		t.Fatal("révocation perdue")
	}
	if _, ok := d2.Authorized(b.ID); !ok {
		t.Fatal("autre appareil touché")
	}
	// Nouvel appairage : pas de doublon.
	d2.Add(a.ID, "Pixel")
	if n := len(d2.List()); n != 2 {
		t.Fatalf("%d appareils", n)
	}
	if r, _ := d2.Rename(b.ID, "  tablette\n"); r.Name != "tablette" {
		t.Fatalf("%q", r.Name)
	}
}

// rawHello ouvre un échange et envoie un hello sans valeur : le pair ne
// connaît pas le code. Il rend la réponse lue, s'il y en a une.
func rawHello(t *testing.T, device *libp2p.Transport, machine transport.PeerID, channel int) (reply, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := device.OpenStream(ctx, machine, Protocol)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.SetDeadline(time.Now().Add(5 * time.Second))
	if err := write(st, hello{Channel: channel, MsgA: []byte("pas un point"), EK: []byte("pas une clé")}); err != nil {
		t.Fatal(err)
	}
	var rep reply
	err = read(bufio.NewReader(st), &rep)
	return rep, err
}

// waitStrikes attend que l'offre soit libre et n échanges sans suite notés :
// la machine coupe l'échange avant de les noter, et un hello envoyé dans
// l'intervalle est refusé (offre occupée) sans être compté.
func waitStrikes(t *testing.T, s *Service, peer transport.PeerID, n int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		s.mu.Lock()
		got, busy := len(s.strikes[peer]), s.offer != nil && s.offer.busy
		s.mu.Unlock()
		if got == n && !busy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d échanges sans suite notés, %d attendus", got, n)
		}
	}
}

// Un hello invalide ne donne au pair rien qui vérifie une hypothèse sur le
// code : il ne coûte pas d'essai. Répétés, ces échanges sont bornés par
// pair : le pair est tenu à l'écart un moment, sans toucher aux essais.
func TestInvalidHellosCostNoAttempt(t *testing.T) {
	machine, device, s := pair(t)
	o, err := s.Offer(OfferOptions{Payload: []byte("machine"), Attempts: 2})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= maxStrikes; i++ {
		rawHello(t, device, machine.LocalPeer(), o.Code.Channel)
		waitStrikes(t, s, device.LocalPeer(), i)
	}
	if n := o.Remaining(); n != 2 {
		t.Fatalf("%d essais restants après des hello invalides, 2 attendus", n)
	}
	// Le pair fautif est écarté, même avec le bon code.
	if _, err := Claim(context.Background(), device, machine.LocalPeer(), o.Code, info("x")); !errors.Is(err, ErrBusy) {
		t.Fatalf("pair écarté : %v", err)
	}
	if n := o.Remaining(); n != 2 {
		t.Fatalf("%d essais restants après le refus, 2 attendus", n)
	}
	// Un autre appareil, avec le bon code, réussit.
	_, other, _ := pair(t)
	other.AddPeer(transport.PeerInfo{ID: machine.LocalPeer(), Addrs: machine.Addrs()})
	if _, err := Claim(context.Background(), other, machine.LocalPeer(), o.Code, info("y")); err != nil {
		t.Fatal(err)
	}
}

// Une annulation (ou une expiration) qui tombe pendant l'enregistrement de
// l'appareil ne fait pas annoncer l'offre en échec alors que l'appareil est
// enregistré : l'enregistrement commencé l'emporte.
func TestCancelDuringAcceptKeepsSuccess(t *testing.T) {
	machine, device, s := pair(t)
	var o *Offer
	accepted := make(chan struct{})
	o, err := s.Offer(OfferOptions{Payload: []byte("machine"), TTL: 300 * time.Millisecond, Accept: func(transport.PeerID, []byte) error {
		o.Cancel()
		time.Sleep(400 * time.Millisecond) // l'expiration passe aussi
		close(accepted)
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(context.Background(), device, machine.LocalPeer(), o.Code, info("x")); err != nil {
		t.Fatal(err)
	}
	<-accepted
	<-o.Done()
	if r := o.Result(); r.Err != nil || r.Peer != device.LocalPeer() {
		t.Fatalf("issue : %+v, l'appareil est pourtant enregistré", r)
	}
}

// Une annulation pendant un enregistrement refusé termine l'offre comme
// annulée.
func TestCancelDuringRefusedAccept(t *testing.T) {
	machine, device, s := pair(t)
	var o *Offer
	o, err := s.Offer(OfferOptions{Payload: []byte("machine"), Accept: func(transport.PeerID, []byte) error {
		o.Cancel()
		return errors.New("refusé")
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(context.Background(), device, machine.LocalPeer(), o.Code, info("x")); !errors.Is(err, ErrRefused) {
		t.Fatalf("claim : %v", err)
	}
	select {
	case <-o.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("offre jamais terminée")
	}
	if r := o.Result(); !errors.Is(r.Err, ErrCanceled) {
		t.Fatalf("issue : %+v", r)
	}
}

// Claim distingue une machine injoignable (rien n'a pu coûter d'essai)
// d'un échange coupé après l'envoi du code (un essai a pu être compté) :
// ni l'un ni l'autre ne passe pour une offre absente.
func TestClaimFailureKinds(t *testing.T) {
	machine, device, _ := pair(t)
	code, err := ParseCode("227-panier-elephant-tresor")
	if err != nil {
		t.Fatal(err)
	}
	ghost, err := libp2p.New(libp2p.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}})
	if err != nil {
		t.Fatal(err)
	}
	ghostID := ghost.LocalPeer()
	ghost.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := Claim(ctx, device, ghostID, code, nil); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("machine injoignable : %v", err)
	}
	cut, err := libp2p.New(libp2p.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}})
	if err != nil {
		t.Fatal(err)
	}
	defer cut.Close()
	cut.RegisterHandler(Protocol, func(_ context.Context, st transport.Stream) {
		buf := make([]byte, 64)
		st.Read(buf)
		st.Reset()
	})
	device.AddPeer(transport.PeerInfo{ID: cut.LocalPeer(), Addrs: cut.Addrs()})
	_ = machine
	_, err = Claim(ctx, device, cut.LocalPeer(), code, nil)
	if err == nil || errors.Is(err, ErrNoOffer) || errors.Is(err, ErrUnreachable) || !errors.Is(err, ErrAborted) {
		t.Fatalf("échange coupé : %v", err)
	}

	// Un statut inconnu n'est ni une offre absente ni une machine
	// injoignable : la machine n'est pas abandonnée pour un autre candidat.
	odd, err := libp2p.New(libp2p.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}})
	if err != nil {
		t.Fatal(err)
	}
	defer odd.Close()
	odd.RegisterHandler(Protocol, func(_ context.Context, st transport.Stream) {
		var h hello
		if read(bufio.NewReader(st), &h) == nil {
			write(st, reply{Status: 9})
		}
		st.Close()
	})
	device.AddPeer(transport.PeerInfo{ID: odd.LocalPeer(), Addrs: odd.Addrs()})
	_, err = Claim(ctx, device, odd.LocalPeer(), code, nil)
	if !errors.Is(err, ErrUnexpectedReply) || errors.Is(err, ErrNoOffer) || errors.Is(err, ErrUnreachable) {
		t.Fatalf("statut inconnu : %v", err)
	}
	// Le statut « pas d'offre » reste une offre absente.
	none, err := libp2p.New(libp2p.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}})
	if err != nil {
		t.Fatal(err)
	}
	defer none.Close()
	none.RegisterHandler(Protocol, func(_ context.Context, st transport.Stream) {
		var h hello
		if read(bufio.NewReader(st), &h) == nil {
			write(st, reply{Status: statusNoOffer})
		}
		st.Close()
	})
	device.AddPeer(transport.PeerInfo{ID: none.LocalPeer(), Addrs: none.Addrs()})
	if _, err = Claim(ctx, device, none.LocalPeer(), code, nil); !errors.Is(err, ErrNoOffer) {
		t.Fatalf("pas d'offre : %v", err)
	}
}
