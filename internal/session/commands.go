package session

import (
	"strings"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// Notify reçoit les accusés d'une commande : d'abord "received" ou
// "rejected", puis "accepted" ou "rejected" quand l'adaptateur répond.
type Notify func(proto.CommandAck)

// command est une commande retenue pour l'idempotence.
type command struct {
	ack    proto.CommandAck
	notify []Notify
	timer  *time.Timer
	// queue garde les accusés à livrer, dans l'ordre où ils ont été
	// décidés ; draining indique qu'une goroutine les livre déjà.
	queue    []delivery
	draining bool
	// approval est la demande visée par une décision d'approbation.
	approval string
	// release rend les pièces jointes à la conservation, à l'état final.
	release func()
}

type delivery struct {
	notify Notify
	ack    proto.CommandAck
}

// Submit soumet une instruction à la session qu'elle vise. Les accusés
// passent tous par notify, dans l'ordre. Une commande déjà reçue n'est pas
// appliquée une seconde fois : notify reçoit son état courant, puis la suite
// si elle est encore en attente.
func (r *Registry) Submit(p proto.Prompt, origin proto.Origin, notify Notify) {
	if p.Delivery == "" {
		p.Delivery = proto.DeliveryStandard
	}
	out := p
	out.SessionID = ""
	out.Origin = &origin
	// Les pièces jointes sont complétées avant le verrou ; leur rejet passe
	// après les contrôles de la session, comme tout rejet retenu pour
	// l'idempotence.
	content, fileCode, fileMsg, release := r.attachments(p.SessionID, p.Content)
	out.Content = content
	r.submit(submission{
		sessionID: p.SessionID,
		commandID: p.CommandID,
		notify:    notify,
		release:   release,
		check: func(e *entry) (string, string, *proto.Resolution) {
			code, msg := checkPrompt(e, p)
			if code == "" && fileCode != "" {
				code, msg = fileCode, fileMsg
			}
			return code, msg, nil
		},
		out: &out,
	})
}

// submission décrit une commande d'un client à transmettre à l'adaptateur
// d'une session.
type submission struct {
	sessionID, commandID string
	notify               Notify
	// check rend un code de rejet si la commande ne peut pas viser la
	// session, sous le verrou.
	check func(e *entry) (code, msg string, res *proto.Resolution)
	// admit, s'il est fourni, prend la commande reçue sous le verrou et dit
	// si elle part tout de suite vers l'adaptateur.
	admit func(e *entry, c *command) (forward bool)
	out   proto.Message
	// release, s'il est fourni, est appelé quand la commande atteint son
	// état final, ou tout de suite si elle n'est pas reçue.
	release func()
}

// submit enregistre une commande, l'accuse et la transmet à l'adaptateur.
func (r *Registry) submit(s submission) {
	kept := false
	if s.release != nil {
		defer func() {
			if !kept {
				s.release()
			}
		}()
	}
	ack := proto.CommandAck{CommandID: s.commandID, SessionID: s.sessionID}
	reject := func(code, msg string) {
		ack.Status, ack.Code, ack.Message = proto.AckRejected, code, msg
		s.notify(ack)
	}
	if strings.TrimSpace(s.commandID) == "" {
		reject(proto.CodeBadRequest, "commande sans identifiant d'idempotence")
		return
	}

	r.mu.Lock()
	e, ok := r.sessions[s.sessionID]
	if !ok {
		r.mu.Unlock()
		reject(proto.CodeUnknownSession, "session inconnue : "+s.sessionID)
		return
	}
	if c, dup := e.commands[s.commandID]; dup {
		if c.ack.Status == proto.AckReceived {
			c.notify = append(c.notify, s.notify)
		}
		c.queue = append(c.queue, delivery{s.notify, c.ack})
		r.mu.Unlock()
		r.drain(c)
		return
	}
	if final, dup := e.tombs[s.commandID]; dup {
		r.mu.Unlock()
		s.notify(final)
		return
	}
	if code, msg, res := s.check(e); code != "" {
		// Un rejet est retenu lui aussi : la même commande renvoyée reçoit
		// le même rejet.
		ack.Status, ack.Code, ack.Message, ack.Resolution = proto.AckRejected, code, msg, res
		r.remember(e, &command{ack: ack})
		r.mu.Unlock()
		s.notify(ack)
		return
	}
	ack.Status = proto.AckReceived
	c := &command{ack: ack, notify: []Notify{s.notify}, queue: []delivery{{s.notify, ack}}, release: s.release}
	kept = true
	sessionID, commandID := s.sessionID, s.commandID
	c.timer = time.AfterFunc(r.opts.CommandTimeout, func() {
		r.resolve(sessionID, commandID, proto.CommandAck{
			Status: proto.AckRejected, Code: proto.CodeCommandTimeout,
			Message: "l'agent n'a pas accusé la commande à temps : résultat inconnu",
		})
	})
	forward := true
	if s.admit != nil {
		forward = s.admit(e, c)
	}
	r.remember(e, c)
	a := e.adapter
	r.mu.Unlock()

	r.drain(c)
	if !forward {
		return
	}
	if err := a.Send(s.out); err != nil {
		r.resolve(sessionID, commandID, proto.CommandAck{
			Status: proto.AckRejected, Code: proto.CodeSessionUnavailable,
			Message: "transmission à l'adaptateur impossible : " + err.Error(),
		})
	}
}

// drain livre les accusés en file d'une commande, hors du verrou du
// registre. Une seule goroutine livre à la fois : l'ordre est celui de la
// file.
func (r *Registry) drain(c *command) {
	r.mu.Lock()
	if c.draining {
		r.mu.Unlock()
		return
	}
	c.draining = true
	for len(c.queue) > 0 {
		d := c.queue[0]
		c.queue = c.queue[1:]
		r.mu.Unlock()
		d.notify(d.ack)
		r.mu.Lock()
	}
	c.draining = false
	r.mu.Unlock()
}

// checkLive rend un code de rejet si la session ne peut recevoir aucune
// commande.
func checkLive(e *entry) (code, msg string) {
	switch e.info.State {
	case proto.StateEnded:
		return proto.CodeSessionEnded, "la session est terminée"
	case proto.StateUnavailable:
		return proto.CodeSessionUnavailable, "l'adaptateur de la session n'est pas connecté"
	}
	if e.adapter == nil {
		return proto.CodeSessionUnavailable, "l'adaptateur de la session n'est pas connecté"
	}
	return "", ""
}

// checkPrompt rend un code de rejet si l'instruction ne peut pas viser la
// session.
func checkPrompt(e *entry, p proto.Prompt) (code, msg string) {
	if code, msg := checkLive(e); code != "" {
		return code, msg
	}
	switch p.Delivery {
	case proto.DeliveryStandard:
	case proto.DeliverySteer:
		if !e.info.HasCapability(proto.CapSteer) {
			return proto.CodeCapabilityMissing, "la session ne déclare pas la capacité " + proto.CapSteer
		}
	case proto.DeliveryFollowUp:
		if !e.info.HasCapability(proto.CapFollowUp) {
			return proto.CodeCapabilityMissing, "la session ne déclare pas la capacité " + proto.CapFollowUp
		}
	default:
		return proto.CodeBadRequest, "mode de livraison inconnu : " + p.Delivery
	}
	empty := true
	for _, c := range p.Content {
		switch c.Type {
		case proto.ContentText:
			if strings.TrimSpace(c.Text) != "" {
				empty = false
			}
		case proto.ContentImage:
			if !e.info.HasCapability(proto.CapImages) {
				return proto.CodeCapabilityMissing, "la session ne déclare pas la capacité " + proto.CapImages
			}
			if c.Data == "" || c.MimeType == "" {
				return proto.CodeBadRequest, "image sans données ou sans type"
			}
			empty = false
		case proto.ContentFile:
			// Une instruction peut ne joindre que des fichiers (F08-08).
			if !e.info.HasCapability(proto.CapFileUpload) {
				return proto.CodeCapabilityMissing, "la session ne déclare pas la capacité " + proto.CapFileUpload
			}
			if c.File == nil || strings.TrimSpace(c.File.ID) == "" {
				return proto.CodeBadRequest, "pièce jointe sans identifiant de fichier"
			}
			empty = false
		default:
			return proto.CodeBadRequest, "contenu d'instruction inconnu : " + c.Type
		}
	}
	if empty {
		return proto.CodeBadRequest, "instruction vide"
	}
	return "", ""
}

// remember retient une commande. Au-delà de MaxCommands, les commandes
// finalisées les plus anciennes ne gardent que leur accusé final (pierres
// tombales, bornées par MaxTombstones) ; une commande en attente n'est
// jamais évincée.
func (r *Registry) remember(e *entry, c *command) {
	e.commands[c.ack.CommandID] = c
	e.order = append(e.order, c.ack.CommandID)
	r.saveCommand(e.info.ID, c.ack)
	if len(e.commands) <= r.opts.MaxCommands {
		return
	}
	kept := make([]string, 0, len(e.order))
	for _, id := range e.order {
		old := e.commands[id]
		if len(e.commands) > r.opts.MaxCommands && old.ack.Status != proto.AckReceived {
			delete(e.commands, id)
			e.tombs[id] = old.ack
			e.tombOrder = append(e.tombOrder, id)
			continue
		}
		kept = append(kept, id)
	}
	e.order = kept
	r.trimTombs(e)
}

// trimTombs oublie les pierres tombales au-delà de MaxTombstones.
func (r *Registry) trimTombs(e *entry) {
	var gone []string
	for len(e.tombOrder) > r.opts.MaxTombstones {
		gone = append(gone, e.tombOrder[0])
		delete(e.tombs, e.tombOrder[0])
		e.tombOrder = e.tombOrder[1:]
	}
	if len(gone) > 0 {
		if err := r.opts.Store.DeleteCommands(e.info.ID, gone); err != nil {
			r.opts.Logger.Error("oubli de commandes impossible", "session", e.info.ID, "err", err)
		}
	}
}

// saveCommand enregistre l'accusé d'une commande, pour que l'idempotence
// survive à un redémarrage du démon.
func (r *Registry) saveCommand(sessionID string, ack proto.CommandAck) {
	ack.SessionID = sessionID
	if err := r.opts.Store.SaveCommand(sessionID, ack); err != nil {
		r.opts.Logger.Error("enregistrement de commande impossible", "session", sessionID, "err", err)
	}
}

// loadCommands recharge les commandes d'une session au démarrage. Une
// commande encore en attente d'accusé ne le recevra jamais : l'adaptateur
// qui l'avait reçue était relié à l'ancien démon. Elle est close par un
// rejet au résultat inconnu, que reçoit tout renvoi de la même commande.
func (r *Registry) loadCommands(e *entry, acks []proto.CommandAck) {
	for _, ack := range acks {
		if ack.Status == proto.AckReceived {
			ack.Status, ack.Code = proto.AckRejected, proto.CodeSessionUnavailable
			ack.Message = "le démon a redémarré avant l'accusé de la commande : résultat inconnu"
			r.saveCommand(e.info.ID, ack)
		}
		if _, dup := e.tombs[ack.CommandID]; !dup {
			e.tombOrder = append(e.tombOrder, ack.CommandID)
		}
		e.tombs[ack.CommandID] = ack
	}
	r.trimTombs(e)
}

// Ack reçoit l'accusé de l'adaptateur pour une commande qu'il a reçue.
func (r *Registry) Ack(sessionID string, a Adapter, ack proto.CommandAck) error {
	if ack.Status != proto.AckAccepted && ack.Status != proto.AckRejected {
		return errorf(proto.CodeBadRequest, "état d'accusé invalide : %s", ack.Status)
	}
	if ack.Status == proto.AckRejected && ack.Code == "" {
		ack.Code = proto.CodeAgentRejected
	}
	r.mu.Lock()
	_, err := r.current(sessionID, a)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	r.resolve(sessionID, ack.CommandID, ack)
	return nil
}

// resolve fixe l'état final d'une commande encore reçue et prévient ceux qui
// attendent.
func (r *Registry) resolve(sessionID, commandID string, ack proto.CommandAck) {
	r.mu.Lock()
	e, ok := r.sessions[sessionID]
	if !ok {
		r.mu.Unlock()
		return
	}
	c, ok := e.commands[commandID]
	if !ok {
		r.mu.Unlock()
		return
	}
	done := r.finalize(c, ack)
	r.mu.Unlock()
	r.drainAll(done)
}

// finalize fixe l'état final d'une commande encore reçue et met l'accusé en
// file pour chaque attente, sous le verrou. Il rend les commandes finalisées,
// celle-ci et celles qu'elle entraîne, dont l'appelant livre les accusés par
// drain une fois le verrou rendu ; rien si la commande était déjà
// finalisée.
func (r *Registry) finalize(c *command, ack proto.CommandAck) []*command {
	if c.ack.Status != proto.AckReceived {
		return nil
	}
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	if c.release != nil {
		c.release()
		c.release = nil
	}
	c.ack.Status, c.ack.Code, c.ack.Message, c.ack.Resolution = ack.Status, ack.Code, ack.Message, ack.Resolution
	var cascade []*command
	if c.approval != "" {
		cascade = r.approvalCommandDone(c)
	}
	r.saveCommand(c.ack.SessionID, c.ack)
	for _, n := range c.notify {
		c.queue = append(c.queue, delivery{n, c.ack})
	}
	c.notify = nil
	done := []*command{c}
	for _, w := range cascade {
		done = append(done, r.finalize(w, ack)...)
	}
	return done
}

// failPending clôt par un rejet les commandes encore en attente d'une
// session, sous le verrou. L'appelant livre les accusés par drain une fois
// le verrou rendu.
func (r *Registry) failPending(e *entry, code, msg string) []*command {
	var out []*command
	for _, id := range e.order {
		if c := e.commands[id]; c != nil {
			out = append(out, r.finalize(c, proto.CommandAck{Status: proto.AckRejected, Code: code, Message: msg})...)
		}
	}
	return out
}

func (r *Registry) drainAll(cs []*command) {
	for _, c := range cs {
		r.drain(c)
	}
}
