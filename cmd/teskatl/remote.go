package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"text/tabwriter"
	"time"

	"github.com/bornholm/teskatl/internal/remote/client"
)

const remoteUsage = `Usage : teskatl remote <pair|machines|rename|forget|unpair> [options]
Client distant : joue le rôle du téléphone depuis un terminal, avec son
propre répertoire d'état (--client-state).
  pair <contenu-ou-code>   s'appaire avec une machine : contenu du QR code
                           affiché par teskatl pair, ou code saisi
  machines [--json]        liste les machines appairées
  rename <machine> <nom>   renomme une machine sur ce client
  forget <machine>         oublie une machine sur ce client (sans la
                           prévenir : ce n'est pas une révocation)
  unpair <machine>         demande à la machine de révoquer cet appareil,
                           puis l'oublie
Ensuite : teskatl sessions --remote <machine>, teskatl attach --remote
<machine> <session>.`

// remoteOptions regroupe les options du client distant.
type remoteOptions struct {
	state      *string
	name       *string
	rendezvous listFlag
	relays     listFlag
	forceRelay *bool
	noMDNS     *bool
	verbose    *bool
}

// remoteFlags ajoute les options du client distant à fs.
func remoteFlags(fs *flag.FlagSet) *remoteOptions {
	host, _ := os.Hostname()
	o := &remoteOptions{
		state:      fs.String("client-state", clientStateDir(), "répertoire d'état du client distant ($TESKATL_CLIENT_STATE le remplace aussi)"),
		name:       fs.String("device-name", "", "nom de cet appareil : proposé à l'appairage (défaut : teskatl-cli@"+host+"), et annoncé aux machines appairées s'il est donné"),
		forceRelay: fs.Bool("force-relay", false, "ne passer que par des relais : ceux de la machine et ceux de --relay (essai du chemin relayé)"),
		noMDNS:     fs.Bool("no-mdns", false, "ne pas chercher les machines sur le réseau local"),
		verbose:    fs.Bool("verbose", false, "journal du client distant sur la sortie d'erreur"),
	}
	fs.Var(&o.rendezvous, "rendezvous", "serveur de rendez-vous à interroger : site (https://…) ou multiaddr terminée par /p2p/<id> (répétable)")
	fs.Var(&o.relays, "relay", "relais par lequel joindre les machines, en plus des leurs : site (https://…) ou multiaddr terminée par /p2p/<id> (répétable)")
	return o
}

// open démarre le client distant.
func (o *remoteOptions) open() (*client.Client, error) {
	level := slog.LevelWarn
	if *o.verbose {
		level = slog.LevelDebug
	}
	name, announce := *o.name, *o.name != ""
	if !announce {
		host, _ := os.Hostname()
		name = "teskatl-cli@" + host
	}
	return client.New(client.Options{
		StateDir:     *o.state,
		DeviceName:   name,
		AnnounceName: announce,
		ClientName:   "teskatl-cli",
		Version:      version,
		Rendezvous:   o.rendezvous.values,
		Relays:       o.relays.values,
		MDNS:         !*o.noMDNS,
		ForceRelay:   *o.forceRelay,
		Logger:       slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})),
	})
}

// remoteDialer ouvre des connexions à une machine appairée ; notify
// reçoit le chemin et le délai de chaque connexion.
func remoteDialer(rc *client.Client, m client.Machine, notify func(string)) dialer {
	return func() (*daemonConn, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		start := time.Now()
		conn, err := rc.Dial(ctx, m.ID)
		if err != nil {
			return nil, err
		}
		notify(fmt.Sprintf("connecté à %s (%s) en %s", m.Name, pathLabel(conn.Path()), time.Since(start).Round(time.Millisecond)))
		// Les fichiers passent par le flux /teskatl/file/1 de la machine,
		// fermé avec la connexion.
		return &daemonConn{
			Client:    conn.Client,
			openFiles: func(ctx context.Context) (fileClient, error) { return conn.Files(ctx) },
		}, nil
	}
}

func pathLabel(p string) string {
	switch p {
	case client.LinkDirect:
		return "direct"
	case client.LinkRelayed:
		return "par un relais"
	}
	return p
}

func runRemote(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, remoteUsage)
		return exitUsage
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "-h", "--help", "help":
		fmt.Println(remoteUsage)
		return exitOK
	case "pair":
		return remotePair(args)
	case "machines", "ls":
		return remoteMachines(args)
	case "rename":
		return remoteChange("rename", "<machine> <nom>", 2, args, func(rc *client.Client, a []string) error {
			m, err := rc.RenameMachine(a[0], a[1])
			if err == nil {
				fmt.Printf("Machine renommée : %s (%s)\n", m.Name, m.ID)
			}
			return err
		})
	case "forget":
		return remoteChange("forget", "<machine>", 1, args, func(rc *client.Client, a []string) error {
			err := rc.ForgetMachine(a[0])
			if err == nil {
				fmt.Println("Machine oubliée sur ce client. Elle autorise toujours cet appareil tant qu'elle ne l'a pas révoqué.")
			}
			return err
		})
	case "unpair":
		return remoteChange("unpair", "<machine>", 1, args, func(rc *client.Client, a []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			d, err := rc.Unpair(ctx, a[0])
			if err == nil {
				name := d.Name
				if name == "" {
					name = rc.PeerID()
				}
				fmt.Printf("Appareil %s révoqué par la machine, machine oubliée sur ce client.\n", name)
			}
			return err
		})
	}
	fmt.Fprintf(os.Stderr, "teskatl remote : sous-commande inconnue : %s\n\n%s\n", sub, remoteUsage)
	return exitUsage
}

func remotePair(args []string) int {
	fs := flag.NewFlagSet("remote pair", flag.ContinueOnError)
	rf := remoteFlags(fs)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage : teskatl remote pair [options] <contenu-du-qr-code-ou-code>")
		fs.PrintDefaults()
	}
	if code, stop := parse(fs, args); stop {
		return code
	}
	if fs.NArg() < 1 {
		fs.Usage()
		return exitUsage
	}
	input := fs.Arg(0)
	if code, stop := parse(fs, fs.Args()[1:]); stop {
		return code
	}
	rc, err := rf.open()
	if err != nil {
		return fail(err)
	}
	defer rc.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	start := time.Now()
	res, err := rc.Pair(ctx, input)
	if err != nil {
		switch n := client.Remaining(err); {
		case errors.Is(err, client.ErrExhausted):
			fmt.Fprintln(os.Stderr, "teskatl : code refusé ; essais épuisés, la procédure est close. Générez un nouveau code sur la machine (teskatl pair).")
		case n > 0:
			fmt.Fprintf(os.Stderr, "teskatl : code refusé ; %d essai(s) restant(s), corrigez la saisie et réessayez avec le même code.\n", n)
		case errors.Is(err, client.ErrNoOffer):
			fmt.Fprintln(os.Stderr, "teskatl : aucune procédure ouverte pour ce code (expirée, close ou déjà utilisée). Générez un nouveau code sur la machine.")
		default:
			return fail(err)
		}
		return exitFailure
	}
	m := res.Machine
	if res.Known {
		fmt.Printf("Machine déjà enregistrée, mise à jour : %s (%s)\n", m.Name, m.ID)
	} else {
		fmt.Printf("Machine appairée : %s (%s)\n", m.Name, m.ID)
	}
	fmt.Printf("Appareil : %s, en %s\n", rc.PeerID(), time.Since(start).Round(time.Millisecond))
	return exitOK
}

func remoteMachines(args []string) int {
	fs := flag.NewFlagSet("remote machines", flag.ContinueOnError)
	rf := remoteFlags(fs)
	asJSON := fs.Bool("json", false, "sortie JSON")
	if code, stop := parse(fs, args); stop {
		return code
	}
	rc, err := rf.open()
	if err != nil {
		return fail(err)
	}
	defer rc.Close()
	list := rc.Machines()
	if *asJSON {
		return printJSON(list)
	}
	if len(list) == 0 {
		fmt.Fprintln(os.Stderr, "Aucune machine. Pour en appairer une : teskatl remote pair <code>")
		return exitOK
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "MACHINE\tNOM\tAPPAIRÉE\tDERNIÈRE CONNEXION\tRELAIS")
	for _, m := range list {
		seen := "-"
		if m.LastSeen != nil {
			seen = since(*m.LastSeen)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\n", m.ID, m.Name, m.PairedAt.Local().Format(time.DateTime), seen, len(m.Relays))
	}
	tw.Flush()
	return exitOK
}

func remoteChange(name, argsUsage string, n int, args []string, do func(*client.Client, []string) error) int {
	fs := flag.NewFlagSet("remote "+name, flag.ContinueOnError)
	rf := remoteFlags(fs)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage : teskatl remote %s [options] %s\n", name, argsUsage)
		fs.PrintDefaults()
	}
	if code, stop := parse(fs, args); stop {
		return code
	}
	if fs.NArg() != n {
		fs.Usage()
		return exitUsage
	}
	rc, err := rf.open()
	if err != nil {
		return fail(err)
	}
	defer rc.Close()
	if err := do(rc, fs.Args()); err != nil {
		return fail(err)
	}
	return exitOK
}
