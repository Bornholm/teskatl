package local

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/privdir"
	"github.com/bornholm/teskatl/proto"
)

// ErrDaemonUnreachable signale un démon absent ou qui ne répond pas.
var ErrDaemonUnreachable = clientapi.ErrUnreachable

// ErrUnsafeSocketDir signale un répertoire de socket qui n'appartient pas à
// l'utilisateur courant ou que d'autres peuvent modifier.
var ErrUnsafeSocketDir = privdir.ErrUnsafe

// Le client local est le client générique du contrat, sur le socket.
type (
	// Client est un client local du démon.
	Client = clientapi.Client
	// ClientSubscription reçoit les événements d'une session.
	ClientSubscription = clientapi.ClientSubscription
	// RemoteError est une erreur rendue par le démon, avec son code.
	RemoteError = clientapi.RemoteError
)

// SubscriptionBuffer est la file d'un abonnement côté client.
const SubscriptionBuffer = clientapi.SubscriptionBuffer

// lineConn porte le contrat en JSONL sur une connexion du socket.
type lineConn struct {
	nc net.Conn
	r  *proto.Reader
	w  *proto.Writer
}

func (c *lineConn) Read() (proto.Message, error) { return c.r.Read() }
func (c *lineConn) Write(m proto.Message) error  { return c.w.Write(m) }
func (c *lineConn) Close() error                 { return c.nc.Close() }

// DialRaw ouvre une connexion au démon, sans se présenter.
func DialRaw(ctx context.Context, path string) (net.Conn, error) {
	// Un socket absent : le démon ne tourne pas. Un socket présent n'est
	// digne de confiance que dans un répertoire à nous seul.
	if _, err := os.Lstat(path); err != nil {
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, err)
	}
	if err := checkSocketDir(filepath.Dir(path), false); err != nil {
		if errors.Is(err, ErrUnsafeSocketDir) {
			return nil, err
		}
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, err)
	}
	var d net.Dialer
	nc, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("%w : %v", ErrDaemonUnreachable, err)
	}
	return nc, nil
}

// Dial se connecte au démon et se présente.
func Dial(ctx context.Context, path, name, version string) (*Client, error) {
	nc, err := DialRaw(ctx, path)
	if err != nil {
		return nil, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	return clientapi.Handshake(ctx, &lineConn{nc: nc, r: proto.NewReader(nc), w: proto.NewWriter(nc)}, name, version)
}
