package session

import (
	"errors"
	"sync"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// ErrNoSession signale une session absente du stockage.
var ErrNoSession = errors.New("session absente du stockage")

// Store garde les sessions et leur journal. Le registre l'appelle sous son
// verrou : un appel doit être court. La mémoire suffit en phase 1 ; un
// stockage persistant (bbolt, phase 2) implémentera la même interface.
type Store interface {
	// SaveSession enregistre ou remplace la description d'une session.
	SaveSession(info proto.SessionInfo) error
	// LoadSessions rend toutes les sessions connues, au démarrage du démon.
	LoadSessions() ([]proto.SessionInfo, error)
	// Append journalise un événement et lui attribue le numéro de séquence
	// suivant dans sa session, à partir de 1.
	Append(sessionID string, at time.Time, ev proto.Event) (proto.Record, error)
	// Read rend au plus limit événements de numéro strictement supérieur à
	// afterSeq, dans l'ordre (limit <= 0 : sans limite).
	Read(sessionID string, afterSeq uint64, limit int) ([]proto.Record, error)
	// Bounds rend les premier et dernier numéros conservés, 0 et 0 pour un
	// journal vide.
	Bounds(sessionID string) (first, last uint64, err error)
}

// MemoryStore est un Store en mémoire.
type MemoryStore struct {
	mu       sync.Mutex
	sessions map[string]proto.SessionInfo
	journals map[string][]proto.Record
}

// NewMemoryStore crée un stockage en mémoire vide.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{sessions: map[string]proto.SessionInfo{}, journals: map[string][]proto.Record{}}
}

// SaveSession implémente Store.
func (m *MemoryStore) SaveSession(info proto.SessionInfo) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[info.ID] = info
	return nil
}

// LoadSessions implémente Store.
func (m *MemoryStore) LoadSessions() ([]proto.SessionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]proto.SessionInfo, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s)
	}
	return out, nil
}

// Append implémente Store.
func (m *MemoryStore) Append(sessionID string, at time.Time, ev proto.Event) (proto.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[sessionID]; !ok {
		return proto.Record{}, ErrNoSession
	}
	j := m.journals[sessionID]
	var seq uint64 = 1
	if n := len(j); n > 0 {
		seq = j[n-1].Seq + 1
	}
	rec := proto.Record{SessionID: sessionID, Seq: seq, Time: at, Event: ev}
	m.journals[sessionID] = append(j, rec)
	return rec, nil
}

// Read implémente Store.
func (m *MemoryStore) Read(sessionID string, afterSeq uint64, limit int) ([]proto.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[sessionID]; !ok {
		return nil, ErrNoSession
	}
	j := m.journals[sessionID]
	if len(j) == 0 || afterSeq >= j[len(j)-1].Seq {
		return nil, nil
	}
	// Les numéros se suivent à partir du premier conservé.
	start := 0
	if afterSeq >= j[0].Seq {
		start = int(afterSeq - j[0].Seq + 1)
	}
	end := len(j)
	if limit > 0 && start+limit < end {
		end = start + limit
	}
	return append([]proto.Record(nil), j[start:end]...), nil
}

// Bounds implémente Store.
func (m *MemoryStore) Bounds(sessionID string) (uint64, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[sessionID]; !ok {
		return 0, 0, ErrNoSession
	}
	j := m.journals[sessionID]
	if len(j) == 0 {
		return 0, 0, nil
	}
	return j[0].Seq, j[len(j)-1].Seq, nil
}
