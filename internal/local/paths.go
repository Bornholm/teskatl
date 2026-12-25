// Package local sert le socket Unix du démon : le contrat local de package
// proto, pour les adaptateurs d'agents et pour les clients de la machine.
//
// Le socket vit dans un répertoire réservé à l'utilisateur (0700), avec le
// mode 0600 ; sous Linux, le serveur vérifie en plus l'identifiant de
// l'appelant. Un verrou sur un fichier voisin garantit une seule instance du
// démon par socket.
package local

import (
	"fmt"
	"os"
	"path/filepath"
)

// EnvSocket désigne la variable d'environnement qui remplace le chemin du
// socket, pour les tests ou plusieurs démons sur une machine.
const EnvSocket = "TESKATL_SOCKET"

// DefaultSocketPath rend le chemin du socket : $TESKATL_SOCKET, sinon
// $XDG_RUNTIME_DIR/teskatl/daemon.sock, sinon un répertoire temporaire
// propre à l'utilisateur.
func DefaultSocketPath() string {
	if p := os.Getenv(EnvSocket); p != "" {
		return p
	}
	return UserSocketPath()
}

// UserSocketPath rend le chemin du socket sans tenir compte de
// $TESKATL_SOCKET : celui où écoute le service systemd de l'utilisateur.
func UserSocketPath() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "teskatl", "daemon.sock")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("teskatl-%d", os.Getuid()), "daemon.sock")
}

// LockPath rend le chemin du verrou associé à un socket.
func LockPath(socket string) string {
	return filepath.Join(filepath.Dir(socket), filepath.Base(socket)+".lock")
}
