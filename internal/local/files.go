package local

import (
	"strings"

	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// noFiles refuse une offre quand le démon ne garde pas de fichiers.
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
