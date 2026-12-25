package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/bornholm/teskatl/internal/bridge"
	"github.com/bornholm/teskatl/internal/local"
)

// envBridgeLog nomme le fichier de journal du pont.
const envBridgeLog = "TESKATL_BRIDGE_LOG"

// runBridge relie un adaptateur au démon par l'entrée et la sortie standard.
// Un adaptateur la lance ; elle n'a pas d'usage au clavier.
func runBridge(args []string) int {
	fs, socket := newFlags("bridge", "")
	noStart := fs.Bool("no-start", os.Getenv("TESKATL_NO_SPAWN") == "1", "ne jamais démarrer le démon ($TESKATL_NO_SPAWN=1)")
	logPath := fs.String("log", os.Getenv(envBridgeLog), "fichier de journal ($"+envBridgeLog+")")
	if code, stop := parse(fs, args); stop {
		return code
	}
	var out io.Writer = io.Discard
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return fail(err)
		}
		defer f.Close()
		out = f
	}
	o := bridge.Options{
		Socket: *socket,
		In:     os.Stdin,
		Out:    os.Stdout,
		Logger: slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug})).With("pid", os.Getpid()),
	}
	if !*noStart {
		exe, err := os.Executable()
		if err != nil {
			return fail(fmt.Errorf("binaire introuvable : %w", err))
		}
		o.Start = bridge.Starter{
			Exe:     exe,
			Socket:  *socket,
			Default: *socket == local.UserSocketPath(),
			Systemd: os.Getenv("TESKATL_SPAWN") == "systemd",
		}.Start
	}
	// SIGINT vise l'agent, qui partage le terminal : sa fin ferme l'entrée.
	signal.Ignore(os.Interrupt)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := bridge.Run(ctx, o); err != nil && !errors.Is(err, context.Canceled) {
		return fail(err)
	}
	return exitOK
}
