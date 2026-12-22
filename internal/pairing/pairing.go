// Copié de github.com/bornholm/tianguis/internal/pairing/pairing.go (v0.6.2,
// 96cb22f). Adapté : un code faux ne consomme plus l'offre (nombre d'essais
// borné, essais restants communiqués), l'appareil invité remet lui aussi
// une description chiffrée (son nom), une seule offre à la fois, trames et
// codec de internal/p2p/wire.

// Package pairing implémente /teskatl/pair/1 : l'appairage d'un appareil
// (le téléphone, ou un client en ligne de commande) avec une machine, à
// partir d'un code court affiché sur la machine.
//
// La machine tire un code (« 482-cactus-violon-sable ») et s'annonce sous le
// canal (482). L'appareil la trouve par le QR code, qui porte son identité
// et ses adresses, ou par la découverte (mDNS, rendez-vous), puis :
//
//	A → M  Hello    { canal, CPace A, clé d'encapsulation ML-KEM-768 }
//	M → A  Reply    { état, CPace B, chiffré ML-KEM, étiquette de M }
//	A → M  Confirm  { étiquette de A, description de A chiffrée } ou { échec }
//	M → A  Result   { description de M chiffrée } ou { échec, essais restants }
//
// CPace (PAKE sur ristretto255) authentifie les deux côtés par le code sans
// permettre d'essai hors ligne : un attaquant actif n'a qu'un essai par
// échange. ML-KEM-768 protège les descriptions d'un enregistrement déchiffré
// plus tard. Les clés dérivent des deux secrets et du transcript, lié au
// canal et aux identités des deux pairs authentifiées par le transport.
//
// Une offre sert jusqu'à sa première réussite. Chaque échange qui reçoit
// une réponse compte pour un essai, qu'il aboutisse ou non : c'est à ce
// moment que l'appareil peut vérifier son code. Un code faux laisse l'offre
// ouverte tant qu'il reste des essais (F02-14) ; l'appareil apprend combien
// (F02-16) ; le dernier essai manqué ferme l'offre (F02-17). Une offre expire
// aussi d'elle-même, et une seule est ouverte à la fois.
package pairing

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"filippo.io/cpace"

	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/internal/p2p/wire"
)

// Protocol est l'identifiant du protocole.
const Protocol transport.ProtocolID = "/teskatl/pair/1"

const (
	label = "teskatl/pair/1"
	// maxFrame borne un message (la clé ML-KEM fait 1184 octets, une
	// description quelques centaines).
	maxFrame = 16 << 10
	// MaxPayload borne une description.
	MaxPayload = 8 << 10
	// ExchangeTimeout borne un échange complet.
	ExchangeTimeout = 20 * time.Second
	// DefaultAttempts est le nombre d'essais d'une offre : bas, car chaque
	// essai est un essai sur le code.
	DefaultAttempts = 3
	// MaxAttempts borne le nombre d'essais qu'une offre peut accorder.
	MaxAttempts = 10
	// DefaultTTL est la durée de validité d'une offre.
	DefaultTTL = 5 * time.Minute
	// maxStrikes échanges sans suite (hello invalide, échange abandonné)
	// d'un même pair en strikeWindow le tiennent à l'écart de l'offre
	// jusqu'à ce que le plus ancien sorte de la fenêtre.
	maxStrikes   = 3
	strikeWindow = time.Minute
)

// errInvalidHello : le hello ne permet pas l'échange ; aucun essai n'est
// compté, le pair n'a rien reçu.
var errInvalidHello = errors.New("hello d'appairage invalide")

var (
	// ErrWrongCode : les deux côtés n'ont pas le même code. Une
	// *WrongCodeError précise les essais restants.
	ErrWrongCode = errors.New("code d'appairage refusé")
	// ErrExhausted : les essais de l'offre sont épuisés ; un nouveau code
	// doit être tiré sur la machine.
	ErrExhausted = errors.New("essais épuisés, procédure close : générez un nouveau code sur la machine")
	// ErrExpired : l'offre a expiré.
	ErrExpired = errors.New("code d'appairage expiré : générez un nouveau code sur la machine")
	// ErrCanceled : l'offre a été annulée sur la machine.
	ErrCanceled = errors.New("appairage annulé")
	// ErrAborted : l'appareil a interrompu l'échange.
	ErrAborted = errors.New("échange interrompu par l'autre appareil")
	// ErrNoOffer : le pair contacté n'a pas d'offre ouverte sur ce canal
	// (jamais ouverte, expirée, annulée, épuisée ou déjà utilisée).
	ErrNoOffer = errors.New("aucune procédure d'appairage ouverte pour ce code sur cette machine")
	// ErrBusy : un autre appareil est en train d'essayer ce code, ou une
	// autre procédure est déjà ouverte sur la machine.
	ErrBusy = errors.New("une procédure d'appairage est déjà en cours")
	// ErrUnreachable : la machine n'a pas pu être jointe ; rien ne lui a
	// été présenté, aucun essai n'a pu être compté.
	ErrUnreachable = errors.New("machine injoignable")
	// ErrUnexpectedReply : la machine a répondu au code par un statut
	// inconnu (version plus récente ?). Ce n'est pas une offre absente : la
	// machine n'est pas abandonnée pour un autre candidat.
	ErrUnexpectedReply = errors.New("réponse d'appairage inattendue de la machine")
	// ErrRefused : la machine a refusé l'appareil après un échange réussi
	// (enregistrement impossible).
	ErrRefused = errors.New("appairage refusé par la machine")
)

// WrongCodeError est un code refusé, avec les essais qui restent. Remaining
// vaut 0 quand l'offre vient d'être close.
type WrongCodeError struct {
	Remaining int
}

func (e *WrongCodeError) Error() string {
	if e.Remaining <= 0 {
		return ErrWrongCode.Error() + " ; " + ErrExhausted.Error()
	}
	return fmt.Sprintf("%s ; %d essai(s) restant(s) avec le même code", ErrWrongCode, e.Remaining)
}

func (e *WrongCodeError) Is(target error) bool {
	return target == ErrWrongCode || (e.Remaining <= 0 && target == ErrExhausted)
}

// États d'une réponse.
const (
	statusOK      = 0
	statusNoOffer = 1
	statusBusy    = 2
)

type hello struct {
	Channel int    `cbor:"1,keyasint"`
	MsgA    []byte `cbor:"2,keyasint"`
	EK      []byte `cbor:"3,keyasint"`
}

type reply struct {
	Status uint8  `cbor:"1,keyasint,omitempty"`
	MsgB   []byte `cbor:"2,keyasint,omitempty"`
	CT     []byte `cbor:"3,keyasint,omitempty"`
	Tag    []byte `cbor:"4,keyasint,omitempty"`
}

type confirm struct {
	Failed bool   `cbor:"1,keyasint,omitempty"`
	Tag    []byte `cbor:"2,keyasint,omitempty"`
	Box    []byte `cbor:"3,keyasint,omitempty"`
}

type result struct {
	Failed    bool   `cbor:"1,keyasint,omitempty"`
	Remaining int    `cbor:"2,keyasint,omitempty"`
	Refused   bool   `cbor:"3,keyasint,omitempty"`
	Box       []byte `cbor:"4,keyasint,omitempty"`
}

// transcript lie l'échange au protocole, au canal, aux deux identités et à
// tous les messages de la poignée de main (champs préfixés par leur
// longueur).
func transcript(channel int, joiner, inviter transport.PeerID, h hello, r reply) []byte {
	sum := sha256.New()
	for _, f := range [][]byte{[]byte(label), []byte(strconv.Itoa(channel)), []byte(joiner), []byte(inviter), h.MsgA, h.EK, r.MsgB, r.CT} {
		sum.Write(binary.AppendUvarint(nil, uint64(len(f))))
		sum.Write(f)
	}
	return sum.Sum(nil)
}

func contextInfo(channel int, joiner, inviter transport.PeerID) *cpace.ContextInfo {
	return cpace.NewContextInfo(string(joiner), string(inviter), []byte(label+"/"+strconv.Itoa(channel)))
}

type keys struct {
	inviterTag, joinerTag, inviterBox, joinerBox []byte
}

// derive combine le secret CPace et le secret ML-KEM : il faut casser les
// deux pour retrouver les clés. Chaque sens a sa clé de chiffrement.
func derive(pake, kem, th []byte) (keys, error) {
	out, err := hkdf.Key(sha256.New, append(append([]byte{}, pake...), kem...), th, label+" keys", 128)
	if err != nil {
		return keys{}, err
	}
	return keys{inviterTag: out[:32], joinerTag: out[32:64], inviterBox: out[64:96], joinerBox: out[96:]}, nil
}

func tag(key, th []byte, role string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(role))
	m.Write(th)
	return m.Sum(nil)
}

// seal chiffre p ; chaque clé ne sert qu'une fois, le nonce nul est sûr.
func seal(key, th, p []byte) ([]byte, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, make([]byte, aead.NonceSize()), p, th), nil
}

func open(key, th, box []byte) ([]byte, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, make([]byte, aead.NonceSize()), box, th)
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func write(st transport.Stream, v any) error {
	data, err := wire.Marshal(v)
	if err != nil {
		return err
	}
	return wire.WriteFrame(st, data)
}

func read(r *bufio.Reader, v any) error {
	data, err := wire.ReadFrame(r, maxFrame)
	if err != nil {
		return err
	}
	return wire.Unmarshal(data, v)
}

// --- Côté machine ---

// Genres d'événements d'une offre.
const (
	// EventAttempt : un appareil présente un code.
	EventAttempt = "attempt"
	// EventFailed : l'essai a échoué ; l'offre reste ouverte s'il reste
	// des essais.
	EventFailed = "failed"
)

// Event signale la progression d'une offre.
type Event struct {
	Kind      string
	Peer      transport.PeerID
	Remaining int
	Err       error
}

// Result est l'issue d'une offre.
type Result struct {
	// Peer : appareil appairé.
	Peer transport.PeerID
	// Info : description remise par l'appareil.
	Info []byte
	Err  error
}

// AcceptFunc enregistre l'appareil authentifié par le code, avant que la
// machine ne lui remette sa description. Une erreur refuse l'appareil.
type AcceptFunc func(peer transport.PeerID, info []byte) error

// OfferOptions règle une offre.
type OfferOptions struct {
	// Payload est la description remise à l'appareil.
	Payload []byte
	// TTL : durée de validité (DefaultTTL par défaut).
	TTL time.Duration
	// Attempts : nombre d'essais (DefaultAttempts par défaut).
	Attempts int
	// Accept enregistre l'appareil appairé.
	Accept AcceptFunc
}

// Offer est une offre d'appairage ouverte.
type Offer struct {
	Code     Code
	Expires  time.Time
	Attempts int

	opts   OfferOptions
	s      *Service
	events chan Event
	done   chan struct{}
	result Result
	timer  *time.Timer

	// Sous s.mu.
	remaining int
	busy      bool
	finished  bool
	// committing : l'appareil est en cours d'enregistrement (Accept). Une
	// expiration ou une annulation qui tombe alors est retenue dans late
	// et ne s'applique que si l'enregistrement échoue : un appareil
	// enregistré n'est jamais annoncé comme un échec.
	committing bool
	late       *Result
}

// Events livre la progression de l'offre. Le canal n'est jamais fermé ; un
// événement est perdu si personne ne lit.
func (o *Offer) Events() <-chan Event { return o.events }

// Done est fermé quand l'offre est terminée (réussie, épuisée, expirée ou
// annulée).
func (o *Offer) Done() <-chan struct{} { return o.done }

// Result renvoie l'issue ; valable après Done.
func (o *Offer) Result() Result { return o.result }

// Remaining rend le nombre d'essais restants.
func (o *Offer) Remaining() int {
	o.s.mu.Lock()
	defer o.s.mu.Unlock()
	return o.remaining
}

// Cancel annule l'offre si elle est encore ouverte.
func (o *Offer) Cancel() { o.finish(Result{Err: ErrCanceled}) }

func (o *Offer) emit(ev Event) {
	select {
	case o.events <- ev:
	default:
	}
}

// finish clôt l'offre. Il rend false si elle l'était déjà, ou si un
// enregistrement est en cours (l'issue est alors retenue, voir commit).
func (o *Offer) finish(r Result) bool {
	o.s.mu.Lock()
	if o.finished {
		o.s.mu.Unlock()
		return false
	}
	if o.committing {
		if o.late == nil {
			o.late = &r
		}
		o.s.mu.Unlock()
		return false
	}
	return o.finishLocked(r)
}

// commit clôt l'offre sur l'appareil enregistré, en écartant une
// expiration ou une annulation retenue pendant l'enregistrement.
func (o *Offer) commit(r Result) {
	o.s.mu.Lock()
	o.committing, o.late = false, nil
	if o.finished {
		o.s.mu.Unlock()
		return
	}
	o.finishLocked(r)
}

// finishLocked clôt l'offre, s.mu tenu ; il le rend.
func (o *Offer) finishLocked(r Result) bool {
	o.finished = true
	o.timer.Stop()
	if o.s.offer == o {
		o.s.offer = nil
	}
	o.s.mu.Unlock()
	o.result = r
	close(o.done)
	return true
}

// Service sert l'offre d'appairage d'une machine.
//
// Compte des essais. CPace ne donne à un pair qui ignore le code qu'une
// hypothèse par échange : son message A est lié au code qu'il suppose, et
// il ne peut vérifier cette hypothèse qu'avec la réponse de la machine
// (message B et étiquette de la machine), hors ligne s'il le veut. Un
// essai est donc compté au moment où la machine envoie cette réponse, que
// le pair confirme ensuite, échoue la confirmation ou disparaisse : il ne
// peut jamais vérifier plus d'hypothèses qu'il n'y a d'essais. Un hello
// invalide (message A ou clé ML-KEM illisibles) est refusé avant toute
// réponse : il ne coûte pas d'essai. Les échanges sans suite d'un pair
// (hello invalide, échange abandonné) sont bornés : au-delà de maxStrikes
// en strikeWindow, ce pair est écarté un moment, pour qu'il ne puisse ni
// occuper l'offre (un seul échange à la fois) ni brûler les essais à la
// chaîne.
type Service struct {
	tr      transport.Transport
	mu      sync.Mutex
	offer   *Offer
	strikes map[transport.PeerID][]time.Time
}

// struckOut dit si peer a épuisé ses échanges sans suite, sous s.mu.
func (s *Service) struckOut(peer transport.PeerID, now time.Time) bool {
	recent := s.strikes[peer][:0]
	for _, at := range s.strikes[peer] {
		if now.Sub(at) < strikeWindow {
			recent = append(recent, at)
		}
	}
	if len(recent) == 0 {
		delete(s.strikes, peer)
		return false
	}
	s.strikes[peer] = recent
	return len(recent) >= maxStrikes
}

// strike note un échange sans suite de peer.
func (s *Service) strike(peer transport.PeerID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.strikes == nil {
		s.strikes = map[transport.PeerID][]time.Time{}
	}
	s.strikes[peer] = append(s.strikes[peer], time.Now())
}

// NewService enregistre le protocole sur tr.
func NewService(tr transport.Transport) (*Service, error) {
	s := &Service{tr: tr}
	return s, tr.RegisterHandler(Protocol, s.handle)
}

// Current rend l'offre ouverte, ou nil.
func (s *Service) Current() *Offer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.offer
}

// Offer ouvre une offre. Une seule offre est ouverte à la fois : ErrBusy
// sinon.
func (s *Service) Offer(opts OfferOptions) (*Offer, error) {
	if len(opts.Payload) == 0 || len(opts.Payload) > MaxPayload {
		return nil, fmt.Errorf("description de %d octets", len(opts.Payload))
	}
	if opts.TTL <= 0 {
		opts.TTL = DefaultTTL
	}
	if opts.Attempts <= 0 {
		opts.Attempts = DefaultAttempts
	}
	if opts.Attempts > MaxAttempts {
		return nil, fmt.Errorf("%d essais demandés, %d au plus", opts.Attempts, MaxAttempts)
	}
	n, err := randInt(maxChannel - minChannel + 1)
	if err != nil {
		return nil, err
	}
	code, err := newCode(minChannel + n)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.offer != nil {
		return nil, ErrBusy
	}
	o := &Offer{
		Code: code, Expires: time.Now().Add(opts.TTL), Attempts: opts.Attempts,
		opts: opts, s: s, events: make(chan Event, 16), done: make(chan struct{}),
		remaining: opts.Attempts,
	}
	o.timer = time.AfterFunc(opts.TTL, func() { o.finish(Result{Err: ErrExpired}) })
	s.offer = o
	return o, nil
}

// begin réserve l'offre du canal pour un échange ; l'essai n'est compté
// qu'à la réponse (consume).
func (s *Service) begin(channel int, peer transport.PeerID) (*Offer, uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.offer
	switch {
	case o == nil || o.Code.Channel != channel || o.finished || o.remaining <= 0:
		return nil, statusNoOffer
	case o.busy || s.struckOut(peer, time.Now()):
		return nil, statusBusy
	}
	o.busy = true
	return o, statusOK
}

// consume compte un essai : la machine va donner au pair de quoi vérifier
// une hypothèse sur le code.
func (o *Offer) consume() {
	o.s.mu.Lock()
	o.remaining--
	o.s.mu.Unlock()
}

func (s *Service) handle(ctx context.Context, st transport.Stream) {
	defer st.Close()
	st.SetDeadline(time.Now().Add(ExchangeTimeout))
	r := bufio.NewReader(st)
	var h hello
	if err := read(r, &h); err != nil {
		st.Reset()
		return
	}
	peer := st.RemotePeer()
	o, status := s.begin(h.Channel, peer)
	if o == nil {
		_ = write(st, reply{Status: status})
		return
	}
	o.emit(Event{Kind: EventAttempt, Peer: peer})
	info, err := o.serve(st, r, h)
	if err == nil {
		o.commit(Result{Peer: peer, Info: info})
		return
	}
	if errors.Is(err, errInvalidHello) || errors.Is(err, ErrAborted) {
		s.strike(peer)
	}
	s.mu.Lock()
	o.busy = false
	remaining := o.remaining
	s.mu.Unlock()
	if errors.Is(err, errInvalidHello) {
		// Rien n'a été donné au pair : ni essai compté, ni échec annoncé.
		return
	}
	if remaining <= 0 {
		o.finish(Result{Peer: peer, Err: ErrExhausted})
		return
	}
	o.emit(Event{Kind: EventFailed, Peer: peer, Remaining: remaining, Err: err})
}

// failure répond à un essai manqué, avec les essais restants.
func (o *Offer) failure(st transport.Stream) {
	_ = write(st, result{Failed: true, Remaining: o.Remaining()})
}

func (o *Offer) serve(st transport.Stream, r *bufio.Reader, h hello) ([]byte, error) {
	joiner, inviter := st.RemotePeer(), o.s.tr.LocalPeer()
	msgB, pake, err := cpace.Exchange(o.Code.String(), contextInfo(o.Code.Channel, joiner, inviter), h.MsgA)
	if err != nil {
		st.Reset()
		return nil, errInvalidHello
	}
	ek, err := mlkem.NewEncapsulationKey768(h.EK)
	if err != nil {
		st.Reset()
		return nil, errInvalidHello
	}
	kem, ct := ek.Encapsulate()
	rep := reply{MsgB: msgB, CT: ct}
	th := transcript(o.Code.Channel, joiner, inviter, h, rep)
	k, err := derive(pake, kem, th)
	if err != nil {
		st.Reset()
		return nil, err
	}
	rep.Tag = tag(k.inviterTag, th, "inviter")
	// La réponse permet au pair de vérifier son hypothèse : l'essai est
	// compté avant qu'elle parte, même si l'écriture échoue (elle a pu
	// passer en partie).
	o.consume()
	if err := write(st, rep); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAborted, err)
	}
	var c confirm
	if err := read(r, &c); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAborted, err)
	}
	if c.Failed || !hmac.Equal(c.Tag, tag(k.joinerTag, th, "joiner")) {
		o.failure(st)
		return nil, ErrWrongCode
	}
	info, err := open(k.joinerBox, th, c.Box)
	if err != nil || len(info) > MaxPayload {
		o.failure(st)
		return nil, ErrWrongCode
	}
	// Scellée avant l'enregistrement : rien ne peut plus échouer après.
	box, err := seal(k.inviterBox, th, o.opts.Payload)
	if err != nil {
		return nil, err
	}
	// L'offre a pu expirer ou être annulée pendant l'échange : rien n'est
	// alors enregistré. Sinon, l'enregistrement commence et l'emporte sur
	// une expiration ou une annulation qui tomberait pendant Accept.
	o.s.mu.Lock()
	finished := o.finished
	if !finished {
		o.committing = true
	}
	o.s.mu.Unlock()
	if finished {
		_ = write(st, result{Refused: true})
		return nil, ErrNoOffer
	}
	if o.opts.Accept != nil {
		if err := o.opts.Accept(joiner, info); err != nil {
			o.s.mu.Lock()
			o.committing = false
			late := o.late
			o.s.mu.Unlock()
			_ = write(st, result{Refused: true})
			if late != nil {
				o.finish(*late)
			}
			return nil, err
		}
	}
	// committing reste vrai : handle clôt l'offre par commit.
	// Une écriture perdue ici laisse l'appareil enregistré sans la
	// description : il recommence avec un nouveau code, sans doublon côté
	// machine. L'offre est consommée dans tous les cas.
	_ = write(st, result{Box: box})
	return info, nil
}

// --- Côté appareil ---

// Claim présente code à peer avec la description info de l'appareil, et
// renvoie la description de la machine. Un code faux rend une
// *WrongCodeError avec les essais restants.
func Claim(ctx context.Context, tr transport.Transport, peer transport.PeerID, code Code, info []byte) ([]byte, error) {
	if len(info) > MaxPayload {
		return nil, fmt.Errorf("description de %d octets", len(info))
	}
	ctx, cancel := context.WithTimeout(ctx, ExchangeTimeout)
	defer cancel()
	st, err := tr.OpenStream(ctx, peer, Protocol, transport.AllowLimited())
	if err != nil {
		return nil, fmt.Errorf("%w : %v", ErrUnreachable, err)
	}
	defer st.Close()
	if dl, ok := ctx.Deadline(); ok {
		st.SetDeadline(dl)
	}
	// Une annulation coupe aussitôt une lecture ou une écriture en
	// attente : l'échéance seule la ferait attendre ExchangeTimeout.
	stop := context.AfterFunc(ctx, func() { st.Reset() })
	defer stop()
	joiner, inviter := tr.LocalPeer(), peer
	msgA, state, err := cpace.Start(code.String(), contextInfo(code.Channel, joiner, inviter))
	if err != nil {
		return nil, err
	}
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		return nil, err
	}
	h := hello{Channel: code.Channel, MsgA: msgA, EK: dk.EncapsulationKey().Bytes()}
	if err := write(st, h); err != nil {
		return nil, err
	}
	r := bufio.NewReader(st)
	var rep reply
	if err := read(r, &rep); err != nil {
		// Le code est parti : la machine a pu compter l'essai avant que
		// l'échange se coupe. Ce n'est pas une offre absente.
		return nil, fmt.Errorf("%w : %v", ErrAborted, err)
	}
	switch rep.Status {
	case statusOK:
	case statusBusy:
		return nil, ErrBusy
	case statusNoOffer:
		return nil, ErrNoOffer
	default:
		return nil, fmt.Errorf("%w : statut %d", ErrUnexpectedReply, rep.Status)
	}
	// fail signale l'échec à la machine et lit les essais restants.
	fail := func() error {
		if err := write(st, confirm{Failed: true}); err != nil {
			return ErrWrongCode
		}
		var res result
		if err := read(r, &res); err != nil {
			return ErrWrongCode
		}
		return &WrongCodeError{Remaining: res.Remaining}
	}
	pake, err := state.Finish(rep.MsgB)
	if err != nil {
		return nil, fail()
	}
	kem, err := dk.Decapsulate(rep.CT)
	if err != nil {
		return nil, fail()
	}
	th := transcript(code.Channel, joiner, inviter, h, rep)
	k, err := derive(pake, kem, th)
	if err != nil {
		return nil, err
	}
	if !hmac.Equal(rep.Tag, tag(k.inviterTag, th, "inviter")) {
		return nil, fail()
	}
	box, err := seal(k.joinerBox, th, info)
	if err != nil {
		return nil, err
	}
	if err := write(st, confirm{Tag: tag(k.joinerTag, th, "joiner"), Box: box}); err != nil {
		return nil, err
	}
	var res result
	if err := read(r, &res); err != nil {
		return nil, err
	}
	switch {
	case res.Refused:
		return nil, ErrRefused
	case res.Failed:
		return nil, &WrongCodeError{Remaining: res.Remaining}
	}
	out, err := open(k.inviterBox, th, res.Box)
	if err != nil {
		return nil, ErrWrongCode
	}
	return out, nil
}
