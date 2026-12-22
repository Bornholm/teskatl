package testadapter_test

import (
	"context"
	"path/filepath"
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

// scripted règle les scénarios d'approbation et d'interruption pour l'agent
// scénarisé.
func scripted(o conformance.Options) conformance.Options {
	o.ApprovalPrompt = "approve ceci"
	o.ExpiryPrompt = "approve expire"
	o.QuestionPrompt = "ask"
	o.LocalPrompt = "local-prompt"
	o.CancelPrompt = "slow, très lentement"
	o.Repeat = 20
	o.ReadPrompt = "read le fichier joint"
	o.OfferPrompt = "offer %s"
	return o
}

func TestConformance(t *testing.T) {
	conformance.Run(t, launcher(testadapter.Config{Cwd: t.TempDir()}), scripted(conformance.Options{Timeout: 5 * time.Second, Prompt: "dis bonjour avec un tool"}))
}

// Les demandes venues du mécanisme de l'agent suivent le même chemin.
func TestConformanceAgentApprovals(t *testing.T) {
	o := scripted(conformance.Options{Timeout: 5 * time.Second})
	o.ApprovalPrompt = "agent-approval"
	o.ExpiryPrompt = "agent-approval expire"
	conformance.Run(t, launcher(testadapter.Config{Cwd: t.TempDir()}), o)
}

// Avec une conversation gardée, l'agent fermé puis relancé transmet
// l'historique à sa nouvelle session.
func TestConformanceHistory(t *testing.T) {
	cfg := testadapter.Config{Cwd: t.TempDir(), AgentSessionID: "conv-1", ByeOnStop: true, Transcript: filepath.Join(t.TempDir(), "conv.jsonl")}
	conformance.Run(t, launcher(cfg), conformance.Options{Timeout: 5 * time.Second, Prompt: "dis bonjour avec un tool", Relaunch: launcher(cfg)})
}

// Un adaptateur qui disparaît puis revient (rechargement) retrouve sa
// session ; l'historique qu'il renvoie n'y est pas dupliqué.
func TestConformanceReattachHistory(t *testing.T) {
	cfg := testadapter.Config{Cwd: t.TempDir(), AgentSessionID: "conv-2", Transcript: filepath.Join(t.TempDir(), "conv.jsonl")}
	conformance.Run(t, launcher(cfg), conformance.Options{Timeout: 5 * time.Second, Prompt: "dis bonjour avec un tool", Relaunch: launcher(cfg)})
}

// Une session qui déclare peu de capacités passe la même suite : les
// commandes qui visent une capacité absente sont rejetées.
func TestConformanceMinimalCapabilities(t *testing.T) {
	conformance.Run(t, launcher(testadapter.Config{Cwd: t.TempDir(), Capabilities: []string{}}), conformance.Options{Timeout: 5 * time.Second})
}

// Un agent d'un autre nom passe la même suite : rien ne dépend de l'agent.
func TestConformanceOtherAgent(t *testing.T) {
	cfg := testadapter.Config{Cwd: t.TempDir(), Agent: proto.Agent{Name: "another-agent", Version: "9"}}
	conformance.Run(t, launcher(cfg), conformance.Options{Timeout: 5 * time.Second})
}
