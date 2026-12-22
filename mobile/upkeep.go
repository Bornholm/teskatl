package mobile

import (
	"cmp"
	"encoding/json"
	"slices"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/bornholm/teskatl/internal/journal"
	"github.com/bornholm/teskatl/proto"
)

// Bornes de l'historique gardé sur le téléphone. Comme sur la machine, les
// tailles se comptent en octets encodés, avant compression ; le fichier en
// prend environ le tiers.
const (
	// maxSessionHistory est celle de la machine : le téléphone garde d'une
	// session ce qu'elle-même en garde.
	maxSessionHistory = 32 << 20
	// maxHistory borne toutes les sessions ensemble. Au-delà, l'historique
	// des sessions inactives depuis le plus longtemps s'efface ; rouvrir une
	// session que la machine a encore la fait revenir.
	maxHistory = 128 << 20
	// goneHistory est le délai après lequel une session que la machine ne
	// liste plus est effacée, depuis sa dernière activité.
	goneHistory = 30 * 24 * time.Hour
	// evictAfter est le délai laissé à l'application, après l'ouverture, pour
	// redire quelles sessions elle suit : rien ne s'efface avant.
	evictAfter = time.Minute
	// upkeepEvery sépare deux entretiens complets.
	upkeepEvery = time.Hour
	// packEvery est le nombre d'événements après lequel une session est
	// rangée sans attendre la fin du tour.
	packEvery = 500
)

type logKey struct{ machine, session string }

// upkeep suit ce qui est à ranger.
type upkeep struct {
	wake chan struct{}
	mu   sync.Mutex
	// added compte les événements reçus par session depuis son rangement ;
	// ready retient celles à ranger.
	added map[logKey]int
	ready []logKey
	// evict exclut le début d'un suivi pendant un effacement : le suivi
	// repart du dernier numéro gardé, et laisserait sinon un trou.
	evict sync.Mutex
}

// note retient les sessions dont un tour vient de finir, ou qui ont reçu
// beaucoup d'événements.
func (u *upkeep) note(added []pendingEvent) {
	u.mu.Lock()
	for _, p := range added {
		k := logKey{p.machine, p.session}
		u.added[k]++
		switch p.ev.Event.Kind {
		case proto.EventTurnEnded, proto.EventSessionEnded:
		default:
			if u.added[k] < packEvery {
				continue
			}
		}
		delete(u.added, k)
		if !slices.Contains(u.ready, k) {
			u.ready = append(u.ready, k)
		}
	}
	any := len(u.ready) > 0
	u.mu.Unlock()
	if any {
		select {
		case u.wake <- struct{}{}:
		default:
		}
	}
}

func (u *upkeep) take() []logKey {
	u.mu.Lock()
	defer u.mu.Unlock()
	list := u.ready
	u.ready = nil
	return list
}

// upkeepLoop entretient l'historique local : tout à l'ouverture, puis les
// sessions qui changent. Le premier passage range ce qu'a laissé une version
// plus ancienne de l'application ; les lectures et les écritures continuent
// pendant ce temps, et un arrêt au milieu ne perd rien.
func (c *Core) upkeepLoop() {
	c.fullUpkeep(func(logKey, func() error) (bool, error) { return false, nil })
	t := time.NewTimer(evictAfter)
	defer t.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.up.wake:
			for _, k := range c.up.take() {
				if c.ctx.Err() != nil {
					return
				}
				if err := c.st.pack(k); err != nil {
					c.log.Warn("rangement de l'historique impossible", "session", k.session, "err", err)
				}
			}
		case <-t.C:
			c.fullUpkeep(c.unlessFollowed)
			t.Reset(upkeepEvery)
		}
	}
}

// fullUpkeep range, borne et compacte tout l'historique ; evict décide de
// l'effacement de chaque session (voir store.limit).
func (c *Core) fullUpkeep(evict func(logKey, func() error) (bool, error)) {
	keys, err := c.st.reconcile()
	if err != nil {
		c.log.Warn("entretien de l'historique impossible", "err", err)
		return
	}
	for _, k := range keys {
		if c.ctx.Err() != nil {
			return
		}
		if err := c.st.pack(k); err != nil {
			c.log.Warn("rangement de l'historique impossible", "session", k.session, "err", err)
		}
	}
	err = c.st.limit(limits{session: maxSessionHistory, total: maxHistory, gone: goneHistory}, time.Now(), evict)
	if err != nil {
		c.log.Warn("bornes de l'historique non appliquées", "err", err)
	}
	if c.ctx.Err() == nil && c.st.wasteful() {
		if err := c.st.compact(); err != nil {
			c.log.Warn("compaction impossible", "err", err)
		}
	}
}

// unlessFollowed exécute drop si la session n'est pas suivie, et empêche
// qu'elle le devienne pendant ce temps. Sans lien vers sa machine, on ne sait
// pas si elle est suivie : elle reste.
func (c *Core) unlessFollowed(k logKey, drop func() error) (bool, error) {
	c.up.evict.Lock()
	defer c.up.evict.Unlock()
	ml, err := c.linkOf(k.machine)
	if err != nil {
		return false, nil
	}
	ml.mu.Lock()
	followed := ml.follows[k.session] != nil
	ml.mu.Unlock()
	if followed {
		return false, nil
	}
	return true, drop()
}

// eachLog appelle fn pour le journal de chaque session.
func eachLog(tx *bolt.Tx, fn func(machine, session string, l journal.Log) error) error {
	root := tx.Bucket(bucketEvents)
	return root.ForEachBucket(func(mk []byte) error {
		return root.Bucket(mk).ForEachBucket(func(sk []byte) error {
			l, _ := sessionLog(tx, string(mk), string(sk))
			return fn(string(mk), string(sk), l)
		})
	})
}

// reconcile rend les journaux gardés. Elle efface d'abord les blocs qui ne
// précèdent plus d'événement récent : une version de l'application qui ne
// connaît pas les blocs a purgé l'historique sans eux, et peut-être repris la
// session depuis le début.
func (s *store) reconcile() ([]logKey, error) {
	var keys, stale []logKey
	err := s.view(func(tx *bolt.Tx) error {
		err := eachLog(tx, func(m, id string, _ journal.Log) error {
			keys = append(keys, logKey{m, id})
			return nil
		})
		if err != nil {
			return err
		}
		root := tx.Bucket(bucketBlocks)
		return root.ForEachBucket(func(mk []byte) error {
			return root.Bucket(mk).ForEachBucket(func(sk []byte) error {
				k := logKey{string(mk), string(sk)}
				l, ok := sessionLog(tx, k.machine, k.session)
				if ok {
					packed, err := l.Packed()
					if err != nil {
						return err
					}
					first := journal.Log{Recent: l.Recent}.First()
					ok = first > packed
				}
				if !ok {
					stale = append(stale, k)
				}
				return nil
			})
		})
	})
	if err != nil || len(stale) == 0 {
		return keys, err
	}
	return keys, s.update(func(tx *bolt.Tx) error {
		for _, k := range stale {
			if err := tx.Bucket(bucketBlocks).Bucket([]byte(k.machine)).DeleteBucket([]byte(k.session)); err != nil {
				return err
			}
		}
		return nil
	})
}

// pack range le journal d'une session en blocs compressés, sauf son dernier
// événement. Une purge ou un oubli qui passe pendant ce temps l'emporte.
func (s *store) pack(k logKey) error {
	for {
		var batch *journal.Batch
		err := s.view(func(tx *bolt.Tx) (err error) {
			if l, ok := sessionLog(tx, k.machine, k.session); ok {
				batch, err = l.Prepare(journal.Options{KeepLast: true})
			}
			return err
		})
		if err != nil || batch == nil {
			return err
		}
		if ok, err := batch.Build(); err != nil || !ok {
			return err
		}
		moved := false
		err = s.update(func(tx *bolt.Tx) error {
			if _, ok := sessionLog(tx, k.machine, k.session); !ok {
				moved = true
				return nil
			}
			l, err := createLog(tx, k.machine, k.session, true)
			if err != nil {
				return err
			}
			if err = batch.Commit(l); err == journal.ErrMoved {
				moved, err = true, nil
			}
			return err
		})
		if err != nil || moved {
			return err
		}
	}
}

// limits borne l'historique local.
type limits struct {
	session, total int64
	gone           time.Duration
}

// limit applique les bornes de l'historique. evict exécute ou non
// l'effacement d'une session : celles qui sont suivies restent, seul leur
// début peut partir.
func (s *store) limit(lim limits, now time.Time, evict func(k logKey, drop func() error) (bool, error)) error {
	type usage struct {
		logKey
		raw  int64
		last time.Time
		gone bool
	}
	var list []usage
	var total int64
	err := s.view(func(tx *bolt.Tx) error {
		return eachLog(tx, func(m, id string, l journal.Log) error {
			n, err := l.Usage()
			if err != nil {
				return err
			}
			u := usage{logKey: logKey{m, id}, raw: n.Raw}
			if b := tx.Bucket(bucketSessions).Bucket([]byte(m)); b != nil {
				var sv sessionView
				if v := b.Get([]byte(id)); v != nil && json.Unmarshal(v, &sv) == nil {
					u.last, u.gone = sv.LastActivity, sv.Gone
				}
			}
			if _, v := l.Cursor().Last(); v != nil {
				var se storedEvent
				if json.Unmarshal(v, &se) == nil && se.Time.After(u.last) {
					u.last = se.Time
				}
			}
			total += u.raw
			list = append(list, u)
			return nil
		})
	})
	if err != nil {
		return err
	}
	slices.SortFunc(list, func(a, b usage) int {
		return cmp.Or(a.last.Compare(b.last), cmp.Compare(a.session, b.session))
	})
	// Les coupes d'abord : une session trop grosse ne chasse pas les autres.
	// La marge évite de couper à chaque passage une session qui grandit.
	for i, u := range list {
		if excess := u.raw - lim.session; excess > lim.session/8 {
			freed, err := s.trim(u.logKey, excess, lim.session/8)
			if err != nil {
				return err
			}
			list[i].raw -= freed
			total -= freed
		}
	}
	for _, u := range list {
		old := u.gone && now.Sub(u.last) > lim.gone
		if !old && total <= lim.total {
			continue
		}
		done, err := evict(u.logKey, func() error { return s.dropHistory(u.logKey, u.gone) })
		if err != nil {
			return err
		}
		if done {
			total -= u.raw
		}
	}
	return nil
}

// dropHistory efface l'historique d'une session, et sa description si la
// machine ne la liste plus : il n'en reste alors rien.
func (s *store) dropHistory(k logKey, forget bool) error {
	return s.update(func(tx *bolt.Tx) error {
		for _, root := range [][]byte{bucketEvents, bucketBlocks} {
			m := tx.Bucket(root).Bucket([]byte(k.machine))
			if m == nil || m.Bucket([]byte(k.session)) == nil {
				continue
			}
			if err := m.DeleteBucket([]byte(k.session)); err != nil {
				return err
			}
		}
		if b := tx.Bucket(bucketSessions).Bucket([]byte(k.machine)); forget && b != nil {
			return b.Delete([]byte(k.session))
		}
		return nil
	})
}

// trim retire au moins excess octets du début d'une session et y laisse une
// lacune : l'utilisateur voit que le début manque. La coupe attend le début
// d'un tour ou d'un message, mais pas plus de slack octets : un tour plus gros
// que la borne est coupé en son milieu, et la suite d'un message ou d'un appel
// dont le début est parti ne s'affiche pas. Rend la place libérée.
func (s *store) trim(k logKey, excess, slack int64) (freed int64, err error) {
	err = s.update(func(tx *bolt.Tx) error {
		l, ok := sessionLog(tx, k.machine, k.session)
		if !ok {
			return nil
		}
		c := l.Cursor()
		var from, cut uint64
		var gone int64
		for seq, v := c.First(); v != nil; seq, v = c.Next() {
			if from == 0 {
				from = seq
				var se storedEvent
				if json.Unmarshal(v, &se) == nil && se.Gap != nil {
					// La lacune déjà là s'agrandit.
					from = se.Gap.FromSeq
				}
			}
			if gone >= excess {
				kind := kindOf(v)
				if gone >= excess+slack || kind == proto.EventTurnStarted || kind == proto.EventMessageStarted {
					cut = seq
					break
				}
			}
			gone += int64(len(v))
		}
		if err := c.Err(); err != nil || cut <= from {
			return err
		}
		head, err := json.Marshal(storedEvent{
			Seq: cut - 1, Time: time.Now().UTC(),
			Event: proto.Event{Kind: proto.EventHistoryGap, Missing: int(cut - from)},
			Gap:   &gapView{FromSeq: from, ToSeq: cut - 1},
		})
		if err != nil {
			return err
		}
		if _, err = l.Trim(cut, head); err == nil {
			freed = gone - int64(len(head))
		}
		return err
	})
	return freed, err
}

// wasteful dit si une compaction vaut la peine.
func (s *store) wasteful() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.db != nil && journal.Wasteful(s.db)
}
