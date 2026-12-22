package pi

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
)

// TestPiConformance passe la suite de conformance contre une vraie session
// Pi interactive, dans un pseudo-terminal. Elle consomme le compte du
// fournisseur de modèle : elle ne tourne qu'avec TESKATL_PI_CONFORMANCE=1.
func TestPiConformance(t *testing.T) {
	if os.Getenv("TESKATL_PI_CONFORMANCE") != "1" {
		t.Skip("TESKATL_PI_CONFORMANCE=1 pour lancer Pi")
	}
	if _, err := exec.LookPath("pi"); err != nil {
		t.Skip("pi introuvable")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script introuvable")
	}
	ext, err := filepath.Abs("index.ts")
	if err != nil {
		t.Fatal(err)
	}
	// Les sessions de Pi vivent dans un répertoire temporaire : la relance
	// reprend la conversation par --continue, sans toucher ~/.pi.
	sessions := t.TempDir()
	start := func(extra string) conformance.Launcher {
		return func(t testing.TB, socket string) func() {
			work := t.TempDir()
			cmd := exec.Command("script", "-q", "-f", "-c",
				"stty cols 120 rows 40; exec pi -ne -nc --tools bash,read,send_to_phone --session-dir "+sessions+" "+extra+" -e "+ext, filepath.Join(work, "tui.log"))
			cmd.Dir = sessions
			// Politique « toujours » : chaque appel de bash attend une
			// décision, qui expire au bout de 25 s sans réponse.
			cmd.Env = append(os.Environ(), "TESKATL_SOCKET="+socket, "TESKATL_NO_SPAWN=1",
				"TESKATL_APPROVALS=always", "TESKATL_APPROVAL_TIMEOUT=25", "TESKATL_PI_LOG="+filepath.Join(work, "extension.log"))
			// L'entrée reste ouverte : Pi attend au clavier.
			in, keep, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stdin = in
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			return func() {
				// SIGTERM au groupe : Pi ferme sa session proprement.
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
				done := make(chan struct{})
				go func() { cmd.Wait(); close(done) }()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
					<-done
				}
				keep.Close()
				in.Close()
			}
		}
	}
	launch := start("")
	approval := "Utilise l'outil bash pour lancer exactement : echo teskatl. Ensuite réponds seulement : fait."
	conformance.Run(t, launch, conformance.Options{
		Timeout:        90 * time.Second,
		Prompt:         "Réponds seulement : bonjour",
		Relaunch:       start("--continue"),
		ApprovalPrompt: approval,
		ExpiryPrompt:   approval,
		CancelPrompt:   "Écris les nombres de 1 à 400 en toutes lettres, un par ligne, sans rien d'autre.",
		ReadPrompt:     "Lis le fichier joint avec l'outil read, puis recopie exactement son contenu, sans rien d'autre.",
		OfferPrompt:    "Envoie-moi le fichier %s avec l'outil send_to_phone, puis réponds seulement : envoyé.",
	})
}
