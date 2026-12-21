package session

import (
	"strings"

	"github.com/bornholm/teskatl/proto"
)

// Notify reçoit les accusés d'une commande : d'abord "received" ou
// "rejected", puis "accepted" ou "rejected" quand l'adaptateur répond.
type Notify func(proto.CommandAck)

// Submit soumet une instruction à la session qu'elle vise. Les accusés
// passent tous par notify, dans l'ordre. Une commande déjà reçue n'est pas
// appliquée une seconde fois : notify reçoit son état courant, puis la suite
// si elle est encore en attente.
func (r *Registry) Submit(p proto.Prompt, origin proto.Origin, notify Notify) {
	ack := proto.CommandAck{CommandID: p.CommandID, SessionID: p.SessionID}
	reject := func(code, msg string) {
		ack.Status, ack.Code, ack.Message = proto.AckRejected, code, msg
		notify(ack)
	}
	if strings.TrimSpace(p.CommandID) == "" {
		reject(proto.CodeBadRequest, "commande sans identifiant d'idempotence")
		return
	}
	if p.Delivery == "" {
		p.Delivery = proto.DeliveryStandard
	}

	r.mu.Lock()
	e, ok := r.sessions[p.SessionID]
	if !ok {
		r.mu.Unlock()
		reject(proto.CodeUnknownSession, "session inconnue : "+p.SessionID)
		return
	}
	if c, dup := e.commands[p.CommandID]; dup {
		cur := c.ack
		if cur.Status == proto.AckReceived {
			c.notify = append(c.notify, notify)
		}
		r.mu.Unlock()
		notify(cur)
		return
	}
	if code, msg := checkPrompt(e, p); code != "" {
		// Un rejet est retenu lui aussi : la même commande renvoyée reçoit
		// le même rejet.
		ack.Status, ack.Code, ack.Message = proto.AckRejected, code, msg
		r.remember(e, &command{ack: ack})
		r.mu.Unlock()
		notify(ack)
		return
	}
	ack.Status = proto.AckReceived
	c := &command{ack: ack, notify: []func(proto.CommandAck){notify}}
	r.remember(e, c)
	a := e.adapter
	r.mu.Unlock()

	notify(ack)
	out := p
	out.SessionID = ""
	out.Origin = &origin
	if err := a.Send(&out); err != nil {
		r.resolve(p.SessionID, p.CommandID, proto.CommandAck{
			Status: proto.AckRejected, Code: proto.CodeSessionUnavailable,
			Message: "transmission à l'adaptateur impossible : " + err.Error(),
		})
	}
}

// checkPrompt rend un code de rejet si la commande ne peut pas viser la
// session.
func checkPrompt(e *entry, p proto.Prompt) (code, msg string) {
	switch e.info.State {
	case proto.StateEnded:
		return proto.CodeSessionEnded, "la session est terminée"
	case proto.StateUnavailable:
		return proto.CodeSessionUnavailable, "l'adaptateur de la session n'est pas connecté"
	}
	if e.adapter == nil {
		return proto.CodeSessionUnavailable, "l'adaptateur de la session n'est pas connecté"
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
		default:
			return proto.CodeBadRequest, "contenu d'instruction inconnu : " + c.Type
		}
	}
	if empty {
		return proto.CodeBadRequest, "instruction vide"
	}
	return "", ""
}

func (r *Registry) remember(e *entry, c *command) {
	e.commands[c.ack.CommandID] = c
	e.order = append(e.order, c.ack.CommandID)
	for len(e.order) > r.opts.MaxCommands {
		delete(e.commands, e.order[0])
		e.order = e.order[1:]
	}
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
	if !ok || c.ack.Status != proto.AckReceived {
		r.mu.Unlock()
		return
	}
	c.ack.Status, c.ack.Code, c.ack.Message = ack.Status, ack.Code, ack.Message
	final := c.ack
	notify := c.notify
	c.notify = nil
	r.mu.Unlock()
	for _, n := range notify {
		n(final)
	}
}
