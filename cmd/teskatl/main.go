// Commande teskatl : le démon et les commandes locales qui le pilotent.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/bornholm/teskatl/internal/local"
)

// version est fixée à la compilation (-ldflags "-X main.version=...").
var version = "dev"

// Codes de sortie.
const (
	exitOK          = 0
	exitFailure     = 1
	exitUsage       = 2
	exitUnreachable = 3
	// exitRunning : un autre démon tient déjà le socket ou le fichier
	// d'état. L'unité systemd ne relance pas le service sur ce code.
	exitRunning = 4
)

type command struct {
	name    string
	summary string
	hidden  bool
	run     func(args []string) int
}

var commands []command

func init() {
	commands = []command{
		{name: "daemon", summary: "démarre le démon au premier plan", run: runDaemon},
		{name: "init", summary: "écrit la configuration du démon : nom, relais, rendez-vous", run: runInit},
		{name: "relay", summary: "liste, ajoute ou retire des relais et des rendez-vous", run: runRelay},
		{name: "doctor", summary: "vérifie le démon, l'accès distant, les relais et les appareils", run: runDoctor},
		{name: "status", summary: "affiche l'état du démon", run: runStatus},
		{name: "sessions", summary: "liste les sessions, avec leur agent et leur état", run: runSessions},
		{name: "attach", summary: "suit une session et envoie chaque ligne saisie comme instruction (--remote : sur une machine appairée)", run: runAttach},
		{name: "send", summary: "offre un fichier aux clients d'une session, ou l'envoie à l'agent (--to-agent)", run: runSend},
		{name: "pair", summary: "ouvre une procédure d'appairage : code court et QR code", run: runPair},
		{name: "devices", summary: "liste, révoque ou renomme les appareils appairés", run: runDevices},
		{name: "remote", summary: "client distant : appairage avec une machine, machines connues", run: runRemote},
		{name: "version", summary: "affiche la version", run: func([]string) int { fmt.Println(version); return exitOK }},
		{name: "bridge", hidden: true, run: runBridge},
		{name: "testadapter", hidden: true, run: runTestAdapter},
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "Usage : teskatl <commande> [options]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Commandes :")
	for _, c := range commands {
		if !c.hidden {
			fmt.Fprintf(w, "  %-10s %s\n", c.name, c.summary)
		}
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Le socket du démon est %s ; --socket ou $%s le remplacent.\n", local.DefaultSocketPath(), local.EnvSocket)
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		usage(os.Stderr)
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		usage(os.Stdout)
		return exitOK
	}
	for _, c := range commands {
		if c.name == args[0] {
			return c.run(args[1:])
		}
	}
	fmt.Fprintf(os.Stderr, "teskatl : commande inconnue : %s\n\n", args[0])
	usage(os.Stderr)
	return exitUsage
}

// newFlags crée le jeu d'options d'une commande, avec --socket.
func newFlags(name, args string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	socket := fs.String("socket", local.DefaultSocketPath(), "chemin du socket du démon")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage : teskatl %s [options] %s\n", name, args)
		fs.PrintDefaults()
	}
	return fs, socket
}

// parse analyse les options ; il rend un code de sortie si la commande doit
// s'arrêter là.
func parse(fs *flag.FlagSet, args []string) (int, bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK, true
		}
		return exitUsage, true
	}
	return 0, false
}

// dial ouvre un client local.
func dial(socket string) (*local.Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return local.Dial(ctx, socket, "teskatl-cli", version)
}

// fail affiche une erreur et rend le code de sortie qui lui correspond.
func fail(err error) int {
	fmt.Fprintf(os.Stderr, "teskatl : %v\n", err)
	if errors.Is(err, local.ErrDaemonUnreachable) {
		fmt.Fprintln(os.Stderr, "Le démon est-il démarré ? (teskatl daemon)")
		return exitUnreachable
	}
	return exitFailure
}
