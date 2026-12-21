package session

import (
	"sync"

	"github.com/bornholm/teskatl/proto"
)

// Subscription suit le journal d'une session. Backlog contient le journal
// après le curseur au moment de l'abonnement ; C livre ensuite le direct,
// sans trou ni doublon avec Backlog. C est fermé à la fin de l'abonnement ;
// Err en donne alors la cause (nil pour une fin demandée).
type Subscription struct {
	SessionID string
	Session   proto.SessionInfo
	Backlog   []proto.Record
	// Gap signale un curseur plus ancien que le journal conservé.
	Gap bool

	c    chan proto.Record
	once sync.Once
	mu   sync.Mutex
	err  error
}

// C rend le canal du direct.
func (s *Subscription) C() <-chan proto.Record { return s.c }

// Err rend la cause de la fin de l'abonnement.
func (s *Subscription) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Subscribe abonne à une session à partir du numéro qui suit afterSeq.
func (r *Registry) Subscribe(sessionID string, afterSeq uint64) (*Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.sessions[sessionID]
	if !ok {
		return nil, errorf(proto.CodeUnknownSession, "session inconnue : %s", sessionID)
	}
	backlog, err := r.opts.Store.Read(sessionID, afterSeq, 0)
	if err != nil {
		return nil, errorf(proto.CodeInternal, "lecture du journal impossible : %v", err)
	}
	first, _, err := r.opts.Store.Bounds(sessionID)
	if err != nil {
		return nil, errorf(proto.CodeInternal, "lecture du journal impossible : %v", err)
	}
	s := &Subscription{
		SessionID: sessionID,
		Session:   e.info,
		Backlog:   backlog,
		// Sans débordement pour un curseur au-delà du journal.
		Gap: first > 0 && afterSeq < first-1,
		c:   make(chan proto.Record, r.opts.SubscriberBuffer),
	}
	e.subs[s] = struct{}{}
	return s, nil
}

// Unsubscribe met fin à un abonnement.
func (r *Registry) Unsubscribe(s *Subscription) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.sessions[s.SessionID]; ok {
		r.dropSub(e, s, nil)
	}
}

func (r *Registry) dropSub(e *entry, s *Subscription, cause error) {
	if _, ok := e.subs[s]; !ok {
		return
	}
	delete(e.subs, s)
	s.mu.Lock()
	s.err = cause
	s.mu.Unlock()
	s.once.Do(func() { close(s.c) })
}
