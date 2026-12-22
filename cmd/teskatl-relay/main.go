// Repris de github.com/bornholm/tianguis/cmd/tianguis-relay/main.go (v0.6.2,
// 96cb22f). Adapté : options et journaux à la manière de cmd/teskatl,
// adresses d'écoute réglables (--listen), page d'information (--http) ; passerelle des liens publics,
// métriques et --rendezvous=false retirés.

// Commande teskatl-relay : relais Circuit v2 et rendez-vous publics pour
// Teskatl.
//
//	teskatl-relay [--data DIR] [--port 4002] [--listen MULTIADDR]...
//	              [--announce /dns4/NOM]... [--http :4003] [--public-url https://NOM]
//	              [--limit-duration 0] [--limit-data 0] [--buffer 65536]
//	              [--max-reservations 128] [--max-circuits 16]
//
// Le relais parle les mêmes protocoles que tianguis-relay 0.6.2 : les
// démons et les téléphones Teskatl s'en servent de la même façon. Ses
// adresses, affichées au démarrage et sur la page HTTP, se donnent à teskatl
// relay add.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	circuit "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/proto"

	"github.com/bornholm/teskatl/internal/p2p/relayserver"
	"github.com/bornholm/teskatl/internal/p2p/rendezvous"
	"github.com/bornholm/teskatl/internal/relayhttp"
	"github.com/bornholm/teskatl/internal/relayurl"
)

// version est fixée à la compilation (-ldflags "-X main.version=...").
var version = "dev"

// Codes de sortie.
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stderr, nil)
	stop()
	os.Exit(code)
}

// listFlag est une option répétable.
type listFlag []string

func (l *listFlag) String() string { return fmt.Sprint(*l) }

func (l *listFlag) Set(s string) error {
	*l = append(*l, s)
	return nil
}

// run démarre le relais et le garde jusqu'à l'annulation de ctx. started,
// s'il est fourni, reçoit le relais démarré (tests).
func run(ctx context.Context, args []string, stderr io.Writer, started func(*relayserver.Server)) int {
	fs := flag.NewFlagSet("teskatl-relay", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage : teskatl-relay [options]")
		fmt.Fprintln(fs.Output(), "Relais Circuit v2 et rendez-vous publics pour Teskatl.")
		fs.PrintDefaults()
	}
	dataDir := fs.String("data", defaultDataDir(), "répertoire de l'identité du relais, identity.key (défaut : teskatl-relay dans le répertoire de configuration de l'utilisateur)")
	port := fs.Int("port", relayserver.DefaultPort, "port d'écoute QUIC et TCP, IPv4 et IPv6")
	var listen listFlag
	fs.Var(&listen, "listen", "adresse d'écoute libp2p (répétable ; remplace --port)")
	var announce listFlag
	fs.Var(&announce, "announce", "adresse publique à annoncer et à afficher, si le relais ne peut pas la connaître (NAT, nom DNS) : /dns4/<nom>, ou /dns4/<nom>/udp/<port>/quic-v1 si le port diffère (répétable)")
	httpAddr := fs.String("http", defaultHTTP, "adresse de la page d'information HTTP (\"none\" : désactivée)")
	publicURL := fs.String("public-url", "", "adresse https:// à laquelle la page est servie, derrière un proxy TLS : la page la propose à la place des multiaddrs")
	limits := relayserver.DefaultLimits()
	fs.DurationVar(&limits.Duration, "limit-duration", 0, "durée maximale d'un circuit (0 : sans limite de durée ; une limite posée rend chaque circuit « limité » pour les clients)")
	fs.Int64Var(&limits.Data, "limit-data", 0, "octets relayés par sens et par circuit (0 : sans limite de volume ; une limite posée rend chaque circuit « limité » pour les clients)")
	fs.IntVar(&limits.BufferSize, "buffer", limits.BufferSize, "tampon de copie par circuit, en octets")
	fs.IntVar(&limits.MaxReservations, "max-reservations", limits.MaxReservations, "réservations simultanées")
	fs.IntVar(&limits.MaxCircuits, "max-circuits", limits.MaxCircuits, "circuits simultanés par pair")
	fs.IntVar(&limits.MaxReservationsPerIP, "max-reservations-per-ip", 0, "réservations par adresse IP (0 : valeur de go-libp2p)")
	fs.IntVar(&limits.MaxReservationsPerASN, "max-reservations-per-asn", 0, "réservations par système autonome (0 : valeur de go-libp2p)")
	level := fs.String("log-level", "info", "niveau de journalisation : debug, info, warn, error")
	showVersion := fs.Bool("version", false, "affiche la version et s'arrête")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "teskatl-relay : argument inattendu : %s\n", fs.Arg(0))
		return exitUsage
	}
	if *showVersion {
		fmt.Println(version)
		return exitOK
	}
	if *dataDir == "" {
		fmt.Fprintln(stderr, "teskatl-relay : répertoire de configuration de l'utilisateur introuvable : préciser --data")
		return exitUsage
	}
	if *httpAddr != "none" {
		if _, _, err := net.SplitHostPort(*httpAddr); err != nil {
			fmt.Fprintf(stderr, "teskatl-relay : --http : %v (attendu : [hôte]:port, ou none)\n", err)
			return exitUsage
		}
	}
	if *publicURL != "" {
		u, err := relayurl.Parse(*publicURL)
		if err == nil && !relayurl.IsURL(u) {
			err = errors.New("attendu une adresse https://")
		}
		if err != nil {
			fmt.Fprintf(stderr, "teskatl-relay : --public-url : %v\n", err)
			return exitUsage
		}
		*publicURL = u
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(*level)); err != nil {
		fmt.Fprintf(stderr, "teskatl-relay : niveau inconnu : %s\n", *level)
		return exitUsage
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: lvl}))
	if len(listen) == 0 {
		listen = relayserver.ListenAddrs(*port)
	}

	srv, err := relayserver.Start(relayserver.Options{
		KeyFile:     filepath.Join(*dataDir, "identity.key"),
		ListenAddrs: listen,
		Announce:    announce,
		Limits:      limits,
	})
	if err != nil {
		fmt.Fprintf(stderr, "teskatl-relay : %v\n", err)
		return exitFailure
	}
	defer srv.Close()
	logger.Info("relais démarré", "version", version, "pair", srv.ID(), "limites", fmt.Sprintf("%+v", limits))
	logger.Info("adresses à donner à teskatl relay add (--announce ajoute un nom DNS public)")
	for _, a := range srv.Addrs() {
		logger.Info("adresse", "multiaddr", a)
	}
	if *httpAddr != "none" {
		// La page aide à configurer ; le relais s'en passe.
		page, addr, err := relayhttp.Listen(*httpAddr, relayhttp.Handler(func() relayhttp.Info { return pageInfo(srv, *publicURL) }, logger), logger)
		if err != nil {
			logger.Error("page d'information indisponible, le relais continue sans elle", "http", *httpAddr, "err", err)
		} else {
			defer page.Close()
			logger.Info("page d'information", "http", addr.String())
		}
	}
	if started != nil {
		started(srv)
	}
	<-ctx.Done()
	logger.Info("arrêt du relais")
	return exitOK
}

// defaultHTTP est l'adresse par défaut de la page d'information : le port
// qui suit celui de libp2p.
const defaultHTTP = ":4003"

func pageInfo(srv *relayserver.Server, publicURL string) relayhttp.Info {
	return relayhttp.NewInfo(srv.ID(), version, publicURL, []relayhttp.Service{
		{Name: "Circuit relay v2", Protocol: circuit.ProtoIDv2Hop},
		{Name: "Rendezvous", Protocol: string(rendezvous.Protocol)},
	}, srv.Announced(), srv.Addrs())
}

// defaultDataDir rend le répertoire de l'identité par défaut, vide si le
// répertoire de configuration de l'utilisateur est inconnu ($HOME absent) :
// --data est alors exigé, plutôt qu'un chemin relatif au répertoire courant.
func defaultDataDir() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "teskatl-relay")
	}
	return ""
}
