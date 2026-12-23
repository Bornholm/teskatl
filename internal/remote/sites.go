package remote

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/relayurl"
	"github.com/bornholm/teskatl/proto"
)

// Suivi des sites de relais. La configuration garde l'adresse du site ; la
// machine relit son document et suit le relais qu'il désigne, sans
// intervention ni redémarrage.
//
// Un relais nouveau est utilisé dès qu'il est connu. Un relais que le
// document ne donne plus reste utilisé relayurl.Retention, sans être donné
// aux appareils : un téléphone qui ne connaît que lui y trouve encore la
// machine et y apprend le nouveau. Puis la connexion est fermée.

// watchTiming règle le suivi ; les valeurs nulles prennent celles de
// defaultWatch.
type watchTiming struct {
	// tick sépare deux examens.
	tick time.Duration
	// refresh sépare deux lectures réussies.
	refresh time.Duration
	// retry est le délai après un échec, doublé jusqu'à maxRetry.
	retry, maxRetry time.Duration
	// down est la durée sans connexion au relais après laquelle le site est
	// relu, puis le délai entre deux lectures, doublé jusqu'à maxRetry.
	down time.Duration
}

var defaultWatch = watchTiming{tick: 10 * time.Second, refresh: 6 * time.Hour, retry: time.Minute, maxRetry: time.Hour, down: 2 * time.Minute}

// relayLists est l'ensemble des relais et rendez-vous utilisés.
type relayLists struct{ relays, rendezvous []string }

func (n *Node) openSites() (err error) {
	if n.opts.Relays, err = relayurl.ParseList(n.opts.Relays); err != nil {
		return fmt.Errorf("relais : %w", err)
	}
	if n.opts.Rendezvous, err = relayurl.ParseList(n.opts.Rendezvous); err != nil {
		return fmt.Errorf("rendez-vous : %w", err)
	}
	if n.opts.watch == (watchTiming{}) {
		n.opts.watch = defaultWatch
	}
	if n.opts.now == nil {
		n.opts.now = time.Now
	}
	n.sites = relayurl.NewDirectoryAt(n.opts.RelayCache, n.opts.Resolver, n.opts.now)
	if err := n.sites.Keep(n.siteURLs()...); err != nil {
		n.opts.Logger.Warn("réponses des sites de relais non gardées", "err", err)
	}
	return nil
}

// siteURLs rend les sites configurés, sans doublon.
func (n *Node) siteURLs() []string {
	var out []string
	for _, a := range slices.Concat(n.opts.Relays, n.opts.Rendezvous) {
		if relayurl.IsURL(a) && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// currentRelays rend les multiaddrs actuelles des relais et des rendez-vous
// configurés.
func (n *Node) currentRelays() (relays, rendezvous []string) {
	if n.sites == nil {
		return n.opts.Relays, n.opts.Rendezvous
	}
	return n.sites.Expand(n.opts.Relays, n.opts.Rendezvous)
}

// deviceRelays rend les relais à donner aux appareils : ceux qu'un téléphone
// peut joindre, et où la machine a le plus de chances de répondre.
func (n *Node) deviceRelays() []string {
	relays, _ := n.currentRelays()
	addrs := n.tr.Addrs()
	return workingRelays(phoneAddrs(relays, n.opts.ShareLocalAddrs), func(id string) bool { return hasCircuit(addrs, id) }, n.connectedTo)
}

// workingRelays garde les adresses de libp2p.MaxReservations pairs au plus :
// ceux où un circuit est réservé, puis ceux auxquels la machine est reliée
// (une réservation chez un relais privé ne s'annonce pas), puis l'ordre donné.
func workingRelays(relays []string, reserved, connected func(id string) bool) []string {
	rank := func(a string) int {
		for id := range peerSet([]string{a}) {
			switch {
			case reserved(id):
				return 0
			case connected(id):
				return 1
			}
		}
		return 2
	}
	sorted := slices.Clone(relays)
	slices.SortStableFunc(sorted, func(a, b string) int { return rank(a) - rank(b) })
	return firstPeers(sorted, libp2p.MaxReservations)
}

// hasCircuit dit si addrs annonce un circuit par le relais id.
func hasCircuit(addrs []string, id string) bool {
	return slices.ContainsFunc(addrs, func(a string) bool { return strings.Contains(a, "/p2p/"+id+"/p2p-circuit") })
}

// withoutCircuits ôte de addrs les circuits par les relais d'identité peers.
func withoutCircuits(addrs []string, peers map[string]bool) []string {
	return slices.DeleteFunc(slices.Clone(addrs), func(a string) bool {
		before, _, circuit := strings.Cut(a, "/p2p-circuit")
		return circuit && peers[before[strings.LastIndexByte(before, '/')+1:]]
	})
}

// firstPeers garde les adresses des max premiers pairs.
func firstPeers(addrs []string, max int) []string {
	var out []string
	seen := map[string]bool{}
	for _, a := range addrs {
		infos, err := libp2p.PeerInfos([]string{a})
		if err != nil {
			continue
		}
		id := string(infos[0].ID)
		if !seen[id] && len(seen) == max {
			continue
		}
		seen[id] = true
		out = append(out, a)
	}
	return out
}

// retiredAddrs rend les adresses retirées depuis peu par les sites, qui ne
// sont pas revenues par ailleurs.
func (n *Node) retiredAddrs() relayLists {
	var l relayLists
	relays, rendezvous := n.currentRelays()
	add := func(list *[]string, current []string, retired []relayurl.Retired) {
		for _, r := range retired {
			if !slices.Contains(current, r.Addr) && !slices.Contains(*list, r.Addr) {
				*list = append(*list, r.Addr)
			}
		}
	}
	for _, u := range n.siteURLs() {
		e := n.sites.Get(u)
		if slices.Contains(n.opts.Relays, u) {
			add(&l.relays, relays, e.RetiredRelays)
		}
		if slices.Contains(n.opts.Rendezvous, u) {
			add(&l.rendezvous, rendezvous, e.RetiredRendezvous)
		}
	}
	return l
}

// wantedRelays ajoute aux adresses actuelles celles retirées depuis peu, dans
// les places que les relais actuels laissent. Les actuels y sont tous, même
// au-delà des réservations : AutoRelay se rabat sur ceux qui répondent.
func (n *Node) wantedRelays() relayLists {
	relays, rendezvous := n.currentRelays()
	retired := n.retiredAddrs()
	left := max(0, libp2p.MaxReservations-len(peerSet(relays)))
	return relayLists{
		relays:     slices.Concat(relays, firstPeers(retired.relays, left)),
		rendezvous: slices.Concat(rendezvous, retired.rendezvous),
	}
}

// lastingAddrs ôte de addrs les circuits par un relais retiré.
func (n *Node) lastingAddrs(addrs []string) []string {
	current, _ := n.currentRelays()
	keep, retired := peerSet(current), peerSet(n.retiredAddrs().relays)
	maps.DeleteFunc(retired, func(id string, _ bool) bool { return keep[id] })
	if len(retired) == 0 {
		return addrs
	}
	return withoutCircuits(addrs, retired)
}

func peerSet(addrs []string) map[string]bool {
	out := map[string]bool{}
	infos, _ := libp2p.PeerInfos(addrs)
	for _, i := range infos {
		out[string(i.ID)] = true
	}
	return out
}

// applyRelays donne à l'hôte les listes voulues, si elles ont changé.
func (n *Node) applyRelays() {
	l := n.wantedRelays()
	if slices.Equal(l.relays, n.applied.relays) && slices.Equal(l.rendezvous, n.applied.rendezvous) {
		return
	}
	if err := n.tr.SetRelays(l.relays); err != nil {
		n.opts.Logger.Error("relais non appliqués", "err", err)
		return
	}
	if n.rdv != nil {
		servers, err := libp2p.PeerInfos(l.rendezvous)
		if err != nil {
			n.opts.Logger.Error("rendez-vous non appliqués", "err", err)
			return
		}
		n.rdv.SetServers(servers...)
	}
	n.applied = l
	n.opts.Logger.Info("relais mis à jour", "relays", l.relays, "rendezvous", l.rendezvous)
}

// siteWatch est l'échéancier d'un site.
type siteWatch struct {
	next      time.Time
	fails     int
	downSince time.Time
	downWait  time.Duration
}

// siteResult est l'issue d'une lecture.
type siteResult struct {
	site          string
	before, after relayurl.Entry
	err           error
}

// watchSites relit chaque site au démarrage, à intervalle, après un échec
// et quand ses relais ne répondent plus. Les sites sont lus en parallèle :
// ce que l'un donne s'applique sans attendre les autres.
func (n *Node) watchSites() {
	w := n.opts.watch
	state := map[string]*siteWatch{}
	for _, u := range n.siteURLs() {
		state[u] = &siteWatch{downWait: w.down}
	}
	results := make(chan siteResult)
	reading := map[string]bool{}
	defer func() {
		for range reading {
			<-results
		}
	}()
	tick := time.NewTicker(w.tick)
	defer tick.Stop()
	for {
		for _, u := range n.siteURLs() {
			if reading[u] || !state[u].due(time.Now(), n.siteDown(u), w) {
				continue
			}
			reading[u] = true
			before := n.sites.Get(u)
			go func() {
				after, err := n.sites.Refresh(n.ctx, u)
				results <- siteResult{u, before, after, err}
			}()
		}
		n.applyRelays()
		select {
		case <-n.ctx.Done():
			return
		case r := <-results:
			delete(reading, r.site)
			if n.ctx.Err() == nil {
				n.siteRead(state[r.site], r)
			}
		case <-tick.C:
		}
	}
}

// due dit si le site est à relire maintenant ; down, que la machine n'est
// reliée à aucun de ses relais.
func (s *siteWatch) due(now time.Time, down bool, w watchTiming) bool {
	switch {
	case !down:
		s.downSince, s.downWait = time.Time{}, w.down
	case s.downSince.IsZero():
		s.downSince = now
	case now.Sub(s.downSince) >= s.downWait:
		s.downSince, s.downWait = now, min(2*s.downWait, max(w.down, w.maxRetry))
		return true
	}
	return !now.Before(s.next)
}

// siteRead prend acte d'une lecture et fixe la suivante.
func (n *Node) siteRead(s *siteWatch, r siteResult) {
	w := n.opts.watch
	if r.err != nil {
		wait := min(w.retry<<min(s.fails, 16), w.maxRetry)
		s.fails++
		s.next = time.Now().Add(wait)
		n.opts.Logger.Warn("site de relais non résolu, dernière réponse gardée", "site", r.site, "known", !r.before.FetchedAt.IsZero(), "retry", wait, "err", r.err)
		return
	}
	n.logPeerChange(r.before, r.after)
	s.fails = 0
	// Un peu de hasard : les machines d'un même relais ne reviennent pas
	// toutes ensemble.
	s.next = time.Now().Add(w.refresh - rand.N(w.refresh/5+1))
}

// logPeerChange signale un site qui désigne d'autres pairs qu'avant, pour les
// rôles que la machine lui demande : rien ne prouve que le nouveau relais
// appartient à la même personne.
func (n *Node) logPeerChange(before, after relayurl.Entry) {
	for _, r := range []struct {
		what       string
		configured []string
		was, is    []string
	}{{"relais", n.opts.Relays, before.Relays, after.Relays}, {"rendez-vous", n.opts.Rendezvous, before.Rendezvous, after.Rendezvous}} {
		was, is := peerSet(r.was), peerSet(r.is)
		if len(was) > 0 && slices.Contains(r.configured, after.URL) && !maps.Equal(was, is) {
			n.opts.Logger.Warn("le site désigne un autre "+r.what, "site", after.URL, "before", slices.Sorted(maps.Keys(was)), "after", slices.Sorted(maps.Keys(is)), "served_by", after.ServedBy)
		}
	}
}

// siteDown dit si la machine n'est reliée à aucun des relais et rendez-vous
// du site dont elle se sert.
func (n *Node) siteDown(site string) bool {
	e := n.sites.Get(site)
	used := peerSet(slices.Concat(n.applied.relays, n.applied.rendezvous))
	ids := peerSet(slices.Concat(e.Relays, e.Rendezvous))
	maps.DeleteFunc(ids, func(id string, _ bool) bool { return !used[id] })
	if len(ids) == 0 || n.opts.PublicReachable {
		return false
	}
	for id := range ids {
		if n.connectedTo(id) {
			return false
		}
	}
	return true
}

func (n *Node) connectedTo(id string) bool {
	p, err := peer.Decode(id)
	return err == nil && n.tr.Host().Network().Connectedness(p) == network.Connected
}

// siteStatus décrit les sites configurés.
func (n *Node) siteStatus() []proto.RelaySite {
	if n.sites == nil {
		return nil
	}
	var out []proto.RelaySite
	for _, u := range n.siteURLs() {
		out = append(out, n.usedSite(n.sites.Get(u)))
	}
	return out
}

// usedSite est SiteStatus sans les adresses retirées d'un rôle que la
// configuration ne demande pas au site.
func (n *Node) usedSite(e relayurl.Entry) proto.RelaySite {
	s := SiteStatus(e)
	if !slices.Contains(n.opts.Relays, e.URL) {
		s.RetiredRelays = nil
	}
	if !slices.Contains(n.opts.Rendezvous, e.URL) {
		s.RetiredRendezvous = nil
	}
	return s
}

// SiteStatus décrit ce qu'on sait d'un site, sous la forme du contrat.
func SiteStatus(e relayurl.Entry) proto.RelaySite {
	s := proto.RelaySite{URL: e.URL, Relays: e.Relays, Rendezvous: e.Rendezvous, Code: e.Code, Error: e.Error, ServedBy: e.ServedBy}
	if !e.FetchedAt.IsZero() {
		s.FetchedAt = &e.FetchedAt
	}
	if !e.CheckedAt.IsZero() {
		s.CheckedAt = &e.CheckedAt
	}
	for _, r := range e.RetiredRelays {
		s.RetiredRelays = append(s.RetiredRelays, r.Addr)
	}
	for _, r := range e.RetiredRendezvous {
		s.RetiredRendezvous = append(s.RetiredRendezvous, r.Addr)
	}
	return s
}
