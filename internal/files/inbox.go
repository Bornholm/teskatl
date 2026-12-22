package files

import (
	"crypto/rand"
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
// l'agent ne voit jamais de fichier partiel. Toutes les opérations passent
// par des descripteurs ouverts sur .teskatl (os.Root) : un répertoire
// remplacé par un lien pendant le dépôt ne le mène pas hors de .teskatl.
// Rend le chemin relatif à cwd et le chemin absolu.
func PlaceInInbox(cwd string, f proto.FileInfo) (rel, abs string, err error) {
	if !filepath.IsAbs(cwd) {
		return "", "", fmt.Errorf("répertoire de travail relatif : %s", cwd)
	}
	root, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", "", fmt.Errorf("répertoire de travail illisible : %w", err)
	}
	top, err := os.OpenRoot(root)
	if err != nil {
		return "", "", fmt.Errorf("répertoire de travail illisible : %w", err)
	}
	defer top.Close()
	dot, err := openRealDir(top, DotDir)
	if err != nil {
		return "", "", err
	}
	defer dot.Close()
	// Le .gitignore n'est écrit qu'une fois : l'utilisateur peut le changer.
	if g, err := dot.OpenFile(".gitignore", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
		_, _ = g.WriteString("# Fichiers reçus par Teskatl : hors du dépôt.\n*\n")
		g.Close()
	}
	inbox, err := openRealDir(dot, InboxDir)
	if err != nil {
		return "", "", err
	}
	defer inbox.Close()

	src, err := os.Open(f.Path)
	if err != nil {
		return "", "", fmt.Errorf("fichier reçu illisible : %w", err)
	}
	defer src.Close()
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	tmpName := ".incoming-" + hex.EncodeToString(rnd[:])
	tmp, err := dot.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", "", err
	}
	defer dot.Remove(tmpName)
	copied, err := tmp.Stat()
	if err != nil {
		tmp.Close()
		return "", "", err
	}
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
		// Le nom assaini n'a pas de séparateur ; le contrôle reste, au cas
		// où l'assainissement changerait.
		if filepath.Base(candidate) != candidate || candidate == "." || candidate == ".." {
			return "", "", fmt.Errorf("nom de fichier hors de la boîte de réception : %q", candidate)
		}
		if beforeLink != nil {
			beforeLink()
		}
		// La boîte de réception est contrôlée de nouveau, sans lien : un
		// lien qui reste dans .teskatl y serait suivi par os.Root.
		if err := isRealDir(dot, InboxDir); err != nil {
			return "", "", err
		}
		if afterCheck != nil {
			afterCheck()
		}
		err := dot.Link(tmpName, filepath.Join(InboxDir, candidate))
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", "", fmt.Errorf("dépôt impossible : %w", err)
		}
		// Le fichier déposé doit être la copie, dans la boîte de réception
		// contrôlée (lue par son descripteur) : sinon la boîte a changé
		// entre son contrôle et le lien, et la copie est retirée.
		if got, err := inbox.Lstat(candidate); err != nil || !os.SameFile(got, copied) {
			if at, err := dot.Lstat(filepath.Join(InboxDir, candidate)); err == nil && os.SameFile(at, copied) {
				_ = dot.Remove(filepath.Join(InboxDir, candidate))
			}
			return "", "", fmt.Errorf("boîte de réception changée pendant le dépôt")
		}
		rel = filepath.Join(DotDir, InboxDir, candidate)
		return rel, filepath.Join(root, rel), nil
	}
	return "", "", fmt.Errorf("trop de fichiers nommés %s dans la boîte de réception", name)
}

// openRealDir crée name sous parent s'il manque, refuse un lien symbolique
// ou autre chose qu'un répertoire, et l'ouvre : le descripteur rendu est
// celui du répertoire contrôlé, même s'il est remplacé ensuite.
func openRealDir(parent *os.Root, name string) (*os.Root, error) {
	if err := parent.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	fi, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return nil, fmt.Errorf("%s n'est pas un répertoire ordinaire", name)
	}
	r, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if st, err := r.Stat("."); err != nil || !os.SameFile(fi, st) {
		r.Close()
		return nil, fmt.Errorf("%s a changé pendant son ouverture", name)
	}
	return r, nil
}

func isRealDir(parent *os.Root, name string) error {
	fi, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s n'est pas un répertoire ordinaire", name)
	}
	return nil
}

// Points d'arrêt des tests, juste avant le dépôt et entre le dernier
// contrôle de la boîte de réception et le dépôt.
var beforeLink, afterCheck func()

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
