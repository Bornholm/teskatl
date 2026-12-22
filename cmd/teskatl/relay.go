package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/relayurl"
	"github.com/bornholm/teskatl/internal/remote"
	"github.com/bornholm/teskatl/internal/store"
	"github.com/bornholm/teskatl/proto"
)

const relayUsage = `Usage : teskatl relay <list|add|remove> [options]
  list [--json]                      liste les relais et les rendez-vous configurés, avec leur état
  add <adresse>...                   ajoute des relais, qui servent aussi de rendez-vous
  remove <adresse | id de pair>...   retire des relais, et des rendez-vous
Options de add et remove :
  --relay-only                       ne changer que la liste des relais
  --rendezvous-only                  ne changer que la liste des rendez-vous
Une adresse est celle d'un site, https://relay.example.org ou son seul nom,
ou une multiaddr terminée par /p2p/<id>. Le démon relit le site et suit le
relais qu'il désigne, même si celui-ci change. Pour remove, un id de pair, ou un
préfixe ou un suffixe sans ambiguïté, retire toutes les adresses de ce pair.
Le démon lit la configuration à son démarrage : le redémarrer ensuite.`

func runRelay(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, relayUsage)
		return exitUsage
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "-h", "--help", "help":
		fmt.Println(relayUsage)
		return exitOK
	case "list", "ls":
		return relayList(args)
	case "add":
		return relayChange("add", "<adresse>...", args, addAddrs)
	case "remove", "rm":
		return relayChange("remove", "<adresse | id de pair>...", args, removeAddrs)
	}
	fmt.Fprintf(os.Stderr, "teskatl relay : sous-commande inconnue : %s\n\n%s\n", sub, relayUsage)
	return exitUsage
}

// relayFlags crée les options communes : socket, état et configuration ;
// path rend le fichier de configuration visé.
func relayFlags(name, args string) (fs *flag.FlagSet, socket, statePath *string, path func() string) {
	fs, socket = newFlags("relay "+name, args)
	statePath = fs.String("state", store.DefaultPath(), "fichier d'état du démon ; la configuration est à côté ($"+store.EnvState+" le remplace aussi)")
	configPath := fs.String("config", "", "fichier de configuration (défaut : config.json à côté du fichier d'état)")
	return fs, socket, statePath, func() string {
		if *configPath != "" {
			return *configPath
		}
		return defaultConfigPath(*statePath)
	}
}

// --- lecture et écriture --------------------------------------------------

// addrList est une des deux listes de la configuration.
type addrList struct {
	// what nomme un élément de la liste.
	what  string
	addrs []string
}

// addrLists rend les deux listes de cfg.
func addrLists(cfg daemonConfig) (relays, rendezvous addrList) {
	return addrList{what: "relais", addrs: cfg.Relays}, addrList{what: "rendez-vous", addrs: cfg.Rendezvous}
}

// --- add et remove ----------------------------------------------------------

// changeFunc applique args aux listes et rend ce qu'il faut annoncer ; une
// erreur n'écrit rien.
//
// excluded sont les listes écartées par --relay-only ou --rendezvous-only.
type changeFunc func(lists, excluded []*addrList, args []string) (messages []string, err error)

func relayChange(name, argsUsage string, args []string, change changeFunc) int {
	fs, socket, _, configPath := relayFlags(name, argsUsage)
	relayOnly := fs.Bool("relay-only", false, "ne changer que la liste des relais")
	rendezvousOnly := fs.Bool("rendezvous-only", false, "ne changer que la liste des rendez-vous")
	// Les options sont acceptées aussi après les adresses.
	var values listFlag
	for {
		if code, stop := parse(fs, args); stop {
			return code
		}
		if fs.NArg() == 0 {
			break
		}
		values.Set(fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(values.values) == 0 {
		fs.Usage()
		return exitUsage
	}
	if *relayOnly && *rendezvousOnly {
		fmt.Fprintln(os.Stderr, "teskatl : --relay-only et --rendezvous-only s'excluent")
		return exitUsage
	}
	path := configPath()
	if name == "add" {
		addrs, err := checkAddrs("adresse", values.values)
		if err != nil {
			fmt.Fprintf(os.Stderr, "teskatl : %v ; rien n'a été écrit\n", err)
			return exitUsage
		}
		values.values = addrs
		// Avant le verrou : un site peut tarder à répondre.
		cfg, err := loadConfig(path, false)
		if err != nil {
			return failBrokenConfig(err)
		}
		var sites []string
		for _, a := range values.values {
			if relayurl.IsURL(a) && !slices.ContainsFunc(slices.Concat(cfg.Relays, cfg.Rendezvous), func(b string) bool { return sameAddr(a, b) }) {
				sites = append(sites, a)
			}
		}
		if err := checkSites(sites); err != nil {
			return fail(fmt.Errorf("%w ; rien n'a été écrit", err))
		}
	}
	unlock, err := lockConfig(path)
	if err != nil {
		return fail(fmt.Errorf("%w ; rien n'a été écrit", err))
	}
	defer unlock()
	// Un fichier que le démon refuse n'est pas complété : la commande
	// annoncerait un succès, et le démon ne redémarrerait pas.
	cfg, err := loadConfig(path, false)
	if err != nil {
		return failBrokenConfig(err)
	}
	relays, rendezvous := addrLists(cfg)
	before := []addrList{relays, rendezvous}
	lists, excluded := []*addrList{&relays, &rendezvous}, []*addrList(nil)
	switch {
	case *relayOnly:
		lists, excluded = lists[:1], lists[1:]
	case *rendezvousOnly:
		lists, excluded = lists[1:], lists[:1]
	}
	messages, err := change(lists, excluded, values.values)
	if err != nil {
		fmt.Fprintf(os.Stderr, "teskatl : %v ; rien n'a été écrit\n", err)
		return exitFailure
	}
	after := []addrList{relays, rendezvous}
	changed := !slices.Equal(before[0].addrs, relays.addrs) || !slices.Equal(before[1].addrs, rendezvous.addrs)
	if changed {
		warnRemoval(before, after)
		cfg.Relays, cfg.Rendezvous = relays.addrs, rendezvous.addrs
		if err := writeJSONFile(path, cfg); err != nil {
			return fail(err)
		}
	}
	unlock() // le démon interrogé ensuite peut tarder
	for _, m := range messages {
		fmt.Println(m)
	}
	view := inspectDaemon(*socket, path)
	for _, w := range view.warnings() {
		attention("%s", w)
	}
	if !changed {
		fmt.Printf("Configuration inchangée : %s\n", path)
		if view.pending(relays.addrs, rendezvous.addrs) {
			fmt.Println("Le démon ne l'applique pas encore.")
			printApply(os.Stdout)
		}
		return exitOK
	}
	fmt.Printf("Configuration écrite : %s\n", path)
	fmt.Println()
	printApply(os.Stdout)
	return exitOK
}

func failBrokenConfig(err error) int {
	return fail(fmt.Errorf("%w ; corriger ce fichier d'abord, rien n'a été écrit", err))
}

// unusedRelay décrit un relais en trop.
var unusedRelay = fmt.Sprintf("non utilisé pour l'instant : %d autres relais sont réservés, le maximum", libp2p.MaxReservations)

func attention(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "attention : "+format+"\n", a...)
}

func addAddrs(lists, _ []*addrList, args []string) ([]string, error) {
	var messages []string
	for _, a := range args {
		for _, l := range lists {
			if slices.ContainsFunc(l.addrs, func(b string) bool { return sameAddr(a, b) }) {
				messages = append(messages, fmt.Sprintf("Déjà présent dans les %s : %s", l.what, a))
				continue
			}
			l.addrs = append(slices.Clone(l.addrs), a)
			messages = append(messages, fmt.Sprintf("Ajouté aux %s : %s", l.what, a))
		}
		warnUnreachable("adresse", a)
	}
	return messages, nil
}

func removeAddrs(lists, excluded []*addrList, args []string) ([]string, error) {
	// Tout est résolu sur les listes de départ avant de rien retirer.
	var match []func(string) bool
	for _, arg := range args {
		if strings.ContainsAny(arg, "/.:") {
			same := func(a string) bool { return sameAddr(arg, a) }
			if !anyAddr(lists, same) {
				return nil, notFound("adresse", arg, lists, excluded, same)
			}
			match = append(match, same)
			continue
		}
		id, err := findPeer(lists, excluded, arg)
		if err != nil {
			return nil, err
		}
		match = append(match, func(a string) bool { return addrPeer(a) == id })
	}
	var messages []string
	for _, l := range lists {
		var kept []string
		for _, a := range l.addrs {
			if slices.ContainsFunc(match, func(m func(string) bool) bool { return m(a) }) {
				messages = append(messages, fmt.Sprintf("Retiré des %s : %s", l.what, a))
				continue
			}
			kept = append(kept, a)
		}
		l.addrs = kept
	}
	return messages, nil
}

// minPeerRef est la longueur minimale d'un id de pair abrégé : plus court,
// une faute de frappe désignerait un relais.
const minPeerRef = 4

// findPeer rend le pair désigné par ref : son id, un préfixe ou un suffixe
// de celui-ci.
func findPeer(lists, excluded []*addrList, ref string) (string, error) {
	if id, err := peer.Decode(ref); err == nil {
		ref = id.String()
	}
	if len(ref) < minPeerRef {
		return "", fmt.Errorf("id de pair trop court : %q (%d caractères au moins)", ref, minPeerRef)
	}
	matches := func(a string) bool {
		id := addrPeer(a)
		return id != "" && (strings.HasPrefix(id, ref) || strings.HasSuffix(id, ref))
	}
	var found []string
	for _, l := range lists {
		for _, a := range l.addrs {
			if id := addrPeer(a); matches(a) && !slices.Contains(found, id) {
				found = append(found, id)
			}
		}
	}
	switch len(found) {
	case 0:
		return "", notFound("pair", ref, lists, excluded, matches)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("id de pair ambigu : %s désigne %s", ref, strings.Join(found, ", "))
}

// notFound dit où ref manque, et s'il est dans une liste écartée.
func notFound(what, ref string, lists, excluded []*addrList, match func(string) bool) error {
	if len(excluded) == 0 {
		return fmt.Errorf("%s introuvable dans la configuration : %s (voir teskatl relay list ; un relais donné par un site se retire par l'adresse du site)", what, ref)
	}
	if anyAddr(excluded, match) {
		return fmt.Errorf("%s absent des %s, mais présent dans les %s : %s", what, lists[0].what, excluded[0].what, ref)
	}
	return fmt.Errorf("%s introuvable dans les %s : %s (voir teskatl relay list)", what, lists[0].what, ref)
}

func anyAddr(lists []*addrList, match func(string) bool) bool {
	return slices.ContainsFunc(lists, func(l *addrList) bool { return slices.ContainsFunc(l.addrs, match) })
}

// addrPeer rend l'id de pair d'une multiaddr, vide si elle n'en a pas.
func addrPeer(a string) string {
	m, err := ma.NewMultiaddr(a)
	if err != nil {
		return ""
	}
	ai, err := peer.AddrInfoFromP2pAddr(m)
	if err != nil {
		return ""
	}
	return ai.ID.String()
}

// addrKey désigne ce qu'une adresse fait connaître : un site, ou un pair.
func addrKey(a string) string {
	if c, err := relayurl.Parse(a); err == nil && relayurl.IsURL(c) {
		return c
	}
	return addrPeer(a)
}

// sameAddr compare deux adresses sous leur forme canonique ; une adresse
// illisible (fichier écrit à la main) se compare telle quelle.
func sameAddr(a, b string) bool {
	if ca, err := relayurl.Parse(a); err == nil && relayurl.IsURL(ca) {
		cb, err := relayurl.Parse(b)
		return err == nil && ca == cb
	}
	ma1, err1 := ma.NewMultiaddr(a)
	ma2, err2 := ma.NewMultiaddr(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	return ma1.Equal(ma2)
}

// warnRemoval prévient, avant l'écriture, de ce qu'un retrait fait perdre.
func warnRemoval(before, after []addrList) {
	lost := false
	for i := range before {
		for _, a := range before[i].addrs {
			key := addrKey(a)
			if key != "" && !slices.ContainsFunc(after[i].addrs, func(b string) bool { return addrKey(b) == key }) {
				lost = true
			}
		}
	}
	if lost {
		attention("un téléphone n'apprend les nouveaux relais qu'à sa prochaine connexion. Un téléphone qui ne connaît que l'ancien ne retrouvera pas la machine hors du réseau local.\n" +
			"  Pour changer de relais : ajouter le nouveau, redémarrer le démon, laisser chaque téléphone se connecter, puis retirer l'ancien.")
	}
	if len(before[0].addrs) > 0 && len(after[0].addrs) == 0 {
		attention("c'était le dernier relais : sans adresse publique, la machine ne sera plus joignable hors du réseau local")
	}
	if len(before[1].addrs) > 0 && len(after[1].addrs) == 0 && len(after[0].addrs) > 0 {
		attention("c'était le dernier rendez-vous : un téléphone hors du réseau local ne retrouvera pas la machine avec le seul code d'appairage")
	}
}

// --- état du démon ------------------------------------------------------------

// daemonView est ce que le démon dit de ses relais.
type daemonView struct {
	running bool
	// config est le fichier qu'il lit, s'il diffère de celui de la commande.
	config string
	remote *proto.RemoteStatus
	// overrides : options du démon qui remplacent le fichier.
	overrides []string
	// overridesUnknown : sa ligne de commande est illisible (hors Linux).
	overridesUnknown bool
}

// inspectDaemon interroge le démon ; un démon arrêté n'est pas une erreur.
// Un seul délai couvre la connexion et la réponse.
func inspectDaemon(socket, configPath string) daemonView {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := local.Dial(ctx, socket, "teskatl-cli", version)
	if err != nil {
		return daemonView{}
	}
	defer c.Close()
	st, err := c.Status(ctx)
	if err != nil {
		return daemonView{}
	}
	v := daemonView{running: true, remote: st.Remote}
	v.overrides, v.overridesUnknown = daemonOverrides(st.PID)
	if st.Config != "" && abs(st.Config) != abs(configPath) {
		v.config = st.Config
	}
	return v
}

// daemonOverrides lit la ligne de commande du démon (Linux) : --relay et
// --rendezvous l'emportent sur le fichier. unknown : elle est illisible,
// hors Linux surtout, et on ne peut rien en dire.
func daemonOverrides(pid int) (overrides []string, unknown bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return nil, true
	}
	return overridesIn(strings.Split(string(bytes.TrimRight(b, "\x00")), "\x00")), false
}

func overridesIn(argv []string) []string {
	i := slices.Index(argv, "daemon")
	if i < 0 {
		return nil
	}
	var out []string
	for _, a := range argv[i+1:] {
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if (name == "relay" || name == "rendezvous") && !slices.Contains(out, "--"+name) {
			out = append(out, "--"+name)
		}
	}
	return out
}

func (v daemonView) warnings() []string {
	if !v.running {
		return nil
	}
	var out []string
	if v.config != "" {
		out = append(out, fmt.Sprintf("le démon lit une autre configuration : %s (la viser avec --config)", v.config))
	}
	for _, o := range v.overrides {
		out = append(out, fmt.Sprintf("le démon est lancé avec %s, qui l'emporte sur le fichier : retirer cette option pour que la configuration serve", o))
	}
	switch {
	case v.remote == nil:
		out = append(out, "l'accès distant du démon est désactivé : relais et rendez-vous ne servent pas")
	case v.remote.Error != "":
		out = append(out, "l'accès distant du démon est indisponible : "+v.remote.Error)
	}
	return out
}

// pending dit si le démon utilise d'autres listes que celles du fichier.
func (v daemonView) pending(relays, rendezvous []string) bool {
	if !v.running || v.remote == nil {
		return false
	}
	usedRelays, usedRendezvous := v.configured()
	return !slices.EqualFunc(relays, usedRelays, sameAddr) || !slices.EqualFunc(rendezvous, usedRendezvous, sameAddr)
}

// configured rend les listes que le démon a lues à son démarrage. Un démon
// d'avant les sites ne donne que ses multiaddrs, les mêmes alors.
func (v daemonView) configured() (relays, rendezvous []string) {
	if len(v.remote.ConfiguredRelays)+len(v.remote.ConfiguredRendezvous) == 0 {
		return relayAddrs(v.remote.Relays), v.remote.Rendezvous
	}
	return v.remote.ConfiguredRelays, v.remote.ConfiguredRendezvous
}

// --- list ---------------------------------------------------------------------

// relayListing est la sortie de teskatl relay list --json.
type relayListing struct {
	Config        string `json:"config"`
	DaemonRunning bool   `json:"daemon_running"`
	// Pending : le démon n'utilise pas les listes du fichier.
	Pending bool `json:"pending"`
	// Overrides : options du démon qui remplacent le fichier.
	Overrides []string `json:"overrides,omitempty"`
	// OverridesUnknown : ces options n'ont pas pu être lues (hors Linux).
	OverridesUnknown bool `json:"overrides_unknown,omitempty"`

	Warnings   []string     `json:"warnings,omitempty"`
	Relays     []relayEntry `json:"relays"`
	Rendezvous []relayEntry `json:"rendezvous"`
}

type relayEntry struct {
	Addr   string `json:"addr"`
	PeerID string `json:"peer_id,omitempty"`
	// Configured : dans le fichier ; Active : utilisé par le démon.
	Configured bool `json:"configured"`
	Active     bool `json:"active"`
	// Relay ou Registration : état donné par le démon.
	Relay        *proto.RelayStatus      `json:"relay,omitempty"`
	Registration *proto.RendezvousStatus `json:"registration,omitempty"`
	// Site : ce qu'un site a donné, et quand ; Resolved, l'état de chaque
	// adresse qu'il a donnée pour cette liste.
	Site *proto.RelaySite `json:"site,omitempty"`
	// Unused : relais en trop, le démon a toutes ses réservations ailleurs.
	Unused   bool         `json:"unused,omitempty"`
	Resolved []relayEntry `json:"resolved,omitempty"`
}

func newRelayListing(path string, relays, rendezvous []string, v daemonView, cached map[string]relayurl.Entry) relayListing {
	l := relayListing{Config: path, DaemonRunning: v.running, Pending: v.pending(relays, rendezvous), Overrides: v.overrides, OverridesUnknown: v.overridesUnknown, Relays: []relayEntry{}, Rendezvous: []relayEntry{}}
	l.Warnings = append(l.Warnings, v.warnings()...)
	if v.overridesUnknown {
		l.Warnings = append(l.Warnings, "les options du démon ne sont pas lisibles sur ce système : s'il est lancé avec --relay ou --rendezvous, elles l'emportent sur le fichier")
	}
	for _, x := range []struct {
		addrs   []string
		entries *[]relayEntry
	}{{relays, &l.Relays}, {rendezvous, &l.Rendezvous}} {
		for _, a := range x.addrs {
			*x.entries = append(*x.entries, relayEntry{Addr: a, PeerID: addrPeer(a), Configured: true})
		}
	}
	if v.remote == nil {
		// Démon arrêté : ce qu'il a gardé des sites sur disque.
		for i := range l.Relays {
			l.Relays[i].fromCache(cached, func(e relayurl.Entry) []string { return e.Relays })
		}
		for i := range l.Rendezvous {
			l.Rendezvous[i].fromCache(cached, func(e relayurl.Entry) []string { return e.Rendezvous })
		}
		return l
	}
	usedRelays, usedRendezvous := v.configured()
	for _, a := range usedRelays {
		e := activeEntry(&l.Relays, a)
		e.fromSite(v.remote, func(s proto.RelaySite) []string { return s.Relays })
	}
	for _, a := range usedRendezvous {
		e := activeEntry(&l.Rendezvous, a)
		e.fromSite(v.remote, func(s proto.RelaySite) []string { return s.Rendezvous })
	}
	for _, rs := range v.remote.Relays {
		forAddr(l.Relays, rs.Addr, func(e *relayEntry) { e.Relay = &rs })
	}
	if allReserved(v.remote.Relays) {
		markUnused(l.Relays)
	}
	for _, rs := range v.remote.RendezvousStatus {
		forAddr(l.Rendezvous, rs.Addr, func(e *relayEntry) { e.Registration = &rs })
	}
	return l
}

// allReserved dit si le démon a toutes les réservations qu'il cherche : un
// relais sans réservation est alors en trop, qu'il réponde ou non.
func allReserved(relays []proto.RelayStatus) bool {
	peers := map[string]bool{}
	for _, r := range relays {
		if r.Reserved {
			peers[addrPeer(r.Addr)] = true
		}
	}
	return len(peers) >= libp2p.MaxReservations
}

func markUnused(list []relayEntry) {
	for i := range list {
		e := &list[i]
		e.Unused = e.Relay != nil && !e.Relay.Reserved
		markUnused(e.Resolved)
	}
}

// fromSite rattache à une entrée ce que son site a donné.
func (e *relayEntry) fromSite(r *proto.RemoteStatus, pick func(proto.RelaySite) []string) {
	for _, s := range r.RelaySites {
		if !sameAddr(s.URL, e.Addr) {
			continue
		}
		e.Site = &s
		for _, a := range pick(s) {
			e.Resolved = append(e.Resolved, relayEntry{Addr: a, PeerID: addrPeer(a), Configured: true, Active: true})
		}
	}
}

func (e *relayEntry) fromCache(cached map[string]relayurl.Entry, pick func(relayurl.Entry) []string) {
	c, err := relayurl.Parse(e.Addr)
	if err != nil || !relayurl.IsURL(c) {
		return
	}
	known, ok := cached[c]
	if !ok {
		return
	}
	s := remote.SiteStatus(known)
	e.Site = &s
	for _, a := range pick(known) {
		e.Resolved = append(e.Resolved, relayEntry{Addr: a, PeerID: addrPeer(a), Configured: true})
	}
}

// forAddr applique set aux entrées actives d'adresse addr, données par la
// configuration ou par un site.
func forAddr(list []relayEntry, addr string, set func(*relayEntry)) {
	for i := range list {
		if list[i].Active && sameAddr(list[i].Addr, addr) {
			set(&list[i])
		}
		forAddr(list[i].Resolved, addr, set)
	}
}

// activeEntry marque addr comme utilisée par le démon, en l'ajoutant si le
// fichier ne la connaît pas.
func activeEntry(list *[]relayEntry, addr string) *relayEntry {
	i := slices.IndexFunc(*list, func(e relayEntry) bool { return sameAddr(e.Addr, addr) })
	if i < 0 {
		*list = append(*list, relayEntry{Addr: addr, PeerID: addrPeer(addr)})
		i = len(*list) - 1
	}
	(*list)[i].Active = true
	return &(*list)[i]
}

func (e relayEntry) state(running bool) string {
	state := ""
	switch {
	case !running && e.Site != nil:
		return "démon arrêté ; site " + siteState(*e.Site)
	case !running:
		return "démon arrêté"
	case !e.Active:
		return "pas encore appliqué par le démon"
	case e.Unused:
		state = unusedRelay
	case e.Relay != nil:
		state = relayState(*e.Relay)
	case e.Registration != nil:
		state = rendezvousState(*e.Registration)
	case e.Site != nil:
		state = siteState(*e.Site)
	default:
		state = "utilisé par le démon"
	}
	if !e.Configured {
		state += " ; absent du fichier, encore utilisé par le démon"
	}
	return state
}

func relayList(args []string) int {
	fs, socket, statePath, configPath := relayFlags("list", "")
	asJSON := fs.Bool("json", false, "sortie JSON")
	if code, stop := parse(fs, args); stop {
		return code
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return exitUsage
	}
	path := configPath()
	cfg, err := loadConfig(path, false)
	if err != nil {
		return fail(err)
	}
	relays, rendezvous := addrLists(cfg)
	l := newRelayListing(path, relays.addrs, rendezvous.addrs, inspectDaemon(*socket, path), relayurl.ReadFile(relayCachePath(*statePath)))
	if *asJSON {
		return printJSON(l)
	}
	printRelayListing(os.Stdout, l)
	return exitOK
}

func printRelayListing(w io.Writer, l relayListing) {
	fmt.Fprintf(w, "Configuration : %s\n", l.Config)
	for _, s := range []struct {
		title   string
		entries []relayEntry
	}{{"Relais", l.Relays}, {"Rendez-vous", l.Rendezvous}} {
		fmt.Fprintf(w, "\n%s\n", s.title)
		if len(s.entries) == 0 {
			fmt.Fprintln(w, "  aucun")
		}
		for _, e := range s.entries {
			fmt.Fprintf(w, "  %s\n      %s\n", e.Addr, e.state(l.DaemonRunning))
			for _, r := range e.Resolved {
				if l.DaemonRunning {
					fmt.Fprintf(w, "      → %s\n        %s\n", r.Addr, r.state(true))
				} else {
					fmt.Fprintf(w, "      → %s\n", r.Addr)
				}
			}
		}
	}
	if !l.DaemonRunning {
		fmt.Fprintln(w, "\nLe démon ne répond pas : état inconnu.")
	}
	if len(l.Warnings) > 0 {
		fmt.Fprintln(w)
	}
	for _, m := range l.Warnings {
		fmt.Fprintf(w, "attention : %s\n", m)
	}
	if l.Pending && len(l.Overrides) == 0 {
		fmt.Fprintln(w, "\nLa configuration écrite n'est pas encore appliquée.")
		printApply(w)
	}
}
