package clientapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"

	"github.com/bornholm/teskatl/proto"
)

// ErrUnreachable signale un démon absent, injoignable ou perdu en route.
// Une nouvelle connexion peut réussir.
var ErrUnreachable = errors.New("démon injoignable")

// RemoteError est une erreur rendue par le démon, avec son code.
type RemoteError struct {
	Code    string
	Message string
}

func (e *RemoteError) Error() string { return fmt.Sprintf("%s (%s)", e.Message, e.Code) }

// MsgConn est une connexion vue du client, quel que soit son encodage.
type MsgConn interface {
	// Read lit le message suivant ; une erreur qui enveloppe
	// proto.ErrMalformed laisse la lecture continuer.
	Read() (proto.Message, error)
	// Write écrit un message ; sûre en accès concurrent.
	Write(proto.Message) error
	Close() error
}

// Client est un client du démon. Une connexion porte plusieurs requêtes,
// abonnements et commandes à la fois.
type Client struct {
	mc MsgConn

	mu      sync.Mutex
	nextID  int
	pending map[string]*pending
	subs    map[string]*ClientSubscription
	acks    map[string]chan proto.CommandAck
	err     error
	done    chan struct{}
	onPair  func(proto.PairUpdate)
}

type pending struct {
	ch  chan proto.Message
	sub *ClientSubscription
}

// Handshake se présente sur mc et attend l'accueil du démon. L'échéance de
// ctx borne l'attente : à son terme, mc est fermée. Un refus du démon rend
// une *RemoteError ; une connexion perdue, ErrUnreachable.
func Handshake(ctx context.Context, mc MsgConn, name, version string) (*Client, error) {
	return HandshakeHello(ctx, mc, proto.ClientHello{Client: name, ClientVersion: version})
}

// HandshakeHello est Handshake avec une présentation complète ; ses
// versions sont celles du paquet proto.
func HandshakeHello(ctx context.Context, mc MsgConn, h proto.ClientHello) (*Client, error) {
	h.Versions = proto.SupportedVersions
	stop := context.AfterFunc(ctx, func() { mc.Close() })
	m, err := func() (proto.Message, error) {
		if err := mc.Write(&h); err != nil {
			return nil, err
		}
		for {
			m, err := mc.Read()
			if errors.Is(err, proto.ErrMalformed) {
				continue
			}
			return m, err
		}
	}()
	if !stop() {
		mc.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w : %v", ErrUnreachable, ctx.Err())
		}
	}
	if err != nil {
		mc.Close()
		return nil, fmt.Errorf("%w : %v", ErrUnreachable, err)
	}
	switch m := m.(type) {
	case *proto.Welcome:
	case *proto.Refused:
		mc.Close()
		return nil, &RemoteError{Code: m.Code, Message: m.Message}
	default:
		mc.Close()
		return nil, fmt.Errorf("réponse inattendue du démon : %s", m.MessageType())
	}
	c := &Client{
		mc:      mc,
		pending: map[string]*pending{}, subs: map[string]*ClientSubscription{},
		acks: map[string]chan proto.CommandAck{}, done: make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

// Close ferme la connexion.
func (c *Client) Close() error {
	err := c.mc.Close()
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

func (c *Client) readLoop() {
	var err error
	for {
		var m proto.Message
		m, err = c.mc.Read()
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
		s.finish(fmt.Errorf("%w : connexion perdue", ErrUnreachable))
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
				go c.mc.Write(&proto.Unsubscribe{SessionID: m.SessionID})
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
	case *proto.PairOffer:
		c.reply(m.ID, m)
	case *proto.Devices:
		c.reply(m.ID, m)
	case *proto.DeviceMsg:
		c.reply(m.ID, m)
	case *proto.FileStatus:
		c.reply(m.ID, m)
	case *proto.FileData:
		c.reply(m.ID, m)
	case *proto.Files:
		c.reply(m.ID, m)
	case *proto.Models:
		c.reply(m.ID, m)
	case *proto.PairUpdate:
		if c.onPair != nil {
			c.onPair(*m)
		}
	}
}

// OnPairUpdate fixe la fonction appelée pour chaque pair_update reçu. Elle
// est appelée par le lecteur de la connexion et ne doit pas bloquer. À
// fixer avant la requête qui ouvre la procédure.
func (c *Client) OnPairUpdate(f func(proto.PairUpdate)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onPair = f
}

// Request envoie une requête construite avec l'identifiant fourni et rend
// la réponse qui porte cet identifiant. Une réponse "error" devient une
// *RemoteError.
func (c *Client) Request(ctx context.Context, build func(id string) proto.Message) (proto.Message, error) {
	return c.request(ctx, build, nil)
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
		return nil, fmt.Errorf("%w : %v", ErrUnreachable, c.err)
	}
	c.nextID++
	id := "r" + strconv.Itoa(c.nextID)
	p := &pending{ch: make(chan proto.Message, 1), sub: sub}
	c.pending[id] = p
	c.mu.Unlock()
	if err := c.mc.Write(build(id)); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("%w : %v", ErrUnreachable, err)
	}
	select {
	case m, ok := <-p.ch:
		if !ok {
			return nil, fmt.Errorf("%w : connexion perdue", ErrUnreachable)
		}
		if e, isErr := m.(*proto.Error); isErr {
			return nil, &RemoteError{Code: e.Code, Message: e.Message}
		}
		return m, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		// La réponse a pu être traitée juste avant l'expiration : un
		// abonnement déjà enregistré que personne ne lira est retiré, et
		// le démon cesse de l'alimenter.
		orphan := sub != nil && sub.Session.ID != "" && c.subs[sub.Session.ID] == sub
		if orphan {
			delete(c.subs, sub.Session.ID)
		}
		c.mu.Unlock()
		if orphan {
			sub.finish(nil)
			_ = c.mc.Write(&proto.Unsubscribe{SessionID: sub.Session.ID})
		}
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

// Unsubscribe met fin à un abonnement : le démon cesse d'émettre les
// événements de la session sur cette connexion, et le canal Records se
// ferme (Err rend nil).
func (c *Client) Unsubscribe(sub *ClientSubscription) {
	c.mu.Lock()
	id := sub.Session.ID
	mine := id != "" && c.subs[id] == sub
	if mine {
		delete(c.subs, id)
	}
	c.mu.Unlock()
	sub.finish(nil)
	if mine {
		_ = c.mc.Write(&proto.Unsubscribe{SessionID: id})
	}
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

// AnswerQuestions soumet la réponse à un questionnaire. Les accusés arrivent
// comme pour Prompt.
func (c *Client) AnswerQuestions(p proto.QuestionReply) (<-chan proto.CommandAck, error) {
	return c.command(p.CommandID, &p)
}

// Models demande une page des modèles d'une session ; q.ID est fixé ici.
func (c *Client) Models(ctx context.Context, q proto.ListModels) (*proto.Models, error) {
	m, err := c.request(ctx, func(id string) proto.Message { q.ID = id; return &q }, nil)
	if err != nil {
		return nil, err
	}
	r, ok := m.(*proto.Models)
	if !ok {
		return nil, fmt.Errorf("réponse inattendue : %s", m.MessageType())
	}
	return r, nil
}

// SetModel change le modèle d'une session. Les accusés arrivent comme pour
// Prompt.
func (c *Client) SetModel(p proto.SetModel) (<-chan proto.CommandAck, error) {
	return c.command(p.CommandID, &p)
}

// SetReasoning change le niveau de raisonnement d'une session. Les accusés
// arrivent comme pour Prompt.
func (c *Client) SetReasoning(p proto.SetReasoning) (<-chan proto.CommandAck, error) {
	return c.command(p.CommandID, &p)
}

// SetTitle change le titre d'une session. Les accusés arrivent comme pour
// Prompt.
func (c *Client) SetTitle(p proto.SetTitle) (<-chan proto.CommandAck, error) {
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
		return nil, fmt.Errorf("%w : %v", ErrUnreachable, c.err)
	}
	if _, busy := c.acks[commandID]; busy {
		c.mu.Unlock()
		return nil, fmt.Errorf("une commande %s attend déjà ses accusés sur cette connexion", commandID)
	}
	c.acks[commandID] = ch
	c.mu.Unlock()
	if err := c.mc.Write(m); err != nil {
		c.mu.Lock()
		delete(c.acks, commandID)
		c.mu.Unlock()
		return nil, fmt.Errorf("%w : %v", ErrUnreachable, err)
	}
	return ch, nil
}
