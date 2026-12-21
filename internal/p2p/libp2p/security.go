// Copié de github.com/bornholm/tianguis/adapters/libp2p/security.go (v0.6.2,
// 96cb22f). Adapté : chemins d'import, erreurs sans sdk/errs.

package libp2p

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"

	ci "github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	"github.com/libp2p/go-libp2p/core/sec"
	tptu "github.com/libp2p/go-libp2p/p2p/net/upgrader"
	libp2ptls "github.com/libp2p/go-libp2p/p2p/security/tls"
	quic "github.com/quic-go/quic-go"
)

// RequiredKeyExchange est le seul échange de clés accepté (ADR 0001).
const RequiredKeyExchange = tls.X25519MLKEM768

// ErrClassicalKeyExchange signale une connexion dont l'échange de clés
// n'est pas hybride post-quantique.
var ErrClassicalKeyExchange = errors.New("échange de clés non post-quantique refusé")

// pqTLS enveloppe le module TLS de libp2p : chaque poignée de main réussie
// est refusée si le groupe négocié n'est pas X25519MLKEM768. Il couvre TCP
// et les circuits relayés, qui passent par l'upgrader ; QUIC est contrôlé
// à l'établissement de la connexion (voir checkQUIC).
type pqTLS struct {
	inner *libp2ptls.Transport
}

var _ sec.SecureTransport = (*pqTLS)(nil)

func newPQTLS(id protocol.ID, key ci.PrivKey, muxers []tptu.StreamMuxer) (*pqTLS, error) {
	inner, err := libp2ptls.New(id, key, muxers)
	if err != nil {
		return nil, err
	}
	return &pqTLS{inner: inner}, nil
}

func (t *pqTLS) ID() protocol.ID { return t.inner.ID() }

func (t *pqTLS) SecureInbound(ctx context.Context, c net.Conn, p peer.ID) (sec.SecureConn, error) {
	sc, err := t.inner.SecureInbound(ctx, c, p)
	return check(sc, err)
}

func (t *pqTLS) SecureOutbound(ctx context.Context, c net.Conn, p peer.ID) (sec.SecureConn, error) {
	sc, err := t.inner.SecureOutbound(ctx, c, p)
	return check(sc, err)
}

type tlsStater interface {
	ConnectionState() tls.ConnectionState
}

func check(sc sec.SecureConn, err error) (sec.SecureConn, error) {
	if err != nil {
		return nil, err
	}
	st, ok := sc.(tlsStater)
	if !ok {
		sc.Close()
		return nil, fmt.Errorf("%w: état TLS illisible", ErrClassicalKeyExchange)
	}
	if curve := st.ConnectionState().CurveID; curve != RequiredKeyExchange {
		sc.Close()
		return nil, fmt.Errorf("%w: %s", ErrClassicalKeyExchange, curve)
	}
	return sc, nil
}

// keyExchange renvoie le groupe TLS d'une connexion QUIC. Les connexions
// TCP et les circuits relayés passent par l'upgrader, donc par pqTLS, qui a
// imposé X25519MLKEM768 ; libp2p ne renseigne pas le module de sécurité
// dans l'état d'un circuit.
func keyExchange(c network.Conn) (tls.CurveID, bool) {
	var qc *quic.Conn
	if c.As(&qc) {
		return qc.ConnectionState().TLS.CurveID, true
	}
	st := c.ConnState()
	return RequiredKeyExchange, st.Security != "" || st.Transport == "p2p-circuit"
}
