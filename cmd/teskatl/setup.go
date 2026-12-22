package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	ma "github.com/multiformats/go-multiaddr"
	manet "github.com/multiformats/go-multiaddr/net"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/relayurl"
	"github.com/bornholm/teskatl/internal/remote"
	"github.com/bornholm/teskatl/internal/store"
	"github.com/bornholm/teskatl/proto"
)

// --- teskatl init -------------------------------------------------------------

// runInit écrit le fichier de configuration du démon : nom de la machine,
// relais, rendez-vous. Les options le remplissent ; sur un terminal, les
// valeurs non données sont demandées, avec la valeur actuelle par défaut.
func runInit(args []string) int {
	fs, _ := newFlags("init", "")
	statePath := fs.String("state", store.DefaultPath(), "fichier d'état du démon ; la configuration est à côté ($"+store.EnvState+" le remplace aussi)")
	configPath := fs.String("config", "", "fichier de configuration à écrire (défaut : config.json à côté du fichier d'état)")
	name := fs.String("name", "", "nom de la machine proposé aux appareils (défaut : nom d'hôte)")
	var relays, rendezvous, listen listFlag
	fs.Var(&relays, "relay", "relais Circuit v2 : site (https://…) ou multiaddr terminée par /p2p/<id> (répétable ; \"none\" : aucun)")
	fs.Var(&rendezvous, "rendezvous", "serveur de rendez-vous : site (https://…) ou multiaddr terminée par /p2p/<id> (répétable ; \"none\" : aucun)")
	fs.Var(&listen, "listen", "adresse d'écoute libp2p (répétable ; défaut : QUIC et TCP, ports libres)")
	noMDNS := fs.Bool("no-mdns", false, "ne pas annoncer la machine sur le réseau local")
	yes := fs.Bool("yes", false, "ne rien demander : garder les valeurs actuelles pour ce qui n'est pas donné")
	if code, stop := parse(fs, args); stop {
		return code
	}
	path := *configPath
	if path == "" {
		path = defaultConfigPath(*statePath)
	}
	ask := !*yes && isTerminal(os.Stdin)
	cfg, err := loadConfig(path, false)
	if err != nil {
		return fail(err)
	}
	read := cfg
	in := bufio.NewReader(os.Stdin)
	host, _ := os.Hostname()

	switch {
	case *name != "":
		cfg.Name = strings.TrimSpace(*name)
	case ask:
		def := cfg.Name
		if def == "" {
			def = host
		}
		cfg.Name = prompt(in, "Nom de la machine, vu des téléphones", def)
		if cfg.Name == host {
			cfg.Name = ""
		}
	}
	if relays.set {
		cfg.Relays = noneList(relays.values)
	} else if ask {
		cfg.Relays = splitAddrs(prompt(in, "Relais (https://<site>, ou multiaddrs terminées par /p2p/<id>, séparés par des virgules ; \"none\" : aucun)", strings.Join(cfg.Relays, ",")))
	}
	if rendezvous.set {
		cfg.Rendezvous = noneList(rendezvous.values)
	} else if ask {
		def := strings.Join(cfg.Rendezvous, ",")
		if def == "" && len(cfg.Relays) > 0 {
			// Un relais Tianguis sert aussi de rendez-vous.
			def = strings.Join(cfg.Relays, ",")
		}
		cfg.Rendezvous = splitAddrs(prompt(in, "Rendez-vous (mêmes formes ; \"none\" : aucun)", def))
	}
	if listen.set {
		cfg.Listen = listen.values
	}
	if *noMDNS {
		f := false
		cfg.MDNS = &f
	}
	var sites []string
	for _, l := range []struct {
		what        string
		list, known *[]string
	}{{"relais", &cfg.Relays, &read.Relays}, {"rendez-vous", &cfg.Rendezvous, &read.Rendezvous}} {
		addrs, err := checkAddrs(l.what, *l.list)
		if err != nil {
			fmt.Fprintf(os.Stderr, "teskatl : %v\n", err)
			return exitUsage
		}
		*l.list = addrs
		for _, a := range addrs {
			warnUnreachable(l.what, a)
			if relayurl.IsURL(a) && !slices.Contains(*l.known, a) && !slices.Contains(sites, a) {
				sites = append(sites, a)
			}
		}
	}
	if err := checkSites(sites); err != nil {
		return fail(fmt.Errorf("%w ; rien n'a été écrit", err))
	}
	// Pas de verrou pendant les questions ni la lecture des sites : on
	// vérifie que le fichier n'a pas changé entre-temps.
	unlock, err := lockConfig(path)
	if err != nil {
		return fail(err)
	}
	defer unlock()
	if now, err := loadConfig(path, false); err != nil || !reflect.DeepEqual(now, read) {
		return fail(fmt.Errorf("%s a changé entre-temps ; relancer teskatl init, rien n'a été écrit", path))
	}
	if err := writeJSONFile(path, cfg); err != nil {
		return fail(err)
	}
	fmt.Printf("Configuration écrite : %s\n", path)
	printConfig(os.Stdout, cfg, host)
	fmt.Println()
	printApply(os.Stdout)
	return exitOK
}

// printApply dit comment faire lire la configuration au démon.
func printApply(w io.Writer) {
	fmt.Fprintln(w, "Le démon la lit à son démarrage. Pour l'appliquer :")
	fmt.Fprintln(w, "  systemctl --user restart teskatl   (service systemd)")
	fmt.Fprintln(w, "  ou arrêter puis relancer teskatl daemon")
	fmt.Fprintln(w, "Puis vérifier : teskatl doctor")
}

// checkAddrs rend la forme canonique d'adresses de relais, sans doublon, ou
// refuse la première qui n'est ni un site ni une multiaddr terminée par
// /p2p/<id>.
func checkAddrs(what string, addrs []string) ([]string, error) {
	out, err := relayurl.ParseList(addrs)
	if err != nil {
		return nil, fmt.Errorf("%s : %w (attendu : https://<site> ou multiaddr terminée par /p2p/<id>)", what, err)
	}
	return out, nil
}

// checkSites lit les sites ajoutés et affiche ce qu'ils donnent. Un site
// sans document valable est refusé. Un site qui ne répond pas est accepté,
// avec un avertissement : la machine est peut-être hors ligne, et le démon
// réessaiera.
func checkSites(sites []string) error {
	for _, s := range sites {
		doc, err := (&relayurl.Resolver{}).Fetch(context.Background(), s)
		switch {
		case relayurl.Transient(err):
			attention("%s : %v. Vérifier l'adresse ; le démon réessaiera", s, err)
			continue
		case err != nil:
			return fmt.Errorf("%s : %w", s, err)
		}
		if to := doc.ServedBy(); to != "" {
			fmt.Printf("%s redirige vers %s, qui désigne :\n", s, to)
		} else {
			fmt.Printf("%s désigne :\n", s)
		}
		for _, l := range []addrList{{"relais", doc.Relays}, {"rendez-vous", doc.Rendezvous}} {
			for _, a := range l.addrs {
				fmt.Printf("  %-12s %s\n", l.what, a)
				warnUnreachable(l.what, a)
			}
			if len(l.addrs) == 0 {
				attention("%s ne donne pas de %s", s, l.what)
			}
		}
	}
	return nil
}

// warnUnreachable signale une adresse qu'un téléphone ne peut pas joindre.
func warnUnreachable(what, addr string) {
	if why := remote.PhoneUnreachable(addr); why != "" {
		fmt.Fprintf(os.Stderr, "attention : %s %s : %s, injoignable depuis un téléphone ; il ne sera pas donné aux appareils\n", what, addr, why)
	}
}

// printConfig résume une configuration.
func printConfig(w io.Writer, cfg daemonConfig, host string) {
	name := cfg.Name
	if name == "" {
		name = host + " (nom d'hôte)"
	}
	fmt.Fprintf(w, "  nom         : %s\n", name)
	fmt.Fprintf(w, "  relais      : %s\n", listOrNone(cfg.Relays))
	fmt.Fprintf(w, "  rendez-vous : %s\n", listOrNone(cfg.Rendezvous))
	if len(cfg.Listen) > 0 {
		fmt.Fprintf(w, "  écoute      : %s\n", strings.Join(cfg.Listen, ", "))
	}
	if cfg.MDNS != nil && !*cfg.MDNS {
		fmt.Fprintln(w, "  mDNS        : désactivé")
	}
}

func listOrNone(l []string) string {
	if len(l) == 0 {
		return "aucun"
	}
	return strings.Join(l, ", ")
}

// writeJSONFile écrit la configuration par renommage : un démon qui démarre
// ne lit jamais un fichier à moitié écrit. Un nouveau fichier n'est lisible
// que de l'utilisateur ; un fichier existant garde ses droits.
func writeJSONFile(path string, v any) error {
	path, err := configFileTarget(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // sans effet après le renommage
	_, err = f.Write(append(b, '\n'))
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// prompt pose une question ; une réponse vide garde def.
func prompt(in *bufio.Reader, question, def string) string {
	if def != "" {
		fmt.Printf("%s [%s] : ", question, def)
	} else {
		fmt.Printf("%s : ", question)
	}
	line, _ := in.ReadString('\n')
	if line = strings.TrimSpace(line); line == "" {
		return def
	}
	return line
}

func splitAddrs(s string) []string {
	var out []string
	for _, a := range strings.Split(s, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return noneList(out)
}

// noneList rend une liste vide pour « none ».
func noneList(l []string) []string {
	if len(l) == 1 && strings.EqualFold(l[0], "none") {
		return nil
	}
	return l
}

// --- teskatl doctor -----------------------------------------------------------

// checkup accumule les constats d'un diagnostic.
type checkup struct {
	w        io.Writer
	problems int
	warnings int
}

func (c *checkup) line(tag, fix, format string, a ...any) {
	fmt.Fprintf(c.w, "  %-9s "+format+"\n", append([]any{tag}, a...)...)
	if fix != "" {
		fmt.Fprintf(c.w, "  %-9s → %s\n", "", fix)
	}
}

func (c *checkup) ok(format string, a ...any)   { c.line("ok", "", format, a...) }
func (c *checkup) info(format string, a ...any) { c.line("info", "", format, a...) }

// warn signale ce qui marche mais limite l'usage ; fix dit quoi faire.
func (c *checkup) warn(fix, format string, a ...any) {
	c.warnings++
	c.line("attention", fix, format, a...)
}

// fail signale ce qui empêche l'usage.
func (c *checkup) fail(fix, format string, a ...any) {
	c.problems++
	c.line("ÉCHEC", fix, format, a...)
}

// runDoctor vérifie l'installation : configuration, démon, accès distant,
// relais, rendez-vous et appareils, et dit en clair ce qui ne va pas. Il
// rend 1 s'il trouve un problème bloquant.
func runDoctor(args []string) int {
	fs, socket := newFlags("doctor", "")
	statePath := fs.String("state", store.DefaultPath(), "fichier d'état attendu ($"+store.EnvState+" le remplace aussi)")
	configPath := fs.String("config", "", "fichier de configuration attendu (défaut : config.json à côté du fichier d'état)")
	if code, stop := parse(fs, args); stop {
		return code
	}
	c := &checkup{w: os.Stdout}
	doctor(c, *socket, *statePath, *configPath)
	fmt.Println()
	switch {
	case c.problems > 0:
		fmt.Printf("%d problème(s), %d avertissement(s).\n", c.problems, c.warnings)
		return exitFailure
	case c.warnings > 0:
		fmt.Printf("Utilisable, %d avertissement(s).\n", c.warnings)
	default:
		fmt.Println("Tout est en ordre.")
	}
	return exitOK
}

func doctor(c *checkup, socket, statePath, configPath string) {
	fmt.Fprintf(c.w, "teskatl %s\n\nConfiguration\n", version)
	if configPath == "" {
		configPath = defaultConfigPath(statePath)
	}
	cfg, err := loadConfig(configPath, false)
	switch {
	case err != nil:
		c.fail("corriger le fichier, ou le supprimer puis lancer teskatl init", "configuration illisible : %v", err)
	case fileExists(configPath):
		c.ok("configuration : %s", configPath)
	default:
		c.info("pas de fichier de configuration (%s) : valeurs par défaut, ni relais ni rendez-vous", configPath)
	}
	for _, l := range []struct {
		what  string
		addrs []string
	}{{"relais", cfg.Relays}, {"rendez-vous", cfg.Rendezvous}} {
		if _, err := checkAddrs(l.what, l.addrs); err != nil {
			c.fail("corriger avec teskatl init", "%v", err)
		}
		for _, a := range l.addrs {
			if why := remote.PhoneUnreachable(a); why != "" {
				c.warn("donner une adresse publique ou un nom DNS joignable depuis le téléphone (teskatl init)",
					"%s %s : %s, injoignable depuis un téléphone ; il n'est pas donné aux appareils (QR code)", l.what, a, why)
			}
		}
	}

	fmt.Fprintln(c.w, "\nDémon")
	cl, err := dial(socket)
	if err != nil {
		fix := "démarrer le démon : teskatl daemon"
		if slices.ContainsFunc(userUnitPaths(), fileExists) {
			fix = "démarrer le service : systemctl --user start teskatl ; journal : journalctl --user -u teskatl"
		} else {
			fix += ", ou l'installer en service : make install install-service"
		}
		c.fail(fix, "démon injoignable sur %s : %v", socket, err)
		if fileExists(local.LockPath(socket)) {
			c.info("verrou présent : %s (un démon a tourné, ou tourne sans répondre)", local.LockPath(socket))
		}
		return
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := cl.Status(ctx)
	if err != nil {
		c.fail("redémarrer le démon", "le démon ne répond pas à get_status : %v", err)
		return
	}
	c.ok("démon en marche : pid %d, version %s, démarré %s", st.PID, st.Version, since(st.StartedAt))
	c.ok("socket : %s", st.Socket)
	if st.Version != version {
		c.warn("réinstaller l'un ou l'autre, puis redémarrer le démon", "version du démon (%s) différente de celle de cette commande (%s)", st.Version, version)
	}
	if st.State != "" {
		if abs(st.State) != abs(statePath) {
			c.warn("lancer les commandes et le démon avec le même $"+store.EnvState+" ou --state", "le démon utilise l'état %s, cette commande attend %s", st.State, statePath)
		} else {
			c.ok("état : %s", st.State)
		}
	}
	if st.Config != "" && abs(st.Config) != abs(configPath) {
		c.warn("passer le même --config au démon et à teskatl init", "le démon lit la configuration %s, cette commande %s", st.Config, configPath)
	}
	c.info("sessions : %d, dont %d non terminées ; %d adaptateurs connectés", st.Sessions, st.ActiveSessions, st.Adapters)

	fmt.Fprintln(c.w, "\nAccès distant")
	r := st.Remote
	if r == nil {
		c.warn("lancer le démon sans --no-remote pour appairer un téléphone", "accès distant désactivé")
		return
	}
	if r.Error != "" {
		c.fail("voir le journal du démon ; vérifier les adresses d'écoute (teskatl init --listen <multiaddr>)", "accès distant indisponible : %s", r.Error)
		return
	}
	c.ok("machine %q, identité %s", r.Name, r.PeerID)
	if len(r.Listen) == 0 {
		c.fail("vérifier les adresses d'écoute (teskatl init --listen <multiaddr>)", "aucune adresse d'écoute")
	} else {
		c.ok("écoute : %s", strings.Join(r.Listen, ", "))
	}
	if cfg.Name != "" && cfg.Name != r.Name {
		c.warn("redémarrer le démon pour appliquer la configuration", "nom configuré %q, nom utilisé %q", cfg.Name, r.Name)
	}
	if (daemonView{running: true, remote: r}).pending(cfg.Relays, cfg.Rendezvous) {
		c.warn("redémarrer le démon pour appliquer la configuration", "relais ou rendez-vous configurés différents de ceux du démon")
	}
	for _, s := range r.RelaySites {
		doctorSite(c, s)
	}
	circuits, public := 0, 0
	for _, a := range r.Addrs {
		switch {
		case strings.Contains(a, "/p2p-circuit"):
			circuits++
		case isPublic(a):
			public++
		}
	}
	switch {
	case circuits > 0:
		c.ok("joignable hors du réseau local par %d circuit(s) de relais", circuits)
	case public > 0:
		c.ok("adresse publique annoncée : joignable hors du réseau local si le pare-feu l'autorise")
	case len(r.Relays) == 0 && len(r.ConfiguredRelays) > 0:
		c.warn("voir le site ci-dessus", "joignable seulement sur le réseau local : aucun site n'a encore donné de relais")
	case len(r.Relays) == 0:
		c.warn("configurer un relais et un rendez-vous : teskatl relay add <https://site ou multiaddr>", "joignable seulement sur le réseau local : ni relais ni adresse publique")
	default:
		c.warn("attendre la réservation, ou vérifier le relais ci-dessous", "aucun circuit de relais annoncé pour l'instant")
	}
	doctorRelays(c, r.Relays)
	if len(r.Rendezvous) == 0 && len(r.ConfiguredRendezvous) == 0 && len(r.Relays) > 0 {
		c.warn("ajouter un rendez-vous (teskatl relay add --rendezvous-only <https://site ou multiaddr>), sinon un téléphone hors du réseau local ne retrouve pas une machine qui change d'adresse", "aucun rendez-vous")
	}
	for _, rs := range r.RendezvousStatus {
		switch {
		case rs.At == nil:
			c.info("rendez-vous %s : inscription en cours", rs.Addr)
		case rs.Registered:
			c.ok("rendez-vous %s : inscrite %s", rs.Addr, since(*rs.At))
		default:
			c.fail("vérifier l'adresse, le réseau et que le serveur tourne", "rendez-vous %s : %s", rs.Addr, rs.Error)
		}
	}

	fmt.Fprintln(c.w, "\nAppareils")
	m, err := cl.Request(ctx, func(id string) proto.Message { return &proto.ListDevices{ID: id} })
	if err != nil {
		c.fail("", "liste des appareils illisible : %v", err)
		return
	}
	active := 0
	for _, d := range m.(*proto.Devices).Devices {
		if d.RevokedAt != nil {
			continue
		}
		active++
		seen := "jamais connecté"
		if d.Connected {
			seen = "connecté (" + d.Path + ")"
		} else if d.LastSeen != nil {
			seen = "vu " + since(*d.LastSeen)
		}
		c.ok("%s : %s", d.Name, seen)
	}
	if active == 0 {
		c.info("aucun appareil appairé : teskatl pair, puis scanner le QR code avec le téléphone")
	}
}

func doctorRelays(c *checkup, relays []proto.RelayStatus) {
	full := allReserved(relays)
	for _, rs := range relays {
		switch {
		case rs.Reserved:
			c.ok("relais %s : circuit réservé", rs.Addr)
		case full:
			c.info("relais %s : %s", rs.Addr, unusedRelay)
		case rs.Connected:
			c.warn("le relais refuse peut-être les réservations (limites, liste d'accès) ; voir son journal", "relais %s : connecté, sans réservation", rs.Addr)
		default:
			c.fail("vérifier l'adresse, le réseau et que le relais tourne", "relais %s : injoignable", rs.Addr)
		}
	}
}

// doctorSite juge un site de relais comme relay add : une panne avertit, la
// machine garde la dernière réponse et réessaie ; un certificat ou un
// document refusé demande une correction.
func doctorSite(c *checkup, s proto.RelaySite) {
	switch s.Code {
	case "":
		if s.FetchedAt == nil {
			c.info("site %s : %s", s.URL, siteState(s))
			break
		}
		c.ok("site %s : %s, %d relais, %d rendez-vous", s.URL, siteState(s), len(s.Relays), len(s.Rendezvous))
	case relayurl.CodeNoAnswer, relayurl.CodeNameNotFound:
		c.warn("vérifier l'adresse si la panne dure ; le démon réessaie seul", "site %s : %s", s.URL, siteState(s))
	default:
		c.fail("vérifier l'adresse ; le site doit servir "+relayurl.WellKnownPath+" avec un certificat valable (docs/relay.md)", "site %s : %s", s.URL, siteState(s))
	}
	// Le relais et le rendez-vous changent le plus souvent ensemble : une
	// ligne suffit alors.
	relay := formerPeers(s.RetiredRelays, s.Relays)
	rendezvous := formerPeers(s.RetiredRendezvous, s.Rendezvous)
	if len(relay) > 0 {
		doctorNewPeer(c, s.URL, "relais", relay, s.Relays)
	}
	if len(rendezvous) > 0 && !slices.Equal(relay, rendezvous) {
		doctorNewPeer(c, s.URL, "rendez-vous", rendezvous, s.Rendezvous)
	}
}

func doctorNewPeer(c *checkup, url, what string, former, addrs []string) {
	c.warn("si ce changement n'est pas voulu, retirer le site : teskatl relay remove "+url,
		"site %s : désigne depuis moins de %d jours un autre %s, %s au lieu de %s", url, int(relayurl.Retention.Hours()/24), what, strings.Join(formerPeers(addrs, nil), ", "), strings.Join(former, ", "))
}

// formerPeers rend les pairs de retired absents de current, sans doublon.
func formerPeers(retired, current []string) []string {
	var out []string
	for _, a := range retired {
		id := addrPeer(a)
		if !slices.Contains(out, id) && !slices.ContainsFunc(current, func(b string) bool { return addrPeer(b) == id }) {
			out = append(out, id)
		}
	}
	return out
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func abs(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return filepath.Clean(a)
	}
	return p
}

// userUnitPaths rend les chemins possibles de l'unité systemd utilisateur :
// celle de make install-service, puis celle des paquets.
func userUnitPaths() []string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return []string{
		filepath.Join(dir, "systemd", "user", "teskatl.service"),
		"/usr/lib/systemd/user/teskatl.service",
	}
}

func relayAddrs(l []proto.RelayStatus) []string {
	out := make([]string, 0, len(l))
	for _, r := range l {
		out = append(out, r.Addr)
	}
	return out
}

// isPublic dit si une multiaddr porte une IP publique.
func isPublic(a string) bool {
	m, err := ma.NewMultiaddr(a)
	return err == nil && manet.IsPublicAddr(m)
}
