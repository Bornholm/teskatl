package testadapter

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/proto"
)

// Fichiers, comme un vrai adaptateur les traite.
//
// Une instruction qui joint des fichiers les fait d'abord déposer dans la
// boîte de réception du répertoire de travail (files.PlaceInInbox) ; un
// dépôt impossible rejette l'instruction, qui n'est pas jouée. Le tour
// annonce chaque fichier déposé (file_received) ; avec le mot "read",
// l'agent scénarisé recopie leur contenu dans sa réponse.
//
// Le mot "offer <chemin>" fait offrir ce fichier aux clients par l'outil
// send_to_phone de l'agent scénarisé : le chemin, relatif au répertoire de
// travail, doit y rester après résolution des liens, désigner un fichier
// ordinaire et ne pas dépasser Config.MaxOffer. Le résultat du démon clôt
// l'appel d'outil.

// DefaultMaxOffer borne la taille d'un fichier offert par l'agent scénarisé.
const DefaultMaxOffer = 64 << 20

// placed est un fichier déposé dans la boîte de réception.
type placed struct {
	info proto.FileInfo
	abs  string
}

// placeFiles dépose les pièces jointes d'une instruction.
func (a *Adapter) placeFiles(p *proto.Prompt) ([]placed, error) {
	var out []placed
	for _, c := range p.Content {
		if c.Type != proto.ContentFile || c.File == nil {
			continue
		}
		rel, abs, err := files.PlaceInInbox(a.cfg.Cwd, *c.File)
		if err != nil {
			return nil, fmt.Errorf("pièce jointe %s : %w", c.File.Name, err)
		}
		info := *c.File
		info.Path, info.State = rel, ""
		out = append(out, placed{info: info, abs: abs})
	}
	return out, nil
}

// offerArg rend le chemin qui suit "offer" dans le texte, ou "".
func offerArg(text string) string {
	fields := strings.Fields(text)
	for i, f := range fields {
		if f == "offer" && i+1 < len(fields) {
			return fields[i+1]
		}
	}
	return ""
}

// checkOffer contrôle un chemin offert par l'agent : dans le répertoire de
// travail après résolution des liens, fichier ordinaire, taille bornée. Il
// rend le chemin réel, la taille et l'empreinte.
func (a *Adapter) checkOffer(path string) (real string, size int64, sha string, err error) {
	root, err := filepath.EvalSymlinks(a.cfg.Cwd)
	if err != nil {
		return "", 0, "", fmt.Errorf("%s : répertoire de travail illisible", proto.CodePathRefused)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	real, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", 0, "", fmt.Errorf("%s : %v", proto.CodeUnknownFile, err)
	}
	if rel, err := filepath.Rel(root, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", 0, "", fmt.Errorf("%s : %s est hors du répertoire de travail", proto.CodePathRefused, path)
	}
	f, err := os.Open(real)
	if err != nil {
		return "", 0, "", fmt.Errorf("%s : %v", proto.CodeUnknownFile, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return "", 0, "", fmt.Errorf("%s : %s n'est pas un fichier ordinaire", proto.CodeNotRegularFile, path)
	}
	limit := a.cfg.MaxOffer
	if limit <= 0 {
		limit = DefaultMaxOffer
	}
	if st.Size() > limit {
		return "", 0, "", fmt.Errorf("%s : %d octets, au plus %d", proto.CodeFileTooLarge, st.Size(), limit)
	}
	size, sha, err = files.Digest(f)
	if err != nil {
		return "", 0, "", err
	}
	return real, size, sha, nil
}

// offer joue l'appel de l'outil send_to_phone : contrôle, offre au démon,
// attente du résultat. Il rend la sortie de l'outil et son état.
func (a *Adapter) offer(path string) (string, string) {
	real, size, sha, err := a.checkOffer(path)
	if err != nil {
		return "envoi refusé : " + err.Error(), proto.ToolFailed
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	id := "o-" + hex.EncodeToString(b[:])
	ch := make(chan proto.FileOfferResult, 1)
	a.state.mu.Lock()
	a.state.offers[id] = ch
	a.state.mu.Unlock()
	defer func() {
		a.state.mu.Lock()
		delete(a.state.offers, id)
		a.state.mu.Unlock()
	}()
	err = a.state.write(&proto.FileOffer{OfferID: id, Path: real, Name: filepath.Base(real), Caption: "envoyé par l'agent scénarisé", Size: size, SHA256: sha})
	if err != nil {
		return "envoi impossible : démon injoignable", proto.ToolFailed
	}
	select {
	case res := <-ch:
		if res.Status != proto.AckAccepted || res.File == nil {
			return fmt.Sprintf("envoi refusé : %s (%s)", res.Message, res.Code), proto.ToolFailed
		}
		return fmt.Sprintf("fichier %s envoyé (%d octets, sha256 %s)", res.File.Name, res.File.Size, res.File.SHA256), proto.ToolCompleted
	case <-time.After(10 * time.Second):
		return "envoi sans réponse du démon", proto.ToolFailed
	}
}

// onOfferResult remet le résultat d'une offre à l'appel qui l'attend.
func (a *Adapter) onOfferResult(m *proto.FileOfferResult) {
	a.state.mu.Lock()
	ch := a.state.offers[m.OfferID]
	a.state.mu.Unlock()
	if ch != nil {
		select {
		case ch <- *m:
		default:
		}
	}
}

// fileStep joue la partie « fichiers » d'un tour : annonce des fichiers
// déposés, offre éventuelle. Il rend le texte que la réponse ajoute.
func (a *Adapter) fileStep(turnID, text string, got []placed, emit func(proto.Event) bool) string {
	var extra []string
	for _, f := range got {
		info := f.info
		emit(proto.Event{Kind: proto.EventFileReceived, Key: a.state.keyPrefix + "file-" + info.ID, File: &info})
		if strings.Contains(text, "read") {
			if b, err := os.ReadFile(f.abs); err == nil {
				extra = append(extra, fmt.Sprintf("%s : %s", info.Path, strings.TrimSpace(string(b))))
			}
		}
	}
	if path := offerArg(text); path != "" {
		args, _ := json.Marshal(map[string]string{"path": path})
		callID := "call-offer-" + turnID
		key := a.state.keyPrefix + callID
		emit(proto.Event{Kind: proto.EventToolCallStarted, Key: key, ToolCall: &proto.ToolCall{ID: callID, Name: "send_to_phone", Status: proto.ToolInProgress, Arguments: args}})
		out, status := a.offer(path)
		emit(proto.Event{Kind: proto.EventToolCallEnded, Key: key, ToolCall: &proto.ToolCall{ID: callID, Status: status, Output: out}})
		extra = append(extra, out)
	}
	return strings.Join(extra, "\n")
}

// write écrit un message non numéroté sur la connexion courante.
func (st *sessionState) write(m proto.Message) error {
	st.out.Lock()
	defer st.out.Unlock()
	if st.current == nil {
		return errors.New("pas de connexion")
	}
	return st.current.Write(m)
}
