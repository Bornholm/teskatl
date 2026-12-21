package files

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/bornholm/teskatl/proto"
)

// Boîte de réception d'une session, relative à son répertoire de travail.
// Le répertoire .teskatl porte un .gitignore qui l'exclut du dépôt.
const (
	DotDir   = ".teskatl"
	InboxDir = "inbox"
)

// InboxPath rend le chemin de la boîte de réception, relatif au répertoire
// de travail.
func InboxPath() string { return filepath.Join(DotDir, InboxDir) }

// PlaceInInbox dépose dans la boîte de réception du répertoire de travail
// cwd le fichier vérifié f (f.Path : son contenu dans le stockage du démon).
// C'est le travail d'un adaptateur ; ce paquet l'offre à ceux qui sont
// écrits en Go.
//
// Le nom est assaini et ne remplace jamais un fichier présent : un nom pris
// reçoit un suffixe (RG-026, F14-12). La copie se fait dans un fichier
// temporaire caché, vérifiée (taille, empreinte), puis liée sous son nom :
// l'agent ne voit jamais de fichier partiel. Le chemin final est contrôlé
// sous la boîte de réception, liens résolus. Rend le chemin relatif à cwd
// et le chemin absolu.
func PlaceInInbox(cwd string, f proto.FileInfo) (rel, abs string, err error) {
	if !filepath.IsAbs(cwd) {
		return "", "", fmt.Errorf("répertoire de travail relatif : %s", cwd)
	}
	root, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", "", fmt.Errorf("répertoire de travail illisible : %w", err)
	}
	dot := filepath.Join(root, DotDir)
	if err := ensureRealDir(dot); err != nil {
		return "", "", err
	}
	// Le .gitignore n'est écrit qu'une fois : l'utilisateur peut le changer.
	if g, err := os.OpenFile(filepath.Join(dot, ".gitignore"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
		_, _ = g.WriteString("# Fichiers reçus par Teskatl : hors du dépôt.\n*\n")
		g.Close()
	}
	inbox := filepath.Join(dot, InboxDir)
	if err := ensureRealDir(inbox); err != nil {
		return "", "", err
	}

	src, err := os.Open(f.Path)
	if err != nil {
		return "", "", fmt.Errorf("fichier reçu illisible : %w", err)
	}
	defer src.Close()
	tmp, err := os.CreateTemp(dot, ".incoming-*")
	if err != nil {
		return "", "", err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), src)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", "", fmt.Errorf("copie impossible : %w", err)
	}
	if n != f.Size {
		return "", "", fmt.Errorf("copie de %d octets, %d attendus", n, f.Size)
	}
	if f.SHA256 != "" && hex.EncodeToString(h.Sum(nil)) != strings.ToLower(f.SHA256) {
		return "", "", fmt.Errorf("empreinte de la copie différente de l'empreinte annoncée")
	}

	name := SanitizeName(f.Name)
	for i := 0; i < 1000; i++ {
		candidate := numbered(name, i)
		final := filepath.Join(inbox, candidate)
		// Le nom assaini n'a pas de séparateur ; le contrôle reste, au cas
		// où l'assainissement changerait.
		if filepath.Dir(final) != inbox {
			return "", "", fmt.Errorf("nom de fichier hors de la boîte de réception : %q", candidate)
		}
		err := os.Link(tmp.Name(), final)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", "", fmt.Errorf("dépôt impossible : %w", err)
		}
		rel, _ := filepath.Rel(root, final)
		return rel, final, nil
	}
	return "", "", fmt.Errorf("trop de fichiers nommés %s dans la boîte de réception", name)
}

// ensureRealDir crée dir s'il manque, et refuse un lien symbolique ou autre
// chose qu'un répertoire : la boîte de réception ne doit pas mener ailleurs.
func ensureRealDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s n'est pas un répertoire ordinaire", dir)
	}
	return nil
}

// numbered rend le nom pour la i-ième tentative : « nom », puis
// « nom (1).ext », « nom (2).ext »...
func numbered(name string, i int) string {
	if i == 0 {
		return name
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" {
		// .bashrc : l'extension est tout le nom.
		base, ext = name, ""
	}
	return fmt.Sprintf("%s (%d)%s", base, i, ext)
}
