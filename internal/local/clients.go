package local

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// serveClient sert un client local : état, liste des sessions, abonnements
// et commandes (instructions, décisions d'approbation, interruptions).
func (s *Server) serveClient(c *conn, r *proto.Reader, h *proto.ClientHello) {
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
	reg := s.opts.Registry
	log := s.opts.Logger.With("client", h.Client)
	origin := proto.Origin{Kind: proto.OriginClient, Client: h.Client}

	var (
		mu   sync.Mutex
		subs = map[string]*session.Subscription{}
		wg   sync.WaitGroup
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
		_ = c.Send(&proto.Error{ID: id, Code: codeOf(err), Message: err.Error()})
	}
	// resolveCommand trouve la session visée par une commande, ou rejette
	// la commande.
	resolveCommand := func(commandID, ref string) (string, bool) {
		id, err := reg.Resolve(ref)
		if err != nil {
			_ = c.Send(&proto.CommandAck{
				CommandID: commandID, SessionID: ref, Status: proto.AckRejected,
				Code: codeOf(err), Message: err.Error(),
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
		m, err := r.Read()
		if err != nil {
			if errors.Is(err, proto.ErrMalformed) {
				log.Warn("ligne ignorée", "err", err)
				_ = c.Send(&proto.Error{Code: proto.CodeBadRequest, Message: err.Error()})
				continue
			}
			return
		}
		switch m := m.(type) {
		case *proto.GetStatus:
			n, active, adapters := reg.Counts()
			_ = c.Send(&proto.Status{
				ID: m.ID, Version: s.opts.Version, ProtocolVersion: v, PID: os.Getpid(),
				Socket: s.opts.Path, StartedAt: s.startedAt, Sessions: n, ActiveSessions: active,
				Adapters: adapters, Clients: int(s.clients.Load()),
			})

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
				s.pump(c, sub)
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

		case *proto.Unknown:
			log.Debug("type de message inconnu ignoré", "type", m.Type)

		default:
			if s.fileRequest(c, m, origin) {
				continue
			}
			_ = c.Send(&proto.Error{Code: proto.CodeBadRequest, Message: "message inattendu d'un client : " + m.MessageType()})
		}
	}
}

// pump écrit le rattrapage puis le direct d'un abonnement.
func (s *Server) pump(c *conn, sub *session.Subscription) {
	var sendErr error
	err := sub.Replay(func(rec proto.Record) error {
		sendErr = c.Send(&proto.RecordMsg{Record: rec})
		return sendErr
	})
	if err != nil {
		s.opts.Registry.Unsubscribe(sub)
		if sendErr == nil {
			// Rejeu impossible : le client l'apprend et se réabonne.
			_ = c.Send(&proto.Error{SessionID: sub.SessionID, Code: codeOf(err), Message: err.Error()})
		}
		return
	}
	for rec := range sub.C() {
		if err := c.Send(&proto.RecordMsg{Record: rec}); err != nil {
			s.opts.Registry.Unsubscribe(sub)
			return
		}
	}
	if err := sub.Err(); err != nil {
		_ = c.Send(&proto.Error{SessionID: sub.SessionID, Code: codeOf(err), Message: err.Error()})
	}
}
