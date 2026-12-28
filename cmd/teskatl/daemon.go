package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/remote"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/internal/store"
)

// parseSize lit une taille : un nombre d'octets, ou suivi de KiB, MiB, GiB.
// Une taille nulle ou négative lève la borne.
func parseSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	mult := int64(1)
	for _, u := range []struct {
		suffix string
		mult   int64
	}{{"KiB", 1 << 10}, {"MiB", 1 << 20}, {"GiB", 1 << 30}, {"B", 1}} {
		if strings.HasSuffix(s, u.suffix) {
			s, mult = strings.TrimSpace(strings.TrimSuffix(s, u.suffix)), u.mult
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("taille illisible : %q", s)
	}
	if n <= 0 {
		return -1, nil
	}
	if n > math.MaxInt64/mult {
		return 0, fmt.Errorf("taille trop grande : %q", s)
	}
	return n * mult, nil
}

func runDaemon(args []string) int {
	fs, socket := newFlags("daemon", "")
	level := fs.String("log-level", "info", "niveau de journalisation : debug, info, warn, error")
	timeout := fs.Duration("unavailable-timeout", 0, "durée avant de terminer une session dont l'adaptateur a disparu (défaut 1h)")
	statePath := fs.String("state", store.DefaultPath(), "fichier d'état : sessions et journaux ($"+store.EnvState+" le remplace aussi)")
	maxAge := fs.Duration("retention-age", session.DefaultMaxAge, "âge au-delà duquel un événement du journal est purgé (négatif : sans limite)")
	maxSize := fs.String("retention-size", "32MiB", "taille maximale du journal d'une session (0 ou négatif : sans limite)")
	endedTTL := fs.Duration("ended-retention", session.DefaultEndedTTL, "délai avant d'effacer une session terminée (négatif : jamais)")
	maxTotal := fs.String("retention-total", "512MiB", "taille maximale des journaux de toutes les sessions (0 ou négatif : sans limite)")
	maxKeys := fs.Int("retention-keys", session.DefaultMaxKeys, "clés d'historique retenues par session pour ne pas réimporter l'historique (négatif : sans limite)")
	configPath := fs.String("config", "", "fichier de configuration de l'accès distant (défaut : config.json à côté du fichier d'état)")
	name := fs.String("name", "", "nom proposé de la machine aux appareils (défaut : nom d'hôte)")
	var relays, rendezvous, listen listFlag
	fs.Var(&relays, "relay", "relais Circuit v2 : site (https://…) ou multiaddr terminée par /p2p/<id> (répétable)")
	fs.Var(&rendezvous, "rendezvous", "serveur de rendez-vous : site (https://…) ou multiaddr terminée par /p2p/<id> (répétable)")
	fs.Var(&listen, "listen", "adresse d'écoute libp2p (répétable ; défaut : QUIC et TCP, ports libres)")
	noRemote := fs.Bool("no-remote", false, "désactiver l'accès distant (socket local seul)")
	noMDNS := fs.Bool("no-mdns", false, "ne pas annoncer la machine sur le réseau local")
	filesDir := fs.String("files-dir", "", "répertoire des fichiers échangés (défaut : files/ à côté du fichier d'état)")
	fileMax := fs.String("file-max-size", "64MiB", "taille maximale d'un fichier échangé (0 ou négatif : sans limite)")
	fileQuota := fs.String("file-quota", "1GiB", "place totale des fichiers échangés (0 ou négatif : sans limite)")
	fileTTL := fs.Duration("file-retention", files.DefaultTTL, "durée de conservation d'un fichier échangé (négatif : sans limite)")
	if code, stop := parse(fs, args); stop {
		return code
	}
	cfgFile := *configPath
	if cfgFile == "" {
		cfgFile = defaultConfigPath(*statePath)
	}
	cfg, err := loadConfig(cfgFile, *configPath != "")
	if err != nil {
		fmt.Fprintf(os.Stderr, "teskatl : configuration : %v\n", err)
		return exitUsage
	}
	if *name != "" {
		cfg.Name = *name
	}
	if relays.set {
		cfg.Relays = relays.values
	}
	if rendezvous.set {
		cfg.Rendezvous = rendezvous.values
	}
	if listen.set {
		cfg.Listen = listen.values
	}
	maxBytes, err := parseSize(*maxSize)
	if err != nil {
		fmt.Fprintf(os.Stderr, "teskatl : --retention-size : %v\n", err)
		return exitUsage
	}
	maxJournals, err := parseSize(*maxTotal)
	if err != nil {
		fmt.Fprintf(os.Stderr, "teskatl : --retention-total : %v\n", err)
		return exitUsage
	}
	maxFile, err := parseSize(*fileMax)
	if err != nil {
		fmt.Fprintf(os.Stderr, "teskatl : --file-max-size : %v\n", err)
		return exitUsage
	}
	quota, err := parseSize(*fileQuota)
	if err != nil {
		fmt.Fprintf(os.Stderr, "teskatl : --file-quota : %v\n", err)
		return exitUsage
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(*level)); err != nil {
		fmt.Fprintf(os.Stderr, "teskatl : niveau inconnu : %s\n", *level)
		return exitUsage
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))

	st, err := store.Open(*statePath)
	if err != nil {
		if errors.Is(err, store.ErrLocked) {
			fmt.Fprintf(os.Stderr, "teskatl : un autre démon utilise déjà ce fichier d'état : %v\n", err)
			return exitRunning
		}
		return fail(err)
	}
	defer st.Close()
	if u := st.Upkeep(); u.Err != nil {
		logger.Warn("entretien du fichier d'état inachevé, repris au prochain démarrage", "err", u.Err)
	} else if u.Dropped > 0 || u.After < u.Before {
		logger.Info("journaux rangés", "before", u.Before, "after", u.After, "dropped", u.Dropped, "duration", u.Duration)
	}
	if *filesDir == "" {
		*filesDir = filepath.Join(filepath.Dir(st.Path()), "files")
	}
	fstore, err := files.Open(files.Options{Dir: *filesDir, MaxSize: maxFile, Quota: quota, TTL: *fileTTL, Logger: logger})
	if err != nil {
		return fail(fmt.Errorf("stockage des fichiers : %w", err))
	}
	reg, err := session.New(session.Options{
		Files:              fstore,
		Store:              st,
		UnavailableTimeout: *timeout,
		Version:            version,
		Retention:          session.Retention{MaxAge: *maxAge, MaxBytes: maxBytes, MaxTotal: maxJournals, EndedTTL: *endedTTL, MaxKeys: *maxKeys},
		Logger:             logger,
	})
	if err != nil {
		return fail(err)
	}
	defer reg.Close()
	// Les fichiers d'une session effacée par la rétention partent avec elle.
	stopFiles := make(chan struct{})
	defer close(stopFiles)
	go fstore.Run(10*time.Minute, func(id string) bool { _, ok := reg.Get(id); return ok }, stopFiles)
	// L'accès distant ne conditionne pas l'usage local : un échec est
	// signalé et le démon continue sur le socket (F01-10).
	var admin local.Admin
	if !*noRemote && (cfg.Remote == nil || *cfg.Remote) {
		devices, err := pairing.NewDevices(st)
		if err != nil {
			return fail(err)
		}
		node := remote.New(remote.Options{
			KeyFile:     filepath.Join(stateDir(*statePath), "identity.key"),
			Name:        cfg.Name,
			ListenAddrs: cfg.Listen,
			Relays:      cfg.Relays,
			Rendezvous:  cfg.Rendezvous,
			RelayCache:  relayCachePath(*statePath),
			MDNS:        !*noMDNS && (cfg.MDNS == nil || *cfg.MDNS),
			Registry:    reg,
			Files:       fstore,
			Devices:     devices,
			Version:     version,
			Logger:      logger.With("component", "remote"),
		})
		if err := node.Start(); err != nil {
			logger.Error("accès distant indisponible, le démon reste utilisable en local", "err", err)
		} else {
			logger.Info("accès distant démarré", "peer", node.PeerID(), "relays", len(cfg.Relays), "rendezvous", len(cfg.Rendezvous))
		}
		defer node.Close()
		admin = node
	}
	srv, err := local.Listen(local.Options{Path: *socket, Registry: reg, Files: fstore, Version: version, Logger: logger, Admin: admin, StatePath: st.Path(), ConfigPath: cfgFile})
	if err != nil {
		if errors.Is(err, local.ErrAlreadyRunning) {
			fmt.Fprintf(os.Stderr, "teskatl : %v\n", err)
			return exitRunning
		}
		return fail(err)
	}
	logger.Info("démon démarré", "socket", srv.Path(), "state", st.Path(), "files", fstore.Dir(), "version", version, "pid", os.Getpid())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve() }()
	select {
	case <-ctx.Done():
		logger.Info("arrêt demandé")
	case err := <-errc:
		if err != nil {
			logger.Error("le socket ne répond plus", "err", err)
			srv.Close()
			return exitFailure
		}
	}
	if err := srv.Close(); err != nil {
		logger.Warn("fermeture du socket", "err", err)
	}
	logger.Info("démon arrêté")
	return exitOK
}
