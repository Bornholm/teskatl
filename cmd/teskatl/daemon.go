package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/session"
)

func runDaemon(args []string) int {
	fs, socket := newFlags("daemon", "")
	level := fs.String("log-level", "info", "niveau de journalisation : debug, info, warn, error")
	timeout := fs.Duration("unavailable-timeout", 0, "durée avant de terminer une session dont l'adaptateur a disparu (défaut 1h)")
	if code, stop := parse(fs, args); stop {
		return code
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(*level)); err != nil {
		fmt.Fprintf(os.Stderr, "teskatl : niveau inconnu : %s\n", *level)
		return exitUsage
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))

	reg, err := session.New(session.Options{UnavailableTimeout: *timeout, Logger: logger})
	if err != nil {
		return fail(err)
	}
	defer reg.Close()
	srv, err := local.Listen(local.Options{Path: *socket, Registry: reg, Version: version, Logger: logger})
	if err != nil {
		if errors.Is(err, local.ErrAlreadyRunning) {
			fmt.Fprintf(os.Stderr, "teskatl : %v\n", err)
			return exitFailure
		}
		return fail(err)
	}
	logger.Info("démon démarré", "socket", srv.Path(), "version", version, "pid", os.Getpid())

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
