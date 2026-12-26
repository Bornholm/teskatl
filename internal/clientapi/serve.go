// Package clientapi sert et parle le contrat des clients du démon : état,
// liste des sessions, abonnements avec curseur et commandes (instructions,
// décisions d'approbation, interruptions).
//
// Le même code sert le socket local (JSONL) et le protocole distant
// /teskatl/session/1 (CBOR sur libp2p) : seuls l'encodage et l'origine des
// commandes changent. Le registre des sessions ne sait pas d'où vient un
// client.
package clientapi

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// Conn est une connexion de client vue du démon, quel que soit son
// encodage.
type Conn interface {
	// Read lit le message suivant. Une erreur qui enveloppe
	// proto.ErrMalformed laisse la lecture continuer ; toute autre met fin
	// à la connexion.
	Read() (proto.Message, error)
	// Send écrit un message. Elle est sûre en accès concurrent.
	Send(proto.Message) error
}

// Options règle le service d'un client.
type Options struct {
	Registry *session.Registry
	// Files garde les fichiers échangés. Sans lui, les requêtes de fichiers
	// sont refusées (capability_missing, ou bad_request avec
	// FilesElsewhere).
	Files *files.Store
	// FilesOnly ne sert que les requêtes de fichiers (annonce, écriture,
	// lecture, liste) : c'est le service de /teskatl/file/1. Tout autre
	// message est refusé.
	FilesOnly bool
	// FilesElsewhere, sans Files, nomme le protocole qui porte les
	// fichiers : une requête de fichier reçue ici est refusée en le
	// citant (bad_request).
	FilesElsewhere string
	// OnFile, s'il est fourni, est appelé pour chaque fichier annoncé ou
	// repris par ce client (suivi des transferts d'un appareil, pour sa
	// révocation).
	OnFile func(proto.FileInfo)
	// Origin est l'origine des commandes du client : son nom (client
	// local, ou nom de l'appareil distant).
	Origin proto.Origin
	Logger *slog.Logger
	// Status rend l'état du démon pour get_status ; nil refuse la requête.
	Status func(id string, version int) *proto.Status
	// Handle traite les messages que ce paquet ne connaît pas (commandes
	// d'administration locales). Il rend false pour un message qu'il ne
	// traite pas non plus.
	Handle func(m proto.Message) bool
}

// CodeOf rend le code du contrat d'une erreur : celui de toute erreur qui
// en porte un (session, fichiers).
func CodeOf(err error) string {
	var e interface{ ErrorCode() string }
	if errors.As(err, &e) {
		return e.ErrorCode()
	}
	return proto.CodeInternal
}

// maxModelRequests borne les listes de modèles qu'une connexion attend en même
// temps.
const maxModelRequests = 4

// Serve négocie la version avec un client qui s'est présenté par h, puis le
// sert jusqu'à la fin de sa connexion.
func Serve(c Conn, h *proto.ClientHello, opts Options) {
	v := proto.Negotiate(proto.SupportedVersions, h.Versions)
	if v == 0 {
		_ = c.Send(&proto.Refused{
			Code:     proto.CodeUnsupportedVersion,
			Message:  fmt.Sprintf("aucune version commune : le client parle %v, le démon %v", h.Versions, proto.SupportedVersions),
			Versions: proto.SupportedVersions,
		})
		return
	}
	if err := c.Send(&proto.Welcome{Version: v}); err != nil {
		return
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	reg := opts.Registry
	log := opts.Logger.With("client", h.Client)
	origin := opts.Origin

	var (
		mu   sync.Mutex
		subs = map[string]*session.Subscription{}
		wg   sync.WaitGroup
		// models compte les listes de modèles en attente.
		models = make(chan struct{}, maxModelRequests)
	)
	defer func() {
		mu.Lock()
		for _, sub := range subs {
			reg.Unsubscribe(sub)
		}
		mu.Unlock()
		wg.Wait()
	}()

	fail := func(id string, err error) {
		_ = c.Send(&proto.Error{ID: id, Code: CodeOf(err), Message: err.Error()})
	}
	// resolveCommand trouve la session visée par une commande, ou rejette
	// la commande.
	resolveCommand := func(commandID, ref string) (string, bool) {
		id, err := reg.Resolve(ref)
		if err != nil {
			_ = c.Send(&proto.CommandAck{
				CommandID: commandID, SessionID: ref, Status: proto.AckRejected,
				Code: CodeOf(err), Message: err.Error(),
			})
			return "", false
		}
		return id, true
	}
	acker := func(id string) session.Notify {
		return func(ack proto.CommandAck) {
			ack.SessionID = id
			_ = c.Send(&ack)
		}
	}

	for {
		m, err := c.Read()
		if err != nil {
			if errors.Is(err, proto.ErrMalformed) {
				log.Warn("message illisible ignoré", "err", err)
				_ = c.Send(&proto.Error{Code: proto.CodeBadRequest, Message: err.Error()})
				continue
			}
			return
		}
		if opts.FilesOnly {
			switch m := m.(type) {
			case *proto.Unknown:
				log.Debug("type de message inconnu ignoré", "type", m.Type)
			default:
				if !fileRequest(c, m, opts) {
					_ = c.Send(&proto.Error{Code: proto.CodeBadRequest, Message: "seules les requêtes de fichiers passent ici : " + m.MessageType()})
				}
			}
			continue
		}
		switch m := m.(type) {
		case *proto.GetStatus:
			if opts.Status == nil {
				_ = c.Send(&proto.Error{ID: m.ID, Code: proto.CodeBadRequest, Message: "état du démon indisponible sur cette connexion"})
				continue
			}
			_ = c.Send(opts.Status(m.ID, v))

		case *proto.ListSessions:
			_ = c.Send(&proto.Sessions{ID: m.ID, Sessions: reg.List()})

		case *proto.Subscribe:
			id, err := reg.Resolve(m.SessionID)
			if err != nil {
				fail(m.ID, err)
				continue
			}
			sub, err := reg.Subscribe(id, m.AfterSeq)
			if err != nil {
				fail(m.ID, err)
				continue
			}
			mu.Lock()
			if old := subs[id]; old != nil {
				reg.Unsubscribe(old)
			}
			subs[id] = sub
			mu.Unlock()
			if err := c.Send(&proto.Subscribed{ID: m.ID, Session: sub.Session, Gap: sub.Gap}); err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				pump(reg, c, sub)
				mu.Lock()
				if subs[id] == sub {
					delete(subs, id)
				}
				mu.Unlock()
			}()

		case *proto.Unsubscribe:
			id, err := reg.Resolve(m.SessionID)
			if err != nil {
				fail(m.ID, err)
				continue
			}
			mu.Lock()
			if sub := subs[id]; sub != nil {
				reg.Unsubscribe(sub)
			}
			mu.Unlock()

		case *proto.Prompt:
			if id, ok := resolveCommand(m.CommandID, m.SessionID); ok {
				p := *m
				p.SessionID = id
				reg.Submit(p, origin, acker(id))
			}

		case *proto.ApprovalReply:
			if id, ok := resolveCommand(m.CommandID, m.SessionID); ok {
				p := *m
				p.SessionID = id
				reg.Reply(p, origin, acker(id))
			}

		case *proto.Cancel:
			if id, ok := resolveCommand(m.CommandID, m.SessionID); ok {
				p := *m
				p.SessionID = id
				reg.Cancel(p, origin, acker(id))
			}

		case *proto.ListModels:
			id, err := reg.Resolve(m.SessionID)
			if err != nil {
				fail(m.ID, err)
				continue
			}
			q := *m
			q.SessionID = id
			select {
			case models <- struct{}{}:
			default:
				_ = c.Send(&proto.Error{ID: m.ID, Code: proto.CodeBusy, Message: "trop de listes de modèles demandées à la fois"})
				continue
			}
			// L'agent peut tarder : la lecture continue. Le registre borne
			// l'attente, et une réponse après la coupure se perd.
			go func() {
				defer func() { <-models }()
				res, err := reg.ListModels(q)
				if err != nil {
					fail(q.ID, err)
					return
				}
				_ = c.Send(res)
			}()

		case *proto.SetModel:
			if id, ok := resolveCommand(m.CommandID, m.SessionID); ok {
				p := *m
				p.SessionID = id
				reg.SetModel(p, origin, acker(id))
			}

		case *proto.SetReasoning:
			if id, ok := resolveCommand(m.CommandID, m.SessionID); ok {
				p := *m
				p.SessionID = id
				reg.SetReasoning(p, origin, acker(id))
			}

		case *proto.SetTitle:
			if id, ok := resolveCommand(m.CommandID, m.SessionID); ok {
				p := *m
				p.SessionID = id
				reg.SetTitle(p, origin, acker(id))
			}

		case *proto.QuestionReply:
			if id, ok := resolveCommand(m.CommandID, m.SessionID); ok {
				p := *m
				p.SessionID = id
				reg.AnswerQuestions(p, origin, acker(id))
			}

		case *proto.Unknown:
			log.Debug("type de message inconnu ignoré", "type", m.Type)

		default:
			if fileRequest(c, m, opts) {
				continue
			}
			if opts.Handle != nil && opts.Handle(m) {
				continue
			}
			_ = c.Send(&proto.Error{Code: proto.CodeBadRequest, Message: "message inattendu d'un client : " + m.MessageType()})
		}
	}
}

// pump écrit le rattrapage puis le direct d'un abonnement.
func pump(reg *session.Registry, c Conn, sub *session.Subscription) {
	var sendErr error
	err := sub.Replay(func(rec proto.Record) error {
		sendErr = c.Send(&proto.RecordMsg{Record: rec})
		return sendErr
	})
	if err != nil {
		reg.Unsubscribe(sub)
		if sendErr == nil {
			// Rejeu impossible : le client l'apprend et se réabonne.
			_ = c.Send(&proto.Error{SessionID: sub.SessionID, Code: CodeOf(err), Message: err.Error()})
		}
		return
	}
	for rec := range sub.C() {
		if err := c.Send(&proto.RecordMsg{Record: rec}); err != nil {
			reg.Unsubscribe(sub)
			return
		}
	}
	if err := sub.Err(); err != nil {
		_ = c.Send(&proto.Error{SessionID: sub.SessionID, Code: CodeOf(err), Message: err.Error()})
	}
}
