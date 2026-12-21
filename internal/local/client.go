package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/privdir"
	"github.com/bornholm/teskatl/proto"
)

// ErrDaemonUnreachable signale un démon absent ou qui ne répond pas.
var ErrDaemonUnreachable = errors.New("démon injoignable")

// ErrUnsafeSocketDir signale un répertoire de socket qui n'appartient pas à
// l'utilisateur courant ou que d'autres peuvent modifier.
var ErrUnsafeSocketDir = privdir.ErrUnsafe

// RemoteError est une erreur rendue par le démon, avec son code.
type RemoteError struct {
	Code    string
	Message string
}

func (e *RemoteError) Error() string { return fmt.Sprintf("%s (%s)", e.Message, e.Code) }

// Client est un client local du démon. Une connexion porte plusieurs
// requêtes, abonnements et commandes à la fois.
type Client struct {
	nc net.Conn
	w  *proto.Writer

	mu      sync.Mutex
	nextID  int
	pending map[string]*pending
	subs    map[string]*ClientSubscription
	acks    map[string]chan proto.CommandAck
	err     error
	done    chan struct{}
}

type pending struct {
	ch  chan proto.Message
	sub *ClientSubscription
}

// Dial se connecte au démon et se présente.
func Dial(ctx context.Context, path, name, version string) (*Client, error) {
	// Un socket absent : le démon ne tourne pas. Un socket présent n'est
	// digne de confiance que dans un répertoire à nous seul.
	if _, err := os.Lstat(path); err != nil {
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, err)
	}
	if err := checkSocketDir(filepath.Dir(path), false); err != nil {
		if errors.Is(err, ErrUnsafeSocketDir) {
			return nil, err
		}
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, err)
	}
	var d net.Dialer
	nc, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, err)
	}
	c := &Client{
		nc: nc, w: proto.NewWriter(nc),
		pending: map[string]*pending{}, subs: map[string]*ClientSubscription{},
		acks: map[string]chan proto.CommandAck{}, done: make(chan struct{}),
	}
	r := proto.NewReader(nc)
	if dl, ok := ctx.Deadline(); ok {
		_ = nc.SetDeadline(dl)
	} else {
		_ = nc.SetDeadline(time.Now().Add(10 * time.Second))
	}
	if err := c.w.Write(&proto.ClientHello{Versions: proto.SupportedVersions, Client: name, ClientVersion: version}); err != nil {
		nc.Close()
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, err)
	}
	m, err := r.Read()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, err)
	}
	switch m := m.(type) {
	case *proto.Welcome:
	case *proto.Refused:
		nc.Close()
		return nil, &RemoteError{Code: m.Code, Message: m.Message}
	default:
		nc.Close()
		return nil, fmt.Errorf("réponse inattendue du démon : %s", m.MessageType())
	}
	_ = nc.SetDeadline(time.Time{})
	go c.readLoop(r)
	return c, nil
}

// Close ferme la connexion.
func (c *Client) Close() error {
	err := c.nc.Close()
	<-c.done
	return err
}

// Done est fermé quand la connexion tombe.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err rend la cause de la fin de connexion.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Client) readLoop(r *proto.Reader) {
	var err error
	for {
		var m proto.Message
		m, err = r.Read()
		if err != nil {
			if errors.Is(err, proto.ErrMalformed) {
				continue
			}
			break
		}
		c.dispatch(m)
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		err = io.EOF
	}
	c.mu.Lock()
	c.err = err
	for _, p := range c.pending {
		close(p.ch)
	}
	c.pending = map[string]*pending{}
	for _, s := range c.subs {
		s.finish(fmt.Errorf("%w : connexion perdue", ErrDaemonUnreachable))
	}
	c.subs = map[string]*ClientSubscription{}
	for _, ch := range c.acks {
		close(ch)
	}
	c.acks = map[string]chan proto.CommandAck{}
	c.mu.Unlock()
	close(c.done)
}

func (c *Client) dispatch(m proto.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch m := m.(type) {
	case *proto.RecordMsg:
		if s := c.subs[m.SessionID]; s != nil {
			// Le lecteur n'attend jamais un consommateur : un abonné dont la
			// file est pleine est coupé, comme le fait le démon, et se
			// réabonne avec son curseur.
			select {
			case s.records <- m.Record:
			default:
				delete(c.subs, m.SessionID)
				s.finish(&RemoteError{Code: proto.CodeLagging, Message: fmt.Sprintf("abonné trop lent, réabonnement nécessaire depuis %d", m.Seq-1)})
				go c.w.Write(&proto.Unsubscribe{SessionID: m.SessionID})
			}
		}
	case *proto.CommandAck:
		if ch := c.acks[m.CommandID]; ch != nil {
			// Le canal a la place des deux accusés d'une commande.
			select {
			case ch <- *m:
			default:
			}
			if m.Status != proto.AckReceived {
				close(ch)
				delete(c.acks, m.CommandID)
			}
		}
	case *proto.Error:
		if m.ID == "" && m.SessionID != "" {
			if s := c.subs[m.SessionID]; s != nil {
				delete(c.subs, m.SessionID)
				s.finish(&RemoteError{Code: m.Code, Message: m.Message})
			}
			return
		}
		c.reply(m.ID, m)
	case *proto.Subscribed:
		if p := c.pending[m.ID]; p != nil && p.sub != nil {
			p.sub.Session = m.Session
			p.sub.Gap = m.Gap
			c.subs[m.Session.ID] = p.sub
		}
		c.reply(m.ID, m)
	case *proto.Status:
		c.reply(m.ID, m)
	case *proto.Sessions:
		c.reply(m.ID, m)
	case *proto.FileStatus:
		c.reply(m.ID, m)
	case *proto.FileData:
		c.reply(m.ID, m)
	case *proto.Files:
		c.reply(m.ID, m)
	}
}

func (c *Client) reply(id string, m proto.Message) {
	if p := c.pending[id]; p != nil {
		delete(c.pending, id)
		p.ch <- m
	}
}

func (c *Client) request(ctx context.Context, build func(id string) proto.Message, sub *ClientSubscription) (proto.Message, error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, c.err)
	}
	c.nextID++
	id := "r" + strconv.Itoa(c.nextID)
	p := &pending{ch: make(chan proto.Message, 1), sub: sub}
	c.pending[id] = p
	c.mu.Unlock()
	if err := c.w.Write(build(id)); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, err)
	}
	select {
	case m, ok := <-p.ch:
		if !ok {
			return nil, fmt.Errorf("%w : connexion perdue", ErrDaemonUnreachable)
		}
		if e, isErr := m.(*proto.Error); isErr {
			return nil, &RemoteError{Code: e.Code, Message: e.Message}
		}
		return m, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

// Status rend l'état du démon.
func (c *Client) Status(ctx context.Context) (*proto.Status, error) {
	m, err := c.request(ctx, func(id string) proto.Message { return &proto.GetStatus{ID: id} }, nil)
	if err != nil {
		return nil, err
	}
	return m.(*proto.Status), nil
}

// Sessions rend la liste des sessions.
func (c *Client) Sessions(ctx context.Context) ([]proto.SessionInfo, error) {
	m, err := c.request(ctx, func(id string) proto.Message { return &proto.ListSessions{ID: id} }, nil)
	if err != nil {
		return nil, err
	}
	return m.(*proto.Sessions).Sessions, nil
}

// SubscriptionBuffer est la file d'un abonnement côté client. Un
// consommateur qui la laisse se remplir perd son abonnement.
const SubscriptionBuffer = 4096

// ClientSubscription reçoit les événements d'une session.
type ClientSubscription struct {
	Session proto.SessionInfo
	Gap     bool
	records chan proto.Record
	once    sync.Once
	err     error
}

// Records livre les événements, dans l'ordre. Le canal est fermé à la fin
// de l'abonnement ; Err en donne la cause.
func (s *ClientSubscription) Records() <-chan proto.Record { return s.records }

// Err rend la cause de la fin de l'abonnement.
func (s *ClientSubscription) Err() error { return s.err }

func (s *ClientSubscription) finish(err error) {
	s.once.Do(func() {
		s.err = err
		close(s.records)
	})
}

// Subscribe s'abonne à une session, désignée par son identifiant ou un
// préfixe, à partir du numéro qui suit afterSeq.
func (c *Client) Subscribe(ctx context.Context, ref string, afterSeq uint64) (*ClientSubscription, error) {
	sub := &ClientSubscription{records: make(chan proto.Record, SubscriptionBuffer)}
	_, err := c.request(ctx, func(id string) proto.Message {
		return &proto.Subscribe{ID: id, SessionID: ref, AfterSeq: afterSeq}
	}, sub)
	if err != nil {
		return nil, err
	}
	return sub, nil
}

// Prompt soumet une instruction. Le canal rendu livre les accusés, puis se
// ferme après l'accusé final (acceptée ou rejetée), ou à la perte de la
// connexion.
func (c *Client) Prompt(p proto.Prompt) (<-chan proto.CommandAck, error) {
	return c.command(p.CommandID, &p)
}

// Reply soumet une décision sur une demande d'approbation. Les accusés
// arrivent comme pour Prompt : l'accusé final est "accepted" si la décision
// a été appliquée, "rejected" sinon, avec l'issue effective de la demande.
func (c *Client) Reply(p proto.ApprovalReply) (<-chan proto.CommandAck, error) {
	return c.command(p.CommandID, &p)
}

// Cancel soumet l'interruption d'un tour. Les accusés arrivent comme pour
// Prompt.
func (c *Client) Cancel(p proto.Cancel) (<-chan proto.CommandAck, error) {
	return c.command(p.CommandID, &p)
}

func (c *Client) command(commandID string, m proto.Message) (<-chan proto.CommandAck, error) {
	if commandID == "" {
		return nil, errors.New("commande sans identifiant")
	}
	ch := make(chan proto.CommandAck, 4)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, c.err)
	}
	if _, busy := c.acks[commandID]; busy {
		c.mu.Unlock()
		return nil, fmt.Errorf("une commande %s attend déjà ses accusés sur cette connexion", commandID)
	}
	c.acks[commandID] = ch
	c.mu.Unlock()
	if err := c.w.Write(m); err != nil {
		c.mu.Lock()
		delete(c.acks, commandID)
		c.mu.Unlock()
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, err)
	}
	return ch, nil
}

// AnnounceFile annonce un fichier à écrire dans une session, désignée par
// son identifiant ou un préfixe. Avec f.ID, il reprend un envoi : la réponse
// donne l'octet où reprendre (Received).
func (c *Client) AnnounceFile(ctx context.Context, ref string, f proto.FileInfo) (proto.FileInfo, error) {
	m, err := c.request(ctx, func(id string) proto.Message {
		return &proto.FileAnnounce{ID: id, SessionID: ref, File: f}
	}, nil)
	if err != nil {
		return proto.FileInfo{}, err
	}
	return m.(*proto.FileStatus).File, nil
}

// WriteChunk écrit un morceau d'un fichier annoncé (files.ChunkWriter).
func (c *Client) WriteChunk(ctx context.Context, fileID string, offset int64, data []byte) (proto.FileInfo, error) {
	m, err := c.request(ctx, func(id string) proto.Message {
		return &proto.FileWrite{ID: id, FileID: fileID, Offset: offset, Data: data}
	}, nil)
	if err != nil {
		return proto.FileInfo{}, err
	}
	return m.(*proto.FileStatus).File, nil
}

// ReadChunk lit un morceau d'un fichier vérifié (files.ChunkReader).
func (c *Client) ReadChunk(ctx context.Context, fileID string, offset int64, n int) ([]byte, bool, error) {
	m, err := c.request(ctx, func(id string) proto.Message {
		return &proto.FileRead{ID: id, FileID: fileID, Offset: offset, Length: n}
	}, nil)
	if err != nil {
		return nil, false, err
	}
	d := m.(*proto.FileData)
	return d.Data, d.EOF, nil
}

// Files rend les fichiers d'une session, dans les deux sens.
func (c *Client) Files(ctx context.Context, ref string) ([]proto.FileInfo, error) {
	m, err := c.request(ctx, func(id string) proto.Message { return &proto.ListFiles{ID: id, SessionID: ref} }, nil)
	if err != nil {
		return nil, err
	}
	return m.(*proto.Files).Files, nil
}

// Upload annonce un fichier dans une session et l'écrit par morceaux depuis
// r. f donne le nom, la taille, l'empreinte, le type et le sens. Rend le
// fichier vérifié, ou l'erreur du démon (taille, quota, empreinte...).
func (c *Client) Upload(ctx context.Context, ref string, r io.ReaderAt, f proto.FileInfo) (proto.FileInfo, error) {
	info, err := c.AnnounceFile(ctx, ref, f)
	if err != nil {
		return info, err
	}
	return files.Send(ctx, c, info, r, files.ChunkSize, nil)
}
