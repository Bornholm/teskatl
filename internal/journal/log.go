package journal

import (
	"bytes"
	"encoding/binary"
	"errors"

	bolt "go.etcd.io/bbolt"

	"github.com/bornholm/teskatl/proto"
)

// Log est un journal dans une transaction : les événements récents, un par
// numéro (clé de 8 octets gros-boutiste), et les blocs, rangés par premier
// numéro couvert. Les blocs précèdent toujours les récents. Blocks est nil si
// le journal n'a jamais été rangé.
type Log struct {
	Recent *bolt.Bucket
	Blocks *bolt.Bucket
}

// Key rend la clé d'un numéro.
func Key(seq uint64) []byte {
	var k [8]byte
	binary.BigEndian.PutUint64(k[:], seq)
	return k[:]
}

func seqOf(k []byte) uint64 {
	if len(k) != 8 {
		return 0
	}
	return binary.BigEndian.Uint64(k)
}

// First rend le premier numéro couvert, trous volontaires compris, 0 pour un
// journal vide.
func (l Log) First() uint64 {
	if l.Blocks != nil {
		if k, _ := l.Blocks.Cursor().First(); k != nil {
			return seqOf(k)
		}
	}
	k, _ := l.Recent.Cursor().First()
	return seqOf(k)
}

// Packed rend le dernier numéro couvert par les blocs, 0 s'il n'y en a pas.
func (l Log) Packed() (uint64, error) {
	if l.Blocks == nil {
		return 0, nil
	}
	k, v := l.Blocks.Cursor().Last()
	if k == nil {
		return 0, nil
	}
	h, _, err := readHeader(v)
	return h.last, err
}

// Usage est la place prise par un journal.
type Usage struct {
	// Events est le nombre d'événements gardés.
	Events int64
	// Raw est la taille de leurs valeurs, avant compression.
	Raw int64
	// Stored est la taille des clés et des valeurs dans le fichier.
	Stored int64
}

// PackedUsage mesure les blocs, sans les décompresser.
func (l Log) PackedUsage() (Usage, error) {
	var u Usage
	if l.Blocks == nil {
		return u, nil
	}
	c := l.Blocks.Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		h, _, err := readHeader(v)
		if err != nil {
			return u, err
		}
		u.Events += int64(h.count)
		u.Raw += int64(h.raw)
		u.Stored += int64(len(k) + len(v))
	}
	return u, nil
}

// Usage mesure tout le journal.
func (l Log) Usage() (Usage, error) {
	u, err := l.PackedUsage()
	if err != nil {
		return u, err
	}
	c := l.Recent.Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		u.Events++
		u.Raw += int64(len(v))
		u.Stored += int64(len(k) + len(v))
	}
	return u, nil
}

// Cursor parcourt un journal dans les deux sens, blocs puis récents. Une
// valeur rendue vaut jusqu'à la fin de la transaction et ne se modifie pas.
// Une position hors du journal rend 0 et nil ; Err dit si c'est faute de
// pouvoir lire un bloc.
type Cursor struct {
	recent, blocks *bolt.Cursor
	// list est le bloc courant et at le rang dedans ; list est nil parmi
	// les récents.
	list []Entry
	at   int
	err  error
}

// Cursor ouvre un parcours.
func (l Log) Cursor() *Cursor {
	c := &Cursor{recent: l.Recent.Cursor()}
	if l.Blocks != nil {
		c.blocks = l.Blocks.Cursor()
	}
	return c
}

// Err rend l'erreur qui a arrêté le parcours.
func (c *Cursor) Err() error { return c.err }

// load ouvre un bloc ; elle rend faux s'il est absent ou illisible.
func (c *Cursor) load(k, v []byte) bool {
	c.list = nil
	if k == nil || c.err != nil {
		return false
	}
	_, list, err := decode(v)
	if err != nil {
		c.err = err
		return false
	}
	c.list = list
	return true
}

func (c *Cursor) entry() (uint64, []byte) {
	if c.err != nil || c.list == nil {
		return 0, nil
	}
	return c.list[c.at].Seq, c.list[c.at].Value
}

func (c *Cursor) recentEntry(k, v []byte) (uint64, []byte) {
	c.list = nil
	if k == nil || c.err != nil {
		return 0, nil
	}
	return seqOf(k), v
}

// First va au premier événement.
func (c *Cursor) First() (uint64, []byte) {
	if c.blocks != nil && c.load(c.blocks.First()) {
		c.at = 0
		return c.entry()
	}
	return c.recentEntry(c.recent.First())
}

// Last va au dernier événement.
func (c *Cursor) Last() (uint64, []byte) {
	if k, v := c.recent.Last(); k != nil {
		return c.recentEntry(k, v)
	}
	return c.lastPacked()
}

func (c *Cursor) lastPacked() (uint64, []byte) {
	if c.blocks != nil && c.load(c.blocks.Last()) {
		c.at = len(c.list) - 1
		return c.entry()
	}
	c.list = nil
	return 0, nil
}

// Seek va au premier événement de numéro au moins seq.
func (c *Cursor) Seek(seq uint64) (uint64, []byte) {
	if c.blocks != nil {
		// Le bloc qui couvre seq est le dernier dont la clé ne le dépasse
		// pas.
		k, v := c.blocks.Seek(Key(seq))
		if k == nil {
			k, v = c.blocks.Last()
		} else if seqOf(k) > seq {
			if pk, pv := c.blocks.Prev(); pk != nil {
				k, v = pk, pv
			} else {
				k, v = c.blocks.First()
			}
		}
		for ; k != nil; k, v = c.blocks.Next() {
			h, _, err := readHeader(v)
			if err != nil {
				c.err = err
				return 0, nil
			}
			if h.last < seq {
				continue
			}
			if !c.load(k, v) {
				return 0, nil
			}
			for c.at = 0; c.at < len(c.list); c.at++ {
				if c.list[c.at].Seq >= seq {
					return c.entry()
				}
			}
		}
	}
	return c.recentEntry(c.recent.Seek(Key(seq)))
}

// Next va à l'événement suivant.
func (c *Cursor) Next() (uint64, []byte) {
	if c.list == nil {
		return c.recentEntry(c.recent.Next())
	}
	if c.at++; c.at < len(c.list) {
		return c.entry()
	}
	if c.load(c.blocks.Next()) {
		c.at = 0
		return c.entry()
	}
	return c.recentEntry(c.recent.First())
}

// Prev va à l'événement précédent.
func (c *Cursor) Prev() (uint64, []byte) {
	if c.list == nil {
		if k, v := c.recent.Prev(); k != nil {
			return c.recentEntry(k, v)
		}
		return c.lastPacked()
	}
	if c.at--; c.at >= 0 {
		return c.entry()
	}
	if c.load(c.blocks.Prev()) {
		c.at = len(c.list) - 1
		return c.entry()
	}
	return 0, nil
}

// windowSize borne ce qu'un rangement prend à la fois, donc sa mémoire et la
// durée de sa transaction. C'est aussi ce qu'un message qui ne finit jamais
// peut retenir hors des blocs.
const windowSize = 4 << 20

// Options règle un rangement.
type Options struct {
	// KeepLast laisse le dernier événement parmi les récents. Le téléphone
	// s'en sert : une version qui ne connaît pas les blocs y lit où
	// reprendre.
	KeepLast bool
}

// Batch est un rangement préparé : des événements récents à remplacer par des
// blocs. Il se prépare dans une transaction de lecture (Prepare), se calcule
// hors de toute transaction (Build) et s'écrit d'un coup (Commit).
type Batch struct {
	opts Options
	// recent est la fenêtre lue ; more dit que d'autres la suivent.
	recent []Entry
	more   bool
	// tail est le dernier bloc s'il est trop petit pour rester seul : le
	// premier du lot le remplace.
	tail    []Entry
	tailKey uint64
	packed  uint64

	blocks []Entry
	last   uint64
	// Dropped compte les événements remplacés par leur suite, et Freed la
	// taille des valeurs qui quittent les récents.
	Dropped int
	Freed   int64
}

// Prepare lit les événements à ranger ; nil s'il n'y en a pas.
func (l Log) Prepare(opts Options) (*Batch, error) {
	b := &Batch{opts: opts}
	size := 0
	c := l.Recent.Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		if size >= windowSize {
			b.more = true
			break
		}
		b.recent = append(b.recent, Entry{Seq: seqOf(k), Value: bytes.Clone(v)})
		size += len(v)
	}
	if len(b.recent) == 0 || opts.KeepLast && len(b.recent) == 1 {
		return nil, nil
	}
	if l.Blocks == nil {
		return b, nil
	}
	k, v := l.Blocks.Cursor().Last()
	if k == nil {
		return b, nil
	}
	h, _, err := readHeader(v)
	if err != nil {
		return nil, err
	}
	b.packed = h.last
	if h.plain < BlockSize/2 {
		if _, b.tail, err = decode(v); err != nil {
			return nil, err
		}
		b.tailKey = seqOf(k)
	}
	return b, nil
}

// Build choisit ce qui est remplacé et compresse le reste. Elle rend faux si
// rien ne peut encore être rangé.
func (b *Batch) Build() (bool, error) {
	events := make([]proto.Event, len(b.recent))
	for i, en := range b.recent {
		events[i] = eventOf(en.Value)
	}
	drop, pending := Superseded(events)
	end := pending
	if b.opts.KeepLast && !b.more {
		end = min(end, len(b.recent)-1)
	}
	kept := func() int {
		for i := end - 1; i >= 0; i-- {
			if !drop[i] {
				return i
			}
		}
		return -1
	}
	n := kept()
	if n < 0 && b.more {
		// Un message resté ouvert remplit la fenêtre : ses fragments sont
		// rangés avec le reste, sans attendre sa fin.
		end = len(b.recent)
		n = kept()
	}
	if n < 0 {
		return false, nil
	}
	// Un bloc finit toujours sur un événement gardé : ce qui suit attend.
	b.last = b.recent[n].Seq

	key := b.packed + 1
	if b.packed == 0 {
		key = b.recent[0].Seq
	}
	list := b.tail
	size := 0
	for _, en := range list {
		size += len(en.Value)
	}
	if list != nil {
		key = b.tailKey
	}
	var enc encoder
	flush := func(last uint64) error {
		v, err := enc.encode(list, last)
		if err != nil {
			return err
		}
		b.blocks = append(b.blocks, Entry{Seq: key, Value: v})
		key, list, size = last+1, nil, 0
		return nil
	}
	for i, en := range b.recent[:n+1] {
		b.Freed += int64(len(en.Value))
		if drop[i] {
			b.Dropped++
			continue
		}
		if size > 0 && size+len(en.Value) > BlockSize+BlockSize/2 {
			// Le bloc s'arrête à son dernier événement ; les numéros sans
			// événement qui suivent reviennent au prochain.
			if err := flush(list[len(list)-1].Seq); err != nil {
				return false, err
			}
		}
		list = append(list, en)
		if size += len(en.Value); size >= BlockSize {
			if err := flush(en.Seq); err != nil {
				return false, err
			}
		}
	}
	if len(list) > 0 {
		if err := flush(b.last); err != nil {
			return false, err
		}
	}
	return true, nil
}

// ErrMoved signale un journal changé (purge, coupe) depuis la préparation du
// rangement : rien n'est écrit.
var ErrMoved = errors.New("journal modifié pendant son rangement")

// Commit écrit les blocs et retire les événements qu'ils remplacent, dans la
// transaction de l : l'un ne va jamais sans l'autre.
func (b *Batch) Commit(l Log) error {
	packed, err := l.Packed()
	if err != nil {
		return err
	}
	c := l.Recent.Cursor()
	if first, _ := c.First(); packed != b.packed || seqOf(first) != b.recent[0].Seq || l.Recent.Get(Key(b.last)) == nil {
		return ErrMoved
	}
	if b.tail != nil {
		if err := l.Blocks.Delete(Key(b.tailKey)); err != nil {
			return err
		}
	}
	l.Blocks.FillPercent = AppendFill
	for _, bl := range b.blocks {
		if err := l.Blocks.Put(Key(bl.Seq), bl.Value); err != nil {
			return err
		}
	}
	for _, en := range b.recent {
		if en.Seq > b.last {
			break
		}
		if err := l.Recent.Delete(Key(en.Seq)); err != nil {
			return err
		}
	}
	return nil
}

// AppendFill est le remplissage des pages d'un compartiment dont les clés ne
// font que croître. À 50 %, la valeur par défaut, une page coupée en deux
// n'est plus jamais complétée et la moitié du fichier reste vide.
const AppendFill = 0.95

// Append garde un événement parmi les récents.
func (l Log) Append(seq uint64, v []byte) error {
	l.Recent.FillPercent = AppendFill
	return l.Recent.Put(Key(seq), v)
}

// Trim retire les événements de numéro inférieur à first, qui devient le
// premier numéro couvert. head, s'il n'est pas nil, est gardé juste avant,
// au numéro first-1 : la marque de ce qui est parti. Trim rend la taille des
// valeurs retirées des récents, head déduit.
func (l Log) Trim(first uint64, head []byte) (freed int64, err error) {
	start := first
	if head != nil {
		start--
	}
	inBlocks := false
	if l.Blocks != nil {
		var gone [][]byte
		var cut []Entry
		var last uint64
		c := l.Blocks.Cursor()
		for k, v := c.First(); k != nil && seqOf(k) < first; k, v = c.Next() {
			h, _, err := readHeader(v)
			if err != nil {
				return 0, err
			}
			if h.last >= first {
				_, list, err := decode(v)
				if err != nil {
					return 0, err
				}
				for _, en := range list {
					if en.Seq >= first {
						cut = append(cut, en)
					}
				}
				last = h.last
			}
			gone = append(gone, bytes.Clone(k))
		}
		for _, k := range gone {
			if err := l.Blocks.Delete(k); err != nil {
				return 0, err
			}
		}
		k, _ := l.Blocks.Cursor().First()
		inBlocks = cut != nil || k != nil
		if inBlocks && (cut != nil || head != nil) {
			if head != nil {
				cut = append([]Entry{{Seq: start, Value: head}}, cut...)
			}
			if last == 0 {
				// La marque est seule dans son bloc : il ne couvre qu'elle.
				last = start
			}
			var enc encoder
			v, err := enc.encode(cut, last)
			if err != nil {
				return 0, err
			}
			if err := l.Blocks.Put(Key(start), v); err != nil {
				return 0, err
			}
		}
	}
	var gone [][]byte
	c := l.Recent.Cursor()
	for k, v := c.First(); k != nil && seqOf(k) < first; k, v = c.Next() {
		freed += int64(len(v))
		gone = append(gone, bytes.Clone(k))
	}
	for _, k := range gone {
		if err := l.Recent.Delete(k); err != nil {
			return 0, err
		}
	}
	if head != nil && !inBlocks {
		freed -= int64(len(head))
		return freed, l.Recent.Put(Key(start), head)
	}
	return freed, nil
}
