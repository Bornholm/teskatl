package relayurl

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Retention est la durée pendant laquelle une adresse disparue du document
// reste utilisée. Un appareil qui ne connaît que l'ancien relais y trouve
// encore la machine, et y apprend le nouveau.
const Retention = 7 * 24 * time.Hour

// Retired est une adresse que le document ne donne plus.
type Retired struct {
	Addr  string    `json:"addr"`
	Until time.Time `json:"until"`
}

// Entry est ce qu'on sait d'un site.
type Entry struct {
	URL string `json:"url"`
	// Relays et Rendezvous : dernière bonne réponse.
	Relays     []string `json:"relays"`
	Rendezvous []string `json:"rendezvous"`
	// FetchedAt : date de la dernière bonne réponse, zéro sans aucune.
	FetchedAt time.Time `json:"fetched_at,omitzero"`
	// CheckedAt : date du dernier essai ; Code et Error, son échec.
	CheckedAt time.Time `json:"checked_at,omitzero"`
	Code      string    `json:"code,omitempty"`
	Error     string    `json:"error,omitempty"`
	// ServedBy : URL qui a servi la dernière bonne réponse, si le site
	// délègue à un autre hôte par une redirection.
	ServedBy string `json:"served_by,omitempty"`

	RetiredRelays     []Retired `json:"retired_relays,omitempty"`
	RetiredRendezvous []Retired `json:"retired_rendezvous,omitempty"`
}

// Directory résout des sites et garde la dernière bonne réponse de chacun,
// sur disque pour les sites retenus par Keep. Les autres ne restent qu'en
// mémoire, les maxUnkept derniers.
type Directory struct {
	path     string
	resolver *Resolver

	// now est l'horloge (time.Now ; une autre pour les tests).
	now func() time.Time

	mu      sync.Mutex
	entries map[string]Entry
	kept    []string
}

// ReadFile rend les réponses gardées dans path, sans erreur : un fichier
// absent ou abîmé ne coûte qu'une nouvelle résolution. Les adresses retirées
// depuis plus de Retention n'y sont plus.
func ReadFile(path string) map[string]Entry { return readFile(path, time.Now()) }

func readFile(path string, now time.Time) map[string]Entry {
	out := map[string]Entry{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var list []Entry
	if json.Unmarshal(b, &list) != nil {
		return out
	}
	for _, e := range list {
		if c, err := Parse(e.URL); err != nil || c != e.URL || !validAddrs(e.Relays) || !validAddrs(e.Rendezvous) {
			continue
		}
		drop := func(r Retired) bool { return !validAddrs([]string{r.Addr}) }
		e.RetiredRelays = slices.DeleteFunc(e.RetiredRelays, drop)
		e.RetiredRendezvous = slices.DeleteFunc(e.RetiredRendezvous, drop)
		out[e.URL] = e.at(now)
	}
	return out
}

// at rend l'entrée telle qu'elle vaut à now : sans les adresses retirées
// dont le délai est passé, et avec des listes jamais nulles.
func (e Entry) at(now time.Time) Entry {
	alive := func(l []Retired) (out []Retired) {
		for _, r := range l {
			if now.Before(r.Until) {
				out = append(out, r)
			}
		}
		return out
	}
	e.RetiredRelays, e.RetiredRendezvous = alive(e.RetiredRelays), alive(e.RetiredRendezvous)
	if e.Relays == nil {
		e.Relays = []string{}
	}
	if e.Rendezvous == nil {
		e.Rendezvous = []string{}
	}
	return e
}

func validAddrs(addrs []string) bool {
	return !slices.ContainsFunc(addrs, func(a string) bool { c, err := Parse(a); return err != nil || IsURL(c) })
}

// NewDirectory lit les réponses gardées dans path (vide : rien sur disque).
// resolver nil prend celui par défaut.
func NewDirectory(path string, resolver *Resolver) *Directory {
	return NewDirectoryAt(path, resolver, time.Now)
}

// NewDirectoryAt est NewDirectory avec une horloge donnée (tests).
func NewDirectoryAt(path string, resolver *Resolver, now func() time.Time) *Directory {
	if resolver == nil {
		resolver = &Resolver{}
	}
	d := &Directory{path: path, resolver: resolver, now: now, entries: map[string]Entry{}}
	if path != "" {
		d.entries = readFile(path, now())
	}
	return d
}

// Keep retient les sites de addrs (les multiaddrs sont ignorées) et oublie
// les autres. Une réponse déjà obtenue pour un site retenu est gardée.
func (d *Directory) Keep(addrs ...string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.kept = nil
	for _, a := range addrs {
		if IsURL(a) && !slices.Contains(d.kept, a) {
			d.kept = append(d.kept, a)
		}
	}
	for u := range d.entries {
		if !slices.Contains(d.kept, u) {
			delete(d.entries, u)
		}
	}
	return d.saveLocked()
}

// Get rend ce qu'on sait d'un site, sans réseau. Les adresses retirées
// rendues sont celles à utiliser encore.
func (d *Directory) Get(site string) Entry {
	d.mu.Lock()
	defer d.mu.Unlock()
	e := d.entries[site]
	e.URL = site
	return e.at(d.now())
}

// Refresh résout un site. Un échec garde la dernière bonne réponse : l'entrée
// rendue la porte, avec l'erreur.
func (d *Directory) Refresh(ctx context.Context, site string) (Entry, error) {
	doc, err := d.resolver.Fetch(ctx, site)
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now().UTC()
	e := d.entries[site].at(now)
	e.URL, e.CheckedAt, e.Code, e.Error = site, now, "", ""
	if err != nil {
		if ctx.Err() == context.Canceled {
			e = d.entries[site].at(now)
			e.URL = site
			return e, err // arrêt demandé : rien d'appris
		}
		e.Code, e.Error = CodeOf(err), err.Error()
	} else {
		e.RetiredRelays = retire(e.RetiredRelays, e.Relays, doc.Relays, now)
		e.RetiredRendezvous = retire(e.RetiredRendezvous, e.Rendezvous, doc.Rendezvous, now)
		e.Relays, e.Rendezvous, e.FetchedAt, e.ServedBy = doc.Relays, doc.Rendezvous, now, doc.servedBy
	}
	d.entries[site] = e
	if slices.Contains(d.kept, site) {
		_ = d.saveLocked() // au pire, résolu de nouveau au démarrage
	} else {
		d.evictLocked()
	}
	return e, err
}

// maxUnkept borne les sites résolus sans être retenus par Keep.
const maxUnkept = 8

// evictLocked oublie les plus anciens essais au-delà de maxUnkept.
func (d *Directory) evictLocked() {
	var unkept []Entry
	for u, e := range d.entries {
		if !slices.Contains(d.kept, u) {
			unkept = append(unkept, e)
		}
	}
	slices.SortFunc(unkept, func(a, b Entry) int { return b.CheckedAt.Compare(a.CheckedAt) })
	for _, e := range unkept[min(len(unkept), maxUnkept):] {
		delete(d.entries, e.URL)
	}
}

// retire ajoute aux adresses retirées celles de before absentes de after,
// et ôte celles qui sont revenues ou périmées.
func retire(old []Retired, before, after []string, now time.Time) []Retired {
	var out []Retired
	for _, r := range old {
		if now.Before(r.Until) && !slices.Contains(after, r.Addr) {
			out = append(out, r)
		}
	}
	for _, a := range before {
		if !slices.Contains(after, a) && !slices.ContainsFunc(out, func(r Retired) bool { return r.Addr == a }) {
			out = append(out, Retired{Addr: a, Until: now.Add(Retention)})
		}
	}
	if len(out) > MaxAddrs {
		out = out[len(out)-MaxAddrs:]
	}
	return out
}

// Expand remplace chaque site de relays et de rendezvous par ses adresses
// connues ; les multiaddrs passent telles quelles.
func (d *Directory) Expand(relays, rendezvous []string) (r, v []string) {
	add := func(out *[]string, a string) {
		if !slices.Contains(*out, a) {
			*out = append(*out, a)
		}
	}
	expand := func(list []string, pick func(Entry) []string) (out []string) {
		for _, a := range list {
			if !IsURL(a) {
				add(&out, a)
				continue
			}
			for _, x := range pick(d.Get(a)) {
				add(&out, x)
			}
		}
		return out
	}
	return expand(relays, func(e Entry) []string { return e.Relays }), expand(rendezvous, func(e Entry) []string { return e.Rendezvous })
}

func (d *Directory) saveLocked() error {
	if d.path == "" {
		return nil
	}
	list := []Entry{}
	for _, u := range d.kept {
		if e, ok := d.entries[u]; ok {
			list = append(list, e)
		}
	}
	if len(list) == 0 {
		if err := os.Remove(d.path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(d.path), 0o700); err != nil {
		return err
	}
	tmp := d.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, d.path)
}
