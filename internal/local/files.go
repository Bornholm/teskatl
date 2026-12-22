package local

import (
	"strings"
	"sync"

	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// noFiles refuse une offre quand le démon ne garde pas de fichiers.
var noFiles = &session.Error{Code: proto.CodeCapabilityMissing, Message: "le démon ne garde pas de fichiers"}

// maxOffers borne les résultats d'offres retenus pour être rejoués.
const maxOffers = 256

// offerCache retient le résultat des dernières offres, par session et
// identifiant d'offre. Un adaptateur coupé avant d'avoir reçu un résultat
// renvoie l'offre sous le même identifiant après sa reconnexion : il reçoit
// le même résultat, sans seconde copie, et n'annonce pas à l'agent l'échec
// d'un fichier livré. Une offre renvoyée pendant son traitement attend le
// résultat de la première.
type offerCache struct {
	mu    sync.Mutex
	slots map[offerKey]*offerSlot
	order []offerKey
}

type offerKey struct{ session, offer string }

type offerSlot struct {
	done chan struct{}
	res  proto.FileOfferResult
}

// claim rend l'emplacement d'une offre et dit si l'appelant doit la
// traiter (première fois) ou attendre son résultat.
func (oc *offerCache) claim(k offerKey) (slot *offerSlot, first bool) {
	oc.mu.Lock()
	defer oc.mu.Unlock()
	if s, ok := oc.slots[k]; ok {
		return s, false
	}
	if oc.slots == nil {
		oc.slots = map[offerKey]*offerSlot{}
	}
	s := &offerSlot{done: make(chan struct{})}
	oc.slots[k] = s
	oc.order = append(oc.order, k)
	// Les plus anciennes offres terminées sont oubliées ; une offre encore
	// en cours arrête le ménage jusqu'à la suivante.
	for len(oc.order) > maxOffers {
		old := oc.slots[oc.order[0]]
		select {
		case <-old.done:
		default:
			return s, true
		}
		delete(oc.slots, oc.order[0])
		oc.order = oc.order[1:]
	}
	return s, true
}

// offer traite l'offre d'un fichier par l'adaptateur d'une session : contrôle
// de la capacité, copie vérifiée dans le stockage, journal, puis résultat à
// l'adaptateur, qui le rend à l'agent (F15-15). Une offre déjà reçue sous
// le même identifiant reçoit le résultat de la première.
func (s *Server) offer(c *conn, sessionID string, m proto.FileOffer) {
	log := s.opts.Logger.With("session", sessionID, "offer", m.OfferID)
	send := func(res proto.FileOfferResult) {
		res.OfferID = m.OfferID
		if err := c.Send(&res); err != nil {
			log.Debug("résultat d'offre non transmis", "err", err)
		}
	}
	var slot *offerSlot
	if strings.TrimSpace(m.OfferID) != "" {
		var first bool
		slot, first = s.offers.claim(offerKey{sessionID, m.OfferID})
		if !first {
			<-slot.done
			log.Info("offre renvoyée : résultat rejoué", "status", slot.res.Status)
			send(slot.res)
			return
		}
	}
	reply := func(res proto.FileOfferResult) {
		if slot != nil {
			slot.res = res
			close(slot.done)
		}
		send(res)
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
