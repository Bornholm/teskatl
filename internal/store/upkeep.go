package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/bornholm/teskatl/internal/journal"
)

// Upkeep rend compte de l'entretien fait à l'ouverture : journaux rangés en
// blocs compressés, puis fichier recopié s'il est surtout vide.
//
// Rien n'y est à refaire à la main. Un arrêt au milieu laisse un fichier
// valable : le rangement avance par transactions et reprend à l'ouverture
// suivante, et la copie ne prend la place de l'original qu'une fois entière et
// synchronisée. Un échec (disque plein) laisse l'original en service.
type Upkeep struct {
	// Before et After sont les tailles du fichier.
	Before, After int64
	// Dropped compte les événements retirés, remplacés par leur suite.
	Dropped  int
	Duration time.Duration
	// Err est ce qui a empêché l'entretien d'aboutir. Le fichier reste
	// utilisable.
	Err error
}

// Upkeep rend compte de l'entretien fait par Open.
func (b *Bolt) Upkeep() Upkeep { return b.upkeep }

// statFile est os.Stat, remplacé dans les tests.
var statFile = os.Stat

// openFile ouvre un fichier bbolt et le verrouille. Un autre démon a pu le
// remplacer (compaction) entre son ouverture et son verrou : le fichier
// verrouillé n'a alors plus de nom, et l'ouverture est refaite.
func openFile(path string) (*bolt.DB, error) {
	for range 3 {
		var file *os.File
		db, err := bolt.Open(path, 0o600, &bolt.Options{
			Timeout: time.Second,
			OpenFile: func(name string, flag int, perm os.FileMode) (*os.File, error) {
				f, err := os.OpenFile(name, flag, perm)
				file = f
				return f, err
			},
		})
		if err != nil {
			if errors.Is(err, bolt.ErrTimeout) {
				return nil, fmt.Errorf("%w : %s", ErrLocked, path)
			}
			return nil, fmt.Errorf("ouverture de %s : %w", path, err)
		}
		opened, err := file.Stat()
		if err != nil {
			db.Close()
			return nil, fmt.Errorf("ouverture de %s : %w", path, err)
		}
		named, err := statFile(path)
		if err != nil && !os.IsNotExist(err) {
			db.Close()
			return nil, fmt.Errorf("ouverture de %s : %w", path, err)
		}
		if err == nil && os.SameFile(opened, named) {
			journal.Tune(db)
			return db, nil
		}
		db.Close()
	}
	return nil, fmt.Errorf("ouverture de %s : fichier remplacé à chaque essai", path)
}

func fileSize(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.Size()
}

// tidy range les journaux et compacte le fichier au besoin.
func (b *Bolt) tidy() {
	start := time.Now()
	u := &b.upkeep
	u.Before = fileSize(b.path)
	defer func() {
		u.After = fileSize(b.path)
		u.Duration = time.Since(start)
	}()
	// Le fichier peut être un lien : c'est sa cible qui est remplacée.
	target, err := filepath.EvalSymlinks(b.path)
	if err != nil {
		u.Err = err
		return
	}
	tmp := target + journal.CompactSuffix
	// Copie laissée par un arrêt brutal.
	_ = os.Remove(tmp)
	var ids []string
	u.Err = b.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bSessions).ForEachBucket(func(id []byte) error {
			if tx.Bucket(bSessions).Bucket(id).Bucket(bEvents) != nil {
				ids = append(ids, string(id))
			}
			return nil
		})
	})
	for _, id := range ids {
		n, err := b.Pack(id)
		u.Dropped += n
		u.Err = errors.Join(u.Err, err)
	}
	if !journal.Wasteful(b.db) {
		return
	}
	// La copie s'ouvre avant que l'original se ferme : le fichier d'état
	// n'est jamais sans verrou.
	db, err := journal.CopyCompact(b.db, tmp)
	if err != nil {
		u.Err = errors.Join(u.Err, err)
		return
	}
	if err := os.Rename(tmp, target); err != nil {
		db.Close()
		os.Remove(tmp)
		u.Err = errors.Join(u.Err, err)
		return
	}
	journal.SyncDir(target)
	old := b.db
	b.db = db
	if err := old.Close(); err != nil {
		u.Err = errors.Join(u.Err, err)
	}
}
