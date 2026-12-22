package conformance

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/proto"
)

// Scénarios de fichiers (F-14, F-15). Ils ne supposent de l'agent que le
// modèle commun : une session qui déclare file_upload reçoit un fichier
// joint à une instruction et le dépose à portée de l'agent (événement
// file_received, chemin relatif au répertoire de travail) ; une session qui
// déclare file_offer offre un fichier quand l'instruction Options.OfferPrompt
// le lui demande. La suite tourne sur la même machine que l'adaptateur :
// elle lit et écrit dans le répertoire de travail de la session.

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func token() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "teskatl-" + hex.EncodeToString(b[:])
}

// remoteCode rend le code d'une erreur du démon ou du transfert.
func remoteCode(err error) string {
	var re *local.RemoteError
	if errors.As(err, &re) {
		return re.Code
	}
	var fe *files.Error
	if errors.As(err, &fe) {
		return fe.Code
	}
	return ""
}

// untilTurnAccepting lit le journal jusqu'à la fin du prochain tour, en
// acceptant toute demande d'approbation : un agent peut devoir lire ou
// écrire un fichier pour suivre l'instruction.
func (s *scenario) untilTurnAccepting(t *testing.T) []proto.Record {
	t.Helper()
	start := len(s.col.all)
	started := false
	for {
		rec := s.col.until(t, s.opts.Timeout, "fin de tour", func(r proto.Record) bool {
			switch r.Event.Kind {
			case proto.EventTurnStarted, proto.EventApprovalRequested:
				return true
			case proto.EventTurnEnded:
				return started
			}
			return false
		})
		switch rec.Event.Kind {
		case proto.EventTurnStarted:
			started = true
		case proto.EventApprovalRequested:
			if s.info.HasCapability(proto.CapApprovals) && rec.Event.Approval != nil {
				s.reply(t, s.client, rec.Event.Approval.ID, proto.DecisionAccept)
			}
		case proto.EventTurnEnded:
			return s.col.all[start:]
		}
	}
}

// upload envoie un contenu dans la session et rend le fichier vérifié.
func (s *scenario) upload(t *testing.T, name string, content []byte) proto.FileInfo {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.Timeout)
	defer cancel()
	info, err := s.client.Upload(ctx, s.info.ID, bytes.NewReader(content), proto.FileInfo{Name: name, Size: int64(len(content)), SHA256: digest(content)})
	if err != nil {
		t.Fatalf("envoi de %q : %v", name, err)
	}
	if info.State != proto.FileVerified || info.SHA256 != digest(content) || info.Size != int64(len(content)) {
		t.Fatalf("fichier envoyé : %+v", info)
	}
	return info
}

// fileUpload : un fichier joint à une instruction, au nom hostile, arrive
// dans le répertoire de travail sous un nom assaini, intact.
func (s *scenario) fileUpload(t *testing.T) {
	secret := token()
	content := []byte(secret + "\n")
	hostile := "../../" + secret + "\x00.txt"
	info := s.upload(t, hostile, content)
	if strings.ContainsAny(info.Name, "/\\\x00") || info.Name == ".." {
		t.Fatalf("nom non assaini : %q", info.Name)
	}
	text := s.opts.ReadPrompt
	if text == "" {
		text = "Fichier joint."
	}
	start := len(s.col.all)
	acks, err := s.client.Prompt(proto.Prompt{CommandID: newCommandID("conf-file"), SessionID: s.info.ID, Content: []proto.Content{
		{Type: proto.ContentText, Text: text}, {Type: proto.ContentFile, File: &proto.FileInfo{ID: info.ID}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	checkAcks(t, acks, s.opts.Timeout, proto.AckAccepted)
	turn := s.untilTurnAccepting(t)
	var got *proto.FileInfo
	for _, r := range s.col.all[start:] {
		if r.Event.Kind == proto.EventFileReceived && r.Event.File != nil && r.Event.File.ID == info.ID {
			got = r.Event.File
		}
	}
	if got == nil {
		t.Fatal("aucun événement file_received pour le fichier joint")
	}
	if got.Path == "" || filepath.IsAbs(got.Path) || strings.HasPrefix(filepath.Clean(got.Path), "..") {
		t.Fatalf("chemin du fichier reçu : %q, relatif au répertoire de travail attendu", got.Path)
	}
	b, err := os.ReadFile(filepath.Join(s.info.Cwd, got.Path))
	if err != nil {
		t.Fatalf("fichier reçu introuvable : %v", err)
	}
	if !bytes.Equal(b, content) {
		t.Fatal("contenu du fichier reçu différent")
	}
	// Rien n'est écrit hors du répertoire de travail.
	if _, err := os.Stat(filepath.Join(s.info.Cwd, "..", "..", secret)); err == nil {
		t.Fatal("fichier écrit hors du répertoire de travail")
	}
	if s.opts.ReadPrompt != "" {
		var reply strings.Builder
		for _, r := range turn {
			if r.Event.Kind == proto.EventMessageEnded && r.Event.Role == proto.RoleAgent {
				reply.WriteString(contentText(r.Event.Content))
			}
		}
		if !strings.Contains(reply.String(), secret) {
			t.Errorf("l'agent n'a pas lu le fichier : réponse %q", clipText(reply.String(), 300))
		}
	}
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// fileRefusals : empreinte fausse, taille dépassée, morceau hors limites.
func (s *scenario) fileRefusals(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.Timeout)
	defer cancel()
	content := []byte("contenu réel")
	info, err := s.client.AnnounceFile(ctx, s.info.ID, proto.FileInfo{Name: "faux.txt", Size: int64(len(content)), SHA256: digest([]byte("autre"))})
	if err != nil {
		t.Fatal(err)
	}
	got, err := files.Send(ctx, s.client, info, bytes.NewReader(content), 0, nil)
	if remoteCode(err) != proto.CodeChecksumMismatch || got.State != proto.FileFailed {
		t.Fatalf("empreinte fausse : %+v %v", got, err)
	}
	// Le fichier refusé ne peut pas être joint (ERR-11).
	acks, err := s.client.Prompt(proto.Prompt{CommandID: newCommandID("conf-bad-file"), SessionID: s.info.ID, Content: []proto.Content{
		{Type: proto.ContentText, Text: "x"}, {Type: proto.ContentFile, File: &proto.FileInfo{ID: info.ID}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	checkRejected(t, acks, s.opts.Timeout, proto.CodeFileUnavailable)

	max := s.env.Files.MaxSize()
	if max > 0 {
		_, err = s.client.AnnounceFile(ctx, s.info.ID, proto.FileInfo{Name: "gros.bin", Size: max + 1, SHA256: digest(nil)})
		if remoteCode(err) != proto.CodeFileTooLarge {
			t.Fatalf("taille dépassée : %v", err)
		}
	}
	small, err := s.client.AnnounceFile(ctx, s.info.ID, proto.FileInfo{Name: "petit.txt", Size: 4, SHA256: digest([]byte("abcd"))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.client.WriteChunk(ctx, small, 0, []byte("abcdef")); remoteCode(err) != proto.CodeSizeMismatch {
		t.Fatalf("contenu plus long que l'annonce : %v", err)
	}
	if _, err := s.client.WriteChunk(ctx, small, 2, []byte("cd")); remoteCode(err) != proto.CodeBadOffset {
		t.Fatalf("morceau avec un trou : %v", err)
	}
}

// fileResume : un envoi coupé avec sa connexion reprend sur une autre, au
// point de reprise que donne le démon.
func (s *scenario) fileResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.Timeout)
	defer cancel()
	content := bytes.Repeat([]byte(token()+"\n"), 4000)
	first := s.env.Dial(t)
	info, err := first.AnnounceFile(ctx, s.info.ID, proto.FileInfo{Name: "reprise.txt", Size: int64(len(content)), SHA256: digest(content)})
	if err != nil {
		t.Fatal(err)
	}
	half := int64(len(content) / 2)
	if _, err := first.WriteChunk(ctx, info, 0, content[:half]); err != nil {
		t.Fatal(err)
	}
	first.Close()
	second := s.env.Dial(t)
	again, err := second.AnnounceFile(ctx, s.info.ID, proto.FileInfo{ID: info.ID})
	if err != nil {
		t.Fatal(err)
	}
	if again.Received != half || again.State != proto.FileInProgress {
		t.Fatalf("reprise : %+v, %d octets attendus", again, half)
	}
	done, err := files.Send(ctx, second, again, bytes.NewReader(content), 4096, nil)
	if err != nil || done.State != proto.FileVerified {
		t.Fatalf("fin de l'envoi repris : %+v %v", done, err)
	}
	// Le fichier repris est intact.
	var out bytes.Buffer
	if err := files.Fetch(ctx, second, done, &out, 0); err != nil || !bytes.Equal(out.Bytes(), content) {
		t.Fatalf("relecture du fichier repris : %v", err)
	}
}

// fileOffer : l'agent offre un fichier de son répertoire de travail ; le
// client le voit dans le journal et le relit avec la bonne empreinte.
func (s *scenario) fileOffer(t *testing.T) {
	name := token() + ".txt"
	content := []byte("rapport " + name + "\n")
	path := filepath.Join(s.info.Cwd, name)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	start := len(s.col.all)
	s.prompt(t, fmt.Sprintf(s.opts.OfferPrompt, name))
	s.untilTurnAccepting(t)
	var offered *proto.Record
	for i, r := range s.col.all[start:] {
		if r.Event.Kind == proto.EventFileOffered && r.Event.File != nil && r.Event.File.Name == name {
			offered = &s.col.all[start+i]
		}
	}
	if offered == nil {
		t.Fatalf("aucun fichier %s offert", name)
	}
	f := *offered.Event.File
	if f.State != proto.FileVerified || f.SHA256 != digest(content) || f.Size != int64(len(content)) || f.Direction != proto.DirectionToClient {
		t.Fatalf("fichier offert : %+v", f)
	}
	if offered.Event.Key != f.ID || offered.Event.Origin == nil || offered.Event.Origin.Kind != proto.OriginAgent {
		t.Errorf("événement d'offre : clé %q, origine %+v", offered.Event.Key, offered.Event.Origin)
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.Timeout)
	defer cancel()
	var out bytes.Buffer
	if err := files.Fetch(ctx, s.client, f, &out, 7); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), content) {
		t.Fatal("contenu relu différent")
	}
	list, err := s.client.Files(ctx, s.info.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range list {
		found = found || x.ID == f.ID
	}
	if !found {
		t.Error("le fichier offert manque à la liste des fichiers de la session")
	}
}

// fileCapabilities : une session sans file_upload refuse fichiers et pièces
// jointes (ERR-08).
func (s *scenario) fileCapabilities(t *testing.T) {
	if s.info.HasCapability(proto.CapFileUpload) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.Timeout)
	defer cancel()
	_, err := s.client.AnnounceFile(ctx, s.info.ID, proto.FileInfo{Name: "a.txt", Size: 1, SHA256: digest([]byte("a"))})
	if remoteCode(err) != proto.CodeCapabilityMissing {
		t.Fatalf("envoi à une session sans file_upload : %v", err)
	}
	acks, err := s.client.Prompt(proto.Prompt{CommandID: newCommandID("cap-file"), SessionID: s.info.ID, Content: []proto.Content{
		{Type: proto.ContentText, Text: "x"}, {Type: proto.ContentFile, File: &proto.FileInfo{ID: "f-0"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	checkRejected(t, acks, s.opts.Timeout, proto.CodeCapabilityMissing)
}

// otherSession ouvre une seconde session, tenue par un adaptateur minimal
// branché directement sur le socket, qui reçoit des fichiers. Elle se
// termine avec le test.
func (s *scenario) otherSession(t *testing.T) string {
	t.Helper()
	nc, err := net.Dial("unix", s.env.Socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	w, r := proto.NewWriter(nc), proto.NewReader(nc)
	if err := w.Write(&proto.Hello{
		Versions: proto.SupportedVersions, Agent: proto.Agent{Name: "conformance-other", Version: "1"},
		Capabilities: []string{proto.CapFileUpload}, Cwd: t.TempDir(), AgentSessionID: "other-" + token(),
	}); err != nil {
		t.Fatal(err)
	}
	m, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	wel, ok := m.(*proto.Welcome)
	if !ok || wel.SessionID == "" {
		t.Fatalf("accueil de la seconde session : %#v", m)
	}
	// La connexion doit être lue : le démon y écrit.
	go func() {
		for {
			if _, err := r.Read(); err != nil {
				return
			}
		}
	}()
	return wel.SessionID
}

// fileIsolation : un fichier d'une autre session n'est ni lisible, ni
// inscriptible, ni listé, ni repris depuis la session du scénario, même si
// son identifiant est connu.
func (s *scenario) fileIsolation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.Timeout)
	defer cancel()
	other := s.otherSession(t)
	content := []byte("fichier de l'autre session " + token())
	done, err := s.client.Upload(ctx, other, bytes.NewReader(content), proto.FileInfo{Name: "autre.txt", Size: int64(len(content)), SHA256: digest(content), Direction: proto.DirectionToClient})
	if err != nil || done.State != proto.FileVerified {
		t.Fatalf("fichier de l'autre session : %+v %v", done, err)
	}
	partial, err := s.client.AnnounceFile(ctx, other, proto.FileInfo{Name: "partiel.txt", Size: int64(len(content)), SHA256: digest(content)})
	if err != nil {
		t.Fatal(err)
	}
	// La session du scénario vise les fichiers de l'autre.
	foreign := func(f proto.FileInfo) proto.FileInfo { f.SessionID = s.info.ID; return f }
	if _, _, err := s.client.ReadChunk(ctx, foreign(done), 0, 16); remoteCode(err) != proto.CodeUnknownFile {
		t.Fatalf("lecture d'un fichier d'une autre session : %v", err)
	}
	if _, err := s.client.WriteChunk(ctx, foreign(partial), 0, content[:4]); remoteCode(err) != proto.CodeUnknownFile {
		t.Fatalf("écriture dans un fichier d'une autre session : %v", err)
	}
	if _, err := s.client.AnnounceFile(ctx, s.info.ID, proto.FileInfo{ID: partial.ID}); remoteCode(err) != proto.CodeUnknownFile {
		t.Fatalf("reprise d'un fichier d'une autre session : %v", err)
	}
	list, err := s.client.Files(ctx, s.info.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range list {
		if f.ID == done.ID || f.ID == partial.ID {
			t.Fatalf("fichier d'une autre session listé : %+v", f)
		}
	}
	// L'envoi partiel de l'autre session n'a pas bougé et reste à elle.
	if got, err := s.env.Files.Get(partial.ID); err != nil || got.Received != 0 || got.SessionID != other {
		t.Fatalf("envoi de l'autre session touché : %+v %v", got, err)
	}
	// Sa propre session lit le fichier.
	var out bytes.Buffer
	if err := files.Fetch(ctx, s.client, done, &out, 0); err != nil || !bytes.Equal(out.Bytes(), content) {
		t.Fatalf("lecture dans sa session : %v", err)
	}
}

func runFiles(t *testing.T, s *scenario) {
	t.Run("file_isolation", s.fileIsolation)
	t.Run("file_capability", s.fileCapabilities)
	if s.info.HasCapability(proto.CapFileUpload) {
		t.Run("file_upload", s.fileUpload)
		t.Run("file_refusals", s.fileRefusals)
		t.Run("file_resume", s.fileResume)
	}
	if s.info.HasCapability(proto.CapFileOffer) && s.opts.OfferPrompt != "" {
		t.Run("file_offer", s.fileOffer)
	}
}
