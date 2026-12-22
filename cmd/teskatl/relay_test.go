package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/p2p/relayserver"
	"github.com/bornholm/teskatl/internal/relayurl"
	"github.com/bornholm/teskatl/proto"
)

const (
	peerA = "12D3KooWBysjcDyzknsx8AxBhxnngJCk5hPvSCMxnx7BKNbyevrK"
	peerB = "12D3KooWKWp3TjCyKGvTTvPCoFeuzK2zNe5n1d31c8CU4hMkCB9F"
	addrA = "/dns4/a.example.org/udp/4002/quic-v1/p2p/" + peerA
	tcpA  = "/dns4/a.example.org/tcp/4002/p2p/" + peerA
	addrB = "/dns4/b.example.org/udp/4002/quic-v1/p2p/" + peerB
)

// relayCLI est une machine de test : état, configuration et socket
// temporaires, commandes lancées dans un processus à part.
type relayCLI struct {
	dir, config, socket string
}

func newRelayCLI(t *testing.T) *relayCLI {
	t.Helper()
	// Un chemin de socket est court : pas t.TempDir.
	dir, err := os.MkdirTemp("", "tk-relay")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return &relayCLI{dir: dir, config: filepath.Join(dir, "config.json"), socket: filepath.Join(dir, "d.sock")}
}

func (c *relayCLI) command(args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), envRunCLI+"=1", "TESKATL_STATE="+filepath.Join(c.dir, "state.db"), "TESKATL_SOCKET="+c.socket,
		"GORACE=atexit_sleep_ms=0") // sinon une seconde d'attente par commande avec -race
	return cmd
}

// run rend la sortie, erreurs comprises, et vérifie le code.
func (c *relayCLI) run(t *testing.T, want int, args ...string) string {
	t.Helper()
	cmd := c.command(args...)
	out, _ := cmd.CombinedOutput()
	if got := cmd.ProcessState.ExitCode(); got != want {
		t.Fatalf("%v : code %d, attendu %d\n%s", args, got, want, out)
	}
	return string(out)
}

func (c *relayCLI) lists(t *testing.T) (relays, rendezvous []string) {
	t.Helper()
	cfg, err := loadConfig(c.config, true)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Relays, cfg.Rendezvous
}

func contains(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Fatalf("sortie sans %q :\n%s", w, out)
		}
	}
}

func TestRelayAdd(t *testing.T) {
	c := newRelayCLI(t)
	out := c.run(t, exitOK, "relay", "add", addrA)
	contains(t, out, "Ajouté aux relais", "Ajouté aux rendez-vous", "systemctl --user restart teskatl")
	if st, _ := os.Stat(c.config); st.Mode().Perm() != 0o600 {
		t.Fatalf("droits : %v", st.Mode())
	}
	before, _ := os.ReadFile(c.config)
	contains(t, c.run(t, exitOK, "relay", "add", addrA), "Déjà présent dans les relais", "Déjà présent dans les rendez-vous", "Configuration inchangée")
	if after, _ := os.ReadFile(c.config); !bytes.Equal(before, after) {
		t.Fatalf("fichier modifié : %s", after)
	}
	// Une adresse invalide parmi plusieurs : rien n'est écrit.
	for _, bad := range []string{"none", "/ip4/192.0.2.1/tcp/4002", "/ip4/x"} {
		contains(t, c.run(t, exitUsage, "relay", "add", addrB, bad), "rien n'a été écrit")
	}
	if after, _ := os.ReadFile(c.config); !bytes.Equal(before, after) {
		t.Fatalf("fichier modifié : %s", after)
	}
	// Une seule liste, l'option étant après l'adresse ; doublon dans la commande.
	c.run(t, exitOK, "relay", "add", addrB, addrB, "--rendezvous-only")
	relays, rendezvous := c.lists(t)
	if !slices.Equal(relays, []string{addrA}) || !slices.Equal(rendezvous, []string{addrA, addrB}) {
		t.Fatalf("%v %v", relays, rendezvous)
	}
	c.run(t, exitUsage, "relay", "add", addrB, "--rendezvous-only", "--relay-only")
	c.run(t, exitUsage, "relay", "add")
	contains(t, c.run(t, exitOK, "relay", "add", "/ip4/127.0.0.1/tcp/4002/p2p/"+peerB), "injoignable depuis un téléphone")
}

func TestRelayRemove(t *testing.T) {
	c := newRelayCLI(t)
	c.run(t, exitOK, "relay", "add", addrA, tcpA, addrB)
	before, _ := os.ReadFile(c.config)
	for ref, want := range map[string]string{
		"12D3KooW":       "ambigu",
		"12D3KooWzzzz":   "introuvable",
		peerA[:3]:        "trop court",
		"/ip4/192.0.2.9": "introuvable",
	} {
		// addrB, valide, ne doit pas partir non plus.
		contains(t, c.run(t, exitFailure, "relay", "remove", addrB, ref), want, "rien n'a été écrit")
	}
	if after, _ := os.ReadFile(c.config); !bytes.Equal(before, after) {
		t.Fatalf("fichier modifié : %s", after)
	}
	// Une adresse d'un pair qui en garde une autre : rien n'est perdu.
	if out := c.run(t, exitOK, "relay", "remove", tcpA); strings.Contains(out, "attention") {
		t.Fatalf("avertissement inutile :\n%s", out)
	}
	c.run(t, exitOK, "relay", "add", tcpA)
	// Id abrégé : toutes ses adresses, dans les deux listes.
	out := c.run(t, exitOK, "relay", "remove", peerA[len(peerA)-6:])
	contains(t, out, "prochaine connexion")
	if strings.Contains(out, "dernier relais") {
		t.Fatalf("il reste un relais :\n%s", out)
	}
	relays, rendezvous := c.lists(t)
	if !slices.Equal(relays, []string{addrB}) || !slices.Equal(rendezvous, []string{addrB}) {
		t.Fatalf("%v %v", relays, rendezvous)
	}
	contains(t, c.run(t, exitOK, "relay", "remove", "--relay-only", peerB), "dernier relais")
	for _, ref := range []string{peerB, addrB} {
		contains(t, c.run(t, exitFailure, "relay", "remove", "--relay-only", ref), "absent des relais, mais présent dans les rendez-vous")
	}
	contains(t, c.run(t, exitFailure, "relay", "remove", "--relay-only", addrA), "introuvable dans les relais")
	if relays, rendezvous = c.lists(t); len(relays) != 0 || len(rendezvous) != 1 {
		t.Fatalf("%v %v", relays, rendezvous)
	}
}

// L'écriture garde les autres réglages, les droits du
// fichier et le lien symbolique qui y mène.
func TestRelayKeepsTheRestOfTheFile(t *testing.T) {
	c := newRelayCLI(t)
	target := filepath.Join(c.dir, "dotfiles.json")
	if err := os.WriteFile(target, []byte(`{"name":"poste","mdns":false,"Relays":["`+addrA+`"],"listen":["/ip4/127.0.0.1/tcp/0"]}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, c.config); err != nil {
		t.Fatal(err)
	}
	c.run(t, exitOK, "relay", "add", addrB)
	if st, _ := os.Lstat(c.config); st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("lien symbolique remplacé")
	}
	if st, _ := os.Stat(target); st.Mode().Perm() != 0o640 {
		t.Fatalf("droits : %v", st.Mode())
	}
	b, _ := os.ReadFile(target)
	contains(t, string(b), `"poste"`, `"mdns": false`, "/ip4/127.0.0.1/tcp/0")
	if relays, _ := c.lists(t); !slices.Equal(relays, []string{addrA, addrB}) || strings.Contains(string(b), "Relays") {
		t.Fatalf("%s", b)
	}
	if left, _ := filepath.Glob(filepath.Join(c.dir, "*.tmp")); len(left) != 0 {
		t.Fatalf("fichiers temporaires : %v", left)
	}
}

// Un fichier que le démon refuserait : le champ est nommé, rien n'est écrit.
func TestRelayRefusesABrokenFile(t *testing.T) {
	for body, want := range map[string]string{
		`{"relays":["` + addrA + `"],"futur":1,"Mdsn":false}`: "champ inconnu : Mdsn, futur",
		`{"mdns":"non"}`: "mdns",
		`{"relays":`:     "config.json",
	} {
		c := newRelayCLI(t)
		if err := os.WriteFile(c.config, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		contains(t, c.run(t, exitFailure, "relay", "add", addrB), want, "rien n'a été écrit")
		contains(t, c.run(t, exitFailure, "relay", "remove", addrA), want, "rien n'a été écrit")
		contains(t, c.run(t, exitFailure, "relay", "list"), want)
		if b, _ := os.ReadFile(c.config); string(b) != body {
			t.Fatalf("fichier modifié : %s", b)
		}
	}
}

func TestRelayConcurrentAdds(t *testing.T) {
	c := newRelayCLI(t)
	const n = 12
	var cmds []*exec.Cmd
	for i := range n {
		cmd := c.command("relay", "add", fmt.Sprintf("/dns4/r%d.example.org/tcp/4002/p2p/%s", i, peerA))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, cmd)
	}
	for _, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}
	if relays, rendezvous := c.lists(t); len(relays) != n || len(rendezvous) != n {
		t.Fatalf("ajouts perdus : %d relais, %d rendez-vous sur %d", len(relays), len(rendezvous), n)
	}
}

func TestBrokenConfigSymlink(t *testing.T) {
	c := newRelayCLI(t)
	target := filepath.Join(c.dir, "absent", "config.json")
	if err := os.Symlink(target, c.config); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"relay", "add", addrA}, {"init", "--yes", "--relay", addrA}} {
		contains(t, c.run(t, exitFailure, args...), "lien symbolique cassé", c.config, target)
	}
	if dest, _ := os.Readlink(c.config); dest != target {
		t.Fatalf("lien remplacé : %q", dest)
	}
	if fileExists(filepath.Dir(target)) {
		t.Fatal("répertoire visé créé")
	}
}

// Une configuration illisible arrête relay add avant toute requête au site.
func TestRelayAddBrokenFileAsksNoSite(t *testing.T) {
	var hits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer site.Close()
	c := newRelayCLI(t)
	os.WriteFile(c.config, []byte(`{"relays":`), 0o600)
	contains(t, c.run(t, exitFailure, "relay", "add", site.URL), "config.json", "rien n'a été écrit")
	if hits.Load() != 0 {
		t.Fatalf("%d requêtes", hits.Load())
	}
}

// « non utilisé » ne se dit que si les réservations sont toutes prises
// ailleurs ; un relais simplement injoignable reste injoignable.
func TestUnusedRelaysAreNamed(t *testing.T) {
	r := &proto.RemoteStatus{}
	for i := range 5 {
		a := fmt.Sprintf("/dns4/r%d.example.org/tcp/1/p2p/%s", i, []string{
			"12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB", "12D3KooWHhp1f7UoXcvbZ14RNSZms68AhVGZcMp7FbyLc6byVW9u", peerA, peerB,
			"12D3KooWGhfsqJnwrowYaDUpGukA7QDJotdiV4ZLiMGptKKFjyqz"}[i])
		r.ConfiguredRelays = append(r.ConfiguredRelays, a)
		r.Relays = append(r.Relays, proto.RelayStatus{Addr: a, Connected: i != 1, Reserved: i != 1})
	}
	for _, tc := range []struct {
		reserved int
		unused   bool
	}{{4, true}, {3, false}} {
		r.Relays[4].Reserved = tc.reserved == 4
		l := newRelayListing("config.json", r.ConfiguredRelays, nil, daemonView{running: true, remote: r}, nil)
		e := l.Relays[1]
		if l.Pending || e.Unused != tc.unused || strings.Contains(e.state(true), "non utilisé") != tc.unused || !tc.unused && !strings.Contains(e.state(true), "injoignable") || l.Relays[0].Unused {
			t.Errorf("%d réservations : %+v, %s", tc.reserved, e, e.state(true))
		}
		var b strings.Builder
		c := &checkup{w: &b}
		doctorRelays(c, r.Relays)
		if (c.problems == 0) != tc.unused {
			t.Errorf("%d réservations, doctor :\n%s", tc.reserved, b.String())
		}
	}
}

func TestOverridesUnknown(t *testing.T) {
	if _, unknown := daemonOverrides(-1); !unknown {
		t.Fatal("ligne de commande illisible non signalée")
	}
	l := newRelayListing("config.json", nil, nil, daemonView{running: true, remote: &proto.RemoteStatus{}, overridesUnknown: true}, nil)
	if !l.OverridesUnknown || len(l.Warnings) != 1 || !strings.Contains(l.Warnings[0], "ne sont pas lisibles") {
		t.Fatalf("%+v", l)
	}
}

func TestOverridesIn(t *testing.T) {
	for _, tc := range []struct {
		argv, want string
	}{
		{"teskatl daemon --no-mdns", ""},
		{"teskatl daemon --relay x -relay y", "--relay"},
		{"teskatl daemon -rendezvous=x --relay=y", "--rendezvous --relay"},
		{"teskatl relay --relay x", ""},
	} {
		if got := strings.Join(overridesIn(strings.Fields(tc.argv)), " "); got != tc.want {
			t.Errorf("%s : %q", tc.argv, got)
		}
	}
}

// Un vrai démon et un vrai relais : configuration écrite mais pas encore
// appliquée, puis appliquée au redémarrage, options du démon qui
// l'emportent, et retrait.
func TestRelayWithDaemon(t *testing.T) {
	hub, err := relayserver.Start(relayserver.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, Limits: relayserver.DefaultLimits()})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	addr := hub.Addrs()[0]
	c := newRelayCLI(t)

	start := func(extra ...string) (stop func()) {
		t.Helper()
		cmd := c.command(append([]string{"daemon", "--no-mdns", "--listen", "/ip4/127.0.0.1/tcp/0"}, extra...)...)
		var logs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &logs, &logs
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stopped := false
		stop = func() {
			if !stopped {
				stopped = true
				cmd.Process.Signal(syscall.SIGTERM)
				cmd.Wait()
			}
		}
		t.Cleanup(stop)
		for deadline := time.Now().Add(15 * time.Second); !list(t, c).DaemonRunning; time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				stop()
				t.Fatalf("démon non démarré :\n%s", logs.String())
			}
		}
		return stop
	}

	contains(t, c.run(t, exitOK, "relay", "list"), "démon ne répond pas", "aucun")
	stop := start()
	c.run(t, exitOK, "relay", "add", addr)
	contains(t, c.run(t, exitOK, "relay", "list"), "pas encore appliqué par le démon", "systemctl --user restart teskatl")
	contains(t, c.run(t, exitOK, "relay", "add", addr), "Déjà présent", "ne l'applique pas encore")
	if l := list(t, c); !l.Pending || l.Relays[0].Active || !l.Relays[0].Configured || l.Relays[0].PeerID != hub.ID() {
		t.Fatalf("%+v", l)
	}
	stop()

	stop = start()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		// Sur la boucle locale, libp2p n'annonce pas de circuit : Reserved
		// reste faux, la connexion suffit.
		l := list(t, c)
		r, v := l.Relays[0], l.Rendezvous[0]
		if !l.Pending && r.Relay != nil && r.Relay.Connected && v.Registration != nil && v.Registration.Registered {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("relais non utilisé : %+v", l)
		}
	}
	contains(t, c.run(t, exitOK, "relay", "remove", hub.ID()[len(hub.ID())-8:]), "dernier relais", "systemctl --user restart teskatl")
	contains(t, c.run(t, exitOK, "relay", "list"), "absent du fichier, encore utilisé par le démon", "pas encore appliquée")
	stop()

	stop = start("--relay", addr)
	defer stop()
	contains(t, c.run(t, exitOK, "relay", "list"), "lancé avec --relay, qui l'emporte sur le fichier")
	if l := list(t, c); !slices.Equal(l.Overrides, []string{"--relay"}) {
		t.Fatalf("%+v", l)
	}
}

// L'adresse d'un site : lue à l'ajout, gardée telle quelle dans la
// configuration, suivie par le démon, montrée avec ce qu'elle a donné.
func TestRelaySite(t *testing.T) {
	hub, err := relayserver.Start(relayserver.Options{ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, Limits: relayserver.DefaultLimits()})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	addr := hub.Addrs()[0]
	var status atomic.Int32
	status.Store(http.StatusOK)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(status.Load()))
		fmt.Fprintf(w, `{"version":1,"relays":[%q],"rendezvous":[%q]}`, addr, addr)
	}))
	defer site.Close()
	c := newRelayCLI(t)
	if s := siteState(proto.RelaySite{URL: "https://example.org", ServedBy: "https://www.example.org/x.json"}); !strings.Contains(s, "redirige vers https://www.example.org/x.json") {
		t.Fatal(s)
	}

	// Sans document : refus. Sans réponse : écrit, avec un avertissement.
	status.Store(http.StatusNotFound)
	contains(t, c.run(t, exitFailure, "relay", "add", site.URL), "pas de document de relais", "rien n'a été écrit")
	contains(t, c.run(t, exitFailure, "init", "--yes", "--relay", site.URL), "pas de document de relais", "rien n'a été écrit")
	contains(t, c.run(t, exitUsage, "relay", "add", "http://relay.example.org"), "https obligatoire", "rien n'a été écrit")
	if fileExists(c.config) {
		t.Fatal("configuration écrite")
	}
	contains(t, c.run(t, exitOK, "relay", "add", "https://127.0.0.1:1"), "le démon réessaiera", "Ajouté aux relais")
	c.run(t, exitOK, "relay", "remove", "127.0.0.1:1")

	status.Store(http.StatusOK)
	contains(t, c.run(t, exitOK, "relay", "add", site.URL+"/"), "désigne", addr, "Ajouté aux relais : "+site.URL)
	contains(t, c.run(t, exitOK, "relay", "add", site.URL), "Déjà présent")
	if relays, rendezvous := c.lists(t); !slices.Equal(relays, []string{site.URL}) || !slices.Equal(rendezvous, []string{site.URL}) {
		t.Fatalf("%v %v", relays, rendezvous)
	}

	cmd := c.command("daemon", "--no-mdns", "--listen", "/ip4/127.0.0.1/tcp/0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			cmd.Process.Signal(syscall.SIGTERM)
			cmd.Wait()
		}
	}
	defer stop()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		l := list(t, c)
		if l.DaemonRunning && len(l.Rendezvous[0].Resolved) == 1 && len(l.Relays) == 1 && len(l.Relays[0].Resolved) == 1 {
			r, v := l.Relays[0].Resolved[0], l.Rendezvous[0].Resolved[0]
			if !l.Pending && r.Addr == addr && r.Relay != nil && r.Relay.Connected && v.Registration != nil && v.Registration.Registered {
				break
			}
		}
		if time.Now().After(deadline) {
			b, _ := json.MarshalIndent(l, "", " ")
			t.Fatalf("site non suivi : %s", b)
		}
	}
	out := c.run(t, exitOK, "relay", "list")
	contains(t, out, site.URL, "lu il y a", "→ "+addr, "connecté", "inscrite")
	t.Log("\n" + out)
	contains(t, c.run(t, exitOK, "status"), "Sites      : "+site.URL)
	contains(t, c.run(t, exitOK, "doctor"), "site "+site.URL+" : lu il y a", "1 relais, 1 rendez-vous")
	contains(t, c.run(t, exitFailure, "relay", "remove", hub.ID()), "se retire par l'adresse du site")
	stop()
	contains(t, c.run(t, exitOK, "relay", "list"), "démon arrêté ; site lu il y a", "→ "+addr)
	contains(t, c.run(t, exitOK, "relay", "remove", site.URL), "Retiré des relais", "Retiré des rendez-vous", "dernier relais")
}

// doctor juge un site comme relay add : une panne avertit, un certificat ou
// un document refusé est un échec. Un relais remplacé par un autre se voit.
func TestDoctorSites(t *testing.T) {
	at := time.Now()
	site := func(code string, fetched bool) proto.RelaySite {
		s := proto.RelaySite{URL: "https://relay.example.org", Relays: []string{addrA}, Code: code}
		if code != "" {
			s.Error = "échec"
		}
		if fetched {
			s.FetchedAt = &at
		}
		return s
	}
	changed := site("", true)
	changed.RetiredRelays = []string{addrB}
	moved := site("", true)
	moved.RetiredRelays = []string{tcpA}
	both := changed
	both.Rendezvous, both.RetiredRendezvous = both.Relays, both.RetiredRelays
	rendezvous := site("", true)
	rendezvous.Rendezvous, rendezvous.RetiredRendezvous = []string{addrA}, []string{addrB}
	for name, tc := range map[string]struct {
		s                  proto.RelaySite
		problems, warnings int
	}{
		"lu":                         {site("", true), 0, 0},
		"en panne, jamais lu":        {site(relayurl.CodeNoAnswer, false), 0, 1},
		"nom inconnu":                {site(relayurl.CodeNameNotFound, false), 0, 1},
		"en panne, déjà lu":          {site(relayurl.CodeNoAnswer, true), 0, 1},
		"certificat, jamais lu":      {site(relayurl.CodeCertificate, false), 1, 0},
		"certificat, déjà lu":        {site(relayurl.CodeCertificate, true), 1, 0},
		"document absent":            {site(relayurl.CodeNoDocument, true), 1, 0},
		"document invalide":          {site(relayurl.CodeInvalidDocument, false), 1, 0},
		"autre relais":               {changed, 0, 1},
		"autre rendez-vous":          {rendezvous, 0, 1},
		"les deux":                   {both, 0, 1},
		"même relais, autre adresse": {moved, 0, 0},
	} {
		var b strings.Builder
		c := &checkup{w: &b}
		doctorSite(c, tc.s)
		if c.problems != tc.problems || c.warnings != tc.warnings {
			t.Errorf("%s : %d échec(s), %d avertissement(s)\n%s", name, c.problems, c.warnings, b.String())
		}
		if said := strings.Contains(b.String(), "un autre rendez-vous"); said != (name == "autre rendez-vous") {
			t.Errorf("%s : %s", name, b.String())
		}
		if name == "autre relais" && (!strings.Contains(b.String(), peerA) || !strings.Contains(b.String(), peerB)) {
			t.Errorf("identités non nommées : %s", b.String())
		}
	}
}

func list(t *testing.T, c *relayCLI) relayListing {
	t.Helper()
	var l relayListing
	if out := c.run(t, exitOK, "relay", "list", "--json"); json.Unmarshal([]byte(out), &l) != nil {
		t.Fatalf("JSON illisible :\n%s", out)
	}
	return l
}
