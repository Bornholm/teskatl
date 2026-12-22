package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"

	"github.com/bornholm/teskatl/internal/store"
	"github.com/bornholm/teskatl/proto"
)

const relayUsage = `Usage : teskatl relay <list|add|remove> [options]
  list [--json]                      liste les relais et les rendez-vous configurés, avec leur état
  add <multiaddr>...                 ajoute des relais, qui servent aussi de rendez-vous
  remove <multiaddr | id de pair>... retire des relais, et des rendez-vous
Options de add et remove :
  --relay-only                       ne changer que la liste des relais
  --rendezvous-only                  ne changer que la liste des rendez-vous
Une multiaddr se termine par /p2p/<id>. Pour remove, un id de pair, ou un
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
		return relayChange("add", "<multiaddr>...", args, addAddrs)
	case "remove", "rm":
		return relayChange("remove", "<multiaddr | id de pair>...", args, removeAddrs)
	}
	fmt.Fprintf(os.Stderr, "teskatl relay : sous-commande inconnue : %s\n\n%s\n", sub, relayUsage)
	return exitUsage
}

// relayFlags crée les options communes : socket, état et configuration ;
// path rend le fichier de configuration visé.
func relayFlags(name, args string) (fs *flag.FlagSet, socket *string, path func() string) {
	fs, socket = newFlags("relay "+name, args)
	statePath := fs.String("state", store.DefaultPath(), "fichier d'état du démon ; la configuration est à côté ($"+store.EnvState+" le remplace aussi)")
	configPath := fs.String("config", "", "fichier de configuration (défaut : config.json à côté du fichier d'état)")
	return fs, socket, func() string {
		if *configPath != "" {
			return *configPath
		}
		return defaultConfigPath(*statePath)
	}
}

// --- lecture et écriture --------------------------------------------------

// addrList est une des deux listes de la configuration.
type addrList struct {
	// what nomme un élément de la liste, key est son champ JSON.
	what, key string
	addrs     []string
}

// readAddrLists lit les relais et les rendez-vous. Un champ inconnu ne
// l'arrête pas : il sera conservé à l'écriture. Le démon, lui, le refuse :
// warn le dit.
func readAddrLists(path string) (relays, rendezvous addrList, warn string, err error) {
	relays, rendezvous = addrList{what: "relais", key: "relays"}, addrList{what: "rendez-vous", key: "rendezvous"}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return relays, rendezvous, "", nil
	}
	if err != nil {
		return relays, rendezvous, "", err
	}
	var cfg daemonConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return relays, rendezvous, "", fmt.Errorf("%s : %w", path, err)
	}
	if _, err := loadConfig(path, true); err != nil {
		warn = fmt.Sprintf("le démon refusera ce fichier : %v", err)
	}
	relays.addrs, rendezvous.addrs = cfg.Relays, cfg.Rendezvous
	return relays, rendezvous, warn, nil
}

// writeAddrLists remplace les listes dans le fichier de configuration et
// garde tous les autres champs tels quels.
func writeAddrLists(path string, lists ...addrList) error {
	fields := map[string]json.RawMessage{}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(b, &fields); err != nil {
			return fmt.Errorf("%s : %w", path, err)
		}
		if fields == nil { // fichier « null »
			fields = map[string]json.RawMessage{}
		}
	}
	for _, l := range lists {
		// encoding/json lit les champs sans tenir compte de la casse.
		for k := range fields {
			if strings.EqualFold(k, l.key) {
				delete(fields, k)
			}
		}
		if len(l.addrs) > 0 {
			v, err := json.Marshal(l.addrs)
			if err != nil {
				return err
			}
			fields[l.key] = v
		}
	}
	return writeJSONFile(path, fields)
}

// --- add et remove ----------------------------------------------------------

// changeFunc applique args aux listes et rend ce qu'il faut annoncer ; une
// erreur n'écrit rien.
type changeFunc func(lists []*addrList, args []string) (messages []string, err error)

func relayChange(name, argsUsage string, args []string, change changeFunc) int {
	fs, socket, configPath := relayFlags(name, argsUsage)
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
	relays, rendezvous, warn, err := readAddrLists(path)
	if err != nil {
		return fail(err)
	}
	if warn != "" {
		attention("%s", warn)
	}
	before := []addrList{relays, rendezvous}
	var lists []*addrList
	if !*rendezvousOnly {
		lists = append(lists, &relays)
	}
	if !*relayOnly {
		lists = append(lists, &rendezvous)
	}
	messages, err := change(lists, values.values)
	if err != nil {
		fmt.Fprintf(os.Stderr, "teskatl : %v ; rien n'a été écrit\n", err)
		if name == "add" {
			return exitUsage
		}
		return exitFailure
	}
	after := []addrList{relays, rendezvous}
	changed := !slices.Equal(before[0].addrs, relays.addrs) || !slices.Equal(before[1].addrs, rendezvous.addrs)
	if changed {
		warnRemoval(before, after)
		if err := writeAddrLists(path, after...); err != nil {
			return fail(err)
		}
	}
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

func attention(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "attention : "+format+"\n", a...)
}

func addAddrs(lists []*addrList, args []string) ([]string, error) {
	if err := checkAddrs("adresse", args); err != nil {
		return nil, err
	}
	var messages []string
	for i, a := range args {
		for _, l := range lists {
			if slices.ContainsFunc(l.addrs, func(b string) bool { return sameAddr(a, b) }) {
				messages = append(messages, fmt.Sprintf("Déjà présent dans les %s : %s", l.what, a))
				continue
			}
			l.addrs = append(slices.Clone(l.addrs), a)
			messages = append(messages, fmt.Sprintf("Ajouté aux %s : %s", l.what, a))
		}
		if !slices.Contains(args[:i], a) {
			warnUnreachable("adresse", a)
		}
	}
	return messages, nil
}

func removeAddrs(lists []*addrList, args []string) ([]string, error) {
	// Tout est résolu sur les listes de départ avant de rien retirer.
	var match []func(string) bool
	for _, arg := range args {
		if strings.HasPrefix(arg, "/") {
			match = append(match, func(a string) bool { return sameAddr(arg, a) })
			if !anyAddr(lists, match[len(match)-1]) {
				return nil, fmt.Errorf("adresse introuvable dans la configuration : %s (voir teskatl relay list)", arg)
			}
			continue
		}
		id, err := findPeer(lists, arg)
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
func findPeer(lists []*addrList, ref string) (string, error) {
	if id, err := peer.Decode(ref); err == nil {
		ref = id.String()
	}
	if len(ref) < minPeerRef {
		return "", fmt.Errorf("id de pair trop court : %q (%d caractères au moins)", ref, minPeerRef)
	}
	var found []string
	for _, l := range lists {
		for _, a := range l.addrs {
			id := addrPeer(a)
			if id == "" || slices.Contains(found, id) {
				continue
			}
			if strings.HasPrefix(id, ref) || strings.HasSuffix(id, ref) {
				found = append(found, id)
			}
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("pair introuvable dans la configuration : %s (voir teskatl relay list)", ref)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("id de pair ambigu : %s désigne %s", ref, strings.Join(found, ", "))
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

// sameAddr compare deux multiaddrs sous leur forme canonique ; une adresse
// illisible (fichier écrit à la main) se compare telle quelle.
func sameAddr(a, b string) bool {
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
			id := addrPeer(a)
			if id != "" && !slices.ContainsFunc(after[i].addrs, func(b string) bool { return addrPeer(b) == id }) {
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
}

// inspectDaemon interroge le démon ; un démon arrêté n'est pas une erreur.
func inspectDaemon(socket, configPath string) daemonView {
	c, err := dial(socket)
	if err != nil {
		return daemonView{}
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := c.Status(ctx)
	if err != nil {
		return daemonView{}
	}
	v := daemonView{running: true, remote: st.Remote, overrides: daemonOverrides(st.PID)}
	if st.Config != "" && abs(st.Config) != abs(configPath) {
		v.config = st.Config
	}
	return v
}

// daemonOverrides lit la ligne de commande du démon (Linux) : --relay et
// --rendezvous l'emportent sur le fichier. Illisible : rien à signaler.
func daemonOverrides(pid int) []string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return nil
	}
	return overridesIn(strings.Split(string(bytes.TrimRight(b, "\x00")), "\x00"))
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
	return v.running && v.remote != nil &&
		(!sameList(relays, relayAddrs(v.remote.Relays)) || !sameList(rendezvous, v.remote.Rendezvous))
}

// --- list ---------------------------------------------------------------------

// relayListing est la sortie de teskatl relay list --json.
type relayListing struct {
	Config        string `json:"config"`
	DaemonRunning bool   `json:"daemon_running"`
	// Pending : le démon n'utilise pas les listes du fichier.
	Pending bool `json:"pending"`
	// Overrides : options du démon qui remplacent le fichier.
	Overrides  []string     `json:"overrides,omitempty"`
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
}

func newRelayListing(path, warn string, relays, rendezvous []string, v daemonView) relayListing {
	l := relayListing{Config: path, DaemonRunning: v.running, Pending: v.pending(relays, rendezvous), Overrides: v.overrides, Relays: []relayEntry{}, Rendezvous: []relayEntry{}}
	if warn != "" {
		l.Warnings = append(l.Warnings, warn)
	}
	l.Warnings = append(l.Warnings, v.warnings()...)
	for _, a := range relays {
		l.Relays = append(l.Relays, relayEntry{Addr: a, PeerID: addrPeer(a), Configured: true})
	}
	for _, a := range rendezvous {
		l.Rendezvous = append(l.Rendezvous, relayEntry{Addr: a, PeerID: addrPeer(a), Configured: true})
	}
	if v.remote == nil {
		return l
	}
	for _, rs := range v.remote.Relays {
		activeEntry(&l.Relays, rs.Addr).Relay = &rs
	}
	for _, a := range v.remote.Rendezvous {
		activeEntry(&l.Rendezvous, a)
	}
	for _, rs := range v.remote.RendezvousStatus {
		activeEntry(&l.Rendezvous, rs.Addr).Registration = &rs
	}
	return l
}

// activeEntry marque addr comme utilisée par le démon, en l'ajoutant si le
// fichier ne la connaît pas.
func activeEntry(list *[]relayEntry, addr string) *relayEntry {
	i := slices.IndexFunc(*list, func(e relayEntry) bool { return e.Addr == addr })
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
	case !running:
		return "démon arrêté"
	case !e.Active:
		return "pas encore appliqué par le démon"
	case e.Relay != nil:
		state = relayState(*e.Relay)
	case e.Registration != nil:
		state = rendezvousState(*e.Registration)
	default:
		state = "utilisé par le démon"
	}
	if !e.Configured {
		state += " ; absent du fichier, encore utilisé par le démon"
	}
	return state
}

func relayList(args []string) int {
	fs, socket, configPath := relayFlags("list", "")
	asJSON := fs.Bool("json", false, "sortie JSON")
	if code, stop := parse(fs, args); stop {
		return code
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return exitUsage
	}
	path := configPath()
	relays, rendezvous, warn, err := readAddrLists(path)
	if err != nil {
		return fail(err)
	}
	l := newRelayListing(path, warn, relays.addrs, rendezvous.addrs, inspectDaemon(*socket, path))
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

// configFileTarget suit un lien symbolique : le renommage remplace le
// fichier visé, pas le lien.
func configFileTarget(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}
