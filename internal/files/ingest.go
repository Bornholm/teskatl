package files

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/bornholm/teskatl/proto"
)

// maxName borne la longueur d'un nom de fichier, en octets.
const maxName = 200

// fallbackName remplace un nom vide ou fait de points.
const fallbackName = "fichier"

// SanitizeName rend un nom de fichier sûr à partir d'un nom fourni par un
// émetteur : le nom de base seul (après le dernier séparateur, « / » ou
// « \ »), sans caractère nul, de contrôle ou invalide, ni nom fait
// seulement de points (« . », « .. »), borné en longueur avec son
// extension. Le résultat ne contient jamais de séparateur.
func SanitizeName(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, r := range name {
		if r == utf8.RuneError || r == 0 || unicode.IsControl(r) || r == '/' {
			continue
		}
		b.WriteRune(r)
	}
	name = strings.TrimSpace(b.String())
	if strings.Trim(name, ".") == "" {
		return fallbackName
	}
	if len(name) > maxName {
		ext := filepath.Ext(name)
		if len(ext) > 16 {
			ext = ""
		}
		base := strings.TrimSuffix(name, ext)
		cut := maxName - len(ext)
		for cut > 0 && !utf8.RuneStart(base[cut]) {
			cut--
		}
		name = base[:cut] + ext
	}
	return name
}

// Ingest copie dans le stockage un fichier offert par l'agent de la
// session, pour les clients (sens to_client). path doit désigner un fichier
// ordinaire, par un chemin sans lien symbolique (l'adaptateur le contrôle
// liens résolus). Sous Linux avec openat2 (noyau 5.6 et plus, appel non
// filtré), un lien à n'importe quel niveau est refusé ; ailleurs, seul un
// lien en dernière position l'est, et un répertoire parent remplacé par un
// lien après le contrôle de l'adaptateur reste suivi. f donne le nom
// présenté, la légende, le type, et la taille et l'empreinte calculées par
// l'adaptateur au contrôle : un fichier modifié depuis est refusé. Le
// fichier n'est disponible qu'une fois copié et vérifié.
func (s *Store) Ingest(sessionID, path string, f proto.FileInfo) (proto.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return proto.FileInfo{}, errorf(proto.CodeBadRequest, "chemin relatif : %s", path)
	}
	var want string
	if f.SHA256 != "" {
		d, err := checkDigest(f.SHA256)
		if err != nil {
			return proto.FileInfo{}, err
		}
		want = d
	}
	src, err := openNoLinks(path)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return proto.FileInfo{}, errorf(proto.CodeNotRegularFile, "%s est un lien symbolique", path)
		}
		return proto.FileInfo{}, errorf(proto.CodeUnknownFile, "fichier illisible : %v", err)
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return proto.FileInfo{}, errorf(proto.CodeUnknownFile, "fichier illisible : %v", err)
	}
	if !st.Mode().IsRegular() {
		return proto.FileInfo{}, errorf(proto.CodeNotRegularFile, "%s n'est pas un fichier ordinaire", path)
	}
	size := st.Size()
	if f.Size > 0 && f.Size != size {
		return proto.FileInfo{}, errorf(proto.CodeSizeMismatch, "le fichier fait %d octets, %d annoncés : il a changé depuis le contrôle", size, f.Size)
	}
	name := f.Name
	if name == "" {
		name = filepath.Base(path)
	}
	name = SanitizeName(name)

	s.mu.Lock()
	if err := s.admit(size); err != nil {
		s.mu.Unlock()
		return proto.FileInfo{}, err
	}
	now := s.opts.Now().UTC()
	info := proto.FileInfo{
		ID: s.uniqueID(), Name: name, Size: size, MimeType: MimeType(f.MimeType, name),
		Direction: proto.DirectionToClient, State: proto.FileInProgress, Caption: strings.TrimSpace(f.Caption),
		SessionID: sessionID, CreatedAt: &now,
	}
	e := &entry{info: info, touched: now}
	e.io.Lock()
	defer e.io.Unlock()
	// Le fichier réserve sa place pendant la copie.
	s.files[info.ID] = e
	s.mu.Unlock()

	fail := func(code, format string, args ...any) (proto.FileInfo, error) {
		// e.io est déjà tenu ici.
		s.mu.Lock()
		s.removeLocked(info.ID)
		s.mu.Unlock()
		return proto.FileInfo{}, errorf(code, format, args...)
	}
	dst, err := os.OpenFile(s.partPath(info.ID), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fail(proto.CodeInternal, "copie impossible : %v", err)
	}
	h := sha256.New()
	// Une lecture au-delà de la taille contrôlée trahit un fichier qui
	// grandit : il est refusé.
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, size+1))
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fail(proto.CodeInternal, "copie impossible : %v", err)
	}
	if n != size {
		return fail(proto.CodeSizeMismatch, "le fichier a changé pendant la copie (%d octets lus, %d attendus)", n, size)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if want != "" && got != want {
		return fail(proto.CodeChecksumMismatch, "empreinte du fichier différente de celle du contrôle : il a changé depuis")
	}
	if err := os.Rename(s.partPath(info.ID), s.dataPath(info.ID)); err != nil {
		return fail(proto.CodeInternal, "copie impossible : %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e.info.SHA256, e.info.State, e.info.Received = got, proto.FileVerified, 0
	s.save(e.info)
	return e.info, nil
}
