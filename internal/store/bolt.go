// Package store garde l'état durable du démon dans un fichier bbolt : les
// sessions, leur journal numéroté, la position du flux de leur adaptateur,
// les clés d'historique et les commandes retenues pour l'idempotence.
//
// Il implémente session.Store, et pairing.DeviceStore pour les appareils
// appairés. Le fichier vit sous $XDG_STATE_HOME/teskatl/
// (repli ~/.local/state/teskatl/) ; $TESKATL_STATE ou l'option du démon le
// remplacent.
package store

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/internal/privdir"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// EnvState désigne la variable d'environnement qui remplace le chemin du
// fichier d'état.
const EnvState = "TESKATL_STATE"

// ErrLocked signale un fichier d'état déjà ouvert par un autre démon.
var ErrLocked = errors.New("fichier d'état déjà utilisé par un autre démon")

// DefaultPath rend le chemin du fichier d'état : $TESKATL_STATE, sinon
// $XDG_STATE_HOME/teskatl/state.db, sinon ~/.local/state/teskatl/state.db.
func DefaultPath() string {
	if p := os.Getenv(EnvState); p != "" {
		return p
	}
	return filepath.Join(defaultDir(), "state.db")
}

// defaultDir rend le répertoire d'état par défaut, hors $TESKATL_STATE :
// $XDG_STATE_HOME/teskatl, ~/.local/state/teskatl, ou en dernier recours
// $TMPDIR/teskatl-<uid>.
func defaultDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, "teskatl")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), fmt.Sprintf("teskatl-%d", os.Getuid()))
	}
	return filepath.Join(home, ".local", "state", "teskatl")
}

// PrepareDir crée un répertoire d'état en 0700. Le répertoire par défaut,
// que l'utilisateur n'a pas choisi (le repli sous $TMPDIR peut avoir été créé
// d'avance par un autre), doit en plus être à lui et à lui seul, comme celui
// du socket : ses droits sont restreints au besoin, et un répertoire d'un
// autre ou un lien symbolique est refusé. Un répertoire choisi explicitement
// (--state, $TESKATL_STATE) est laissé tel quel s'il existe.
func PrepareDir(dir string) error {
	if filepath.Clean(dir) == filepath.Clean(defaultDir()) {
		return privdir.Ensure(dir)
	}
	return os.MkdirAll(dir, 0o700)
}

// Noms des compartiments et des clés.
var (
	bSessions = []byte("sessions")
	bDevices  = []byte("devices")
	bMeta     = []byte("meta")
	bEvents   = []byte("events")
	bKeys     = []byte("keys")
	bKeyOrder = []byte("key_order")
	bCommands = []byte("commands")
	kInfo     = []byte("info")
	kSource   = []byte("source")
	kSize     = []byte("size")
	kVersion  = []byte("version")
)

// formatVersion est la version du format du fichier.
const formatVersion = 1

// Bolt est un session.Store dans un fichier bbolt.
type Bolt struct {
	db *bolt.DB
}

var _ session.Store = (*Bolt)(nil)

// Open ouvre ou crée le fichier d'état. Le répertoire est préparé par
// PrepareDir, le fichier créé en 0600.
func Open(path string) (*Bolt, error) {
	if err := PrepareDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		if errors.Is(err, bolt.ErrTimeout) {
			return nil, fmt.Errorf("%w : %s", ErrLocked, path)
		}
		return nil, fmt.Errorf("ouverture de %s : %w", path, err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		if _, err := tx.CreateBucketIfNotExists(bSessions); err != nil {
			return err
		}
		if _, err := tx.CreateBucketIfNotExists(bDevices); err != nil {
			return err
		}
		meta, err := tx.CreateBucketIfNotExists(bMeta)
		if err != nil {
			return err
		}
		if v := meta.Get(kVersion); v != nil {
			if got := binary.BigEndian.Uint64(v); got != formatVersion {
				return fmt.Errorf("format d'état %d inconnu (attendu %d)", got, formatVersion)
			}
			return nil
		}
		return meta.Put(kVersion, u64(formatVersion))
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Bolt{db: db}, nil
}

// Close ferme le fichier.
func (b *Bolt) Close() error { return b.db.Close() }

// Path rend le chemin du fichier.
func (b *Bolt) Path() string { return b.db.Path() }

func u64(n uint64) []byte {
	var k [8]byte
	binary.BigEndian.PutUint64(k[:], n)
	return k[:]
}

func sessionBucket(tx *bolt.Tx, id string) *bolt.Bucket {
	return tx.Bucket(bSessions).Bucket([]byte(id))
}

func mustSession(tx *bolt.Tx, id string) (*bolt.Bucket, error) {
	s := sessionBucket(tx, id)
	if s == nil {
		return nil, session.ErrNoSession
	}
	return s, nil
}

// SaveSession implémente session.Store.
func (b *Bolt) SaveSession(info proto.SessionInfo) error {
	v, err := json.Marshal(info)
	if err != nil {
		return err
	}
	return b.db.Update(func(tx *bolt.Tx) error {
		s, err := tx.Bucket(bSessions).CreateBucketIfNotExists([]byte(info.ID))
		if err != nil {
			return err
		}
		for _, name := range [][]byte{bEvents, bKeys, bKeyOrder, bCommands} {
			if _, err := s.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}
		return s.Put(kInfo, v)
	})
}

// bounds rend le premier numéro conservé et le dernier attribué. Le dernier
// vient de la séquence du compartiment, qui ne recule jamais.
func bounds(s *bolt.Bucket) (first, last uint64) {
	ev := s.Bucket(bEvents)
	last = ev.Sequence()
	k, _ := ev.Cursor().First()
	switch {
	case k != nil:
		first = binary.BigEndian.Uint64(k)
	case last > 0:
		first = last + 1
	}
	return first, last
}

// LoadSessions implémente session.Store.
func (b *Bolt) LoadSessions() ([]session.Stored, error) {
	var out []session.Stored
	err := b.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bSessions).ForEachBucket(func(id []byte) error {
			s := tx.Bucket(bSessions).Bucket(id)
			var st session.Stored
			v := s.Get(kInfo)
			if v == nil {
				return nil
			}
			if err := json.Unmarshal(v, &st.Info); err != nil {
				return fmt.Errorf("session %s illisible : %w", id, err)
			}
			if v := s.Get(kSource); v != nil {
				if err := json.Unmarshal(v, &st.Source); err != nil {
					return fmt.Errorf("flux de la session %s illisible : %w", id, err)
				}
			}
			st.Info.FirstSeq, st.Info.LastSeq = bounds(s)
			if _, v := s.Bucket(bEvents).Cursor().Last(); v != nil {
				var rec proto.Record
				if json.Unmarshal(v, &rec) == nil && rec.Time.After(st.Info.LastActivity) {
					st.Info.LastActivity = rec.Time
				}
			}
			cmds, err := loadCommands(s)
			if err != nil {
				return fmt.Errorf("commandes de la session %s illisibles : %w", id, err)
			}
			st.Commands = cmds
			out = append(out, st)
			return nil
		})
	})
	return out, err
}

type storedCommand struct {
	Order uint64           `json:"order"`
	Ack   proto.CommandAck `json:"ack"`
}

func loadCommands(s *bolt.Bucket) ([]proto.CommandAck, error) {
	var cmds []storedCommand
	err := s.Bucket(bCommands).ForEach(func(_, v []byte) error {
		var c storedCommand
		if err := json.Unmarshal(v, &c); err != nil {
			return err
		}
		cmds = append(cmds, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Ordre de réception.
	sortCommands(cmds)
	out := make([]proto.CommandAck, len(cmds))
	for i, c := range cmds {
		out[i] = c.Ack
	}
	return out, nil
}

func sortCommands(cmds []storedCommand) {
	sort.Slice(cmds, func(i, j int) bool { return cmds[i].Order < cmds[j].Order })
}

// DeleteSession implémente session.Store.
func (b *Bolt) DeleteSession(id string) error {
	return b.db.Update(func(tx *bolt.Tx) error {
		err := tx.Bucket(bSessions).DeleteBucket([]byte(id))
		if errors.Is(err, bolt.ErrBucketNotFound) {
			return nil
		}
		return err
	})
}

func addSize(s *bolt.Bucket, delta int64) error {
	var size int64
	if v := s.Get(kSize); v != nil {
		size = int64(binary.BigEndian.Uint64(v))
	}
	size += delta
	if size < 0 {
		size = 0
	}
	return s.Put(kSize, u64(uint64(size)))
}

func putSource(s *bolt.Bucket, src session.Source) error {
	v, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return s.Put(kSource, v)
}

// Append implémente session.Store.
func (b *Bolt) Append(sessionID string, at time.Time, ev proto.Event, src *session.Source) (proto.Record, error) {
	var rec proto.Record
	err := b.db.Update(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		events := s.Bucket(bEvents)
		seq, err := events.NextSequence()
		if err != nil {
			return err
		}
		rec = proto.Record{SessionID: sessionID, Seq: seq, Time: at, Event: ev}
		v, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		if err := events.Put(u64(seq), v); err != nil {
			return err
		}
		if err := addSize(s, int64(len(v))); err != nil {
			return err
		}
		if ev.Key != "" {
			if err := putKey(s, session.EventKey{Kind: ev.Kind, Key: ev.Key}, seq); err != nil {
				return err
			}
		}
		if src != nil {
			return putSource(s, *src)
		}
		return nil
	})
	return rec, err
}

// SetSource implémente session.Store.
func (b *Bolt) SetSource(sessionID string, src session.Source) error {
	return b.db.Update(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		return putSource(s, src)
	})
}

func keyBytes(k session.EventKey) []byte { return []byte(k.Kind + "\x00" + k.Key) }

// putKey retient une clé avec le numéro de l'événement qui l'apporte. Le
// compartiment key_order range les clés par numéro, pour oublier les plus
// anciennes ; une entrée périmée (clé revue plus tard) y est tolérée.
func putKey(s *bolt.Bucket, k session.EventKey, seq uint64) error {
	order, err := s.CreateBucketIfNotExists(bKeyOrder)
	if err != nil {
		return err
	}
	kb := keyBytes(k)
	if err := s.Bucket(bKeys).Put(kb, u64(seq)); err != nil {
		return err
	}
	return order.Put(append(u64(seq), kb...), nil)
}

// HasKeys implémente session.Store.
func (b *Bolt) HasKeys(sessionID string, keys []session.EventKey) ([]bool, error) {
	out := make([]bool, len(keys))
	err := b.db.View(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		kb := s.Bucket(bKeys)
		for i, k := range keys {
			out[i] = kb.Get(keyBytes(k)) != nil
		}
		return nil
	})
	return out, err
}

// PruneKeys implémente session.Store.
func (b *Bolt) PruneKeys(sessionID string, keep int, before uint64) (int, error) {
	// Le compte des clés se lit sans bloquer les écrivains : la purge
	// passe souvent sans rien à oublier.
	excess := 0
	err := b.db.View(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		excess = s.Bucket(bKeys).Stats().KeyN - keep
		return nil
	})
	if err != nil || excess <= 0 {
		return 0, err
	}
	n := 0
	err = b.db.Update(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		keys := s.Bucket(bKeys)
		excess := keys.Stats().KeyN - keep
		order := s.Bucket(bKeyOrder)
		if excess <= 0 || order == nil {
			return nil
		}
		var stale, drop [][]byte
		c := order.Cursor()
		for k, _ := c.First(); k != nil && n < excess; k, _ = c.Next() {
			seq := binary.BigEndian.Uint64(k[:8])
			if seq >= before {
				break
			}
			kb := append([]byte(nil), k[8:]...)
			stale = append(stale, append([]byte(nil), k...))
			// La clé a pu être revue depuis : seule l'entrée qui porte son
			// numéro actuel l'oublie.
			if v := keys.Get(kb); v != nil && len(v) == 8 && binary.BigEndian.Uint64(v) == seq {
				drop = append(drop, kb)
				n++
			}
		}
		for _, k := range stale {
			if err := order.Delete(k); err != nil {
				return err
			}
		}
		for _, k := range drop {
			if err := keys.Delete(k); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

// Read implémente session.Store.
func (b *Bolt) Read(sessionID string, afterSeq uint64, limit int) ([]proto.Record, error) {
	sized, err := b.ReadSized(sessionID, afterSeq, limit)
	if err != nil || len(sized) == 0 {
		return nil, err
	}
	out := make([]proto.Record, len(sized))
	for i, r := range sized {
		out[i] = r.Record
	}
	return out, nil
}

// ReadSized implémente session.Store. La taille est celle de la valeur
// stockée, celle que compte kSize.
func (b *Bolt) ReadSized(sessionID string, afterSeq uint64, limit int) ([]session.Sized, error) {
	var out []session.Sized
	err := b.db.View(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		if afterSeq == ^uint64(0) {
			return nil
		}
		c := s.Bucket(bEvents).Cursor()
		for k, v := c.Seek(u64(afterSeq + 1)); k != nil; k, v = c.Next() {
			var rec proto.Record
			if err := json.Unmarshal(v, &rec); err != nil {
				return fmt.Errorf("événement %d illisible : %w", binary.BigEndian.Uint64(k), err)
			}
			out = append(out, session.Sized{Record: rec, Size: int64(len(v))})
			if limit > 0 && len(out) >= limit {
				break
			}
		}
		return nil
	})
	return out, err
}

// Bounds implémente session.Store.
func (b *Bolt) Bounds(sessionID string) (first, last uint64, err error) {
	err = b.db.View(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		first, last = bounds(s)
		return nil
	})
	return first, last, err
}

// Size implémente session.Store.
func (b *Bolt) Size(sessionID string) (int64, error) {
	var size int64
	err := b.db.View(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		if v := s.Get(kSize); v != nil {
			size = int64(binary.BigEndian.Uint64(v))
		}
		return nil
	})
	return size, err
}

// Trim implémente session.Store.
func (b *Bolt) Trim(sessionID string, firstKept uint64) error {
	return b.db.Update(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		events := s.Bucket(bEvents)
		// Supprimer en parcourant ferait sauter des clés au curseur : les
		// clés sont d'abord relevées.
		var keys [][]byte
		var freed int64
		c := events.Cursor()
		for k, v := c.First(); k != nil && binary.BigEndian.Uint64(k) < firstKept; k, v = c.Next() {
			freed += int64(len(v))
			keys = append(keys, append([]byte(nil), k...))
		}
		for _, k := range keys {
			if err := events.Delete(k); err != nil {
				return err
			}
		}
		return addSize(s, -freed)
	})
}

// SaveCommand implémente session.Store.
func (b *Bolt) SaveCommand(sessionID string, ack proto.CommandAck) error {
	return b.db.Update(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		cmds := s.Bucket(bCommands)
		c := storedCommand{Ack: ack}
		if v := cmds.Get([]byte(ack.CommandID)); v != nil {
			var old storedCommand
			if err := json.Unmarshal(v, &old); err == nil {
				c.Order = old.Order
			}
		}
		if c.Order == 0 {
			if c.Order, err = cmds.NextSequence(); err != nil {
				return err
			}
		}
		v, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return cmds.Put([]byte(ack.CommandID), v)
	})
}

// DeleteCommands implémente session.Store.
func (b *Bolt) DeleteCommands(sessionID string, ids []string) error {
	return b.db.Update(func(tx *bolt.Tx) error {
		s, err := mustSession(tx, sessionID)
		if err != nil {
			return err
		}
		cmds := s.Bucket(bCommands)
		for _, id := range ids {
			if err := cmds.Delete([]byte(id)); err != nil {
				return err
			}
		}
		return nil
	})
}

var _ pairing.DeviceStore = (*Bolt)(nil)

// LoadDevices implémente pairing.DeviceStore.
func (b *Bolt) LoadDevices() ([]pairing.Device, error) {
	var out []pairing.Device
	err := b.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bDevices).ForEach(func(_, v []byte) error {
			var d pairing.Device
			if err := json.Unmarshal(v, &d); err != nil {
				return err
			}
			out = append(out, d)
			return nil
		})
	})
	return out, err
}

// SaveDevice implémente pairing.DeviceStore.
func (b *Bolt) SaveDevice(d pairing.Device) error {
	v, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return b.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bDevices).Put([]byte(d.ID), v)
	})
}
