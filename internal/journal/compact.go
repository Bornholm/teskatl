package journal

import (
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

// CompactSuffix nomme la copie d'une compaction, à côté du fichier.
const CompactSuffix = ".compact"

// growStep est le pas d'agrandissement d'un fichier bbolt. Celui de la
// bibliothèque, 16 Mio, dépasse la taille d'un historique rangé.
const growStep = 1 << 20

// Tune règle une base ouverte pour des fichiers de quelques Mio.
func Tune(db *bolt.DB) { db.AllocSize = growStep }

// minWaste est la place perdue sous laquelle une compaction ne vaut pas la
// peine.
const minWaste = 4 << 20

// Wasteful dit si le fichier de db est surtout fait de place perdue : pages
// libres et fin jamais écrite.
func Wasteful(db *bolt.DB) bool {
	fi, err := os.Stat(db.Path())
	if err != nil {
		return false
	}
	var live int64
	_ = db.View(func(tx *bolt.Tx) error {
		st := db.Stats()
		live = tx.Size() - int64(st.FreePageN+st.PendingPageN)*int64(db.Info().PageSize)
		return nil
	})
	waste := fi.Size() - live
	return waste > minWaste && waste > live
}

// CopyCompact copie db dans un fichier neuf, sans place perdue, et le rend
// ouvert, donc verrouillé, et synchronisé sur le disque. Un échec, disque
// plein compris, efface la copie et laisse db intacte.
func CopyCompact(db *bolt.DB, path string) (*bolt.DB, error) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	dst, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	Tune(dst)
	// La copie ne sert qu'une fois entière : une seule synchronisation, à la
	// fin.
	dst.NoSync = true
	if err = bolt.Compact(dst, db, 1<<20); err == nil {
		err = dst.Sync()
	}
	dst.NoSync = false
	if err != nil {
		dst.Close()
		os.Remove(path)
		return nil, err
	}
	return dst, nil
}

// SyncDir rend durable un renommage dans le répertoire de path. Certains
// systèmes de fichiers ne savent pas synchroniser un répertoire : c'est alors
// sans effet.
func SyncDir(path string) {
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		d.Close()
	}
}
