package session

import (
	"sync"

	"github.com/bornholm/teskatl/proto"
)

// Subscription suit le journal d'une session à partir d'un curseur.
//
// Replay rejoue le journal qui suit le curseur, jusqu'au dernier événement
// connu à l'abonnement ; C livre ensuite le direct, à partir de l'événement
// suivant. Les numéros croissent, avec des trous là où Store.Pack a retiré
// des événements que leur suite remplace. Le rejeu lit le stockage par pages, hors du verrou du registre,
// et le direct s'accumule dans C pendant ce temps : le passage de l'un à
// l'autre ne perd ni ne double rien (F12-10, F12-11).
//
// C est fermé à la fin de l'abonnement ; Err en donne alors la cause (nil
// pour une fin demandée).
type Subscription struct {
	SessionID string
	// Session décrit la session à l'abonnement, avec les bornes du journal.
	Session proto.SessionInfo
	// Gap signale un curseur plus ancien que le journal conservé : le rejeu
	// commence à Session.FirstSeq (CE-12).
	Gap bool

	reg   *Registry
	after uint64 // dernier numéro déjà connu du client
	until uint64 // dernier numéro à rejouer ; le direct suit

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

// Replay appelle fn pour chaque événement du journal entre le curseur et le
// direct, dans l'ordre. Il rend une erreur de code cursor_expired si la
// purge supprime des événements pendant le rejeu : le client doit se
// réabonner, et apprend alors la lacune. Une erreur de fn arrête le rejeu
// et est rendue telle quelle.
func (s *Subscription) Replay(fn func(proto.Record) error) error {
	if s.after >= s.until {
		return nil
	}
	next := s.after + 1
	if s.Gap {
		next = s.Session.FirstSeq
	}
	for next <= s.until {
		limit := s.reg.opts.ReplayPage
		if rest := s.until - next + 1; rest < uint64(limit) {
			limit = int(rest)
		}
		recs, err := s.reg.opts.Store.Read(s.SessionID, next-1, limit)
		if err != nil {
			return errorf(proto.CodeInternal, "lecture du journal impossible : %v", err)
		}
		// Un trou dans les numéros ne dit rien : le rangement en laisse
		// exprès. Seule la borne du journal, qui ne recule jamais, dit si une
		// purge a rattrapé la page qui vient d'être lue.
		first, _, err := s.reg.opts.Store.Bounds(s.SessionID)
		if err != nil {
			return errorf(proto.CodeInternal, "lecture du journal impossible : %v", err)
		}
		if first > next {
			return errorf(proto.CodeCursorExpired, "le journal a été purgé pendant le rejeu : réabonnement nécessaire depuis %d", next-1)
		}
		if len(recs) == 0 {
			// Le reste a été remplacé par un événement que livre le direct.
			return nil
		}
		for _, rec := range recs {
			if rec.Seq > s.until {
				return nil
			}
			if err := fn(rec); err != nil {
				return err
			}
			next = rec.Seq + 1
		}
	}
	return nil
}

// Backlog rend tout le rejeu d'un coup. Pratique pour les tests et les
// petits journaux.
func (s *Subscription) Backlog() ([]proto.Record, error) {
	var out []proto.Record
	err := s.Replay(func(rec proto.Record) error {
		out = append(out, rec)
		return nil
	})
	return out, err
}

// Subscribe abonne à une session à partir du numéro qui suit afterSeq.
func (r *Registry) Subscribe(sessionID string, afterSeq uint64) (*Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.sessions[sessionID]
	if !ok {
		return nil, errorf(proto.CodeUnknownSession, "session inconnue : %s", sessionID)
	}
	first, last, err := r.opts.Store.Bounds(sessionID)
	if err != nil {
		return nil, errorf(proto.CodeInternal, "lecture du journal impossible : %v", err)
	}
	info := e.info
	info.FirstSeq, info.LastSeq = first, last
	s := &Subscription{
		SessionID: sessionID,
		Session:   info,
		// Sans débordement pour un curseur au-delà du journal.
		Gap:   first > 0 && afterSeq < first-1,
		reg:   r,
		after: afterSeq,
		until: last,
		c:     make(chan proto.Record, r.opts.SubscriberBuffer),
	}
	e.subs[s] = struct{}{}
	return s, nil
}

// Subscribers rend le nombre d'abonnés d'une session.
func (r *Registry) Subscribers(sessionID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.sessions[sessionID]; ok {
		return len(e.subs)
	}
	return 0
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
