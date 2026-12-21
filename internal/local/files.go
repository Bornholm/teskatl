package local

import (
	"strings"

	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// noFiles refuse une requête de fichier quand le démon n'en garde pas.
var noFiles = &session.Error{Code: proto.CodeCapabilityMissing, Message: "le démon ne garde pas de fichiers"}

// offer traite l'offre d'un fichier par l'adaptateur d'une session : contrôle
// de la capacité, copie vérifiée dans le stockage, journal, puis résultat à
// l'adaptateur, qui le rend à l'agent (F15-15).
func (s *Server) offer(c *conn, sessionID string, m proto.FileOffer) {
	log := s.opts.Logger.With("session", sessionID, "offer", m.OfferID)
	reply := func(res proto.FileOfferResult) {
		res.OfferID = m.OfferID
		if err := c.Send(&res); err != nil {
			log.Debug("résultat d'offre non transmis", "err", err)
		}
	}
	reject := func(err error) {
		log.Info("offre de fichier refusée", "code", codeOf(err), "err", err)
		reply(proto.FileOfferResult{Status: proto.AckRejected, Code: codeOf(err), Message: err.Error()})
	}
	if strings.TrimSpace(m.OfferID) == "" {
		reject(&session.Error{Code: proto.CodeBadRequest, Message: "offre sans identifiant"})
		return
	}
	if s.opts.Files == nil {
		reject(noFiles)
		return
	}
	reg := s.opts.Registry
	if err := reg.CheckOffer(sessionID, c); err != nil {
		reject(err)
		return
	}
	info, err := s.opts.Files.Ingest(sessionID, m.Path, proto.FileInfo{
		Name: m.Name, Caption: m.Caption, MimeType: m.MimeType, Size: m.Size, SHA256: m.SHA256,
	})
	if err != nil {
		reject(err)
		return
	}
	if err := reg.PublishFile(sessionID, info, proto.Origin{Kind: proto.OriginAgent}); err != nil {
		s.opts.Files.Remove(info.ID)
		reject(err)
		return
	}
	log.Info("fichier offert par l'agent", "file", info.ID, "size", info.Size)
	reply(proto.FileOfferResult{Status: proto.AckAccepted, File: &info})
}

// fileRequest sert une requête de fichier d'un client. Elle rend faux si le
// message n'en est pas une.
func (s *Server) fileRequest(c *conn, m proto.Message, origin proto.Origin) bool {
	st := s.opts.Files
	reg := s.opts.Registry
	fail := func(id string, err error) {
		_ = c.Send(&proto.Error{ID: id, Code: codeOf(err), Message: err.Error()})
	}
	switch m := m.(type) {
	case *proto.FileAnnounce:
		if st == nil {
			fail(m.ID, noFiles)
			return true
		}
		id, err := reg.Resolve(m.SessionID)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		if m.File.ID != "" {
			// Reprise : l'état du fichier, dont l'octet où reprendre.
			info, err := st.Get(m.File.ID)
			if err == nil && info.SessionID != id {
				err = &session.Error{Code: proto.CodeUnknownFile, Message: "fichier inconnu dans cette session : " + m.File.ID}
			}
			if err != nil {
				fail(m.ID, err)
				return true
			}
			_ = c.Send(&proto.FileStatus{ID: m.ID, File: info})
			return true
		}
		if err := reg.CheckUpload(id, m.File.Direction); err != nil {
			fail(m.ID, err)
			return true
		}
		info, err := st.Create(id, m.File)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		s.opts.Logger.Debug("fichier annoncé", "session", id, "file", info.ID, "size", info.Size, "direction", info.Direction)
		_ = c.Send(&proto.FileStatus{ID: m.ID, File: info})

	case *proto.FileWrite:
		if st == nil {
			fail(m.ID, noFiles)
			return true
		}
		info, verified, err := st.WriteAt(m.FileID, m.Offset, m.Data)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		if verified && info.Direction == proto.DirectionToClient {
			// Un fichier de la machine, offert aux clients de la session.
			if err := reg.PublishFile(info.SessionID, info, origin); err != nil {
				fail(m.ID, err)
				return true
			}
		}
		if verified {
			s.opts.Logger.Info("fichier reçu et vérifié", "session", info.SessionID, "file", info.ID, "size", info.Size)
		}
		_ = c.Send(&proto.FileStatus{ID: m.ID, File: info})

	case *proto.FileRead:
		if st == nil {
			fail(m.ID, noFiles)
			return true
		}
		data, eof, err := st.ReadAt(m.FileID, m.Offset, m.Length)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		_ = c.Send(&proto.FileData{ID: m.ID, FileID: m.FileID, Offset: m.Offset, Data: data, EOF: eof})

	case *proto.ListFiles:
		if st == nil {
			fail(m.ID, noFiles)
			return true
		}
		id, err := reg.Resolve(m.SessionID)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		list := st.List(id)
		if list == nil {
			list = []proto.FileInfo{}
		}
		_ = c.Send(&proto.Files{ID: m.ID, Files: list})

	default:
		return false
	}
	return true
}
