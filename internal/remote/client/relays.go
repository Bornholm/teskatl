package client

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/rendezvous"
	"github.com/bornholm/teskatl/internal/relayurl"
)

// Âges au-delà desquels la réponse d'un site est relue : à l'appairage, un
// geste de l'utilisateur, plus tôt que lors d'une recherche, que le lien
// relance tout seul.
const (
	pairSiteAge   = 5 * time.Minute
	lookupSiteAge = time.Hour
	// retrySiteAge sépare deux essais d'un site qui échoue.
	retrySiteAge = 5 * time.Minute
)

func parseRelays(relays, rendezvous []string) (r, v []string, err error) {
	if r, err = relayurl.ParseList(relays); err != nil {
		return nil, nil, fmt.Errorf("%w : relais : %w", ErrBadOption, err)
	}
	if v, err = relayurl.ParseList(rendezvous); err != nil {
		return nil, nil, fmt.Errorf("%w : rendez-vous : %w", ErrBadOption, err)
	}
	return r, v, nil
}

// SetRelays remplace les relais et les rendez-vous de l'appareil, à chaud :
// la prochaine recherche ou connexion s'en sert. Les connexions ouvertes ne
// changent pas. Les sites sont résolus en arrière-plan.
func (c *Client) SetRelays(relays, rendezvous []string) error {
	r, v, err := parseRelays(relays, rendezvous)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.relays, c.rendezvous = r, v
	c.mu.Unlock()
	c.keepSites()
	c.refreshSites(pairSiteAge)
	return nil
}

// RelayAddrs rend les relais et les rendez-vous donnés par l'utilisateur,
// sites compris.
func (c *Client) RelayAddrs() (relays, rendezvous []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.relays), slices.Clone(c.rendezvous)
}

// sites rend les sites parmi eux, sans doublon.
func (c *Client) sites() []string {
	var out []string
	relays, rendezvous := c.RelayAddrs()
	for _, a := range slices.Concat(relays, rendezvous) {
		if relayurl.IsURL(a) && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// Site rend ce qu'on sait d'un site, sans réseau.
func (c *Client) Site(site string) relayurl.Entry { return c.dir.Get(site) }

// ResolveSite relit le document d'un site. La réponse n'est gardée sur
// disque que si le site est l'un des relais de l'appareil.
// Close l'interrompt et l'attend.
func (c *Client) ResolveSite(ctx context.Context, site string) (relayurl.Entry, error) {
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return c.dir.Get(site), errClosed
	}
	c.fetching.Add(1)
	c.mu.Unlock()
	defer c.fetching.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(c.ctx, cancel)()
	return c.dir.Refresh(ctx, site)
}

var errClosed = errors.New("client arrêté")

func (c *Client) keepSites() {
	if err := c.dir.Keep(c.sites()...); err != nil {
		c.opts.Logger.Warn("réponses des sites de relais non gardées", "err", err)
	}
}

// ownRelays rend les multiaddrs connues des relais et des rendez-vous de
// l'appareil.
func (c *Client) ownRelays() (relays, rendezvous []string) {
	c.mu.Lock()
	r, v := c.relays, c.rendezvous
	c.mu.Unlock()
	return c.dir.Expand(r, v)
}

func (c *Client) hasRendezvous() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.rendezvous) > 0
}

// rendezvousClient interroge les serveurs de more et ceux de l'appareil ;
// nil s'il n'y en a pas.
func (c *Client) rendezvousClient(more []string) *rendezvous.Client {
	_, own := c.ownRelays()
	servers, err := libp2p.PeerInfos(append(append([]string{}, more...), own...))
	if err != nil || len(servers) == 0 {
		return nil
	}
	return &rendezvous.Client{Transport: c.tr, Addrs: c.tr, Servers: servers}
}

// refreshSites relit en parallèle les sites dont la réponse a plus de
// maxAge. Le canal rendu se ferme à la fin ; il est nil si rien n'est à
// relire. Un échec laisse la dernière bonne réponse.
func (c *Client) refreshSites(maxAge time.Duration) <-chan struct{} {
	var wg sync.WaitGroup
	var due []string
	for _, a := range c.sites() {
		e := c.dir.Get(a)
		if time.Since(e.FetchedAt) < maxAge || e.Code != "" && maxAge > pairSiteAge && time.Since(e.CheckedAt) < retrySiteAge {
			continue
		}
		due = append(due, a)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(due) == 0 || c.closing {
		return nil
	}
	for _, a := range due {
		wg.Go(func() {
			if _, err := c.dir.Refresh(c.ctx, a); err != nil {
				c.opts.Logger.Warn("site de relais non résolu", "site", a, "err", err)
			}
		})
	}
	done := make(chan struct{})
	c.fetching.Go(func() { wg.Wait(); close(done) })
	return done
}

// siteFailure rend l'échec d'un site de l'appareil qui n'a jamais répondu.
func (c *Client) siteFailure() error {
	for _, a := range c.sites() {
		if e := c.dir.Get(a); e.FetchedAt.IsZero() && e.Error != "" {
			return fmt.Errorf("%s : %s", a, e.Error)
		}
	}
	return nil
}
