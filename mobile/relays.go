package mobile

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/bornholm/teskatl/internal/relayurl"
)

// ResolveRelay dit ce que donne une adresse de relais saisie (relay) :
// site (https://, ou nom seul) ou multiaddr. Le site est lu maintenant, au
// plus en 10 s. Aucun réglage ne change : SetRelays s'en charge. Un échec est
// décrit dans le résultat (failure) ; seul un cœur fermé est une erreur.
func (c *Core) ResolveRelay(address string) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	a, err := relayurl.Parse(address)
	if err != nil {
		return mustJSON(relayView{Address: strings.TrimSpace(address), Relays: []string{}, Rendezvous: []string{}, Failure: failureOf(err)}), nil
	}
	if !relayurl.IsURL(a) {
		// teskatl-relay sert les deux à la même adresse.
		return mustJSON(relayView{Address: a, Kind: RelayMultiaddr, Relays: []string{a}, Rendezvous: []string{a}}), nil
	}
	ctx, cancel := context.WithTimeout(c.ctx, 2*relayurl.Timeout)
	defer cancel()
	e, err := c.cl.ResolveSite(ctx, a)
	if err != nil {
		if cerr := c.checkOpen(); cerr != nil {
			return "", cerr
		}
	}
	c.mu.Lock()
	network := c.network
	c.mu.Unlock()
	return mustJSON(resolvedView(a, e, err, network)), nil
}

// resolvedView est la vue d'une résolution qui vient de finir par err. Une
// erreur donne toujours un échec, même si l'entrée n'en porte pas (résolution
// interrompue).
func resolvedView(address string, e relayurl.Entry, err error, network bool) relayView {
	switch {
	case err != nil && e.Code == "":
		e.Code, e.Error = relayurl.CodeNoAnswer, err.Error()
	case e.Code == relayurl.CodeNameNotFound && !network:
		// Sans réseau, Android répond qu'aucun nom n'existe.
		e.Code = relayurl.CodeNoAnswer
	}
	return siteView(address, e)
}

// SetRelays remplace à chaud les relais et les rendez-vous propres au
// téléphone (tableaux JSON de chaînes, ou "" pour aucun), sans rouvrir le
// cœur. Mêmes formes que dans les options d'Open. Le cœur ne garde pas ces
// listes : l'application les repasse à Open. bad_request si une adresse
// est mal formée ; rien ne change alors.
func (c *Core) SetRelays(relaysJSON, rendezvousJSON string) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	var lists [2][]string
	for i, s := range []string{relaysJSON, rendezvousJSON} {
		if strings.TrimSpace(s) == "" {
			continue
		}
		if err := json.Unmarshal([]byte(s), &lists[i]); err != nil {
			return errorf(CodeBadRequest, "relais : %v", err)
		}
	}
	if err := c.cl.SetRelays(lists[0], lists[1]); err != nil {
		return errorf(CodeBadRequest, "%v", err)
	}
	return nil
}

// Relays rend les relais et rendez-vous propres au téléphone, avec ce que
// chaque adresse a donné en dernier (tableau de relay). Sans réseau.
func (c *Core) Relays() (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	out := []relayView{}
	relays, rendezvous := c.cl.RelayAddrs()
	for _, a := range slices.Concat(relays, rendezvous) {
		if slices.ContainsFunc(out, func(v relayView) bool { return v.Address == a }) {
			continue
		}
		v := relayView{Address: a, Kind: RelayMultiaddr, Relays: []string{}, Rendezvous: []string{}}
		if relayurl.IsURL(a) {
			v = siteView(a, c.cl.Site(a))
		} else {
			if slices.Contains(relays, a) {
				v.Relays = []string{a}
			}
			if slices.Contains(rendezvous, a) {
				v.Rendezvous = []string{a}
			}
		}
		out = append(out, v)
	}
	return mustJSON(out), nil
}

func siteView(address string, e relayurl.Entry) relayView {
	v := relayView{Address: address, Kind: RelayURL, Relays: nonNil(e.Relays), Rendezvous: nonNil(e.Rendezvous), FetchedAt: datep(e.FetchedAt), CheckedAt: datep(e.CheckedAt), ServedBy: e.ServedBy}
	if e.Code != "" {
		v.Failure = &failure{Code: e.Code, Message: e.Error}
	}
	return v
}

func datep(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
