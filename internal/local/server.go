package local

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// Options règle un serveur.
type Options struct {
	// Path est le chemin du socket.
	Path     string
	Registry *session.Registry
	// Files garde les fichiers échangés. Sans lui, les requêtes de fichiers
	// sont refusées et les offres de l'agent rejetées.
	Files *files.Store
	// Version est la version du démon, rendue par get_status.
	Version string
	// StatePath et ConfigPath : fichiers d'état et de configuration du
	// démon, rendus par get_status (diagnostic).
	StatePath, ConfigPath string
	Logger                *slog.Logger
	// HelloTimeout borne l'attente du premier message. Par défaut 10 s.
	HelloTimeout time.Duration
	// WriteTimeout borne chaque écriture vers un pair. Par défaut 10 s : un
	// pair qui ne lit plus est coupé plutôt que de bloquer le démon.
	WriteTimeout time.Duration
	// OnRefused, s'il est fourni, est appelé pour chaque message d'un
	// adaptateur refusé en tout ou partie (la suite de conformance s'en
	// sert).
	OnRefused func(sessionID, messageType string, err error)
	// Admin administre l'accès distant ; nil si le démon n'en a pas.
	Admin Admin
}

// Server sert le contrat local sur un socket Unix.
type Server struct {
	opts      Options
	ln        net.Listener
	lock      *os.File
	startedAt time.Time
	clients   atomic.Int64

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
	wg     sync.WaitGroup

	// offers garde les offres de fichiers récentes : voir offerSlot.
	offers offerCache
}

// Listen prend le verrou d'instance, crée le socket et son répertoire, sans
// encore servir. Un socket périmé, laissé par un démon arrêté brutalement,
// est remplacé.
func Listen(opts Options) (*Server, error) {
	if opts.Registry == nil {
		return nil, errors.New("serveur local sans registre")
	}
	if opts.Path == "" {
		opts.Path = DefaultSocketPath()
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.HelloTimeout <= 0 {
		opts.HelloTimeout = 10 * time.Second
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = 10 * time.Second
	}
	dir := filepath.Dir(opts.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// Le répertoire peut préexister : il doit être à nous, et ses droits
	// sont restreints s'il le faut.
	if err := checkSocketDir(dir, true); err != nil {
		return nil, err
	}
	lock, err := lockFile(LockPath(opts.Path))
	if err != nil {
		return nil, err
	}
	// Le verrou est à nous : un socket présent est périmé.
	if err := os.Remove(opts.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		lock.Close()
		return nil, err
	}
	ln, err := net.Listen("unix", opts.Path)
	if err != nil {
		lock.Close()
		return nil, err
	}
	if err := os.Chmod(opts.Path, 0o600); err != nil {
		ln.Close()
		lock.Close()
		return nil, err
	}
	return &Server{opts: opts, ln: ln, lock: lock, startedAt: time.Now(), conns: map[net.Conn]struct{}{}}, nil
}

// Path rend le chemin du socket.
func (s *Server) Path() string { return s.opts.Path }

// Serve accepte les connexions jusqu'à Close.
func (s *Server) Serve() error {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			c.Close()
			return nil
		}
		s.conns[c] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
				c.Close()
			}()
			s.handle(c)
		}()
	}
}

// Close ferme le socket et toutes les connexions, puis rend le verrou.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	err := s.ln.Close()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.lock.Close()
	return err
}

// conn écrit vers un pair avec une échéance par écriture. Elle sert
// d'Adapter au registre pour une connexion d'adaptateur.
type conn struct {
	c       net.Conn
	w       *proto.Writer
	timeout time.Duration
	mu      sync.Mutex
}

func newConn(c net.Conn, timeout time.Duration) *conn {
	return &conn{c: c, w: proto.NewWriter(c), timeout: timeout}
}

// Send implémente session.Adapter.
func (c *conn) Send(m proto.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.c.SetWriteDeadline(time.Now().Add(c.timeout))
	if err := c.w.Write(m); err != nil {
		// Une écriture interrompue laisse une ligne tronquée : on coupe.
		c.c.Close()
		return err
	}
	return nil
}

// Close implémente session.Adapter.
func (c *conn) Close() error { return c.c.Close() }

func (s *Server) handle(nc net.Conn) {
	log := s.opts.Logger
	if err := checkPeer(nc); err != nil {
		log.Warn("connexion refusée", "err", err)
		return
	}
	c := newConn(nc, s.opts.WriteTimeout)
	r := proto.NewReader(nc)
	_ = nc.SetReadDeadline(time.Now().Add(s.opts.HelloTimeout))
	m, err := r.Read()
	if err != nil {
		if !errors.Is(err, io.EOF) {
			log.Debug("ouverture illisible", "err", err)
			_ = c.Send(&proto.Refused{Code: proto.CodeBadRequest, Message: "premier message illisible"})
		}
		return
	}
	_ = nc.SetReadDeadline(time.Time{})
	switch m := m.(type) {
	case *proto.Hello:
		s.serveAdapter(c, r, m)
	case *proto.ClientHello:
		s.clients.Add(1)
		defer s.clients.Add(-1)
		s.serveClient(c, r, m)
	default:
		_ = c.Send(&proto.Refused{Code: proto.CodeBadRequest, Message: fmt.Sprintf("premier message inattendu : %s", m.MessageType())})
	}
}

// codeOf rend le code du contrat d'une erreur.
func codeOf(err error) string { return clientapi.CodeOf(err) }

func (s *Server) serveAdapter(c *conn, r *proto.Reader, h *proto.Hello) {
	v := proto.Negotiate(proto.SupportedVersions, h.Versions)
	if v == 0 {
		_ = c.Send(&proto.Refused{
			Code:     proto.CodeUnsupportedVersion,
			Message:  fmt.Sprintf("aucune version commune : l'adaptateur parle %v, le démon %v", h.Versions, proto.SupportedVersions),
			Versions: proto.SupportedVersions,
		})
		return
	}
	reg := s.opts.Registry
	o, err := reg.Attach(*h, c)
	if err != nil {
		_ = c.Send(&proto.Refused{Code: codeOf(err), Message: err.Error()})
		return
	}
	info := o.Info
	log := s.opts.Logger.With("session", info.ID, "agent", info.Agent.Name)
	log.Info("adaptateur connecté", "resumed", o.Resumed, "received", o.Received, "cwd", info.Cwd)
	if err := c.Send(&proto.Welcome{Version: v, SessionID: info.ID, Resumed: o.Resumed, Received: o.Received}); err != nil {
		reg.Detach(info.ID, c)
		return
	}
	for {
		m, err := r.Read()
		if err != nil {
			if errors.Is(err, proto.ErrMalformed) {
				log.Warn("ligne ignorée", "err", err)
				continue
			}
			log.Info("adaptateur déconnecté", "err", err)
			reg.Detach(info.ID, c)
			return
		}
		var opErr error
		switch m := m.(type) {
		case *proto.EventMsg:
			opErr = reg.PublishSeq(info.ID, c, m.Event, m.Seq)
		case *proto.History:
			var n int
			n, opErr = reg.History(info.ID, c, m.Events, m.Seq)
			log.Debug("historique importé", "events", len(m.Events), "imported", n)
		case *proto.CommandAck:
			opErr = reg.Ack(info.ID, c, *m)
		case *proto.Models:
			opErr = reg.Models(info.ID, c, *m)
		case *proto.ApprovalRequest:
			opErr = reg.RequestApproval(info.ID, c, m.Approval, m.Seq)
		case *proto.ApprovalResult:
			opErr = reg.ResolveApproval(info.ID, c, m.ApprovalID, m.Resolution, m.Seq)
		case *proto.FileOffer:
			// La copie peut prendre du temps : la lecture continue.
			offer := *m
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.offer(c, info.ID, offer)
			}()
		case *proto.Bye:
			if m.Reason == proto.EndReload {
				reg.Detach(info.ID, c)
			} else {
				reg.End(info.ID, c, m.Reason)
			}
			log.Info("adaptateur parti", "reason", m.Reason)
			return
		case *proto.Unknown:
			log.Debug("type de message inconnu ignoré", "type", m.Type)
		default:
			opErr = &session.Error{Code: proto.CodeBadRequest, Message: "message inattendu d'un adaptateur : " + m.MessageType()}
		}
		if opErr != nil {
			code := codeOf(opErr)
			log.Warn("message d'adaptateur refusé", "type", m.MessageType(), "err", opErr)
			if s.opts.OnRefused != nil {
				s.opts.OnRefused(info.ID, m.MessageType(), opErr)
			}
			_ = c.Send(&proto.Error{Code: code, Message: opErr.Error()})
			if code == proto.CodeSessionUnavailable {
				// Un autre adaptateur a pris la session.
				return
			}
		}
	}
}
