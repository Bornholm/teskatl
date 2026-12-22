package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

// memFile sert un fichier vérifié depuis la mémoire.
type memFile struct{ data []byte }

func (m memFile) ReadChunk(_ context.Context, _ proto.FileInfo, off int64, n int) ([]byte, bool, error) {
	end := min(int(off)+n, len(m.data))
	return m.data[off:end], end == len(m.data), nil
}

func (memFile) WriteChunk(context.Context, proto.FileInfo, int64, []byte) (proto.FileInfo, error) {
	return proto.FileInfo{}, errors.New("non")
}

func (memFile) AnnounceFile(context.Context, string, proto.FileInfo) (proto.FileInfo, error) {
	return proto.FileInfo{}, errors.New("non")
}

func (memFile) Files(context.Context, string) ([]proto.FileInfo, error) { return nil, nil }

// Un fichier dont les droits n'ont pas pu être donnés n'est pas mis en
// place en silence : l'enregistrement échoue et ne laisse rien.
func TestSaveFileChmodFailure(t *testing.T) {
	data := []byte("contenu")
	sum := sha256.Sum256(data)
	info := proto.FileInfo{ID: "f1", Name: "a.txt", Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	dir := t.TempDir()
	chmodFile = func(string, os.FileMode) error { return errors.New("droits refusés") }
	defer func() { chmodFile = os.Chmod }()
	if path, err := saveFile(memFile{data}, info, dir); err == nil {
		t.Fatalf("enregistré malgré l'échec des droits : %s", path)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("restes : %v", ents)
	}
	chmodFile = os.Chmod
	path, err := saveFile(memFile{data}, info, dir)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("droits : %v %v", st.Mode(), err)
	}
}
