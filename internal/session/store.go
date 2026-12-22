package session

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/journal"
	"github.com/bornholm/teskatl/proto"
)

// ErrNoSession signale une session absente du stockage.
var ErrNoSession = errors.New("session absente du stockage")

// Source situe un événement dans le flux d'un adaptateur : l'identifiant du
// flux (Hello.Stream) et le numéro du message (EventMsg.Seq).
type Source struct {
	Stream string `json:"stream,omitempty"`
	Seq    uint64 `json:"seq,omitempty"`
}

// Stored est une session telle que le stockage la rend au démarrage.
type Stored struct {
	Info proto.SessionInfo
	// Source est la position du dernier message journalisé du flux de son
	// adaptateur.
	Source Source
	// Commands sont les accusés des commandes retenues, dans l'ordre de
	// leur réception.
	Commands []proto.CommandAck
}

// EventKey est un couple (type, clé) d'événement d'historique.
type EventKey struct {
	Kind string
	Key  string
}

// Sized est un événement journalisé avec sa taille encodée, telle que le
// stockage la compte.
type Sized struct {
	proto.Record
	Size int64
}

// Store garde les sessions, leur journal et ce qu'il faut pour les reprendre
// après un redémarrage du démon.
//
// Le registre l'appelle sous son verrou, qui est commun à toutes les
// sessions : la latence d'un appel (une transaction sur disque pour un
// stockage durable) retarde les événements de toutes les sessions, pas
// seulement de celle qui écrit. Un appel doit donc rester court ; les
// parcours longs (rejeu, purge) se font hors du verrou.
//
// Les numéros de séquence d'une session croissent à partir de 1 et ne sont
// jamais réutilisés, même quand la purge a vidé le journal (F12-04).
type Store interface {
	// SaveSession enregistre ou remplace la description d'une session.
	// FirstSeq, LastSeq et LastActivity viennent du journal : le stockage
	// peut les recalculer.
	SaveSession(info proto.SessionInfo) error
	// LoadSessions rend toutes les sessions connues, au démarrage du démon,
	// avec leurs bornes de journal à jour.
	LoadSessions() ([]Stored, error)
	// DeleteSession efface une session, son journal et ses commandes.
	DeleteSession(sessionID string) error

	// Append journalise un événement et lui attribue le numéro de séquence
	// suivant dans sa session. Si src n'est pas nil, la position du flux de
	// l'adaptateur est enregistrée dans la même opération. Un événement qui
	// porte une clé l'ajoute aux clés connues de la session.
	Append(sessionID string, at time.Time, ev proto.Event, src *Source) (proto.Record, error)
	// SetSource enregistre la position du flux de l'adaptateur sans
	// journaliser d'événement.
	SetSource(sessionID string, src Source) error
	// HasKeys indique, pour chaque couple, si un événement de ce type et de
	// cette clé a été journalisé dans la session, même s'il a été purgé
	// depuis (dans la limite de PruneKeys). Une seule lecture pour tous.
	HasKeys(sessionID string, keys []EventKey) ([]bool, error)
	// PruneKeys oublie les clés les plus anciennes au-delà de keep, parmi
	// celles des événements de numéro inférieur à before (déjà purgés). Elle
	// rend le nombre de clés oubliées.
	PruneKeys(sessionID string, keep int, before uint64) (int, error)
	// Read rend au plus limit événements de numéro strictement supérieur à
	// afterSeq, dans l'ordre (limit <= 0 : sans limite). Les numéros peuvent
	// avoir des trous : ceux que Pack a retirés.
	Read(sessionID string, afterSeq uint64, limit int) ([]proto.Record, error)
	// ReadSized fait comme Read et rend aussi la taille encodée de chaque
	// événement, sans le réencoder.
	ReadSized(sessionID string, afterSeq uint64, limit int) ([]Sized, error)
	// Bounds rend le premier numéro conservé et le dernier numéro attribué :
	// 0 et 0 pour un journal jamais écrit, last+1 et last pour un journal
	// entièrement purgé. Un événement retiré par Pack compte comme conservé :
	// rien ne manque à qui lit la suite.
	Bounds(sessionID string) (first, last uint64, err error)
	// Size rend la taille du journal conservé, en octets encodés, avant
	// toute compression.
	Size(sessionID string) (int64, error)
	// Trim supprime les événements de numéro strictement inférieur à
	// firstKept. Les clés de ces événements restent connues.
	Trim(sessionID string, firstKept uint64) error
	// Pack retire du journal les événements que leur suite remplace
	// (journal.Superseded) et range le reste au plus serré. Bounds et les
	// clés n'en changent pas, et un lecteur qui a reçu une partie de ce qui
	// est retiré arrive au même état. Elle rend le nombre d'événements
	// retirés. Append et Read peuvent courir en même temps, pas Trim ni un
	// autre Pack.
	Pack(sessionID string) (dropped int, err error)

	// SaveCommand enregistre ou met à jour l'accusé d'une commande.
	SaveCommand(sessionID string, ack proto.CommandAck) error
	// DeleteCommands oublie des commandes.
	DeleteCommands(sessionID string, ids []string) error
}

// RecordSize rend la taille d'un événement journalisé, telle que la comptent
// les stockages : la longueur de son encodage JSON.
func RecordSize(rec proto.Record) int64 {
	b, err := json.Marshal(rec)
	if err != nil {
		return 0
	}
	return int64(len(b))
}

// MemoryStore est un Store en mémoire, pour les tests.
type MemoryStore struct {
	mu       sync.Mutex
	sessions map[string]*memSession
}

type memSession struct {
	info    proto.SessionInfo
	journal []proto.Record
	sizes   []int64
	size    int64
	last    uint64
	// first est le premier numéro conservé, et packed le dernier que Pack a
	// examiné ; first est nul tant que rien n'est écrit.
	first    uint64
	packed   uint64
	source   Source
	keys     map[EventKey]uint64 // numéro de l'événement qui a apporté la clé
	commands map[string]proto.CommandAck
	order    map[string]int
	n        int
}

// NewMemoryStore crée un stockage en mémoire vide.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{sessions: map[string]*memSession{}}
}

func (m *MemoryStore) get(id string) (*memSession, error) {
	s, ok := m.sessions[id]
	if !ok {
		return nil, ErrNoSession
	}
	return s, nil
}

// SaveSession implémente Store.
func (m *MemoryStore) SaveSession(info proto.SessionInfo) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[info.ID]
	if !ok {
		s = &memSession{keys: map[EventKey]uint64{}, commands: map[string]proto.CommandAck{}, order: map[string]int{}}
		m.sessions[info.ID] = s
	}
	s.info = info
	return nil
}

// LoadSessions implémente Store.
func (m *MemoryStore) LoadSessions() ([]Stored, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Stored, 0, len(m.sessions))
	for _, s := range m.sessions {
		st := Stored{Info: s.info, Source: s.source}
		st.Info.FirstSeq, st.Info.LastSeq = s.bounds()
		if n := len(s.journal); n > 0 && s.journal[n-1].Time.After(st.Info.LastActivity) {
			st.Info.LastActivity = s.journal[n-1].Time
		}
		ids := make([]string, 0, len(s.commands))
		for id := range s.commands {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return s.order[ids[i]] < s.order[ids[j]] })
		for _, id := range ids {
			st.Commands = append(st.Commands, s.commands[id])
		}
		out = append(out, st)
	}
	return out, nil
}

// DeleteSession implémente Store.
func (m *MemoryStore) DeleteSession(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, id)
	return nil
}

// Append implémente Store.
func (m *MemoryStore) Append(sessionID string, at time.Time, ev proto.Event, src *Source) (proto.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return proto.Record{}, err
	}
	s.last++
	if s.first == 0 {
		s.first = s.last
	}
	rec := proto.Record{SessionID: sessionID, Seq: s.last, Time: at, Event: ev}
	size := RecordSize(rec)
	s.journal = append(s.journal, rec)
	s.sizes = append(s.sizes, size)
	s.size += size
	if src != nil {
		s.source = *src
	}
	if ev.Key != "" {
		s.keys[EventKey{ev.Kind, ev.Key}] = rec.Seq
	}
	return rec, nil
}

// SetSource implémente Store.
func (m *MemoryStore) SetSource(sessionID string, src Source) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return err
	}
	s.source = src
	return nil
}

// HasKeys implémente Store.
func (m *MemoryStore) HasKeys(sessionID string, keys []EventKey) ([]bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]bool, len(keys))
	for i, k := range keys {
		_, out[i] = s.keys[k]
	}
	return out, nil
}

// PruneKeys implémente Store.
func (m *MemoryStore) PruneKeys(sessionID string, keep int, before uint64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return 0, err
	}
	excess := len(s.keys) - keep
	if excess <= 0 {
		return 0, nil
	}
	type aged struct {
		k   EventKey
		seq uint64
	}
	var old []aged
	for k, seq := range s.keys {
		if seq < before {
			old = append(old, aged{k, seq})
		}
	}
	sort.Slice(old, func(i, j int) bool { return old[i].seq < old[j].seq })
	n := min(excess, len(old))
	for _, a := range old[:n] {
		delete(s.keys, a.k)
	}
	return n, nil
}

// Read implémente Store.
func (m *MemoryStore) Read(sessionID string, afterSeq uint64, limit int) ([]proto.Record, error) {
	sized, err := m.ReadSized(sessionID, afterSeq, limit)
	if err != nil || len(sized) == 0 {
		return nil, err
	}
	out := make([]proto.Record, len(sized))
	for i, r := range sized {
		out[i] = r.Record
	}
	return out, nil
}

// ReadSized implémente Store.
func (m *MemoryStore) ReadSized(sessionID string, afterSeq uint64, limit int) ([]Sized, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return nil, err
	}
	j := s.journal
	if len(j) == 0 || afterSeq >= j[len(j)-1].Seq {
		return nil, nil
	}
	start := sort.Search(len(j), func(i int) bool { return j[i].Seq > afterSeq })
	end := len(j)
	if limit > 0 && start+limit < end {
		end = start + limit
	}
	out := make([]Sized, 0, end-start)
	for i := start; i < end; i++ {
		out = append(out, Sized{Record: j[i], Size: s.sizes[i]})
	}
	return out, nil
}

func (s *memSession) bounds() (uint64, uint64) { return s.first, s.last }

// Bounds implémente Store.
func (m *MemoryStore) Bounds(sessionID string) (uint64, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return 0, 0, err
	}
	first, last := s.bounds()
	return first, last, nil
}

// Size implémente Store.
func (m *MemoryStore) Size(sessionID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return 0, err
	}
	return s.size, nil
}

// Trim implémente Store.
func (m *MemoryStore) Trim(sessionID string, firstKept uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return err
	}
	n := 0
	for n < len(s.journal) && s.journal[n].Seq < firstKept {
		s.size -= s.sizes[n]
		n++
	}
	s.journal = append([]proto.Record(nil), s.journal[n:]...)
	s.sizes = append([]int64(nil), s.sizes[n:]...)
	if s.first < firstKept {
		s.first = min(firstKept, s.last+1)
	}
	return nil
}

// Pack implémente Store. Rien à compresser en mémoire : seuls partent les
// événements remplacés.
func (m *MemoryStore) Pack(sessionID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return 0, err
	}
	start := sort.Search(len(s.journal), func(i int) bool { return s.journal[i].Seq > s.packed })
	var events []proto.Event
	for _, rec := range s.journal[start:] {
		events = append(events, rec.Event)
	}
	drop, pending := journal.Superseded(events)
	kept, sizes := s.journal[:start:start], s.sizes[:start:start]
	n := 0
	for i, rec := range s.journal[start:] {
		if i < pending {
			s.packed = rec.Seq
			if drop[i] {
				s.size -= s.sizes[start+i]
				n++
				continue
			}
		}
		kept, sizes = append(kept, rec), append(sizes, s.sizes[start+i])
	}
	s.journal, s.sizes = kept, sizes
	return n, nil
}

// SaveCommand implémente Store.
func (m *MemoryStore) SaveCommand(sessionID string, ack proto.CommandAck) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return err
	}
	if _, ok := s.order[ack.CommandID]; !ok {
		s.n++
		s.order[ack.CommandID] = s.n
	}
	s.commands[ack.CommandID] = ack
	return nil
}

// DeleteCommands implémente Store.
func (m *MemoryStore) DeleteCommands(sessionID string, ids []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.get(sessionID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		delete(s.commands, id)
		delete(s.order, id)
	}
	return nil
}
