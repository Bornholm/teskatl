package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

// runTestAdapter joue une session scénarisée, sans agent réel. Commande
// cachée, pour les essais du démon et des clients.
func runTestAdapter(args []string) int {
	fs, socket := newFlags("testadapter", "")
	agent := fs.String("agent", testadapter.Name, "nom de l'agent annoncé")
	agentSession := fs.String("agent-session", "", "identifiant de session propre à l'agent (défaut : aléatoire)")
	caps := fs.String("capabilities", "streaming,steer,follow_up,tool_details,session_links", "capacités déclarées, séparées par des virgules")
	step := fs.Duration("step", 50*time.Millisecond, "délai entre deux fragments")
	if code, stop := parse(fs, args); stop {
		return code
	}
	cwd, _ := os.Getwd()
	cfg := testadapter.Config{
		Socket:         *socket,
		Agent:          proto.Agent{Name: *agent, Version: version},
		Capabilities:   splitList(*caps),
		Cwd:            cwd,
		AgentSessionID: *agentSession,
		Step:           *step,
		Logger:         slog.New(slog.NewTextHandler(os.Stderr, nil)),
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := testadapter.Serve(ctx, cfg, func(a *testadapter.Adapter) {
		fmt.Fprintf(os.Stderr, "session %s (rattachée : %v)\n", a.SessionID, a.Resumed)
	})
	if err != nil && ctx.Err() == nil {
		return fail(err)
	}
	return exitOK
}

func splitList(s string) []string {
	out := []string{}
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}
