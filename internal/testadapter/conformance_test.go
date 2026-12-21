package testadapter_test

import (
	"context"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

func launcher(cfg testadapter.Config) conformance.Launcher {
	return func(t testing.TB, socket string) func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		cfg.Socket = socket
		go func() {
			defer close(done)
			testadapter.Serve(ctx, cfg, nil)
		}()
		return func() {
			cancel()
			<-done
		}
	}
}

func TestConformance(t *testing.T) {
	conformance.Run(t, launcher(testadapter.Config{Cwd: "/tmp/projet"}), conformance.Options{Timeout: 5 * time.Second, Prompt: "dis bonjour avec un tool"})
}

// Une session qui déclare peu de capacités passe la même suite : les
// commandes qui visent une capacité absente sont rejetées.
func TestConformanceMinimalCapabilities(t *testing.T) {
	conformance.Run(t, launcher(testadapter.Config{Cwd: "/tmp/projet", Capabilities: []string{}}), conformance.Options{Timeout: 5 * time.Second})
}

// Un agent d'un autre nom passe la même suite : rien ne dépend de l'agent.
func TestConformanceOtherAgent(t *testing.T) {
	cfg := testadapter.Config{Cwd: "/srv/x", Agent: proto.Agent{Name: "another-agent", Version: "9"}}
	conformance.Run(t, launcher(cfg), conformance.Options{Timeout: 5 * time.Second})
}
