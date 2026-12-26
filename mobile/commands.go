package mobile

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bornholm/teskatl/internal/remote/client"
	"github.com/bornholm/teskatl/proto"
)

// NewCommandID rend un identifiant de commande neuf, tiré au hasard.
func NewCommandID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "m-" + hex.EncodeToString(b)
}

func pendingState(s string) bool {
	return s == CommandQueued || s == CommandSending || s == CommandReceived
}

// SendInstruction soumet une instruction à une session et rend la
// commande créée (command). L'instruction est gardée dans la file d'envoi
// avec son identifiant (commandID, NewCommandID si vide), puis transmise
// dès que la machine est connectée, dans l'ordre de soumission ; ses états
// arrivent par OnCommand. Un second appel avec le même identifiant ne crée
// rien et rend la commande existante (F08-14).
//
// delivery vaut "standard" (défaut), "steer" (réorienter le tour en
// cours) ou "follow_up" (traiter après le tour en cours). Une
// réorientation n'est jamais mise en file : hors connexion, elle échoue
// aussitôt (machine_unreachable), et elle échoue aussi (turn_ended) si
// targetTurn n'est plus le tour en cours au moment de l'envoi.
//
// Une instruction refusée sur le téléphone (session terminée connue,
// réorientation hors ligne) est rendue en état failed, avec son motif :
// son texte reste disponible.
func (c *Core) SendInstruction(machineID, sessionID, commandID, text, delivery, targetTurn string) (string, error) {
	return c.sendInstruction(machineID, sessionID, commandID, text, delivery, targetTurn, nil)
}

// SendInstructionWithFiles fait comme SendInstruction avec des pièces
// jointes : transferIDsJSON est un tableau JSON d'identifiants de
// transferts créés par SendFile pour la même session. Le texte peut être
// vide : l'instruction ne porte alors que les fichiers (un fichier envoyé
// seul). L'instruction est gardée en file comme les autres et ne part
// qu'une fois toutes ses pièces jointes vérifiées par la machine (F14-11),
// dans l'ordre de la file ; si l'une échoue ou est annulée, l'instruction
// est rendue failed (attachment_failed). Une réorientation (steer) exige
// des pièces jointes déjà vérifiées (attachment_pending sinon). Un
// transfert ne se joint qu'à une instruction à la fois (transfer_in_use).
func (c *Core) SendInstructionWithFiles(machineID, sessionID, commandID, text, delivery, targetTurn, transferIDsJSON string) (string, error) {
	ids, err := parseTransferIDs(transferIDsJSON)
	if err != nil {
		return "", err
	}
	return c.sendInstruction(machineID, sessionID, commandID, text, delivery, targetTurn, ids)
}

func (c *Core) sendInstruction(machineID, sessionID, commandID, text, delivery, targetTurn string, attachments []string) (string, error) {
	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()
	cmd, err := c.createCommandLocked(machineID, sessionID, commandID, text, delivery, targetTurn, attachments, "")
	if err != nil {
		return "", err
	}
	return mustJSON(cmd), nil
}

// createCommandLocked crée et garde une commande, sous cmdMu. replaces est
// la commande qu'elle remplace (RetryCommand) : ses pièces jointes peuvent
// passer à la nouvelle.
func (c *Core) createCommandLocked(machineID, sessionID, commandID, text, delivery, targetTurn string, attachments []string, replaces string) (*commandView, error) {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return nil, err
	}
	if sessionID == "" {
		return nil, errorf(CodeBadRequest, "session manquante")
	}
	if strings.TrimSpace(text) == "" && len(attachments) == 0 {
		return nil, errorf(CodeBadRequest, "instruction vide")
	}
	switch delivery {
	case "":
		delivery = proto.DeliveryStandard
	case proto.DeliveryStandard, proto.DeliverySteer, proto.DeliveryFollowUp:
	default:
		return nil, errorf(CodeBadRequest, "mode de livraison inconnu : %s", delivery)
	}
	if commandID == "" {
		commandID = NewCommandID()
	}
	if old, err := c.st.command(commandID); err != nil {
		return nil, err
	} else if old != nil {
		if old.MachineID != machineID || old.SessionID != sessionID {
			return nil, errorf(CodeBadRequest, "identifiant de commande déjà employé pour une autre session")
		}
		return old, nil
	}
	now := time.Now().UTC()
	cmd := &commandView{
		ID: commandID, MachineID: machineID, SessionID: sessionID, Text: text,
		Delivery: delivery, TargetTurn: targetTurn, State: CommandQueued,
		CreatedAt: now, UpdatedAt: now, Attachments: attachments,
	}
	c.tmu.Lock()
	defer c.tmu.Unlock()
	ready, err := c.checkAttachments(machineID, sessionID, commandID, replaces, attachments)
	if err != nil {
		return nil, err
	}
	if sv, ok := ml.session(sessionID); ok && (sv.Gone || sv.State == proto.StateEnded) {
		cmd.State, cmd.Undeliverable = CommandFailed, true
		cmd.Failure = &failure{Code: proto.CodeSessionEnded}
	} else if delivery == proto.DeliverySteer && !ml.connected() {
		cmd.State = CommandFailed
		cmd.Failure = &failure{Code: CodeMachineUnreachable, Message: "une réorientation n'est pas mise en file"}
	} else if delivery == proto.DeliverySteer && !ready {
		cmd.State = CommandFailed
		cmd.Failure = &failure{Code: CodeAttachmentPending, Message: "une réorientation ne part qu'avec des pièces jointes vérifiées"}
	}
	if err := c.st.putCommand(cmd); err != nil {
		return nil, err
	}
	var bound []*transferView
	if cmd.State == CommandQueued {
		bound = c.bindAttachments(attachments, commandID)
	}
	c.emitCommand(cmd)
	for _, t := range bound {
		c.emitTransfer(t)
	}
	ml.poke()
	return cmd, nil
}

func (c *Core) emitCommand(cmd *commandView) {
	js := mustJSON(cmd)
	c.disp.post(func(l Listener) { l.OnCommand(js) })
}

// Commands rend les commandes de ce téléphone pour une session, dans
// l'ordre de soumission (tableau de command).
func (c *Core) Commands(machineID, sessionID string) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	list, err := c.st.commands(func(cmd *commandView) bool {
		return cmd.MachineID == machineID && cmd.SessionID == sessionID
	})
	if err != nil {
		return "", err
	}
	return mustJSON(list), nil
}

// Outbox rend la file d'envoi : les commandes de toutes les machines pas
// encore arrivées à leur issue (queued, sending, received), dans l'ordre
// (tableau de command).
func (c *Core) Outbox() (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	list, err := c.st.commands(func(cmd *commandView) bool { return pendingState(cmd.State) })
	if err != nil {
		return "", err
	}
	return mustJSON(list), nil
}

// DeleteCommand retire une commande encore en file (queued) ou arrivée à
// son issue. Une commande en cours de transmission ne peut pas l'être
// (command_in_flight). OnCommand reçoit la commande avec deleted à vrai.
func (c *Core) DeleteCommand(commandID string) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()
	cmd, err := c.st.command(commandID)
	if err != nil {
		return err
	}
	if cmd == nil {
		return errorf(CodeUnknownCommand, "commande inconnue : %s", commandID)
	}
	if cmd.State == CommandSending || cmd.State == CommandReceived {
		return errorf(CodeCommandInFlight, "commande en cours de transmission")
	}
	if err := c.st.deleteCommands(func(x *commandView) bool { return x.ID == commandID }); err != nil {
		return err
	}
	c.releaseAttachments(cmd)
	cmd.Deleted = true
	c.emitCommand(cmd)
	return nil
}

// RetryCommand remplace une commande arrivée à un échec (rejected,
// failed, unknown) par une nouvelle, de même texte et de même
// destination, avec un nouvel identifiant (newCommandID, NewCommandID si
// vide), mise en fin de file. Rend la nouvelle commande (command). Une
// commande au résultat inconnu a pu être traitée : la relancer est un
// choix de l'utilisateur, jamais automatique.
func (c *Core) RetryCommand(commandID, newCommandID string) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	if newCommandID == "" {
		newCommandID = NewCommandID()
	}
	c.cmdMu.Lock()
	cmd, err := c.st.command(commandID)
	if err != nil {
		c.cmdMu.Unlock()
		return "", err
	}
	if cmd == nil {
		c.cmdMu.Unlock()
		return "", errorf(CodeUnknownCommand, "commande inconnue : %s", commandID)
	}
	switch cmd.State {
	case CommandRejected, CommandFailed, CommandUnknown:
	default:
		c.cmdMu.Unlock()
		return "", errorf(CodeBadRequest, "seule une commande en échec se relance (état %s)", cmd.State)
	}
	if dup, err := c.st.command(newCommandID); err != nil || dup != nil {
		c.cmdMu.Unlock()
		if err != nil {
			return "", err
		}
		return "", errorf(CodeBadRequest, "identifiant de commande déjà employé")
	}
	// La nouvelle commande d'abord : si sa création échoue, l'ancienne
	// reste telle quelle, texte compris. Puis l'ancienne est retirée, sous
	// le même verrou : la file montre toujours l'une ou l'autre.
	defer c.cmdMu.Unlock()
	created, err := c.createCommandLocked(cmd.MachineID, cmd.SessionID, newCommandID, cmd.Text, cmd.Delivery, cmd.TargetTurn, cmd.Attachments, commandID)
	if err != nil {
		return "", err
	}
	if err := c.st.deleteCommands(func(x *commandView) bool { return x.ID == commandID }); err != nil {
		return "", err
	}
	old := *cmd
	old.Deleted = true
	c.emitCommand(&old)
	return mustJSON(created), nil
}

// flushOutbox transmet les commandes de la machine, une à une, dans
// l'ordre, tant qu'elle est connectée. Une commande dont l'accusé final
// n'est pas arrivé (coupure) est renvoyée avec le même identifiant : le
// démon ne l'applique qu'une fois et rend son état.
func (ml *machineLink) flushOutbox() {
	c := ml.c
	for ml.ctx.Err() == nil && ml.connected() {
		list, err := c.st.commands(func(cmd *commandView) bool {
			return cmd.MachineID == ml.id && pendingState(cmd.State)
		})
		if err != nil || len(list) == 0 {
			return
		}
		if !ml.deliver(list[0].ID) {
			return
		}
	}
}

// deliver transmet une commande ; false si elle reste à transmettre.
func (ml *machineLink) deliver(id string) bool {
	c := ml.c
	c.cmdMu.Lock()
	cmd, err := c.st.command(id)
	if err != nil || cmd == nil || !pendingState(cmd.State) {
		c.cmdMu.Unlock()
		return err == nil
	}
	if cmd.State == CommandQueued {
		// Vérification de la session avant la première transmission
		// (F13-10) : la liste vient d'être relevée.
		sv, ok := ml.session(cmd.SessionID)
		var f *failure
		switch {
		case !ok || sv.Gone:
			f = &failure{Code: proto.CodeUnknownSession}
		case sv.State == proto.StateEnded:
			f = &failure{Code: proto.CodeSessionEnded}
		case cmd.Delivery == proto.DeliverySteer && cmd.TargetTurn != "" && sv.TurnID != cmd.TargetTurn:
			f = &failure{Code: proto.CodeTurnEnded}
		}
		if f == nil && len(cmd.Attachments) > 0 {
			// Les pièces jointes d'abord : l'instruction attend leur
			// vérification, à son rang dans la file.
			_, ready, af := c.attachmentContent(cmd)
			if af != nil {
				f = af
			} else if !ready {
				c.cmdMu.Unlock()
				return false
			}
		}
		if f != nil {
			cmd.State, cmd.Failure, cmd.UpdatedAt = CommandFailed, f, time.Now().UTC()
			cmd.Undeliverable = f.Code != proto.CodeTurnEnded && f.Code != CodeAttachmentFailed
			err := c.st.putCommand(cmd)
			c.cmdMu.Unlock()
			c.emitCommand(cmd)
			return err == nil
		}
		cmd.State = CommandSending
	}
	cmd.Attempts++
	cmd.UpdatedAt = time.Now().UTC()
	if err := c.st.putCommand(cmd); err != nil {
		c.cmdMu.Unlock()
		return false
	}
	c.cmdMu.Unlock()
	c.emitCommand(cmd)
	if h := afterSendingHook; h != nil {
		h(id)
	}

	var content []proto.Content
	if strings.TrimSpace(cmd.Text) != "" {
		content = proto.TextContent(cmd.Text)
	}
	if len(cmd.Attachments) > 0 {
		files, ready, af := c.attachmentContent(cmd)
		if !ready {
			// Pièce jointe changée depuis la vérification : l'instruction
			// n'est pas partie. Elle échoue si la pièce a disparu ou
			// échoué (attachment_failed), sinon (lecture impossible)
			// elle retourne en file ; jamais elle ne reste en envoi.
			ml.setCommand(id, func(cmd *commandView) bool {
				if cmd.State != CommandSending {
					return false
				}
				cmd.Attempts = max(0, cmd.Attempts-1)
				if af != nil {
					cmd.State, cmd.Failure = CommandFailed, af
				} else {
					cmd.State = CommandQueued
				}
				return true
			})
			return af != nil
		}
		content = append(content, files...)
	}
	prompt := proto.Prompt{
		CommandID: cmd.ID, SessionID: cmd.SessionID,
		Content: content, Delivery: cmd.Delivery,
	}
	ctx, cancel := context.WithTimeout(ml.ctx, c.cmdTO)
	defer cancel()
	ack, err := ml.link.PromptAcks(ctx, prompt, func(proto.CommandAck) {
		ml.setCommand(id, func(cmd *commandView) bool {
			if cmd.State != CommandSending {
				return false
			}
			cmd.State = CommandReceived
			return true
		})
	})
	if err != nil {
		c.log.Info("commande sans accusé final", "command", id, "attempt", cmd.Attempts, "err", err)
		if errors.Is(err, client.ErrNotConnected) {
			// Jamais partie : elle retourne en file, sans compter l'essai.
			ml.setCommand(id, func(cmd *commandView) bool {
				if cmd.State != CommandSending {
					return false
				}
				cmd.State = CommandQueued
				cmd.Attempts = max(0, cmd.Attempts-1)
				return true
			})
			return false
		}
		// Partie sans accusé final : renvoyée avec le même identifiant au
		// prochain passage, au plus maxSendAttempts fois en tout, puis
		// rendue à l'utilisateur (unknown), qui peut la supprimer ou la
		// relancer.
		gaveUp := false
		ml.setCommand(id, func(cmd *commandView) bool {
			if !inFlight(cmd.State) || cmd.Attempts < maxSendAttempts {
				return false
			}
			cmd.State = CommandUnknown
			cmd.Failure = &failure{Code: CodeResultUnknown, Message: fmt.Sprintf("aucun accusé final après %d envois : %v", cmd.Attempts, err)}
			gaveUp = true
			return true
		})
		return gaveUp
	}
	ml.setCommand(id, func(cmd *commandView) bool {
		switch {
		case ack.Status == proto.AckAccepted:
			cmd.State, cmd.Failure = CommandAccepted, nil
		case ack.Code == proto.CodeNotConfirmed || ack.Code == proto.CodeCommandTimeout || ack.Code == proto.CodeSessionUnavailable:
			cmd.State = CommandUnknown
			cmd.Failure = &failure{Code: ack.Code, Message: ack.Message}
		default:
			cmd.State = CommandRejected
			cmd.Failure = &failure{Code: ack.Code, Message: ack.Message}
			cmd.Undeliverable = ack.Code == proto.CodeSessionEnded || ack.Code == proto.CodeUnknownSession
		}
		return true
	})
	return true
}

// afterSendingHook est appelé quand une commande passe en envoi (tests).
var afterSendingHook func(id string)

// maxSendAttempts borne les envois d'une commande sans accusé final.
const maxSendAttempts = 3

// inFlight dit si une commande est partie sans accusé final.
func inFlight(state string) bool { return state == CommandSending || state == CommandReceived }

// expireInFlight rend à l'utilisateur, en état unknown, les commandes de
// la machine parties sans accusé final depuis plus de deux délais
// d'accusé alors que la machine n'est pas joignable : elle peut ne jamais
// revenir, et une commande en cours d'envoi n'est ni supprimable ni
// relançable. Une machine qui revient rend leur vrai état à un renvoi
// (RetryCommand ou nouvel envoi du même texte).
func (ml *machineLink) expireInFlight() {
	c := ml.c
	limit := time.Now().Add(-2 * c.cmdTO)
	list, err := c.st.commands(func(cmd *commandView) bool {
		return cmd.MachineID == ml.id && inFlight(cmd.State) && cmd.UpdatedAt.Before(limit)
	})
	if err != nil {
		return
	}
	for _, x := range list {
		ml.setCommand(x.ID, func(cmd *commandView) bool {
			if !inFlight(cmd.State) || !cmd.UpdatedAt.Before(limit) || ml.connected() {
				return false
			}
			cmd.State = CommandUnknown
			cmd.Failure = &failure{Code: CodeResultUnknown, Message: "machine injoignable depuis l'envoi : résultat inconnu"}
			return true
		})
	}
}

// setCommand applique change à une commande gardée et diffuse le
// changement s'il y en a un.
func (ml *machineLink) setCommand(id string, change func(*commandView) bool) {
	c := ml.c
	c.cmdMu.Lock()
	cmd, err := c.st.command(id)
	if err != nil || cmd == nil || !change(cmd) {
		c.cmdMu.Unlock()
		return
	}
	cmd.UpdatedAt = time.Now().UTC()
	err = c.st.putCommand(cmd)
	c.cmdMu.Unlock()
	if err == nil {
		c.emitCommand(cmd)
	}
}

// --- Commandes jamais mises en file ------------------------------------------

// remoteFailure traduit l'échec d'une commande directe : non envoyée
// (machine_unreachable) ou envoyée sans accusé final (result_unknown).
func remoteFailure(err error) *failure {
	switch {
	case errors.Is(err, client.ErrNotConnected):
		return &failure{Code: CodeMachineUnreachable, Message: err.Error()}
	case errors.Is(err, client.ErrUnreachable), errors.Is(err, context.DeadlineExceeded):
		return &failure{Code: CodeResultUnknown, Message: err.Error()}
	}
	return failureOf(err)
}

// ReplyApproval répond à une demande d'approbation (approval_result).
// decision vaut "accept" ou "deny". sessionID peut être vide : la session
// est alors cherchée parmi les demandes en attente connues. commandID est
// la clé d'idempotence (NewCommandID si vide). La réponse n'est jamais
// mise en file ni renvoyée (F13-13) : hors connexion, l'issue est failed
// (machine_unreachable) ; une coupure avant l'accusé donne failed
// (result_unknown). Une réponse tardive donne rejected, avec l'issue
// effective et son décideur (F11-13).
func (c *Core) ReplyApproval(machineID, sessionID, approvalID, decision, commandID string) (string, error) {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return "", err
	}
	if decision != proto.DecisionAccept && decision != proto.DecisionDeny {
		return "", errorf(CodeBadRequest, "décision inconnue : %s", decision)
	}
	if approvalID == "" {
		return "", errorf(CodeBadRequest, "demande manquante")
	}
	if sessionID == "" {
		for _, s := range ml.sessionList() {
			for _, a := range s.Approvals {
				if a.ID == approvalID {
					sessionID = s.ID
				}
			}
		}
		if sessionID == "" {
			return mustJSON(approvalResult{Outcome: ApprovalFailed, Failure: &failure{Code: proto.CodeUnknownApproval}}), nil
		}
	}
	if commandID == "" {
		commandID = NewCommandID()
	}
	ctx, cancel := context.WithTimeout(ml.ctx, 30*time.Second)
	defer cancel()
	ack, err := ml.link.Reply(ctx, proto.ApprovalReply{CommandID: commandID, SessionID: sessionID, ApprovalID: approvalID, Decision: decision})
	if err != nil {
		return mustJSON(approvalResult{Outcome: ApprovalFailed, Failure: remoteFailure(err)}), nil
	}
	ml.poke()
	switch {
	case ack.Status == proto.AckAccepted:
		return mustJSON(approvalResult{Outcome: ApprovalApplied, Resolution: ack.Resolution}), nil
	case ack.Code == proto.CodeApprovalResolved:
		return mustJSON(approvalResult{Outcome: ApprovalRejected, Resolution: ack.Resolution}), nil
	}
	return mustJSON(approvalResult{Outcome: ApprovalFailed, Resolution: ack.Resolution, Failure: &failure{Code: ack.Code, Message: ack.Message}}), nil
}

// Interrupt demande l'interruption du tour turnID d'une session (le tour
// en cours connu si turnID est vide) (interrupt_result). Jamais mise en
// file ni renvoyée (F09-12, F13-14) : hors connexion, l'issue est refused
// (machine_unreachable). Acceptée, le tour reste « en cours
// d'interruption » (OnInterrupting) jusqu'à sa fin constatée.
func (c *Core) Interrupt(machineID, sessionID, turnID, commandID string) (string, error) {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return "", err
	}
	if sessionID == "" {
		return "", errorf(CodeBadRequest, "session manquante")
	}
	if turnID == "" {
		if sv, ok := ml.session(sessionID); ok {
			turnID = sv.TurnID
		}
		if turnID == "" {
			return mustJSON(interruptResult{Outcome: InterruptRefused, Failure: &failure{Code: proto.CodeTurnEnded}}), nil
		}
	}
	if commandID == "" {
		commandID = NewCommandID()
	}
	ctx, cancel := context.WithTimeout(ml.ctx, 30*time.Second)
	defer cancel()
	ack, err := ml.link.Cancel(ctx, proto.Cancel{CommandID: commandID, SessionID: sessionID, TurnID: turnID})
	if err != nil {
		return mustJSON(interruptResult{Outcome: InterruptRefused, Failure: remoteFailure(err)}), nil
	}
	if ack.Status != proto.AckAccepted {
		return mustJSON(interruptResult{Outcome: InterruptRefused, Failure: &failure{Code: ack.Code, Message: ack.Message}}), nil
	}
	ml.setInterrupting(sessionID, turnID)
	ml.poke()
	return mustJSON(interruptResult{Outcome: InterruptRequested}), nil
}

// Interrupting rend le tour dont l'interruption est demandée et pas
// encore constatée, ou une chaîne vide.
func (c *Core) Interrupting(machineID, sessionID string) (string, error) {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return "", err
	}
	return ml.interruptingTurn(sessionID), nil
}

// AnswerQuestions répond à un questionnaire de l'agent (question_result).
// answerJSON est un objet question_answer. Comme une décision, la réponse
// n'est jamais mise en file ni renvoyée : hors connexion, l'issue est failed
// (machine_unreachable) ; une coupure avant l'accusé donne failed
// (result_unknown), et la liste des questionnaires de la session dit alors
// s'il est clos. Un questionnaire déjà clos donne rejected.
func (c *Core) AnswerQuestions(machineID, sessionID, questionnaireID, answerJSON, commandID string) (string, error) {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return "", err
	}
	if sessionID == "" || questionnaireID == "" {
		return "", errorf(CodeBadRequest, "session ou questionnaire manquant")
	}
	var a questionAnswer
	if err := json.Unmarshal([]byte(answerJSON), &a); err != nil {
		return "", errorf(CodeBadRequest, "réponse illisible : %v", err)
	}
	if commandID == "" {
		commandID = NewCommandID()
	}
	ctx, cancel := context.WithTimeout(ml.ctx, 30*time.Second)
	defer cancel()
	ack, err := ml.link.AnswerQuestions(ctx, proto.QuestionReply{
		CommandID: commandID, SessionID: sessionID, QuestionnaireID: questionnaireID,
		Answers: a.Answers, Note: a.Note, Decline: a.Decline,
	})
	if err != nil {
		return mustJSON(questionResult{Outcome: QuestionFailed, Failure: remoteFailure(err)}), nil
	}
	ml.poke()
	switch {
	case ack.Status == proto.AckAccepted:
		return mustJSON(questionResult{Outcome: QuestionApplied}), nil
	case ack.Code == proto.CodeQuestionClosed:
		return mustJSON(questionResult{Outcome: QuestionRejected, Failure: &failure{Code: ack.Code, Message: ack.Message}}), nil
	}
	return mustJSON(questionResult{Outcome: QuestionFailed, Failure: &failure{Code: ack.Code, Message: ack.Message}}), nil
}

// Models rend une page des modèles utilisables dans une session
// (models_page) : le modèle courant, puis ceux que la personne a retenus,
// puis les autres. query garde ceux dont l'identifiant, le nom ou le
// fournisseur contient chacun de ses mots ; limit vaut 100 si elle est nulle,
// 500 au plus. La liste vient de l'agent à chaque appel : elle n'est pas
// gardée hors ligne. Un échec lève une erreur (machine_unreachable,
// capability_missing, session_unavailable, command_timeout...).
func (c *Core) Models(machineID, sessionID, query string, offset, limit int64) (string, error) {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return "", err
	}
	if sessionID == "" || offset < 0 || limit < 0 {
		return "", errorf(CodeBadRequest, "session manquante ou page invalide")
	}
	if limit > proto.MaxModelsLimit {
		limit = proto.MaxModelsLimit
	}
	ctx, cancel := context.WithTimeout(ml.ctx, 30*time.Second)
	defer cancel()
	m, err := ml.link.Models(ctx, proto.ListModels{SessionID: sessionID, Query: query, Offset: int(offset), Limit: int(limit)})
	if err != nil {
		f := remoteFailure(err)
		return "", errorf(f.Code, "%s", f.Message)
	}
	page := modelsPage{Models: m.Models, Total: m.Total, Offset: m.Offset}
	if page.Models == nil {
		page.Models = []proto.ModelInfo{}
	}
	return mustJSON(page), nil
}

// SetModel change le modèle d'une session (change_result) ; modelID est un
// identifiant rendu par Models. Le changement ne vaut que pour la session.
// Pendant un tour, la réponse en cours finit avec l'ancien modèle. Comme une
// décision, la commande n'est jamais mise en file ni renvoyée : hors
// connexion, l'issue est refused (machine_unreachable) ; une coupure avant
// l'accusé donne refused (result_unknown), et la session dit alors le modèle
// en vigueur.
func (c *Core) SetModel(machineID, sessionID, modelID, commandID string) (string, error) {
	return c.change(machineID, sessionID, modelID, commandID, func(ctx context.Context, ml *machineLink, id string) (proto.CommandAck, error) {
		return ml.link.SetModel(ctx, proto.SetModel{CommandID: id, SessionID: sessionID, Model: modelID})
	})
}

// SetReasoning change le niveau de raisonnement d'une session
// (change_result), aux mêmes conditions que SetModel. level est l'une des
// valeurs de session.reasoning.levels.
func (c *Core) SetReasoning(machineID, sessionID, level, commandID string) (string, error) {
	return c.change(machineID, sessionID, level, commandID, func(ctx context.Context, ml *machineLink, id string) (proto.CommandAck, error) {
		return ml.link.SetReasoning(ctx, proto.SetReasoning{CommandID: id, SessionID: sessionID, Level: level})
	})
}

// SetTitle change le titre d'une session (change_result), aux mêmes
// conditions que SetModel. L'agent garde le titre avec la session.
func (c *Core) SetTitle(machineID, sessionID, title, commandID string) (string, error) {
	return c.change(machineID, sessionID, strings.TrimSpace(title), commandID, func(ctx context.Context, ml *machineLink, id string) (proto.CommandAck, error) {
		return ml.link.SetTitle(ctx, proto.SetTitle{CommandID: id, SessionID: sessionID, Title: title})
	})
}

func (c *Core) change(machineID, sessionID, value, commandID string, send func(context.Context, *machineLink, string) (proto.CommandAck, error)) (string, error) {
	ml, err := c.linkOf(machineID)
	if err != nil {
		return "", err
	}
	if sessionID == "" || value == "" {
		return "", errorf(CodeBadRequest, "session ou valeur manquante")
	}
	if commandID == "" {
		commandID = NewCommandID()
	}
	ctx, cancel := context.WithTimeout(ml.ctx, 30*time.Second)
	defer cancel()
	ack, err := send(ctx, ml, commandID)
	if err != nil {
		return mustJSON(changeResult{Outcome: ChangeRefused, Failure: remoteFailure(err)}), nil
	}
	if ack.Status != proto.AckAccepted {
		return mustJSON(changeResult{Outcome: ChangeRefused, Failure: &failure{Code: ack.Code, Message: ack.Message}}), nil
	}
	ml.poke()
	return mustJSON(changeResult{Outcome: ChangeApplied}), nil
}
