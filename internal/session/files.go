package session

import (
	"strings"

	"github.com/bornholm/teskatl/proto"
)

// Fichiers vus du registre. Le registre ne stocke aucun fichier : il vérifie
// qu'une session peut en recevoir ou en offrir (capacités), complète les
// pièces jointes d'une instruction avant de la transmettre et journalise
// les fichiers offerts aux clients.

// FileSource donne les pièces jointes d'une instruction.
type FileSource interface {
	// Attachment rend un fichier vérifié destiné à l'agent de la session,
	// avec le chemin local de son contenu.
	Attachment(sessionID, fileID string) (proto.FileInfo, error)
}

// attachments complète les blocs "file" d'une instruction, hors du verrou :
// le stockage des fichiers n'a pas à attendre le registre. Il rend le
// contenu à transmettre, ou le code et le motif d'un rejet.
func (r *Registry) attachments(sessionID string, content []proto.Content) ([]proto.Content, string, string) {
	var out []proto.Content
	for i, c := range content {
		if c.Type != proto.ContentFile {
			continue
		}
		if c.File == nil || strings.TrimSpace(c.File.ID) == "" {
			return nil, proto.CodeBadRequest, "pièce jointe sans identifiant de fichier"
		}
		if r.opts.Files == nil {
			return nil, proto.CodeCapabilityMissing, "le démon ne reçoit pas de fichiers"
		}
		info, err := r.opts.Files.Attachment(sessionID, c.File.ID)
		if err != nil {
			return nil, codeOf(err, proto.CodeFileUnavailable), err.Error()
		}
		if out == nil {
			out = append([]proto.Content(nil), content...)
		}
		out[i] = proto.Content{Type: proto.ContentFile, File: &info}
	}
	if out == nil {
		return content, "", ""
	}
	return out, "", ""
}

// CheckUpload dit si un client peut envoyer un fichier à la session, dans le
// sens donné : vers l'agent, la session doit déclarer file_upload ; dans
// les deux sens, elle ne doit pas être terminée.
func (r *Registry) CheckUpload(sessionID, direction string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.sessions[sessionID]
	if !ok {
		return errorf(proto.CodeUnknownSession, "session inconnue : %s", sessionID)
	}
	if e.info.State == proto.StateEnded {
		return errorf(proto.CodeSessionEnded, "la session est terminée")
	}
	if direction != proto.DirectionToClient && !e.info.HasCapability(proto.CapFileUpload) {
		return errorf(proto.CodeCapabilityMissing, "la session ne déclare pas la capacité %s", proto.CapFileUpload)
	}
	return nil
}

// CheckOffer dit si l'adaptateur a peut offrir un fichier de son agent aux
// clients : il doit être celui de la session, qui déclare file_offer.
func (r *Registry) CheckOffer(sessionID string, a Adapter) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.current(sessionID, a)
	if err != nil {
		return err
	}
	if !e.info.HasCapability(proto.CapFileOffer) {
		return errorf(proto.CodeCapabilityMissing, "la session ne déclare pas la capacité %s", proto.CapFileOffer)
	}
	return nil
}

// PublishFile journalise un fichier vérifié offert aux clients (événement
// file_offered, de clé l'identifiant du fichier), dans le tour en cours
// s'il y en a un : le fichier apparaît là où l'agent l'a envoyé (F15-04).
func (r *Registry) PublishFile(sessionID string, info proto.FileInfo, origin proto.Origin) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.sessions[sessionID]
	if !ok {
		return errorf(proto.CodeUnknownSession, "session inconnue : %s", sessionID)
	}
	info.Path, info.Received = "", 0
	ev := proto.Event{Kind: proto.EventFileOffered, Key: info.ID, File: &info, Origin: &origin}
	if e.running {
		ev.TurnID = e.turn
	}
	if _, err := r.append(e, ev, nil); err != nil {
		return errorf(proto.CodeInternal, "journalisation impossible : %v", err)
	}
	return nil
}
