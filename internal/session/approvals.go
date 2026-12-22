package session

import (
	"strings"

	"github.com/bornholm/teskatl/proto"
)

// Demandes d'approbation et interruptions.
//
// Le registre ne décide jamais d'une demande. Il la journalise, la présente
// aux clients, transmet à l'adaptateur la première décision reçue et fait
// attendre les suivantes. L'adaptateur arbitre entre cette décision, son
// interface locale, l'échéance et l'interruption du tour, puis rend l'issue
// appliquée (approval_result) : c'est elle qui fixe l'accusé de chaque
// décision (RG-013, RG-014). Aucune perte de connexion, aucun délai, aucun
// redémarrage ne produit d'acceptation (PF-08) : faute d'issue, une décision
// est rejetée au résultat inconnu, et la demande reste en attente tant que
// l'adaptateur la maintient.

// maxResolved borne le nombre d'issues gardées par session pour répondre aux
// décisions tardives.
const maxResolved = 256

// pendingApproval est une demande en attente d'issue.
type pendingApproval struct {
	approval proto.Approval
	// inflight est la décision transmise à l'adaptateur, sans issue encore.
	inflight *command
	// waiters sont les décisions reçues ensuite : elles attendent l'issue.
	waiters []*command
}

// Reply soumet la décision d'un client sur une demande d'approbation. Les
// accusés passent par notify, comme pour Submit : "received", puis
// "accepted" si l'adaptateur applique cette décision, "rejected" sinon, avec
// l'issue effective quand la demande est tranchée par ailleurs.
func (r *Registry) Reply(p proto.ApprovalReply, origin proto.Origin, notify Notify) {
	out := proto.ApprovalReply{CommandID: p.CommandID, ApprovalID: p.ApprovalID, Decision: p.Decision, Origin: &origin}
	r.submit(submission{
		sessionID: p.SessionID,
		commandID: p.CommandID,
		notify:    notify,
		check: func(e *entry) (string, string, *proto.Resolution) {
			return r.checkReply(e, p)
		},
		admit: func(e *entry, c *command) bool {
			c.approval = p.ApprovalID
			pa := e.approvals[p.ApprovalID]
			if pa.inflight != nil {
				// Une décision est déjà partie : celle-ci attend l'issue.
				pa.waiters = append(pa.waiters, c)
				return false
			}
			pa.inflight = c
			return true
		},
		out: &out,
	})
}

func (r *Registry) checkReply(e *entry, p proto.ApprovalReply) (string, string, *proto.Resolution) {
	if p.Decision != proto.DecisionAccept && p.Decision != proto.DecisionDeny {
		return proto.CodeBadRequest, "décision inconnue : " + p.Decision, nil
	}
	if strings.TrimSpace(p.ApprovalID) == "" {
		return proto.CodeBadRequest, "décision sans demande d'approbation", nil
	}
	if !e.info.HasCapability(proto.CapApprovals) {
		return proto.CodeCapabilityMissing, "la session ne déclare pas la capacité " + proto.CapApprovals, nil
	}
	if _, ok := e.approvals[p.ApprovalID]; !ok {
		if res, ok := e.resolved[p.ApprovalID]; ok {
			return proto.CodeApprovalResolved, "la demande " + p.ApprovalID + " est déjà tranchée : " + res.Outcome, &res
		}
		known, err := r.opts.Store.HasKeys(e.info.ID, []EventKey{{proto.EventApprovalResolved, p.ApprovalID}})
		if err == nil && known[0] {
			return proto.CodeApprovalResolved, "la demande " + p.ApprovalID + " est déjà tranchée", nil
		}
		return proto.CodeUnknownApproval, "aucune demande d'approbation " + p.ApprovalID + " dans la session", nil
	}
	// La session est vivante : une décision n'attend pas un adaptateur
	// absent, elle serait rejouée plus tard sans que le client le sache
	// (RG-022).
	if code, msg := checkLive(e); code != "" {
		return code, msg, nil
	}
	return "", "", nil
}

// Cancel soumet l'interruption d'un tour. Elle est rejetée (turn_ended) si
// le tour visé n'est plus en cours, sans rien interrompre (F09-11).
func (r *Registry) Cancel(p proto.Cancel, origin proto.Origin, notify Notify) {
	out := proto.Cancel{CommandID: p.CommandID, TurnID: p.TurnID, Origin: &origin}
	r.submit(submission{
		sessionID: p.SessionID,
		commandID: p.CommandID,
		notify:    notify,
		check: func(e *entry) (string, string, *proto.Resolution) {
			if strings.TrimSpace(p.TurnID) == "" {
				return proto.CodeBadRequest, "interruption sans tour visé", nil
			}
			if code, msg := checkLive(e); code != "" {
				return code, msg, nil
			}
			if !e.info.HasCapability(proto.CapCancel) {
				return proto.CodeCapabilityMissing, "la session ne déclare pas la capacité " + proto.CapCancel, nil
			}
			// Le démon tranche seul quand il connaît le tour en cours ;
			// sinon l'adaptateur vérifie.
			if e.turnKnown && e.turn != p.TurnID {
				if e.turn == "" {
					return proto.CodeTurnEnded, "le tour " + p.TurnID + " est terminé : aucun tour en cours", nil
				}
				return proto.CodeTurnEnded, "le tour " + p.TurnID + " est terminé : le tour en cours est " + e.turn, nil
			}
			return "", "", nil
		},
		out: &out,
	})
}

// RequestApproval journalise une demande d'approbation de l'adaptateur,
// numérotée seq dans son flux (0 : sans numéro). Une demande déjà en
// attente ou déjà tranchée est ignorée : c'est un renvoi.
func (r *Registry) RequestApproval(sessionID string, a Adapter, ap proto.Approval, seq uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.current(sessionID, a)
	if err != nil {
		return err
	}
	src, dup := e.numbered(seq)
	if dup {
		r.traceDup(e, seq)
		return nil
	}
	if err := checkApproval(e, ap); err != nil {
		r.skip(e, src)
		return err
	}
	if _, pending := e.approvals[ap.ID]; pending {
		r.skip(e, src)
		return nil
	}
	if _, done := e.resolved[ap.ID]; done {
		r.skip(e, src)
		return nil
	}
	known, err := r.opts.Store.HasKeys(e.info.ID, []EventKey{{proto.EventApprovalResolved, ap.ID}})
	if err != nil {
		return errorf(proto.CodeInternal, "lecture du journal impossible : %v", err)
	}
	if known[0] {
		r.skip(e, src)
		return nil
	}
	ap.Resolution = nil
	now := r.opts.Now().UTC()
	ap.RequestedAt = &now
	cp := ap
	// La demande n'existe qu'une fois journalisée : en cas d'échec, ni la
	// description de la session ni les clients ne la voient, et le flux
	// n'avance pas (même règle que PublishSeq).
	if _, err := r.append(e, proto.Event{
		Kind: proto.EventApprovalRequested, TurnID: ap.TurnID, Key: ap.ID, Approval: &cp,
		Origin: &proto.Origin{Kind: proto.OriginDaemon},
	}, src); err != nil {
		return errorf(proto.CodeInternal, "journalisation impossible : %v", err)
	}
	// Le verrou est tenu depuis le début : aucun abonné ne peut lire la
	// description entre l'écriture et l'enregistrement en mémoire.
	e.approvals[ap.ID] = &pendingApproval{approval: ap}
	e.approvalOrder = append(e.approvalOrder, ap.ID)
	e.syncApprovals()
	r.save(e)
	r.refreshState(e)
	return nil
}

func checkApproval(e *entry, ap proto.Approval) error {
	if !e.info.HasCapability(proto.CapApprovals) {
		return errorf(proto.CodeCapabilityMissing, "la session ne déclare pas la capacité %s", proto.CapApprovals)
	}
	if strings.TrimSpace(ap.ID) == "" {
		return errorf(proto.CodeBadRequest, "demande d'approbation sans identifiant")
	}
	switch ap.Source {
	case proto.ApprovalSourceAgent, proto.ApprovalSourcePolicy:
	default:
		return errorf(proto.CodeBadRequest, "origine de demande inconnue : %q", ap.Source)
	}
	if ap.ToolCall == nil || ap.ToolCall.ID == "" || ap.ToolCall.Name == "" {
		return errorf(proto.CodeBadRequest, "demande d'approbation sans appel d'outil")
	}
	return nil
}

// checkResolution refuse une issue invalide : elle n'est ni journalisée ni
// prise pour une décision (PF-08).
func checkResolution(res proto.Resolution) error {
	switch res.Outcome {
	case proto.OutcomeAccepted, proto.OutcomeDenied, proto.OutcomeExpired, proto.OutcomeCancelled:
	default:
		return errorf(proto.CodeBadRequest, "issue de demande inconnue : %q", res.Outcome)
	}
	switch res.DecidedBy.Kind {
	case proto.DeciderLocalUI, proto.DeciderClient, proto.DeciderExpiry, proto.DeciderCancellation:
	default:
		return errorf(proto.CodeBadRequest, "décideur inconnu : %q", res.DecidedBy.Kind)
	}
	if res.Outcome == proto.OutcomeAccepted && res.DecidedBy.Kind != proto.DeciderLocalUI && res.DecidedBy.Kind != proto.DeciderClient {
		return errorf(proto.CodeBadRequest, "une acceptation vient d'une personne, pas de %s", res.DecidedBy.Kind)
	}
	return nil
}

// ResolveApproval journalise l'issue d'une demande rendue par l'adaptateur,
// numérotée seq dans son flux, et accuse les décisions des clients qui la
// visaient.
func (r *Registry) ResolveApproval(sessionID string, a Adapter, approvalID string, res proto.Resolution, seq uint64) error {
	var done []*command
	defer func() { r.drainAll(done) }()
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.current(sessionID, a)
	if err != nil {
		return err
	}
	src, dup := e.numbered(seq)
	if dup {
		r.traceDup(e, seq)
		return nil
	}
	if err := checkResolution(res); err != nil {
		r.skip(e, src)
		return err
	}
	if _, pending := e.approvals[approvalID]; !pending {
		r.skip(e, src)
		if _, ok := e.resolved[approvalID]; ok {
			// Renvoi d'une issue déjà journalisée.
			return nil
		}
		return errorf(proto.CodeUnknownApproval, "issue d'une demande inconnue : %s", approvalID)
	}
	done, err = r.settle(e, approvalID, res, src)
	return err
}

// settle clôt une demande en attente sous le verrou : il journalise l'issue,
// met à jour l'état et finalise les décisions des clients. L'appelant livre
// les accusés des commandes rendues.
//
// Coût sous le verrou : outre l'issue et la description de la session,
// chaque décision finalisée (celle en vol et chaque décision en attente
// derrière elle) est enregistrée par finalize, soit une écriture de
// stockage de plus par décision, verrou tenu. Le verrou étant commun à
// toutes les sessions (voir Store), un stockage lent retarde alors les
// autres sessions. C'est assumé, comme pour remember : en cours de vie, un
// renvoi de la commande lit l'accusé en mémoire, mais l'accusé enregistré
// est celui que retrouve le démon après un redémarrage ; l'écrire dans la
// même section critique que l'issue journalisée garde les écritures d'une
// commande dans l'ordre (reçue, puis finale) et cohérentes avec le journal,
// sans course avec la suppression de la session. Sortir ces écritures du
// verrou demanderait de garantir cet ordre autrement. Le nombre de
// décisions en attente sur une demande est petit en pratique (une par
// client).
func (r *Registry) settle(e *entry, approvalID string, res proto.Resolution, src *Source) ([]*command, error) {
	pa := e.approvals[approvalID]
	delete(e.approvals, approvalID)
	for i, id := range e.approvalOrder {
		if id == approvalID {
			e.approvalOrder = append(e.approvalOrder[:i:i], e.approvalOrder[i+1:]...)
			break
		}
	}
	e.syncApprovals()
	e.resolved[approvalID] = res
	e.resolvedOrder = append(e.resolvedOrder, approvalID)
	for len(e.resolvedOrder) > maxResolved {
		delete(e.resolved, e.resolvedOrder[0])
		e.resolvedOrder = e.resolvedOrder[1:]
	}
	ap := pa.approval
	ap.Resolution = &res
	_, err := r.append(e, proto.Event{
		Kind: proto.EventApprovalResolved, TurnID: ap.TurnID, Key: ap.ID, Approval: &ap,
		Origin: &proto.Origin{Kind: proto.OriginDaemon},
	}, src)
	r.save(e)
	r.refreshState(e)

	var done []*command
	resCopy := res
	late := proto.CommandAck{
		Status: proto.AckRejected, Code: proto.CodeApprovalResolved, Resolution: &resCopy,
		Message: "la demande " + approvalID + " a été tranchée par " + deciderLabel(res.DecidedBy) + " : " + res.Outcome,
	}
	if c := pa.inflight; c != nil {
		ack := late
		if res.DecidedBy.Kind == proto.DeciderClient && res.DecidedBy.CommandID == c.ack.CommandID {
			ack = proto.CommandAck{Status: proto.AckAccepted, Resolution: &resCopy}
		}
		done = append(done, r.finalize(c, ack)...)
	}
	for _, w := range pa.waiters {
		done = append(done, r.finalize(w, late)...)
	}
	if err != nil {
		return done, errorf(proto.CodeInternal, "journalisation impossible : %v", err)
	}
	return done, nil
}

func deciderLabel(d proto.Decider) string {
	switch d.Kind {
	case proto.DeciderLocalUI:
		return "l'interface locale"
	case proto.DeciderClient:
		if d.Client != "" {
			return "le client " + d.Client
		}
		return "un client"
	case proto.DeciderExpiry:
		return "l'expiration"
	case proto.DeciderCancellation:
		return "l'annulation"
	}
	return d.Kind
}

// cancelApprovals clôt comme annulées toutes les demandes en attente, sous
// le verrou : l'adaptateur ne les maintient plus.
func (r *Registry) cancelApprovals(e *entry, reason string) []*command {
	var done []*command
	for len(e.approvalOrder) > 0 {
		id := e.approvalOrder[0]
		cmds, _ := r.settle(e, id, proto.Resolution{
			Outcome: proto.OutcomeCancelled, DecidedBy: proto.Decider{Kind: proto.DeciderCancellation}, Reason: reason,
		}, nil)
		done = append(done, cmds...)
	}
	return done
}

// approvalCommandDone détache une décision finalisée de sa demande, sous le
// verrou. Si c'était la décision transmise et que la demande reste en
// attente (l'adaptateur l'a rejetée, n'a pas répondu à temps ou a disparu),
// les décisions qui attendaient derrière elle reçoivent le même sort : elles
// n'ont pas été transmises, le client peut les renvoyer.
func (r *Registry) approvalCommandDone(c *command) []*command {
	e, ok := r.sessions[c.ack.SessionID]
	if !ok {
		return nil
	}
	pa, ok := e.approvals[c.approval]
	if !ok {
		return nil
	}
	if pa.inflight == c {
		pa.inflight = nil
		waiters := pa.waiters
		pa.waiters = nil
		return waiters
	}
	for i, w := range pa.waiters {
		if w == c {
			pa.waiters = append(pa.waiters[:i:i], pa.waiters[i+1:]...)
			break
		}
	}
	return nil
}

// syncApprovals recopie les demandes en attente dans la description de la
// session, dans l'ordre de leur arrivée.
func (e *entry) syncApprovals() {
	if len(e.approvalOrder) == 0 {
		e.info.Approvals = nil
		return
	}
	out := make([]proto.Approval, 0, len(e.approvalOrder))
	for _, id := range e.approvalOrder {
		out = append(out, e.approvals[id].approval)
	}
	e.info.Approvals = out
}

// refreshState tire l'état d'une session raccordée de ses demandes en
// attente et de son tour.
func (r *Registry) refreshState(e *entry) {
	if e.info.State == proto.StateEnded || e.adapter == nil {
		return
	}
	switch {
	case len(e.approvalOrder) > 0:
		r.setState(e, proto.StateAwaitingApproval)
	case e.running:
		r.setState(e, proto.StateRunning)
	default:
		r.setState(e, proto.StateIdle)
	}
}
