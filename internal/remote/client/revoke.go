package client

import (
	"context"
	"errors"
	"fmt"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/proto"
)

// RevokeSelf demande à la machine de retirer l'appairage de cet appareil
// (revoke_self) et rend l'appareil tel que la machine l'a révoqué. La
// machine coupe ensuite tous les flux de l'appareil. La machine reste
// connue de l'appareil : l'appelant l'oublie (ForgetMachine).
func (s *Conn) RevokeSelf(ctx context.Context) (proto.DeviceInfo, error) {
	m, err := s.Request(ctx, func(id string) proto.Message { return &proto.RevokeSelf{ID: id} })
	if err != nil {
		var re *clientapi.RemoteError
		if errors.As(err, &re) && re.Code == proto.CodeUnauthorized {
			return proto.DeviceInfo{}, fmt.Errorf("%w : %s", ErrUnauthorized, re.Message)
		}
		return proto.DeviceInfo{}, err
	}
	d, ok := m.(*proto.DeviceMsg)
	if !ok {
		return proto.DeviceInfo{}, fmt.Errorf("réponse inattendue à revoke_self : %s", m.MessageType())
	}
	return d.Device, nil
}

// RevokeSelf demande la révocation de cet appareil par la connexion
// établie du lien (ErrNotConnected sans elle).
func (l *Link) RevokeSelf(ctx context.Context) (proto.DeviceInfo, error) {
	conn, err := l.current()
	if err != nil {
		return proto.DeviceInfo{}, err
	}
	return conn.RevokeSelf(ctx)
}

// Unpair retire l'appairage de cet appareil sur une machine : la machine
// le révoque, puis l'appareil l'oublie. Une machine qui refuse déjà
// l'appareil (révoqué, ou appairage effacé) est oubliée aussi : le
// résultat est le même. Une machine injoignable reste connue
// (ErrUnreachable) : rien n'a changé.
func (c *Client) Unpair(ctx context.Context, ref string) (proto.DeviceInfo, error) {
	m, err := c.Machine(ref)
	if err != nil {
		return proto.DeviceInfo{}, err
	}
	conn, err := c.Dial(ctx, m.ID)
	var d proto.DeviceInfo
	if err == nil {
		d, err = conn.RevokeSelf(ctx)
		conn.Close()
	}
	if err != nil && !errors.Is(err, ErrUnauthorized) {
		return d, err
	}
	return d, c.ForgetMachine(m.ID)
}
