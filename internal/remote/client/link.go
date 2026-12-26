package client

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/proto"
)

// LinkListener reçoit les changements d'état du lien avec une machine.
// Les appels viennent d'une goroutine du lien et ne doivent pas bloquer.
type LinkListener interface {
	// OnLinkState signale un état (LinkConnecting, LinkDirect, LinkRelayed,
	// LinkOffline, LinkRefused) et sa cause éventuelle.
	OnLinkState(state, detail string)
}

// FollowHandler reçoit les événements d'une session suivie. Les appels
// viennent d'une goroutine du lien, dans l'ordre, et ne doivent pas
// bloquer longtemps.
type FollowHandler interface {
	// OnSubscribed signale chaque (ré)abonnement, avec l'état courant de
	// la session ; gap signale des événements purgés après le curseur.
	OnSubscribed(info proto.SessionInfo, gap bool)
	// OnRecord livre un événement : numéros strictement croissants, sans
	// doublon d'une reconnexion à l'autre.
	OnRecord(rec proto.Record)
	// OnEnd signale la fin définitive du suivi (session inconnue, Stop).
	OnEnd(err error)
}

// Délais de reconnexion : croissants et bornés (F19-07).
//
// Une commande renvoyée avec le même identifiant après une coupure reste
// dédoublonnée quel que soit le délai : le registre de la machine ne la
// retient pas pour une durée mais par nombre (MaxCommands, puis
// MaxTombstones identifiants finalisés par session, 512 et 8192 par
// défaut), sur disque, à travers ses redémarrages. Un renvoi après
// maxBackoff ne sort de la fenêtre que si des milliers d'autres commandes
// ont été finalisées dans la même session entre-temps ; aucune borne côté
// client n'est donc nécessaire.
var (
	minBackoff = 500 * time.Millisecond
	maxBackoff = 30 * time.Second
	// pathPoll sépare deux relevés du chemin, pour voir un circuit devenir
	// direct (F19-04).
	pathPoll = 5 * time.Second
)

// Link tient une connexion à une machine : il se reconnecte seul après une
// coupure, avec un délai croissant, et réabonne les sessions suivies à
// partir de leur curseur.
type Link struct {
	c        *Client
	machine  string
	listener LinkListener

	ctx    context.Context
	cancel context.CancelFunc
	kick   chan struct{}
	done   chan struct{}

	mu      sync.Mutex
	conn    *Conn
	state   string
	detail  string
	follows map[*Follow]struct{}
	changed chan struct{}
}

// Link ouvre un lien avec une machine appairée. listener peut être nil.
func (c *Client) Link(ref string, listener LinkListener) (*Link, error) {
	m, err := c.Machine(ref)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(c.ctx)
	l := &Link{
		c: c, machine: m.ID, listener: listener, ctx: ctx, cancel: cancel,
		kick: make(chan struct{}, 1), done: make(chan struct{}),
		follows: map[*Follow]struct{}{}, changed: make(chan struct{}),
	}
	go l.run()
	return l, nil
}

// MachineID rend l'identité de la machine.
func (l *Link) MachineID() string { return l.machine }

// State rend l'état du lien et sa cause éventuelle.
func (l *Link) State() (state, detail string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state, l.detail
}

// Reconnect demande une tentative immédiate (changement de réseau, F19-08,
// ou reconnexion manuelle, F03-07), même après un refus.
func (l *Link) Reconnect() {
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

// Drop coupe la connexion établie, s'il y en a une : le lien se reconnecte
// aussitôt et réabonne ses suivis. Sert après un changement de réseau, où
// la connexion en place passe par une interface disparue.
func (l *Link) Drop() {
	l.mu.Lock()
	conn := l.conn
	l.mu.Unlock()
	if conn != nil {
		conn.Close()
	}
}

// Close ferme le lien et met fin aux suivis.
func (l *Link) Close() {
	l.cancel()
	<-l.done
}

func (l *Link) setState(state, detail string) {
	l.mu.Lock()
	same := l.state == state && l.detail == detail
	l.state, l.detail = state, detail
	if !same {
		close(l.changed)
		l.changed = make(chan struct{})
	}
	l.mu.Unlock()
	if !same && l.listener != nil {
		l.listener.OnLinkState(state, detail)
	}
}

// WaitState attend que le lien soit dans l'un des états donnés.
func (l *Link) WaitState(ctx context.Context, states ...string) (string, error) {
	for {
		l.mu.Lock()
		st, ch := l.state, l.changed
		l.mu.Unlock()
		for _, s := range states {
			if st == s {
				return st, nil
			}
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return st, ctx.Err()
		}
	}
}

func (l *Link) run() {
	defer close(l.done)
	defer func() {
		l.mu.Lock()
		follows := l.follows
		l.follows = map[*Follow]struct{}{}
		l.mu.Unlock()
		for f := range follows {
			f.end(errors.New("lien fermé"))
		}
	}()
	backoff := minBackoff
	for l.ctx.Err() == nil {
		l.setState(LinkConnecting, "")
		conn, err := l.c.Dial(l.ctx, l.machine)
		if err != nil {
			if l.ctx.Err() != nil {
				return
			}
			state := LinkOffline
			wait := backoff
			if errors.Is(err, ErrUnauthorized) {
				// Un refus ne se règle pas en insistant : on attend une
				// demande explicite.
				state, wait = LinkRefused, 0
			}
			l.setState(state, err.Error())
			if !l.wait(wait) {
				return
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}
		backoff = minBackoff
		l.mu.Lock()
		l.conn = conn
		follows := make([]*Follow, 0, len(l.follows))
		for f := range l.follows {
			follows = append(follows, f)
		}
		l.mu.Unlock()
		l.setState(conn.Path(), "")
		for _, f := range follows {
			go f.serve(conn)
		}
		l.hold(conn)
		l.mu.Lock()
		l.conn = nil
		l.mu.Unlock()
		conn.Close()
		if l.ctx.Err() != nil {
			return
		}
		l.setState(LinkOffline, fmt.Sprintf("connexion perdue : %v", conn.Err()))
	}
}

// wait attend d (0 : sans limite) ou une demande de reconnexion ; false si
// le lien est fermé.
func (l *Link) wait(d time.Duration) bool {
	var timer <-chan time.Time
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-l.ctx.Done():
		return false
	case <-l.kick:
	case <-timer:
	}
	return true
}

// hold suit une connexion jusqu'à sa chute, en relevant son chemin.
func (l *Link) hold(conn *Conn) {
	t := time.NewTicker(pathPoll)
	defer t.Stop()
	for {
		select {
		case <-conn.Done():
			return
		case <-l.ctx.Done():
			return
		case <-l.kick:
			// Reconnexion demandée sur un lien établi : on garde la
			// connexion si elle répond.
			ctx, cancel := context.WithTimeout(l.ctx, 5*time.Second)
			_, err := conn.Sessions(ctx)
			cancel()
			if err != nil {
				return
			}
		case <-t.C:
		}
		if p := conn.Path(); p != LinkOffline {
			l.setState(p, "")
		}
	}
}

// ErrNotConnected : le lien n'a pas de connexion établie ; la commande
// n'a pas été envoyée. Enveloppe ErrUnreachable.
var ErrNotConnected = fmt.Errorf("%w : lien non établi", ErrUnreachable)

// current rend la connexion établie, ou ErrNotConnected.
func (l *Link) current() (*Conn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn == nil {
		return nil, fmt.Errorf("%w (%s)", ErrNotConnected, l.detail)
	}
	return l.conn, nil
}

// Sessions rend la liste des sessions de la machine.
func (l *Link) Sessions(ctx context.Context) ([]proto.SessionInfo, error) {
	conn, err := l.current()
	if err != nil {
		return nil, err
	}
	return conn.Sessions(ctx)
}

// finalAck attend l'accusé final d'une commande. Une connexion perdue
// avant lui laisse le résultat inconnu (ERR-03) : la commande peut être
// renvoyée avec le même identifiant, le démon ne l'appliquera qu'une fois.
func finalAck(ctx context.Context, ch <-chan proto.CommandAck) (proto.CommandAck, error) {
	for {
		select {
		case a, ok := <-ch:
			if !ok {
				return proto.CommandAck{}, fmt.Errorf("%w : connexion perdue avant l'accusé, résultat inconnu", ErrUnreachable)
			}
			if a.Status != proto.AckReceived {
				return a, nil
			}
		case <-ctx.Done():
			return proto.CommandAck{}, ctx.Err()
		}
	}
}

// Prompt envoie une instruction et rend son accusé final.
func (l *Link) Prompt(ctx context.Context, p proto.Prompt) (proto.CommandAck, error) {
	return l.PromptAcks(ctx, p, nil)
}

// PromptAcks envoie une instruction et rend son accusé final ; onAck, s'il
// est fourni, reçoit aussi l'accusé intermédiaire (reçue par le démon).
func (l *Link) PromptAcks(ctx context.Context, p proto.Prompt, onAck func(proto.CommandAck)) (proto.CommandAck, error) {
	conn, err := l.current()
	if err != nil {
		return proto.CommandAck{}, err
	}
	ch, err := conn.Prompt(p)
	if err != nil {
		return proto.CommandAck{}, err
	}
	return relayAcks(ctx, ch, onAck)
}

// relayAcks rend l'accusé final de ch et passe les accusés intermédiaires
// à onAck, jamais après son retour : l'accusé tardif d'une tentative
// abandonnée (échéance de ctx) ne touche pas à l'état de la suivante. Le
// reste de ch est vidé à part jusqu'à sa fermeture (accusé final ou perte
// de la connexion).
func relayAcks(ctx context.Context, ch <-chan proto.CommandAck, onAck func(proto.CommandAck)) (proto.CommandAck, error) {
	if onAck == nil {
		return finalAck(ctx, ch)
	}
	var (
		mu       sync.Mutex
		returned bool
	)
	done := make(chan struct{})
	relay := make(chan proto.CommandAck, 4)
	go func() {
		defer close(relay)
		for a := range ch {
			if a.Status == proto.AckReceived {
				mu.Lock()
				if !returned {
					onAck(a)
				}
				mu.Unlock()
			}
			select {
			case relay <- a:
			case <-done:
			}
		}
	}()
	ack, err := finalAck(ctx, relay)
	mu.Lock()
	returned = true
	mu.Unlock()
	close(done)
	return ack, err
}

// Reply envoie une décision d'approbation et rend son accusé final, qui
// porte l'issue effective de la demande.
func (l *Link) Reply(ctx context.Context, r proto.ApprovalReply) (proto.CommandAck, error) {
	conn, err := l.current()
	if err != nil {
		return proto.CommandAck{}, err
	}
	ch, err := conn.Reply(r)
	if err != nil {
		return proto.CommandAck{}, err
	}
	return finalAck(ctx, ch)
}

// Cancel demande l'interruption d'un tour et rend son accusé final.
func (l *Link) Cancel(ctx context.Context, c proto.Cancel) (proto.CommandAck, error) {
	conn, err := l.current()
	if err != nil {
		return proto.CommandAck{}, err
	}
	ch, err := conn.Cancel(c)
	if err != nil {
		return proto.CommandAck{}, err
	}
	return finalAck(ctx, ch)
}

// AnswerQuestions répond à un questionnaire et rend l'accusé final.
func (l *Link) AnswerQuestions(ctx context.Context, p proto.QuestionReply) (proto.CommandAck, error) {
	conn, err := l.current()
	if err != nil {
		return proto.CommandAck{}, err
	}
	ch, err := conn.AnswerQuestions(p)
	if err != nil {
		return proto.CommandAck{}, err
	}
	return finalAck(ctx, ch)
}

// Models rend une page des modèles d'une session.
func (l *Link) Models(ctx context.Context, q proto.ListModels) (*proto.Models, error) {
	conn, err := l.current()
	if err != nil {
		return nil, err
	}
	return conn.Models(ctx, q)
}

// SetModel change le modèle d'une session et rend l'accusé final.
func (l *Link) SetModel(ctx context.Context, p proto.SetModel) (proto.CommandAck, error) {
	conn, err := l.current()
	if err != nil {
		return proto.CommandAck{}, err
	}
	ch, err := conn.SetModel(p)
	if err != nil {
		return proto.CommandAck{}, err
	}
	return finalAck(ctx, ch)
}

// SetReasoning change le niveau de raisonnement d'une session et rend
// l'accusé final.
func (l *Link) SetReasoning(ctx context.Context, p proto.SetReasoning) (proto.CommandAck, error) {
	conn, err := l.current()
	if err != nil {
		return proto.CommandAck{}, err
	}
	ch, err := conn.SetReasoning(p)
	if err != nil {
		return proto.CommandAck{}, err
	}
	return finalAck(ctx, ch)
}

// SetTitle change le titre d'une session et rend l'accusé final.
func (l *Link) SetTitle(ctx context.Context, p proto.SetTitle) (proto.CommandAck, error) {
	conn, err := l.current()
	if err != nil {
		return proto.CommandAck{}, err
	}
	ch, err := conn.SetTitle(p)
	if err != nil {
		return proto.CommandAck{}, err
	}
	return finalAck(ctx, ch)
}

// Follow est le suivi d'une session à travers les reconnexions.
type Follow struct {
	l       *Link
	session string
	h       FollowHandler

	mu     sync.Mutex
	cursor uint64
	ended  bool
	// conn et sub sont l'abonnement en cours, désabonné par Stop.
	conn *Conn
	sub  *clientapi.ClientSubscription
	// serving sérialise les abonnements : un seul à la fois livre.
	serving sync.Mutex
}

// Follow suit une session à partir du numéro qui suit afterSeq. Le suivi
// survit aux coupures : à chaque reconnexion, il se réabonne après le
// dernier événement livré.
func (l *Link) Follow(sessionID string, afterSeq uint64, h FollowHandler) *Follow {
	f := &Follow{l: l, session: sessionID, h: h, cursor: afterSeq}
	l.mu.Lock()
	l.follows[f] = struct{}{}
	conn := l.conn
	l.mu.Unlock()
	if conn != nil {
		go f.serve(conn)
	}
	return f
}

// Cursor rend le dernier numéro livré.
func (f *Follow) Cursor() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cursor
}

// Stop arrête le suivi : la machine est désabonnée, elle cesse d'émettre
// les événements de la session, et la goroutine du suivi se termine.
func (f *Follow) Stop() {
	f.l.mu.Lock()
	delete(f.l.follows, f)
	f.l.mu.Unlock()
	f.end(nil)
	f.mu.Lock()
	conn, sub := f.conn, f.sub
	f.conn, f.sub = nil, nil
	f.mu.Unlock()
	if sub != nil {
		conn.Unsubscribe(sub)
	}
}

func (f *Follow) end(err error) {
	f.mu.Lock()
	if f.ended {
		f.mu.Unlock()
		return
	}
	f.ended = true
	f.mu.Unlock()
	f.h.OnEnd(err)
}

func (f *Follow) isEnded() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ended
}

// retryable : un réabonnement sur la même connexion reprend le fil.
func retryable(err error) bool {
	var re *clientapi.RemoteError
	return errors.As(err, &re) && (re.Code == proto.CodeLagging || re.Code == proto.CodeCursorExpired)
}

// fail termine le suivi sur une erreur définitive du démon (session
// inconnue ou effacée, requête refusée) : il quitte le lien et OnEnd reçoit
// l'erreur. Les autres erreurs (connexion perdue) ne font rien : le lien
// réabonnera le suivi à la reconnexion.
func (f *Follow) fail(err error) {
	var re *clientapi.RemoteError
	if !errors.As(err, &re) || retryable(err) {
		return
	}
	f.l.mu.Lock()
	delete(f.l.follows, f)
	f.l.mu.Unlock()
	f.end(err)
}

// serve abonne le suivi sur une connexion et livre ses événements jusqu'à
// la chute de la connexion ou la fin du suivi.
func (f *Follow) serve(conn *Conn) {
	f.serving.Lock()
	defer f.serving.Unlock()
	for !f.isEnded() {
		select {
		case <-conn.Done():
			return
		default:
		}
		ctx, cancel := context.WithTimeout(f.l.ctx, 10*time.Second)
		sub, err := conn.Subscribe(ctx, f.session, f.Cursor())
		cancel()
		if err != nil {
			f.fail(err)
			return
		}
		f.mu.Lock()
		stopped := f.ended
		if !stopped {
			f.conn, f.sub = conn, sub
		}
		f.mu.Unlock()
		if stopped {
			// Arrêté pendant l'abonnement.
			conn.Unsubscribe(sub)
			return
		}
		f.h.OnSubscribed(sub.Session, sub.Gap)
		if sub.Gap {
			f.mu.Lock()
			if first := sub.Session.FirstSeq; first > 0 && first-1 > f.cursor {
				f.cursor = first - 1
			}
			f.mu.Unlock()
		}
		for rec := range sub.Records() {
			if f.isEnded() {
				return
			}
			f.mu.Lock()
			if rec.Seq <= f.cursor {
				f.mu.Unlock()
				continue
			}
			f.cursor = rec.Seq
			f.mu.Unlock()
			f.h.OnRecord(rec)
		}
		if err := sub.Err(); err != nil && !retryable(err) {
			// Erreur du démon sur une connexion vivante (session
			// effacée) : définitive, le suivi se termine. Connexion
			// perdue : le lien réabonnera à la reconnexion.
			f.fail(err)
			return
		}
		select {
		case <-conn.Done():
			return
		case <-f.l.ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}
