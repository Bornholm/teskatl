package bridge

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/bornholm/teskatl/internal/privdir"
)

// Service est l'unité systemd utilisateur du démon.
const Service = "teskatl.service"

// Starter démarre le démon de la machine quand il manque.
type Starter struct {
	// Exe est le binaire teskatl.
	Exe    string
	Socket string
	// Default indique que Socket est le socket par défaut, celui du service.
	Default bool
	// Systemd : démarrer le service au lieu d'un démon détaché.
	Systemd bool
	// Systemctl lance systemctl et rend sa sortie ; remplacé par les tests.
	Systemctl func(ctx context.Context, args ...string) (string, error)
}

func systemctl(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", args...).Output()
	return string(out), err
}

// Start démarre le démon, ou dit pourquoi elle s'en abstient.
func (s Starter) Start(ctx context.Context) (held string, err error) {
	run := s.Systemctl
	if run == nil {
		run = systemctl
	}
	// Le service n'écoute que sur le socket par défaut : pour un autre, il
	// serait injoignable.
	if s.Default {
		if s.Systemd {
			_, err := run(ctx, "--user", "start", Service)
			return "", err
		}
		if out, err := run(ctx, "--user", "show", Service, "--property=LoadState,UnitFileState,ActiveState"); err == nil {
			if held := serviceHold(out); held != "" {
				return held, nil
			}
		}
	}
	return "", s.spawn()
}

// serviceHold dit pourquoi laisser le démon à son service, "" si rien ne s'y
// oppose. Un service activé démarre avec la session de l'utilisateur : s'il
// est arrêté, quelqu'un l'a arrêté, ou il a échoué. Un démon détaché prendrait
// son socket et son état, et le service ne pourrait plus démarrer (code 4).
func serviceHold(show string) string {
	props := map[string]string{}
	for l := range strings.Lines(show) {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		props[k] = v
	}
	if props["LoadState"] != "loaded" {
		return ""
	}
	if props["ActiveState"] == "active" {
		return "service actif, mais il ne répond pas : systemctl --user restart teskatl"
	}
	if slices.Contains([]string{"activating", "deactivating", "reloading", "refreshing"}, props["ActiveState"]) {
		return "service en cours de démarrage ou d'arrêt"
	}
	if !strings.HasPrefix(props["UnitFileState"], "enabled") {
		return ""
	}
	what := "arrêté"
	if props["ActiveState"] == "failed" {
		what = "en échec"
	}
	return "service " + what + " : systemctl --user start teskatl"
}

// spawn démarre un démon détaché, qui survit à l'agent. Un shell le lance et
// s'arrête aussitôt : le démon n'est plus un descendant du pont, et l'agent
// qui arrête le pont avec ses enfants ne l'emporte pas.
func (s Starter) spawn() error {
	dir := filepath.Dir(s.Socket)
	if err := privdir.Ensure(dir); err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(dir, "daemon.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command("/bin/sh", "-c", `"$0" "$@" &`, s.Exe, "daemon", "--socket", s.Socket)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s : %w", s.Exe, err)
	}
	return nil
}
