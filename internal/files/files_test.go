package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func open(t *testing.T, opts Options) *Store {
	t.Helper()
	if opts.Dir == "" {
		opts.Dir = filepath.Join(t.TempDir(), "files")
	}
	s, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestSanitizeName(t *testing.T) {
	for in, want := range map[string]string{
		"rapport.md":              "rapport.md",
		"../../etc/passwd":        "passwd",
		`..\..\Windows\win.ini`:   "win.ini",
		"/abs/path/x.txt":         "x.txt",
		"..":                      fallbackName,
		".":                       fallbackName,
		"...":                     fallbackName,
		"":                        fallbackName,
		"dir/":                    fallbackName,
		"a\x00b.txt":              "ab.txt",
		"ligne\nnouvelle\r.txt":   "lignenouvelle.txt",
		"  espace .txt ":          "espace .txt",
		".bashrc":                 ".bashrc",
		"capture d'écran (1).png": "capture d'écran (1).png",
		"x\xff\xfey.bin":          "xy.bin",
	} {
		if got := SanitizeName(in); got != want {
			t.Errorf("SanitizeName(%q) = %q, attendu %q", in, got, want)
		}
	}
	long := strings.Repeat("é", 300) + ".tar.gz"
	got := SanitizeName(long)
	if len(got) > maxName || !strings.HasSuffix(got, ".gz") || !strings.HasPrefix(got, "é") {
		t.Errorf("nom long mal borné : %d octets, %q", len(got), got[len(got)-10:])
	}
	for _, in := range []string{"../a", "a/../../b", "..\x00/..", "x/y/z"} {
		if g := SanitizeName(in); strings.ContainsAny(g, "/\\\x00") || g == ".." || g == "." {
			t.Errorf("nom dangereux : %q → %q", in, g)
		}
	}
}

func TestUploadVerified(t *testing.T) {
	s := open(t, Options{})
	content := bytes.Repeat([]byte("teskatl "), 1000)
	info, err := s.Create("s1", proto.FileInfo{Name: "../../notes.txt", Size: int64(len(content)), SHA256: sum(content)})
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "notes.txt" || info.State != proto.FileAnnounced || info.Direction != proto.DirectionToAgent || info.MimeType != "text/plain" {
		t.Fatalf("annonce : %+v", info)
	}
	if _, err := s.Attachment("s1", info.ID); code(err) != proto.CodeFileUnavailable {
		t.Fatalf("fichier non vérifié remis : %v", err)
	}
	got, err := Send(context.Background(), s, info, bytes.NewReader(content), 3000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != proto.FileVerified || got.Received != int64(len(content)) {
		t.Fatalf("état final : %+v", got)
	}
	att, err := s.Attachment("s1", info.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(att.Path)
	if err != nil || !bytes.Equal(b, content) {
		t.Fatalf("contenu remis différent : %v", err)
	}
	if _, err := s.Attachment("s2", info.ID); code(err) != proto.CodeFileUnavailable {
		t.Fatalf("fichier remis à une autre session : %v", err)
	}
	// Seul le démon lit son stockage.
	fi, _ := os.Stat(att.Path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("droits du fichier : %v", fi.Mode().Perm())
	}
	di, _ := os.Stat(s.Dir())
	if di.Mode().Perm() != 0o700 {
		t.Errorf("droits du répertoire : %v", di.Mode().Perm())
	}
	var out bytes.Buffer
	if err := Fetch(context.Background(), s, got, &out, 777); err != nil || !bytes.Equal(out.Bytes(), content) {
		t.Fatalf("relecture : %v", err)
	}
}

func TestEmptyFile(t *testing.T) {
	s := open(t, Options{})
	info, err := s.Create("s1", proto.FileInfo{Name: "vide", Size: 0, SHA256: sum(nil)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Send(context.Background(), s, info, bytes.NewReader(nil), 0, nil)
	if err != nil || got.State != proto.FileVerified {
		t.Fatalf("fichier vide : %+v %v", got, err)
	}
}

func TestChecksumMismatch(t *testing.T) {
	s := open(t, Options{})
	content := []byte("contenu réel")
	info, err := s.Create("s1", proto.FileInfo{Name: "a.txt", Size: int64(len(content)), SHA256: sum([]byte("autre contenu"))})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Send(context.Background(), s, info, bytes.NewReader(content), 0, nil)
	if code(err) != proto.CodeChecksumMismatch || got.State != proto.FileFailed {
		t.Fatalf("empreinte fausse acceptée : %+v %v", got, err)
	}
	if _, err := os.Stat(s.partPath(info.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Error("contenu refusé conservé")
	}
	if _, err := os.Stat(s.dataPath(info.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Error("contenu refusé disponible")
	}
	if _, err := s.Attachment("s1", info.ID); code(err) != proto.CodeFileUnavailable {
		t.Fatalf("fichier échoué remis : %v", err)
	}
	if _, _, err := s.WriteAt(info.ID, 0, content); code(err) != proto.CodeFileUnavailable {
		t.Fatalf("écriture après échec : %v", err)
	}
}

func TestRefusals(t *testing.T) {
	s := open(t, Options{MaxSize: 100, Quota: 150})
	digest := sum([]byte("x"))
	if _, err := s.Create("s1", proto.FileInfo{Name: "gros", Size: 101, SHA256: digest}); code(err) != proto.CodeFileTooLarge {
		t.Fatalf("taille dépassée : %v", err)
	}
	if _, err := s.Create("s1", proto.FileInfo{Name: "x", Size: 1, SHA256: "pas une empreinte"}); code(err) != proto.CodeBadRequest {
		t.Fatalf("empreinte mal formée : %v", err)
	}
	if _, err := s.Create("s1", proto.FileInfo{Name: "x", Size: 1, SHA256: digest, Direction: "ailleurs"}); code(err) != proto.CodeBadRequest {
		t.Fatalf("sens inconnu : %v", err)
	}
	if _, err := s.Create("s1", proto.FileInfo{Name: "a", Size: 100, SHA256: digest}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("s1", proto.FileInfo{Name: "b", Size: 60, SHA256: digest}); code(err) != proto.CodeQuotaExceeded {
		t.Fatalf("quota dépassé : %v", err)
	}
	s2 := open(t, Options{FreeSpace: func(string) (int64, error) { return 10, nil }})
	if _, err := s2.Create("s1", proto.FileInfo{Name: "a", Size: 11, SHA256: digest}); code(err) != proto.CodeNoSpace {
		t.Fatalf("espace disque : %v", err)
	}
}

func TestWriteRules(t *testing.T) {
	s := open(t, Options{})
	content := []byte("0123456789")
	info, _ := s.Create("s1", proto.FileInfo{Name: "a", Size: 10, SHA256: sum(content)})
	if _, _, err := s.WriteAt(info.ID, 3, content[3:5]); code(err) != proto.CodeBadOffset {
		t.Fatalf("trou accepté : %v", err)
	}
	if _, _, err := s.WriteAt(info.ID, 0, append(content, 'x')); code(err) != proto.CodeSizeMismatch {
		t.Fatalf("dépassement accepté : %v", err)
	}
	if _, _, err := s.WriteAt("f-inconnu", 0, nil); code(err) != proto.CodeUnknownFile {
		t.Fatalf("fichier inconnu : %v", err)
	}
	st, _, err := s.WriteAt(info.ID, 0, content[:6])
	if err != nil || st.Received != 6 || st.State != proto.FileInProgress {
		t.Fatalf("premier morceau : %+v %v", st, err)
	}
	// Un morceau renvoyé, qui chevauche le reçu, est réécrit.
	st, _, err = s.WriteAt(info.ID, 4, content[4:8])
	if err != nil || st.Received != 8 {
		t.Fatalf("morceau renvoyé : %+v %v", st, err)
	}
	st, verified, err := s.WriteAt(info.ID, 8, content[8:])
	if err != nil || !verified || st.State != proto.FileVerified {
		t.Fatalf("dernier morceau : %+v %v", st, err)
	}
	// Le dernier morceau renvoyé ne change rien.
	st, verified, err = s.WriteAt(info.ID, 8, content[8:])
	if err != nil || verified || st.State != proto.FileVerified {
		t.Fatalf("dernier morceau renvoyé : %+v %v", st, err)
	}
	if _, _, err := s.ReadAt(info.ID, 11, 4); code(err) != proto.CodeBadOffset {
		t.Fatalf("lecture hors du fichier : %v", err)
	}
}

// Un envoi coupé reprend au point de reprise, y compris après un
// redémarrage du démon.
func TestResumeAfterReopen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "files")
	s := open(t, Options{Dir: dir})
	content := bytes.Repeat([]byte("abcdefgh"), 4096)
	info, _ := s.Create("s1", proto.FileInfo{Name: "gros.bin", Size: int64(len(content)), SHA256: sum(content)})
	if _, _, err := s.WriteAt(info.ID, 0, content[:10000]); err != nil {
		t.Fatal(err)
	}
	s2 := open(t, Options{Dir: dir})
	got, err := s2.Get(info.ID)
	if err != nil || got.Received != 10000 || got.State != proto.FileInProgress || got.Name != "gros.bin" {
		t.Fatalf("reprise : %+v %v", got, err)
	}
	got, err = Send(context.Background(), s2, got, bytes.NewReader(content), 4096, nil)
	if err != nil || got.State != proto.FileVerified {
		t.Fatalf("fin de l'envoi : %+v %v", got, err)
	}
	s3 := open(t, Options{Dir: dir})
	if got, err := s3.Get(info.ID); err != nil || got.State != proto.FileVerified {
		t.Fatalf("fichier vérifié perdu au redémarrage : %+v %v", got, err)
	}
}

func TestIngest(t *testing.T) {
	s := open(t, Options{MaxSize: 1000})
	work := t.TempDir()
	path := filepath.Join(work, "rapport.md")
	content := []byte("# Rapport\n")
	os.WriteFile(path, content, 0o644)
	info, err := s.Ingest("s1", path, proto.FileInfo{Caption: " le rapport ", Size: int64(len(content)), SHA256: sum(content)})
	if err != nil {
		t.Fatal(err)
	}
	if info.State != proto.FileVerified || info.Name != "rapport.md" || info.Direction != proto.DirectionToClient ||
		info.SHA256 != sum(content) || info.Caption != "le rapport" || info.MimeType != "text/markdown" {
		t.Fatalf("offre : %+v", info)
	}
	data, eof, err := s.ReadAt(info.ID, 0, 100)
	if err != nil || !eof || !bytes.Equal(data, content) {
		t.Fatalf("lecture : %q %v %v", data, eof, err)
	}
	if _, err := s.Attachment("s1", info.ID); code(err) != proto.CodeFileUnavailable {
		t.Fatalf("fichier offert remis à l'agent : %v", err)
	}

	link := filepath.Join(work, "lien")
	os.Symlink(path, link)
	if _, err := s.Ingest("s1", link, proto.FileInfo{}); code(err) != proto.CodeNotRegularFile {
		t.Fatalf("lien symbolique accepté : %v", err)
	}
	if _, err := s.Ingest("s1", work, proto.FileInfo{}); code(err) != proto.CodeNotRegularFile {
		t.Fatalf("répertoire accepté : %v", err)
	}
	if _, err := s.Ingest("s1", path, proto.FileInfo{Size: 3}); code(err) != proto.CodeSizeMismatch {
		t.Fatalf("taille changée acceptée : %v", err)
	}
	if _, err := s.Ingest("s1", path, proto.FileInfo{SHA256: sum([]byte("autre"))}); code(err) != proto.CodeChecksumMismatch {
		t.Fatalf("contenu changé accepté : %v", err)
	}
	big := filepath.Join(work, "gros")
	os.WriteFile(big, make([]byte, 1001), 0o644)
	if _, err := s.Ingest("s1", big, proto.FileInfo{}); code(err) != proto.CodeFileTooLarge {
		t.Fatalf("fichier trop gros accepté : %v", err)
	}
	if _, err := s.Ingest("s1", "relatif.txt", proto.FileInfo{}); code(err) != proto.CodeBadRequest {
		t.Fatalf("chemin relatif accepté : %v", err)
	}
	if n := len(s.List("s1")); n != 1 {
		t.Fatalf("%d fichiers gardés, les refus ne laissent rien", n)
	}
}

func TestCleanup(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	s := open(t, Options{Now: clock, TTL: time.Hour, PartialTTL: 10 * time.Minute})
	content := []byte("x")
	done, _ := s.Create("s1", proto.FileInfo{Name: "a", Size: 1, SHA256: sum(content)})
	s.WriteAt(done.ID, 0, content)
	partial, _ := s.Create("s1", proto.FileInfo{Name: "b", Size: 1, SHA256: sum(content)})
	other, _ := s.Create("s2", proto.FileInfo{Name: "c", Size: 1, SHA256: sum(content)})
	alive := func(id string) bool { return id == "s1" }

	now = now.Add(5 * time.Minute)
	s.Cleanup(alive)
	if _, err := s.Get(other.ID); code(err) != proto.CodeUnknownFile {
		t.Fatal("fichier d'une session disparue gardé")
	}
	if _, err := s.Get(partial.ID); err != nil {
		t.Fatal("envoi récent abandonné")
	}
	now = now.Add(10 * time.Minute)
	s.Cleanup(alive)
	if _, err := s.Get(partial.ID); code(err) != proto.CodeUnknownFile {
		t.Fatal("envoi abandonné gardé")
	}
	if got, _ := s.Get(done.ID); got.State != proto.FileVerified {
		t.Fatalf("fichier vérifié expiré trop tôt : %s", got.State)
	}
	now = now.Add(time.Hour)
	s.Cleanup(alive)
	if got, _ := s.Get(done.ID); got.State != proto.FileExpired {
		t.Fatalf("fichier vérifié non expiré : %s", got.State)
	}
	if _, _, err := s.ReadAt(done.ID, 0, 1); code(err) != proto.CodeFileUnavailable {
		t.Fatalf("fichier expiré lisible : %v", err)
	}
	if s.Usage() != 0 {
		t.Fatalf("place encore réservée : %d", s.Usage())
	}
	now = now.Add(2 * time.Hour)
	s.Cleanup(alive)
	if _, err := s.Get(done.ID); code(err) != proto.CodeUnknownFile {
		t.Fatal("expiration jamais oubliée")
	}
	entries, _ := os.ReadDir(s.Dir())
	if len(entries) != 0 {
		t.Fatalf("restes dans le stockage : %v", entries)
	}
}

func TestPlaceInInbox(t *testing.T) {
	s := open(t, Options{})
	cwd := t.TempDir()
	put := func(name string, content []byte) proto.FileInfo {
		info, err := s.Create("s1", proto.FileInfo{Name: name, Size: int64(len(content)), SHA256: sum(content)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Send(context.Background(), s, info, bytes.NewReader(content), 0, nil); err != nil {
			t.Fatal(err)
		}
		att, err := s.Attachment("s1", info.ID)
		if err != nil {
			t.Fatal(err)
		}
		return att
	}
	rel, abs, err := PlaceInInbox(cwd, put("../../../etc/passwd", []byte("un")))
	if err != nil {
		t.Fatal(err)
	}
	if rel != filepath.Join(".teskatl", "inbox", "passwd") || filepath.Dir(abs) != filepath.Join(cwd, ".teskatl", "inbox") {
		t.Fatalf("dépôt : %s %s", rel, abs)
	}
	// Un nom déjà pris ne remplace rien.
	rel2, _, err := PlaceInInbox(cwd, put("passwd", []byte("deux")))
	if err != nil || rel2 != filepath.Join(".teskatl", "inbox", "passwd (1)") {
		t.Fatalf("second dépôt : %s %v", rel2, err)
	}
	if b, _ := os.ReadFile(abs); string(b) != "un" {
		t.Fatal("fichier présent écrasé")
	}
	if g, err := os.ReadFile(filepath.Join(cwd, ".teskatl", ".gitignore")); err != nil || !strings.Contains(string(g), "*") {
		t.Fatalf(".gitignore : %q %v", g, err)
	}
	// Rien de partiel ni de temporaire ne reste.
	entries, _ := os.ReadDir(filepath.Join(cwd, ".teskatl"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".incoming") {
			t.Errorf("fichier temporaire laissé : %s", e.Name())
		}
	}
	// Une empreinte fausse est refusée.
	bad := put("x.txt", []byte("x"))
	bad.SHA256 = sum([]byte("y"))
	if _, _, err := PlaceInInbox(cwd, bad); err == nil {
		t.Fatal("copie à l'empreinte fausse déposée")
	}
	// Une boîte de réception qui mène ailleurs est refusée.
	other := t.TempDir()
	cwd2 := t.TempDir()
	os.Symlink(other, filepath.Join(cwd2, ".teskatl"))
	if _, _, err := PlaceInInbox(cwd2, put("y.txt", []byte("y"))); err == nil {
		t.Fatal("dépôt à travers un lien symbolique")
	}
	if entries, _ := os.ReadDir(other); len(entries) != 0 {
		t.Fatalf("fichier créé hors du répertoire de travail : %v", entries)
	}
}

// Une boîte de réception remplacée par un lien entre son contrôle et le
// dépôt ne mène pas ailleurs : le dépôt est refusé.
func TestPlaceInInboxParentSwappedForLink(t *testing.T) {
	s := open(t, Options{})
	content := []byte("contenu")
	info, err := s.Create("s1", proto.FileInfo{Name: "a.txt", Size: int64(len(content)), SHA256: sum(content)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Send(context.Background(), s, info, bytes.NewReader(content), 0, nil); err != nil {
		t.Fatal(err)
	}
	att, err := s.Attachment("s1", info.ID)
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	other := t.TempDir()
	beforeLink = func() {
		inbox := filepath.Join(cwd, DotDir, InboxDir)
		if err := os.Rename(inbox, inbox+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, inbox); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { beforeLink = nil }()
	if _, _, err := PlaceInInbox(cwd, att); err == nil {
		t.Error("dépôt à travers un lien accepté")
	}
	if entries, _ := os.ReadDir(other); len(entries) != 0 {
		t.Fatalf("fichier déposé hors du répertoire de travail : %v", entries)
	}
}

// Une boîte de réception remplacée, juste après son dernier contrôle, par
// un lien qui reste dans .teskatl : le dépôt est refusé et ne reste pas
// ailleurs.
func TestPlaceInInboxLinkLandsElsewhere(t *testing.T) {
	s := open(t, Options{})
	content := []byte("contenu")
	info, err := s.Create("s1", proto.FileInfo{Name: "a.txt", Size: int64(len(content)), SHA256: sum(content)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Send(context.Background(), s, info, bytes.NewReader(content), 0, nil); err != nil {
		t.Fatal(err)
	}
	att, err := s.Attachment("s1", info.ID)
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	other := filepath.Join(cwd, DotDir, "ailleurs")
	afterCheck = func() {
		if err := os.Mkdir(other, 0o700); err != nil {
			t.Fatal(err)
		}
		inbox := filepath.Join(cwd, DotDir, InboxDir)
		if err := os.Rename(inbox, inbox+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("ailleurs", inbox); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { afterCheck = nil }()
	if _, _, err := PlaceInInbox(cwd, att); err == nil {
		t.Error("dépôt hors de la boîte de réception contrôlée accepté")
	}
	if entries, _ := os.ReadDir(other); len(entries) != 0 {
		t.Fatalf("copie laissée hors de la boîte de réception : %v", entries)
	}
}

// Ingest ouvre le chemin contrôlé par l'adaptateur sans suivre de lien,
// à aucun niveau : un répertoire parent remplacé par un lien est refusé.
func TestIngestRefusesLinkedParent(t *testing.T) {
	if !noLinksAtAnyLevel() {
		t.Skip("openat2 indisponible : seul le dernier composant est protégé")
	}
	s := open(t, Options{})
	dir := t.TempDir()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "secret"), []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Le chemin contrôlé était dir/sub/secret ; sub est devenu un lien.
	if err := os.Symlink(other, filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}
	_, err := s.Ingest("s1", filepath.Join(dir, "sub", "secret"), proto.FileInfo{})
	var fe *Error
	if !errors.As(err, &fe) || fe.Code != proto.CodeNotRegularFile {
		t.Fatalf("parent lié accepté : %v", err)
	}
}

// Une suppression pendant l'écriture d'un morceau attend la fin de celle-ci :
// la description du fichier n'est pas réenregistrée après sa suppression,
// et le fichier ne revient pas au démarrage suivant.
func TestRemoveDuringWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "files")
	var hook func()
	s := open(t, Options{Dir: dir, Now: func() time.Time {
		if h := hook; h != nil {
			hook = nil
			h()
		}
		return time.Now()
	}})
	content := []byte("contenu à écrire")
	info, err := s.Create("s1", proto.FileInfo{Name: "a.txt", Size: int64(len(content)), SHA256: sum(content)})
	if err != nil {
		t.Fatal(err)
	}
	removed := make(chan struct{})
	hook = func() {
		// Appelé par WriteAt après l'écriture, avant l'enregistrement.
		go func() { s.Remove(info.ID); close(removed) }()
		select {
		case <-removed:
		case <-time.After(200 * time.Millisecond):
		}
	}
	_, _, _ = s.WriteAt(info.ID, 0, content[:4])
	<-removed
	again := open(t, Options{Dir: dir})
	if got, err := again.Get(info.ID); err == nil {
		t.Fatalf("fichier supprimé revenu au démarrage : %+v", got)
	}
}

// Un fichier tenu par une instruction pas encore remise n'expire pas ; il
// expire une fois rendu.
func TestHoldProtectsFromExpiry(t *testing.T) {
	now := time.Now()
	s := open(t, Options{TTL: time.Hour, Now: func() time.Time { return now }})
	content := []byte("pièce jointe")
	info, err := s.Create("s1", proto.FileInfo{Name: "a.txt", Size: int64(len(content)), SHA256: sum(content)})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.WriteAt(info.ID, 0, content); err != nil || !ok {
		t.Fatalf("écriture : %v", err)
	}
	release := s.Hold(info.ID)
	now = now.Add(2 * time.Hour)
	s.Cleanup(nil)
	if _, err := s.Attachment("s1", info.ID); err != nil {
		t.Fatalf("fichier tenu expiré : %v", err)
	}
	release()
	release()
	s.Cleanup(nil)
	if got, _ := s.Get(info.ID); got.State != proto.FileExpired {
		t.Fatalf("fichier rendu : %s", got.State)
	}
}

// À l'ouverture, les contenus, fichiers partiels et descriptions
// temporaires sans description valable sont effacés ; le reste demeure.
func TestOpenSweepsOrphans(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "files")
	s := open(t, Options{Dir: dir})
	content := []byte("gardé")
	info, err := s.Create("s1", proto.FileInfo{Name: "a.txt", Size: int64(len(content)), SHA256: sum(content)})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.WriteAt(info.ID, 0, content); err != nil {
		t.Fatal(err)
	}
	orphans := []string{"f-0000000000000001.part", "f-0000000000000002", "f-0000000000000003.json.tmp", info.ID + ".json.tmp"}
	for _, n := range orphans {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Un fichier étranger au stockage n'est pas touché.
	if err := os.WriteFile(filepath.Join(dir, "autre"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	again := open(t, Options{Dir: dir})
	for _, n := range orphans {
		if _, err := os.Stat(filepath.Join(dir, n)); !os.IsNotExist(err) {
			t.Errorf("orphelin gardé : %s", n)
		}
	}
	for _, n := range []string{info.ID, info.ID + ".json", "autre"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("fichier effacé à tort : %s", n)
		}
	}
	if data, _, err := again.ReadAt(info.ID, 0, 0); err != nil || !bytes.Equal(data, content) {
		t.Fatalf("fichier gardé illisible : %v", err)
	}
}
