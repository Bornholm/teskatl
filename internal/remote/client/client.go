// Package client est le client distant de Teskatl : il joue le rôle du
// téléphone. Il s'appaire avec des machines (contenu de QR code ou code
// saisi), garde leur description, s'y connecte en direct ou par un relais,
// et suit des sessions en reprenant au curseur après chaque coupure, sans
// perte ni doublon.
//
// La façade gomobile (phase 7) l'emballe : ses signatures n'exposent aucun
// type libp2p, seulement des types de base, les types du contrat (package
// proto) et des interfaces de rappel.
//
// Un client a un répertoire d'état à lui : son identité (identity.key, en
// 0600) et ses machines (machines.json).
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/mdns"
	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/relayurl"
)

// Erreurs du client.
var (
	// ErrUnreachable : la machine ne répond pas (réseau, machine éteinte,
	// démon arrêté). Une nouvelle tentative peut réussir.
	ErrUnreachable = clientapi.ErrUnreachable
	// ErrUnauthorized : la machine refuse cet appareil (jamais appairé ou
	// révoqué). Un nouvel appairage est nécessaire (F04-08, ERR-15).
	ErrUnauthorized = errors.New("cet appareil n'est pas autorisé sur la machine : un nouvel appairage est nécessaire")
	// ErrBadOption : une option du client est invalide.
	ErrBadOption = errors.New("option invalide")
	// ErrUnknownMachine : aucune machine appairée ne correspond.
	ErrUnknownMachine = errors.New("machine inconnue")
)

// Options règle un client.
type Options struct {
	// StateDir est le répertoire d'état du client.
	StateDir string
	// DeviceName est le nom que l'appareil propose aux machines.
	DeviceName string
	// AnnounceName annonce DeviceName aux machines appairées à chaque
	// connexion : un nom changé depuis l'appairage y est appliqué. Sans
	// lui, DeviceName ne sert qu'aux appairages.
	AnnounceName bool
	// ClientName et Version présentent le client au démon.
	ClientName string
	Version    string
	// ListenAddrs : adresses d'écoute (QUIC et TCP, ports libres, par
	// défaut).
	ListenAddrs []string
	// Rendezvous : serveurs de rendez-vous à interroger en plus de ceux des
	// machines, pour trouver une machine à partir du seul code. Une adresse
	// https:// désigne un site qui les donne (relayurl).
	Rendezvous []string
	// Relays : relais Circuit v2 (multiaddrs terminées par /p2p/<id>) par
	// lesquels joindre une machine, en plus des siens : pour un
	// appairage par le seul code hors du réseau local, quand le
	// rendez-vous ne donne pas de chemin joignable. Une adresse https://
	// est acceptée aussi.
	Relays []string
	// Resolver lit les documents des sites (défaut : celui de relayurl).
	Resolver *relayurl.Resolver
	// MDNS cherche les machines sur le réseau local.
	MDNS bool
	// ForceRelay n'essaie que les circuits des relais des machines (essais
	// du chemin relayé).
	ForceRelay bool
	Logger     *slog.Logger
}

// Machine est une machine appairée, vue du client (SPEC 13.1).
type Machine struct {
	// ID est l'identité réseau de la machine.
	ID string `json:"id"`
	// Name est le nom local, choisi par l'utilisateur.
	Name string `json:"name"`
	// ProposedName est le nom fourni par la machine à l'appairage.
	ProposedName string     `json:"proposed_name"`
	Addrs        []string   `json:"addrs,omitempty"`
	Relays       []string   `json:"relays,omitempty"`
	Rendezvous   []string   `json:"rendezvous,omitempty"`
	PairedAt     time.Time  `json:"paired_at"`
	LastSeen     *time.Time `json:"last_seen,omitempty"`
}

// Client est un client distant.
type Client struct {
	opts Options
	tr   *libp2p.Transport
	md   *mdns.Discovery

	ctx    context.Context
	cancel context.CancelFunc

	// dir garde les réponses des sites ; relays et rendezvous sont les
	// adresses données par l'utilisateur, sous leur forme canonique.
	dir *relayurl.Directory

	mu         sync.Mutex
	machines   map[string]Machine
	relays     []string
	rendezvous []string
	// closing : Close est appelé, plus aucune lecture de site ne part.
	closing  bool
	fetching sync.WaitGroup
}

// New ouvre le répertoire d'état et démarre l'hôte du client.
func New(opts Options) (*Client, error) {
	if opts.StateDir == "" {
		return nil, errors.New("répertoire d'état du client manquant")
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.ClientName == "" {
		opts.ClientName = "teskatl-remote"
	}
	relays, rendezvous, err := parseRelays(opts.Relays, opts.Rendezvous)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(opts.StateDir, 0o700); err != nil {
		return nil, err
	}
	c := &Client{opts: opts, machines: map[string]Machine{}, relays: relays, rendezvous: rendezvous}
	c.dir = relayurl.NewDirectory(filepath.Join(opts.StateDir, "relays.json"), opts.Resolver)
	c.keepSites()
	if err := c.load(); err != nil {
		return nil, err
	}
	tr, err := libp2p.New(libp2p.Options{
		KeyFile:     filepath.Join(opts.StateDir, "identity.key"),
		ListenAddrs: opts.ListenAddrs,
	})
	if err != nil {
		return nil, err
	}
	c.tr = tr
	c.ctx, c.cancel = context.WithCancel(context.Background())
	if opts.MDNS && !opts.ForceRelay {
		c.md = mdns.New(tr.Host())
		if err := c.md.Advertise(c.ctx, pairing.LocalNamespace); err != nil {
			opts.Logger.Warn("mDNS indisponible", "err", err)
		}
	}
	return c, nil
}

// Close arrête le client. Il attend les lectures de sites en cours, qui
// écrivent leur cache.
func (c *Client) Close() error {
	c.cancel()
	c.mu.Lock()
	c.closing = true
	c.mu.Unlock()
	c.fetching.Wait()
	return c.tr.Close()
}

// PeerID rend l'identité réseau de l'appareil.
func (c *Client) PeerID() string { return string(c.tr.LocalPeer()) }

// DeviceName rend le nom que l'appareil propose aux machines.
func (c *Client) DeviceName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.opts.DeviceName
}

// announcedName rend le nom annoncé à la connexion, ou "".
func (c *Client) announcedName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.opts.AnnounceName {
		return ""
	}
	return c.opts.DeviceName
}

// SetDeviceName change le nom de l'appareil : il est proposé aux
// prochains appairages et annoncé aux machines appairées à chaque
// connexion (client_hello, AnnounceName devient vrai), les connexions
// ouvertes gardant l'ancien.
func (c *Client) SetDeviceName(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.opts.DeviceName = name
	c.opts.AnnounceName = true
}

func (c *Client) machinesPath() string { return filepath.Join(c.opts.StateDir, "machines.json") }

func (c *Client) load() error {
	b, err := os.ReadFile(c.machinesPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var list []Machine
	if err := json.Unmarshal(b, &list); err != nil {
		return fmt.Errorf("%s illisible : %w", c.machinesPath(), err)
	}
	for _, m := range list {
		c.machines[m.ID] = m
	}
	return nil
}

// saveLocked écrit la liste des machines ; c.mu est tenu.
func (c *Client) saveLocked() error {
	list := c.listLocked()
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.machinesPath() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.machinesPath())
}

func (c *Client) listLocked() []Machine {
	list := make([]Machine, 0, len(c.machines))
	for _, m := range c.machines {
		list = append(list, m)
	}
	slices.SortFunc(list, func(a, b Machine) int { return a.PairedAt.Compare(b.PairedAt) })
	return list
}

// Machines rend les machines appairées, par date d'appairage.
func (c *Client) Machines() []Machine {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.listLocked()
}

// Machine trouve une machine par son identité, un préfixe ou un suffixe
// sans ambiguïté de celle-ci, ou son nom local.
func (c *Client) Machine(ref string) (Machine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.machineLocked(ref)
}

func (c *Client) machineLocked(ref string) (Machine, error) {
	ref = strings.TrimSpace(ref)
	if m, ok := c.machines[ref]; ok {
		return m, nil
	}
	var found []Machine
	for _, m := range c.machines {
		if ref != "" && (strings.HasPrefix(m.ID, ref) || strings.HasSuffix(m.ID, ref) || strings.EqualFold(m.Name, ref)) {
			found = append(found, m)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return Machine{}, fmt.Errorf("%w : %s", ErrUnknownMachine, ref)
	}
	return Machine{}, fmt.Errorf("désignation de machine ambiguë : %s", ref)
}

// RenameMachine change le nom local d'une machine, sans toucher à son
// identité (F03-06).
func (c *Client) RenameMachine(ref, name string) (Machine, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Machine{}, errors.New("nom vide")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m, err := c.machineLocked(ref)
	if err != nil {
		return Machine{}, err
	}
	m.Name = name
	c.machines[m.ID] = m
	return m, c.saveLocked()
}

// ForgetMachine oublie une machine sur cet appareil. La machine n'en est
// pas informée : ce n'est pas une révocation.
func (c *Client) ForgetMachine(ref string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, err := c.machineLocked(ref)
	if err != nil {
		return err
	}
	delete(c.machines, m.ID)
	return c.saveLocked()
}

// remember enregistre ou met à jour une machine ; known indique qu'elle
// l'était déjà (F02-12 : pas de doublon, le nom local est gardé).
func (c *Client) remember(d pairing.Descriptor) (m Machine, known bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, known = c.machines[d.PeerID]
	if !known {
		m = Machine{ID: d.PeerID, Name: d.Name, PairedAt: time.Now().UTC()}
		if m.Name == "" {
			m.Name = d.PeerID
		}
	}
	m.ProposedName = d.Name
	m.Addrs, m.Relays, m.Rendezvous = d.Addrs, d.Relays, d.Rendezvous
	c.machines[m.ID] = m
	return m, known, c.saveLocked()
}

// seen note une connexion réussie.
func (c *Client) seen(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.machines[id]
	if !ok {
		return
	}
	now := time.Now().UTC()
	m.LastSeen = &now
	c.machines[id] = m
	_ = c.saveLocked()
}

// reachTimeout borne la demande des moyens de joindre une machine.
const reachTimeout = 5 * time.Second

// refreshReach demande à une machine connectée comment la joindre
// (status.reach) et le garde : ses relais et rendez-vous actuels, et ses
// adresses en plus de celles déjà connues. Une machine reconfigurée après
// l'appairage reste ainsi joignable hors du réseau local. Sans réponse,
// rien ne change.
func (c *Client) refreshReach(ctx context.Context, cl *clientapi.Client, id string) {
	ctx, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	st, err := cl.Status(ctx)
	if err != nil || st.Reach == nil {
		return
	}
	r := st.Reach
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.machines[id]
	if !ok {
		return
	}
	addrs := mergeAddrs(r.Addrs, m.Addrs)
	if slices.Equal(addrs, m.Addrs) && slices.Equal(r.Relays, m.Relays) && slices.Equal(r.Rendezvous, m.Rendezvous) {
		return
	}
	m.Addrs, m.Relays, m.Rendezvous = addrs, r.Relays, r.Rendezvous
	c.machines[id] = m
	if err := c.saveLocked(); err != nil {
		c.opts.Logger.Warn("adresses de la machine non gardées", "machine", id, "err", err)
		return
	}
	c.opts.Logger.Debug("moyens de joindre la machine mis à jour", "machine", id, "addrs", len(addrs), "relays", len(r.Relays), "rendezvous", len(r.Rendezvous))
}

// relocate garde les adresses trouvées pour une machine, pour que la
// prochaine connexion les essaie d'emblée.
func (c *Client) relocate(id string, addrs []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.machines[id]
	if !ok {
		return
	}
	m.Addrs = addrs
	c.machines[id] = m
	_ = c.saveLocked()
}

// circuits rend les adresses de circuit d'une machine par ses relais.
func circuits(id string, relays []string) []string {
	var out []string
	for _, r := range relays {
		out = append(out, strings.TrimSuffix(r, "/")+"/p2p-circuit/p2p/"+id)
	}
	return out
}

// addPeer donne au transport les adresses connues d'une machine : celles
// reçues (directes et circuits) et les circuits par ses relais ; libp2p
// essaie les directes d'abord. En ForceRelay, les seuls circuits.
func (c *Client) addPeer(id string, addrs, relays []string) {
	var list []string
	for _, a := range addrs {
		if !c.opts.ForceRelay || strings.Contains(a, "/p2p-circuit") {
			list = append(list, a)
		}
	}
	// Les relais de la machine d'abord, puis ceux du client.
	seen := map[string]bool{}
	own, _ := c.ownRelays()
	for _, r := range slices.Concat(relays, own) {
		if !seen[r] {
			seen[r] = true
			list = append(list, circuits(id, []string{r})...)
		}
	}
	c.tr.AddPeer(transport.PeerInfo{ID: transport.PeerID(id), Addrs: list})
}
