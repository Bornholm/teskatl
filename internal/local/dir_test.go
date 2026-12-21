//go:build unix

package local_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/session"
)

// Le démon refuse un répertoire de socket qui est un lien symbolique : son
// propriétaire pourrait le rediriger vers un socket à lui.
func TestListenRefusesSymlinkedDir(t *testing.T) {
	base := shortDir(t)
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	reg, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	srv, err := local.Listen(local.Options{Path: filepath.Join(link, "d.sock"), Registry: reg})
	if err == nil {
		srv.Close()
		t.Fatal("répertoire lien symbolique accepté")
	}
}

// Un client refuse un socket dont le répertoire est ouvert aux autres.
func TestDialRefusesOpenDir(t *testing.T) {
	dir := filepath.Join(shortDir(t), "open")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			time.Sleep(time.Second)
			c.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = local.Dial(ctx, path, "test", "")
	if !errors.Is(err, local.ErrUnsafeSocketDir) {
		t.Fatalf("erreur %v", err)
	}
}
