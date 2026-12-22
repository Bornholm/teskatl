package client

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bornholm/teskatl/internal/p2p/discovery"
	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/internal/pairing"
)

// Erreurs de l'appairage, à distinguer pour l'interface.
var (
	// ErrWrongCode : code refusé ; *pairing.WrongCodeError précise les
	// essais restants. Le même code peut être ressaisi.
	ErrWrongCode = pairing.ErrWrongCode
	// ErrExhausted : essais épuisés, un nouveau code est nécessaire.
	ErrExhausted = pairing.ErrExhausted
	// ErrNoOffer : aucune procédure ouverte pour ce code (expirée, close
	// ou jamais ouverte) ; un nouveau code est nécessaire.
	ErrNoOffer = pairing.ErrNoOffer
	// ErrBadCode : code mal formé, détecté avant tout échange.
	ErrBadCode = pairing.ErrBadCode
	// ErrNotFound : aucune machine trouvée pour ce code.
	ErrNotFound = errors.New("aucune machine trouvée pour ce code (même réseau local, ou rendez-vous configuré ?)")
)

// PairResult est l'issue d'un appairage réussi.
type PairResult struct {
	Machine Machine
	// Known : la machine était déjà appairée ; son entrée est mise à jour,
	// sans doublon (CA-F02-04).
	Known bool
}

// Remaining rend les essais restants d'une erreur de code, ou -1.
func Remaining(err error) int {
	var w *pairing.WrongCodeError
	if errors.As(err, &w) {
		return w.Remaining
	}
	return -1
}

// findTimeout borne la recherche d'une machine à partir du seul code.
const findTimeout = 5 * time.Second

// siteWait est le temps ajouté à une recherche par code pour lire les sites
// de relais : la recherche entière dure 10 s au plus. Une lecture plus longue
// continue et sert à l'essai suivant.
const siteWait = 5 * time.Second

// Pair s'appaire avec une machine à partir du contenu de son QR code ou du
// code affiché. Avec le seul code, la machine est cherchée sur le réseau
// local (mDNS) et aux rendez-vous configurés.
func (c *Client) Pair(ctx context.Context, input string) (*PairResult, error) {
	return c.PairProgress(ctx, input, nil)
}

// Étapes d'un appairage, signalées à mesure (SPEC 10.7).
const (
	// PairStepCodeRead : le code ou le QR code est lu et bien formé.
	PairStepCodeRead = "code_read"
	// PairStepMachineFound : une machine candidate est trouvée.
	PairStepMachineFound = "machine_found"
	// PairStepSecureExchange : l'échange chiffré avec la machine commence.
	PairStepSecureExchange = "secure_exchange"
	// PairStepRegistration : la machine a accepté ; l'appareil l'enregistre.
	PairStepRegistration = "registration"
)

// PairProgress est Pair, avec step appelé au début de chaque étape (nil
// accepté).
func (c *Client) PairProgress(ctx context.Context, input string, step func(string)) (*PairResult, error) {
	if step == nil {
		step = func(string) {}
	}
	var (
		code       pairing.Code
		candidates []transport.PeerInfo
		relays     = map[transport.PeerID][]string{}
	)
	if pairing.IsInvite(input) {
		inv, cd, err := pairing.ParseInvite(input)
		if err != nil {
			return nil, err
		}
		code = cd
		id := transport.PeerID(inv.Machine.PeerID)
		candidates = []transport.PeerInfo{{ID: id, Addrs: inv.Machine.Addrs}}
		relays[id] = inv.Machine.Relays
		step(PairStepCodeRead)
	} else {
		cd, err := pairing.ParseCode(input)
		if err != nil {
			return nil, err
		}
		code = cd
		step(PairStepCodeRead)
		candidates, err = c.find(ctx, code.Namespace())
		if err != nil {
			return nil, err
		}
	}
	step(PairStepMachineFound)
	info, err := pairing.MarshalDeviceInfo(pairing.DeviceInfo{Name: c.DeviceName()})
	if err != nil {
		return nil, err
	}
	var lastErr error = ErrNotFound
	for _, cand := range candidates {
		c.addPeer(string(cand.ID), cand.Addrs, relays[cand.ID])
		step(PairStepSecureExchange)
		payload, err := pairing.Claim(ctx, c.tr, cand.ID, code, info)
		if err != nil {
			// Avec le seul code, une autre machine peut s'annoncer sous le
			// même canal : on passe à la suivante si celle-ci n'a rien pu
			// compter (injoignable, ou sans offre pour ce canal). Tout
			// autre échec, après l'envoi du code, est rendu tel quel :
			// un essai a pu être compté, ce n'est pas « introuvable ».
			if len(candidates) == 1 || !nextCandidate(err) {
				return nil, err
			}
			lastErr = err
			continue
		}
		desc, err := pairing.UnmarshalDescriptor(payload)
		if err != nil {
			return nil, err
		}
		if desc.PeerID != string(cand.ID) {
			// L'identité remise doit être celle que le transport a
			// authentifiée.
			return nil, fmt.Errorf("la machine annonce l'identité %s mais répond sous %s", desc.PeerID, cand.ID)
		}
		step(PairStepRegistration)
		m, known, err := c.remember(desc)
		if err != nil {
			return nil, err
		}
		return &PairResult{Machine: m, Known: known}, nil
	}
	if errors.Is(lastErr, pairing.ErrNoOffer) {
		return nil, lastErr
	}
	return nil, fmt.Errorf("%w : %v", ErrNotFound, lastErr)
}

// nextCandidate dit si l'échec d'un candidat laisse essayer le suivant :
// seulement s'il n'a pas pu coûter d'essai.
func nextCandidate(err error) bool {
	return errors.Is(err, pairing.ErrUnreachable) || errors.Is(err, pairing.ErrNoOffer)
}

// find cherche les machines qui s'annoncent sous ns : mDNS et rendez-vous.
func (c *Client) find(ctx context.Context, ns discovery.Namespace) ([]transport.PeerInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, findTimeout+siteWait)
	defer cancel()
	// Le client qui s'arrête met fin à la recherche.
	defer context.AfterFunc(c.ctx, cancel)()
	var finders []discovery.Discovery
	if c.md != nil {
		if err := c.md.Advertise(ctx, ns); err == nil {
			finders = append(finders, c.md)
		}
	}
	local := len(finders)
	// Les sites de relais sont relus pendant la recherche : celle-ci dure
	// findTimeout après leur réponse, siteWait de plus au pire.
	refreshed := c.refreshSites(pairSiteAge)
	if rc := c.rendezvousClient(nil); rc != nil {
		finders = append(finders, rc)
	}
	if len(finders) == 0 && refreshed == nil {
		return nil, fmt.Errorf("%w : ni mDNS ni rendez-vous configuré", ErrNotFound)
	}
	deadline := time.NewTimer(findTimeout)
	defer deadline.Stop()
	expired := false
	notFound := func() error {
		if err := c.siteFailure(); err != nil {
			return fmt.Errorf("%w : %v", ErrNotFound, err)
		}
		return ErrNotFound
	}
	seen := map[transport.PeerID]bool{}
	var out []transport.PeerInfo
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		for _, f := range finders {
			fctx, cancel := context.WithTimeout(ctx, findTimeout)
			peers, _ := f.FindPeers(fctx, ns)
			cancel()
			for _, p := range peers {
				if !seen[p.ID] && p.ID != c.tr.LocalPeer() {
					seen[p.ID] = true
					out = append(out, p)
				}
			}
		}
		if len(out) > 0 {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return nil, notFound()
		case <-refreshed:
			refreshed = nil
			finders = finders[:local]
			if rc := c.rendezvousClient(nil); rc != nil {
				finders = append(finders, rc)
			}
			if len(finders) == 0 || expired && len(finders) == local {
				return nil, notFound()
			}
			expired = false
			deadline.Reset(findTimeout)
		case <-deadline.C:
			if refreshed == nil {
				return nil, notFound()
			}
			expired = true
		case <-tick.C:
		}
	}
}
