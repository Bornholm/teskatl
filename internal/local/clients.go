package local

import (
	"os"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/proto"
)

// Admin administre l'accès distant pour les clients locaux : appairage et
// appareils. Ses erreurs portent leur code dans une *session.Error.
type Admin interface {
	// RemoteStatus décrit l'accès distant.
	RemoteStatus() *proto.RemoteStatus
	// StartPairing ouvre une procédure d'appairage.
	StartPairing(ttl time.Duration, attempts int) (Pairing, error)
	Devices() []proto.DeviceInfo
	RevokeDevice(ref string) (proto.DeviceInfo, error)
	RenameDevice(ref, name string) (proto.DeviceInfo, error)
}

// Pairing est une procédure d'appairage ouverte.
type Pairing interface {
	// Offer décrit la procédure (sans identifiant de requête).
	Offer() proto.PairOffer
	// Updates livre la progression ; le canal est fermé après l'état
	// final.
	Updates() <-chan proto.PairUpdate
	// Cancel annule la procédure si elle est encore ouverte.
	Cancel()
}

// serveClient sert un client local : le contrat commun des clients, plus
// l'administration de l'accès distant.
func (s *Server) serveClient(c *conn, r *proto.Reader, h *proto.ClientHello) {
	var (
		mu       sync.Mutex
		pairings []Pairing
		wg       sync.WaitGroup
	)
	// Une procédure d'appairage vit tant que la connexion qui l'a ouverte
	// (F02-06 : annuler à tout moment).
	defer func() {
		mu.Lock()
		for _, p := range pairings {
			p.Cancel()
		}
		mu.Unlock()
		wg.Wait()
	}()
	admin := s.opts.Admin
	fail := func(id string, err error) {
		_ = c.Send(&proto.Error{ID: id, Code: clientapi.CodeOf(err), Message: err.Error()})
	}
	unavailable := func(id string) {
		_ = c.Send(&proto.Error{ID: id, Code: proto.CodeRemoteUnavailable, Message: "accès distant désactivé sur ce démon"})
	}
	handle := func(m proto.Message) bool {
		switch m := m.(type) {
		case *proto.PairStart:
			if admin == nil {
				unavailable(m.ID)
				return true
			}
			p, err := admin.StartPairing(time.Duration(m.TTL)*time.Second, m.Attempts)
			if err != nil {
				fail(m.ID, err)
				return true
			}
			mu.Lock()
			pairings = append(pairings, p)
			mu.Unlock()
			offer := p.Offer()
			offer.ID = m.ID
			_ = c.Send(&offer)
			wg.Add(1)
			go func() {
				defer wg.Done()
				for u := range p.Updates() {
					u.ID = m.ID
					_ = c.Send(&u)
				}
			}()
		case *proto.ListDevices:
			if admin == nil {
				_ = c.Send(&proto.Devices{ID: m.ID, Devices: []proto.DeviceInfo{}})
				return true
			}
			_ = c.Send(&proto.Devices{ID: m.ID, Devices: admin.Devices()})
		case *proto.RevokeDevice:
			if admin == nil {
				unavailable(m.ID)
				return true
			}
			d, err := admin.RevokeDevice(m.Device)
			if err != nil {
				fail(m.ID, err)
				return true
			}
			_ = c.Send(&proto.DeviceMsg{ID: m.ID, Device: d})
		case *proto.RenameDevice:
			if admin == nil {
				unavailable(m.ID)
				return true
			}
			d, err := admin.RenameDevice(m.Device, m.Name)
			if err != nil {
				fail(m.ID, err)
				return true
			}
			_ = c.Send(&proto.DeviceMsg{ID: m.ID, Device: d})
		default:
			return false
		}
		return true
	}
	clientapi.Serve(&lineServerConn{c: c, r: r}, h, clientapi.Options{
		Registry: s.opts.Registry,
		Files:    s.opts.Files,
		Origin:   proto.Origin{Kind: proto.OriginClient, Client: h.Client},
		Logger:   s.opts.Logger,
		Status:   s.status,
		Handle:   handle,
	})
}

// status rend l'état du démon.
func (s *Server) status(id string, version int) *proto.Status {
	n, active, adapters := s.opts.Registry.Counts()
	st := &proto.Status{
		ID: id, Version: s.opts.Version, ProtocolVersion: version, PID: os.Getpid(),
		Socket: s.opts.Path, StartedAt: s.startedAt, Sessions: n, ActiveSessions: active,
		Adapters: adapters, Clients: int(s.clients.Load()),
		State: s.opts.StatePath, Config: s.opts.ConfigPath,
	}
	if s.opts.Admin != nil {
		st.Remote = s.opts.Admin.RemoteStatus()
	}
	return st
}

// lineServerConn adapte une connexion du socket à clientapi.Conn.
type lineServerConn struct {
	c *conn
	r *proto.Reader
}

func (l *lineServerConn) Read() (proto.Message, error) { return l.r.Read() }
func (l *lineServerConn) Send(m proto.Message) error   { return l.c.Send(m) }
