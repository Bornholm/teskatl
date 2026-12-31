package pi

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/proto"
)

// TestShell lance une commande de shell dans une vraie session Pi. Aucun
// modèle n'est appelé : Pi tourne dans un répertoire neuf, sans compte. Elle
// ne tourne qu'avec TESKATL_PI_SHELL=1.
func TestShell(t *testing.T) {
	if os.Getenv("TESKATL_PI_SHELL") != "1" {
		t.Skip("TESKATL_PI_SHELL=1 pour lancer Pi")
	}
	ext, err := filepath.Abs("index.ts")
	if err != nil {
		t.Fatal(err)
	}
	env, work, home := conformance.NewEnv(t), t.TempDir(), t.TempDir()
	screen := filepath.Join(home, "ecran")
	cmd := exec.Command("script", "-q", "-f", "-c", "stty cols 120 rows 40; exec pi -ne -nc -e "+ext, screen)
	cmd.Dir = work
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TERM=xterm-256color", "LANG=C.UTF-8", "HOME=" + home, "PI_CODING_AGENT_DIR=" + home, "PI_OFFLINE=1",
		"TESKATL_SOCKET=" + env.Socket, "TESKATL_NO_SPAWN=1"}
	in, keep, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = in
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		keep.Close()
		in.Close()
	}()

	var id string
	for end := time.Now().Add(20 * time.Second); id == ""; time.Sleep(50 * time.Millisecond) {
		if l := env.Registry.List(); len(l) > 0 {
			id = l[0].ID
		} else if time.Now().After(end) {
			b, _ := os.ReadFile(screen)
			t.Fatalf("aucune session : %s", b)
		}
	}
	client := env.Dial(t)
	sub, err := client.Subscribe(context.Background(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	acks, err := client.Prompt(proto.Prompt{CommandID: "s1", SessionID: id, Content: proto.TextContent("!pwd; echo $((40 + 2)); exit 3")})
	if err != nil {
		t.Fatal(err)
	}
	for a := range acks {
		if a.Status == proto.AckRejected {
			t.Fatalf("accusé %+v", a)
		}
	}
	var out, status string
	for done := false; !done; {
		select {
		case r := <-sub.Records():
			switch r.Event.Kind {
			case proto.EventToolCallEnded:
				out, status = r.Event.ToolCall.Output, r.Event.ToolCall.Status
			case proto.EventTurnEnded:
				done = true
			}
		case <-time.After(20 * time.Second):
			t.Fatal("la commande ne finit pas")
		}
	}
	if status != proto.ToolFailed || !strings.Contains(out, work) || !strings.HasSuffix(out, "42\n[code de sortie 3]") {
		t.Errorf("%s : %q", status, out)
	}
	// La personne au terminal voit la commande.
	time.Sleep(500 * time.Millisecond)
	if b, _ := os.ReadFile(screen); !strings.Contains(string(b), "code de sortie 3") {
		t.Errorf("écran : %s", b)
	}
}
