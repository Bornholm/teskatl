package mobile

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/bornholm/teskatl/internal/journal"
	"github.com/bornholm/teskatl/proto"
)

// store est l'historique local du téléphone, dans un fichier bbolt :
//
//	events/<machine>/<session>/<seq sur 8 octets> → storedEvent, les récents
//	blocks/<machine>/<session>/<seq sur 8 octets> → bloc de storedEvent
//	sessions/<machine>/<session>                   → sessionView
//	commands/<rang sur 8 octets>                   → commandView
//	command_ids/<identifiant de commande>          → rang
//	transfers/<identifiant de transfert>           → transferView
//
// Les numéros de séquence sont ceux de la machine : un événement n'est
// gardé qu'une fois, et la reprise repart du plus grand numéro gardé.
//
// Les événements anciens passent dans des blocs compressés (internal/journal,
// et upkeep.go). Le plus récent d'une session reste toujours parmi les
// récents : une version de l'application qui ne connaît pas les blocs y lit où
// reprendre, au lieu de tout redemander.
type store struct {
	path string
	// mu protège db : une compaction le remplace.
	mu sync.RWMutex
	db *bolt.DB
	// broken : la base n'a pas pu être rouverte après une compaction ;
	// tout accès rend cette erreur.
	broken error
	// writes compte les écritures, pour voir celles d'une copie en cours.
	writes atomic.Uint64
	// compactMu fait passer les compactions l'une après l'autre : elles
	// partagent le fichier de copie.
	compactMu sync.Mutex
}

var (
	bucketEvents     = []byte("events")
	bucketBlocks     = []byte("blocks")
	bucketSessions   = []byte("sessions")
	bucketCommands   = []byte("commands")
	bucketCommandIDs = []byte("command_ids")
	bucketTransfers  = []byte("transfers")
)

func openStore(path string) (*store, error) {
	db, err := openBolt(path)
	if err != nil {
		return nil, err
	}
	return &store{path: path, db: db}, nil
}

func openBolt(path string) (*bolt.DB, error) {
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, errorf(CodeStorage, "historique local %s : %v", path, err)
	}
	journal.Tune(db)
	err = db.Update(func(tx *bolt.Tx) error {
		for _, b := range [][]byte{bucketEvents, bucketBlocks, bucketSessions, bucketCommands, bucketCommandIDs, bucketTransfers} {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, errorf(CodeStorage, "historique local %s : %v", path, err)
	}
	return db, nil
}

// close ferme la base pour de bon : tout accès suivant, compaction
// comprise, rend CodeClosed, et rien ne la rouvre.
func (s *store) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	db := s.db
	s.db = nil
	s.broken = errorf(CodeClosed, "historique local fermé")
	if db == nil {
		return nil
	}
	return db.Close()
}

func (s *store) view(fn func(tx *bolt.Tx) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return s.broken
	}
	if err := s.db.View(fn); err != nil {
		return storageErr(err)
	}
	return nil
}

func (s *store) update(fn func(tx *bolt.Tx) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return s.broken
	}
	s.writes.Add(1)
	if err := s.db.Update(fn); err != nil {
		return storageErr(err)
	}
	return nil
}

func storageErr(err error) error {
	var ce *codedError
	if errors.As(err, &ce) {
		return err
	}
	return errorf(CodeStorage, "historique local : %v", err)
}

func seqKey(n uint64) []byte { return journal.Key(n) }

// sessionLog rend le journal d'une session, et faux s'il n'existe pas.
func sessionLog(tx *bolt.Tx, machine, session string) (journal.Log, bool) {
	sub := func(root []byte) *bolt.Bucket {
		if m := tx.Bucket(root).Bucket([]byte(machine)); m != nil {
			return m.Bucket([]byte(session))
		}
		return nil
	}
	l := journal.Log{Recent: sub(bucketEvents), Blocks: sub(bucketBlocks)}
	return l, l.Recent != nil
}

// createLog rend le journal d'une session, compartiment des récents créé au
// besoin, et celui des blocs avec blocks.
func createLog(tx *bolt.Tx, machine, session string, blocks bool) (journal.Log, error) {
	roots := [][]byte{bucketEvents}
	if blocks {
		roots = append(roots, bucketBlocks)
	}
	for _, root := range roots {
		m, err := tx.Bucket(root).CreateBucketIfNotExists([]byte(machine))
		if err != nil {
			return journal.Log{}, err
		}
		if _, err := m.CreateBucketIfNotExists([]byte(session)); err != nil {
			return journal.Log{}, err
		}
	}
	l, _ := sessionLog(tx, machine, session)
	return l, nil
}

// pendingEvent est un événement à garder.
type pendingEvent struct {
	machine, session string
	// sub est l'abonnement qui l'a reçu : s'il est arrêté, l'événement
	// est abandonné (il sera relevé de nouveau).
	sub *followSub
	ev  storedEvent
}

// appendEvents garde des événements, dans une seule transaction, et rend
// ceux qui ne l'étaient pas encore, dans l'ordre.
func (s *store) appendEvents(list []pendingEvent) ([]pendingEvent, error) {
	var added []pendingEvent
	err := s.update(func(tx *bolt.Tx) error {
		added = added[:0]
		for _, p := range list {
			l, err := createLog(tx, p.machine, p.session, false)
			if err != nil {
				return err
			}
			packed, err := l.Packed()
			if err != nil {
				return err
			}
			if p.ev.Seq <= packed || l.Recent.Get(seqKey(p.ev.Seq)) != nil {
				continue
			}
			v, err := json.Marshal(p.ev)
			if err != nil {
				return err
			}
			if err := l.Append(p.ev.Seq, v); err != nil {
				return err
			}
			added = append(added, p)
		}
		return nil
	})
	return added, err
}

// lastSeq rend le plus grand numéro gardé pour une session, 0 sinon.
func (s *store) lastSeq(machine, session string) (uint64, error) {
	var last uint64
	err := s.view(func(tx *bolt.Tx) error {
		l, ok := sessionLog(tx, machine, session)
		if !ok {
			return nil
		}
		c := l.Cursor()
		last, _ = c.Last()
		return c.Err()
	})
	return last, err
}

func decodeEvent(machine, session string, v []byte) (eventView, error) {
	var se storedEvent
	if err := json.Unmarshal(v, &se); err != nil {
		return eventView{}, err
	}
	return eventView{MachineID: machine, SessionID: session, Seq: se.Seq, Time: se.Time, Event: se.Event, Gap: se.Gap}, nil
}

// history rend au plus limit événements de numéro strictement supérieur à
// after, dans l'ordre croissant.
func (s *store) history(machine, session string, after uint64, limit int) (historyPage, error) {
	page := historyPage{Events: []eventView{}}
	err := s.view(func(tx *bolt.Tx) error {
		l, ok := sessionLog(tx, machine, session)
		if !ok {
			return nil
		}
		c := l.Cursor()
		for _, v := c.Seek(after + 1); v != nil; _, v = c.Next() {
			if len(page.Events) == limit {
				page.More = true
				return nil
			}
			ev, err := decodeEvent(machine, session, v)
			if err != nil {
				return err
			}
			page.Events = append(page.Events, ev)
		}
		return c.Err()
	})
	return page, err
}

// historyBefore rend au plus limit événements de numéro strictement
// inférieur à before (0 : depuis le plus récent), dans l'ordre croissant :
// la page qui précède, pour remonter le fil.
func (s *store) historyBefore(machine, session string, before uint64, limit int) (historyPage, error) {
	page := historyPage{Events: []eventView{}}
	err := s.view(func(tx *bolt.Tx) error {
		l, ok := sessionLog(tx, machine, session)
		if !ok {
			return nil
		}
		c := l.Cursor()
		var v []byte
		if before == 0 {
			_, v = c.Last()
		} else {
			_, v = previousOf(c, before)
		}
		for ; v != nil; _, v = c.Prev() {
			if len(page.Events) == limit {
				page.More = true
				break
			}
			ev, err := decodeEvent(machine, session, v)
			if err != nil {
				return err
			}
			page.Events = append(page.Events, ev)
		}
		slices.Reverse(page.Events)
		return c.Err()
	})
	return page, err
}

// previousOf va au dernier événement de numéro inférieur à before.
func previousOf(c *journal.Cursor, before uint64) (uint64, []byte) {
	if _, v := c.Seek(before); v == nil {
		return c.Last()
	}
	return c.Prev()
}

// kindOf rend le type d'un événement gardé sans le décoder : une remontée
// du journal passe sur des milliers de fragments. La marque ne peut pas
// venir d'un texte, dont les guillemets sont échappés.
func kindOf(v []byte) string {
	_, rest, ok := bytes.Cut(v, []byte(`"event":{"kind":"`))
	if !ok {
		return ""
	}
	kind, _, _ := bytes.Cut(rest, []byte(`"`))
	return string(kind)
}

// contextScan borne la remontée hors de tout tour, dans un historique
// importé par exemple : ce qui y est ouvert l'est à quelques événements de
// là. Dans un tour, la remontée va jusqu'à son début.
const contextScan = 500

// importedScan est le nombre de messages et d'appels de suite sans tour qui
// suffit à conclure qu'on est dans un historique importé. Il ne contient
// aucune limite de tour : la chercher relirait tout le journal à chaque
// page. Quelques entrées importées au milieu d'un tour (reprises après une
// coupure) ne trompent pas la remontée.
const importedScan = 200

// maxTurnScan borne la recherche du début du tour dans tous les cas, même si
// un historique nomme ses tours sans en donner les limites. Un tour plus long
// se replie alors comme hors de tout tour.
const maxTurnScan = 50_000

// countImported compte les entrées d'historique de suite, en remontant :
// messages et appels qui ne nomment pas leur tour. Son identifiant suit le
// type dans la forme gardée.
func countImported(n int, v []byte, kind string) int {
	switch kind {
	case proto.EventMessageStarted, proto.EventMessageEnded, proto.EventToolCallStarted, proto.EventToolCallEnded:
		if bytes.Contains(v, []byte(`"kind":"`+kind+`","turn_id":"`)) {
			return 0
		}
		return n + 1
	case proto.EventMessageDelta, proto.EventToolCallUpdated:
		// Un historique n'en a pas : c'est du direct.
		return 0
	}
	return n
}

// openBefore rend ce qui est ouvert juste avant l'événement before : le
// début du tour en cours, les demandes d'approbation sans issue, les
// questionnaires sans réponse, les appels d'outils sans fin et les messages
// sans fin, avec leurs mises à jour. Une page lue à partir de before se
// replie alors comme le journal entier.
// Les fragments d'un message ouvert sont réunis en un seul par partie, au
// numéro du dernier ; seules les dernières mises à jour d'un appel sont
// rendues. Les numéros sont croissants et inférieurs à before.
func (s *store) openBefore(machine, session string, before uint64) (historyPage, error) {
	page := historyPage{Events: []eventView{}}
	if before == 0 {
		return page, nil
	}
	err := s.view(func(tx *bolt.Tx) error {
		l, ok := sessionLog(tx, machine, session)
		if !ok {
			return nil
		}
		c := l.Cursor()
		// D'abord la limite du tour, sans rien décoder.
		from := uint64(0)
		inTurn := false
		imported, seen := 0, 0
		for seq, v := previousOf(c, before); v != nil && imported < importedScan && seen < maxTurnScan; seq, v = c.Prev() {
			seen++
			kind := kindOf(v)
			if kind == proto.EventTurnStarted || kind == proto.EventTurnEnded {
				from, inTurn = seq, kind == proto.EventTurnStarted
				break
			}
			imported = countImported(imported, v, kind)
		}
		o := openScan{closed: map[string]bool{}, resolved: map[string]eventView{}, fragments: map[string]*fragment{}}
		n := 0
		for seq, v := previousOf(c, before); v != nil && seq >= from; seq, v = c.Prev() {
			if n++; !inTurn && n > contextScan {
				break
			}
			if !contextKinds[kindOf(v)] {
				continue
			}
			ev, err := decodeEvent(machine, session, v)
			if err != nil {
				return err
			}
			o.visit(ev)
		}
		page.Events = append(page.Events, o.events()...)
		return c.Err()
	})
	return page, err
}

var contextKinds = map[string]bool{
	proto.EventTurnStarted: true, proto.EventApprovalRequested: true, proto.EventApprovalResolved: true,
	proto.EventToolCallStarted: true, proto.EventToolCallUpdated: true, proto.EventToolCallEnded: true,
	proto.EventMessageStarted: true, proto.EventMessageDelta: true, proto.EventMessageEnded: true,
	proto.EventQuestionAsked: true, proto.EventQuestionClosed: true,
}

// openScan retient, en remontant le journal, ce qu'aucun événement plus
// récent n'a fermé. resolved garde les issues dont la demande n'a pas encore
// été rencontrée.
type openScan struct {
	open []eventView
	// closed marque ce dont la fin ou le début a été vu.
	closed    map[string]bool
	resolved  map[string]eventView
	fragments map[string]*fragment
}

// first dit si la marque est nouvelle, et la pose.
func (o *openScan) first(mark, id string) bool {
	k := mark + id
	if o.closed[k] {
		return false
	}
	o.closed[k] = true
	return true
}

func (o *openScan) visit(ev eventView) {
	e := &ev.Event
	keep := false
	switch e.Kind {
	case proto.EventTurnStarted:
		keep = true
	case proto.EventApprovalResolved:
		if e.Approval != nil && o.first("a:", e.Approval.ID) {
			o.resolved[e.Approval.ID] = ev
		}
	case proto.EventApprovalRequested:
		if e.Approval == nil {
			return
		}
		// Tranchée, elle compte encore tant que l'appel visé est ouvert :
		// il porte la décision et son origine.
		if res, ok := o.resolved[e.Approval.ID]; ok {
			if t := e.Approval.ToolCall; t != nil && !o.closed["t:"+t.ID] {
				o.open = append(o.open, res)
				keep = true
			}
			delete(o.resolved, e.Approval.ID)
		} else {
			keep = o.first("a:", e.Approval.ID)
		}
	case proto.EventQuestionAsked, proto.EventQuestionClosed:
		// Clos, il compte encore tant que l'appel qui l'a posé est ouvert :
		// un lecteur montre l'un à la place de l'autre.
		if q := e.Questionnaire; q != nil && o.first("q:", q.ID) {
			keep = e.Kind == proto.EventQuestionAsked || (q.ToolCallID != "" && !o.closed["t:"+q.ToolCallID])
		}
	case proto.EventToolCallStarted, proto.EventToolCallEnded:
		keep = e.ToolCall != nil && o.first("t:", e.ToolCall.ID) && e.Kind == proto.EventToolCallStarted
	case proto.EventToolCallUpdated:
		if e.ToolCall == nil || o.closed["t:"+e.ToolCall.ID] {
			return
		}
		// La dernière sortie (et sa marque de troncature, qui voyage avec
		// elle) et le dernier état suffisent.
		output := e.ToolCall.Output != "" && o.first("o:", e.ToolCall.ID)
		status := e.ToolCall.Status != "" && o.first("s:", e.ToolCall.ID)
		keep = output || status
	case proto.EventMessageStarted, proto.EventMessageEnded:
		keep = o.first("m:", e.MessageID) && e.Kind == proto.EventMessageStarted
	case proto.EventMessageDelta:
		if o.closed["m:"+e.MessageID] {
			return
		}
		id := e.MessageID + "\x00" + e.Part
		f := o.fragments[id]
		if f == nil {
			f = &fragment{ev: ev}
			o.fragments[id] = f
		}
		f.parts = append(f.parts, e.Text)
	}
	if keep {
		o.open = append(o.open, ev)
	}
}

// events rend les événements retenus, dans l'ordre du journal. Un fragment
// ou une mise à jour dont le début n'a pas été trouvé est écarté.
func (o *openScan) events() []eventView {
	started := map[string]bool{}
	for _, ev := range o.open {
		switch ev.Event.Kind {
		case proto.EventMessageStarted:
			started["m:"+ev.Event.MessageID] = true
		case proto.EventToolCallStarted:
			started["t:"+ev.Event.ToolCall.ID] = true
		}
	}
	out := slices.DeleteFunc(o.open, func(ev eventView) bool {
		return ev.Event.Kind == proto.EventToolCallUpdated && !started["t:"+ev.Event.ToolCall.ID]
	})
	for _, f := range o.fragments {
		if started["m:"+f.ev.Event.MessageID] {
			slices.Reverse(f.parts)
			f.ev.Event.Text = strings.Join(f.parts, "")
			out = append(out, f.ev)
		}
	}
	slices.SortFunc(out, func(a, b eventView) int { return cmp.Compare(a.Seq, b.Seq) })
	return out
}

// fragment réunit les fragments d'une partie d'un message ouvert, du plus
// récent au plus ancien.
type fragment struct {
	ev    eventView
	parts []string
}

// saveSessions remplace la liste des sessions d'une machine. Une session
// gardée en cache mais absente de la liste reste, marquée Gone.
func (s *store) saveSessions(machine string, list []sessionView) ([]sessionView, error) {
	var out []sessionView
	err := s.update(func(tx *bolt.Tx) error {
		out = out[:0]
		b, err := tx.Bucket(bucketSessions).CreateBucketIfNotExists([]byte(machine))
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, sv := range list {
			seen[sv.ID] = true
			v, err := json.Marshal(sv)
			if err != nil {
				return err
			}
			if err := b.Put([]byte(sv.ID), v); err != nil {
				return err
			}
		}
		return b.ForEach(func(k, v []byte) error {
			var sv sessionView
			if err := json.Unmarshal(v, &sv); err != nil {
				return err
			}
			if !seen[sv.ID] && !sv.Gone {
				sv.Gone = true
				nv, err := json.Marshal(sv)
				if err != nil {
					return err
				}
				if err := b.Put(k, nv); err != nil {
					return err
				}
			}
			out = append(out, sv)
			return nil
		})
	})
	return out, err
}

// saveSession met à jour une session dans le cache.
func (s *store) saveSession(sv sessionView) error {
	return s.update(func(tx *bolt.Tx) error {
		b, err := tx.Bucket(bucketSessions).CreateBucketIfNotExists([]byte(sv.MachineID))
		if err != nil {
			return err
		}
		v, err := json.Marshal(sv)
		if err != nil {
			return err
		}
		return b.Put([]byte(sv.ID), v)
	})
}

// sessions rend les sessions gardées d'une machine, par identifiant.
func (s *store) sessions(machine string) ([]sessionView, error) {
	out := []sessionView{}
	err := s.view(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketSessions).Bucket([]byte(machine))
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			var sv sessionView
			if err := json.Unmarshal(v, &sv); err != nil {
				return err
			}
			out = append(out, sv)
			return nil
		})
	})
	return out, err
}

// putCommand enregistre une commande ; une nouvelle reçoit le rang
// suivant.
func (s *store) putCommand(c *commandView) error {
	return s.update(func(tx *bolt.Tx) error {
		ids := tx.Bucket(bucketCommandIDs)
		b := tx.Bucket(bucketCommands)
		if k := ids.Get([]byte(c.ID)); k != nil {
			c.Order = binary.BigEndian.Uint64(k)
		} else {
			n, err := b.NextSequence()
			if err != nil {
				return err
			}
			c.Order = n
			if err := ids.Put([]byte(c.ID), seqKey(n)); err != nil {
				return err
			}
		}
		v, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return b.Put(seqKey(c.Order), v)
	})
}

// command rend une commande, nil si elle est inconnue.
func (s *store) command(id string) (*commandView, error) {
	var out *commandView
	err := s.view(func(tx *bolt.Tx) error {
		k := tx.Bucket(bucketCommandIDs).Get([]byte(id))
		if k == nil {
			return nil
		}
		v := tx.Bucket(bucketCommands).Get(k)
		if v == nil {
			return nil
		}
		out = &commandView{}
		return json.Unmarshal(v, out)
	})
	return out, err
}

// commands rend les commandes qui satisfont keep, dans l'ordre de la file.
func (s *store) commands(keep func(*commandView) bool) ([]commandView, error) {
	out := []commandView{}
	err := s.view(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketCommands).ForEach(func(_, v []byte) error {
			var c commandView
			if err := json.Unmarshal(v, &c); err != nil {
				return err
			}
			if keep(&c) {
				out = append(out, c)
			}
			return nil
		})
	})
	return out, err
}

// deleteCommands retire les commandes qui satisfont drop.
func (s *store) deleteCommands(drop func(*commandView) bool) error {
	return s.update(func(tx *bolt.Tx) error {
		b, ids := tx.Bucket(bucketCommands), tx.Bucket(bucketCommandIDs)
		var keys [][]byte
		var names []string
		err := b.ForEach(func(k, v []byte) error {
			var c commandView
			if err := json.Unmarshal(v, &c); err != nil {
				return err
			}
			if drop(&c) {
				keys = append(keys, bytes.Clone(k))
				names = append(names, c.ID)
			}
			return nil
		})
		if err != nil {
			return err
		}
		for i, k := range keys {
			if err := b.Delete(k); err != nil {
				return err
			}
			if err := ids.Delete([]byte(names[i])); err != nil {
				return err
			}
		}
		return nil
	})
}

// purgeEvents efface l'historique d'une machine, ou de toutes si machine
// est vide.
func (s *store) purgeEvents(machine string) error {
	return s.update(func(tx *bolt.Tx) error {
		for _, root := range [][]byte{bucketEvents, bucketBlocks} {
			if machine == "" {
				if err := tx.DeleteBucket(root); err != nil {
					return err
				}
				if _, err := tx.CreateBucket(root); err != nil {
					return err
				}
				continue
			}
			if err := tx.Bucket(root).DeleteBucket([]byte(machine)); err != nil && !errors.Is(err, bolt.ErrBucketNotFound) {
				return err
			}
		}
		return nil
	})
}

// forgetMachine efface tout ce qui concerne une machine : historique,
// sessions et commandes.
func (s *store) forgetMachine(machine string) error {
	if err := s.purgeEvents(machine); err != nil {
		return err
	}
	err := s.update(func(tx *bolt.Tx) error {
		err := tx.Bucket(bucketSessions).DeleteBucket([]byte(machine))
		if errors.Is(err, bolt.ErrBucketNotFound) {
			return nil
		}
		return err
	})
	if err != nil {
		return err
	}
	if err := s.deleteCommands(func(c *commandView) bool { return c.MachineID == machine }); err != nil {
		return err
	}
	return s.deleteTransfers(func(t *transferView) bool { return t.MachineID == machine })
}

// putTransfer enregistre un transfert.
func (s *store) putTransfer(t *transferView) error {
	return s.update(func(tx *bolt.Tx) error {
		v, err := json.Marshal(t)
		if err != nil {
			return err
		}
		return tx.Bucket(bucketTransfers).Put([]byte(t.ID), v)
	})
}

// transfer rend un transfert, nil s'il est inconnu.
func (s *store) transfer(id string) (*transferView, error) {
	var out *transferView
	err := s.view(func(tx *bolt.Tx) error {
		v := tx.Bucket(bucketTransfers).Get([]byte(id))
		if v == nil {
			return nil
		}
		out = &transferView{}
		return json.Unmarshal(v, out)
	})
	return out, err
}

// transfers rend les transferts qui satisfont keep, par date de création.
func (s *store) transfers(keep func(*transferView) bool) ([]transferView, error) {
	out := []transferView{}
	err := s.view(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketTransfers).ForEach(func(_, v []byte) error {
			var t transferView
			if err := json.Unmarshal(v, &t); err != nil {
				return err
			}
			if keep(&t) {
				out = append(out, t)
			}
			return nil
		})
	})
	slices.SortStableFunc(out, func(a, b transferView) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return bytes.Compare([]byte(a.ID), []byte(b.ID))
	})
	return out, err
}

// deleteTransfers retire les transferts qui satisfont drop.
func (s *store) deleteTransfers(drop func(*transferView) bool) error {
	return s.update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketTransfers)
		var keys [][]byte
		err := b.ForEach(func(k, v []byte) error {
			var t transferView
			if err := json.Unmarshal(v, &t); err != nil {
				return err
			}
			if drop(&t) {
				keys = append(keys, bytes.Clone(k))
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, k := range keys {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
		return nil
	})
}

// usage mesure la place occupée.
func (s *store) usage() (storageView, error) {
	var u storageView
	err := s.view(func(tx *bolt.Tx) error {
		u.DatabaseBytes = tx.Size()
		return eachLog(tx, func(_, _ string, l journal.Log) error {
			n, err := l.Usage()
			u.HistoryBytes += n.Stored
			u.Events += n.Events
			return err
		})
	})
	return u, err
}

// compact recopie l'historique dans un fichier neuf pour rendre au
// système la place libérée par une purge.
func (s *store) compact() error {
	// La copie se fait sous le verrou partagé : lectures et écritures
	// continuent. Si une écriture passe pendant la copie, la copie est
	// refaite sous le verrou exclusif, pour ne rien perdre ; sinon le
	// verrou exclusif n'est pris que pour l'échange des fichiers.
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	tmp := s.path + journal.CompactSuffix
	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return s.broken
	}
	before := s.writes.Load()
	err := s.copyTo(tmp)
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		os.Remove(tmp)
		return s.broken
	}
	if s.writes.Load() != before {
		if err := s.copyTo(tmp); err != nil {
			return err
		}
	}
	if err := s.db.Close(); err != nil {
		// La base est peut-être encore ouverte : elle est rouverte.
		os.Remove(tmp)
		return s.reopenLocked(storageErr(err))
	}
	if err := os.Rename(tmp, s.path); err != nil {
		// Le fichier d'origine est intact : on le rouvre.
		os.Remove(tmp)
		return s.reopenLocked(storageErr(err))
	}
	journal.SyncDir(s.path)
	return s.reopenLocked(nil)
}

// compactCopyHook est appelé pendant la copie d'une compaction (tests).
var compactCopyHook func()

// openDBHook remplace openBolt à la réouverture (tests).
var openDBHook func(path string) (*bolt.DB, error)

// copyTo copie la base compactée dans tmp.
func (s *store) copyTo(tmp string) error {
	if h := compactCopyHook; h != nil {
		h()
	}
	dst, err := journal.CopyCompact(s.db, tmp)
	if err != nil {
		return storageErr(err)
	}
	if err := dst.Close(); err != nil {
		os.Remove(tmp)
		return storageErr(err)
	}
	return nil
}

// reopenLocked rouvre la base après l'échange, sous le verrou exclusif,
// en réessayant. Rend cause (nil si l'échange a réussi) une fois la base
// rouverte. Si elle ne se rouvre pas, le magasin est marqué hors d'usage :
// tout accès rend une erreur de stockage (CodeStorage), au lieu de viser
// une base fermée ; le cœur est à fermer et à rouvrir.
func (s *store) reopenLocked(cause error) error {
	open := openBolt
	if h := openDBHook; h != nil {
		open = h
	}
	var err error
	for i := 0; i < 3; i++ {
		var db *bolt.DB
		if db, err = open(s.path); err == nil {
			s.db = db
			return cause
		}
		time.Sleep(time.Duration(i+1) * 100 * time.Millisecond)
	}
	s.db = nil
	s.broken = errorf(CodeStorage, "historique local inutilisable après compaction, rouvrir le cœur : %v", err)
	return s.broken
}
