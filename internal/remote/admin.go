package remote

import (
	"context"
	"errors"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/rendezvous"
	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/internal/pairing"
	"github.com/bornholm/teskatl/proto"
)

var _ local.Admin = (*Node)(nil)

// deviceInfo décrit un appareil pour le contrat.
func (n *Node) deviceInfo(d pairing.Device) proto.DeviceInfo {
	info := proto.DeviceInfo{ID: d.ID, Name: d.Name, PairedAt: d.PairedAt, LastSeen: d.LastSeen, RevokedAt: d.RevokedAt}
	n.mu.Lock()
	info.Connected = len(n.streams[d.ID]) > 0
	n.mu.Unlock()
	if info.Connected {
		info.Path = n.pathOf(d.ID)
	}
	return info
}

// Devices implémente local.Admin.
func (n *Node) Devices() []proto.DeviceInfo {
	list := n.opts.Devices.List()
	out := make([]proto.DeviceInfo, 0, len(list))
	for _, d := range list {
		out = append(out, n.deviceInfo(d))
	}
	return out
}

func deviceError(err error) error {
	if errors.Is(err, pairing.ErrUnknownDevice) || errors.Is(err, pairing.ErrAmbiguousDevice) {
		return errorf(proto.CodeUnknownDevice, "%v", err)
	}
	return errorf(proto.CodeInternal, "%v", err)
}

// RevokeDevice implémente local.Admin : la révocation est persistée, puis
// les flux ouverts de l'appareil sont coupés (F04-05, SEC-05).
func (n *Node) RevokeDevice(ref string) (proto.DeviceInfo, error) {
	d, err := n.revoke(ref, nil)
	if err != nil {
		return proto.DeviceInfo{}, err
	}
	return n.deviceInfo(d), nil
}

// revoke révoque un appareil, coupe ses flux sauf keep, et efface ses
// transferts inachevés. La révocation est persistée et les flux retirés
// sous n.mu, le verrou de l'acceptation des flux : aucun flux de
// l'appareil n'est accepté ensuite.
func (n *Node) revoke(ref string, keep *deviceStream) (pairing.Device, error) {
	n.mu.Lock()
	d, err := n.opts.Devices.Revoke(ref)
	if err != nil {
		n.mu.Unlock()
		return pairing.Device{}, deviceError(err)
	}
	streams := n.streams[d.ID]
	delete(n.streams, d.ID)
	owned := n.files[d.ID]
	delete(n.files, d.ID)
	n.mu.Unlock()
	for ds := range streams {
		if ds != keep {
			ds.st.Reset()
		}
	}
	// Les flux coupés, ses transferts inachevés ne peuvent plus reprendre :
	// ils sont effacés (place et quota rendus).
	dropped := n.dropFiles(d.ID, owned)
	n.opts.Logger.Info("appareil révoqué", "device", d.Name, "peer", d.ID, "streams", len(streams), "transfers", dropped, "by_device", keep != nil)
	return d, nil
}

// revokeSelf répond à revoke_self : l'appareil du flux ds retire son
// propre appairage. Seule l'identité authentifiée du flux est révoquée,
// jamais une désignation fournie par l'appareil. La réponse part avant la
// fermeture du flux : l'appareil sait que la révocation a eu lieu.
func (n *Node) revokeSelf(peer string, ds *deviceStream, id string) {
	d, err := n.revoke(peer, ds)
	if err == nil && d.ID != peer {
		// Impossible : l'identité exacte est cherchée d'abord.
		err = errorf(proto.CodeInternal, "appareil révoqué inattendu")
	}
	if err != nil {
		_ = ds.Send(&proto.Error{ID: id, Code: clientapi.CodeOf(err), Message: err.Error()})
		return
	}
	_ = ds.Send(&proto.DeviceMsg{ID: id, Device: n.deviceInfo(d)})
	ds.st.Close()
}

// RenameDevice implémente local.Admin. Les commandes déjà journalisées
// gardent l'ancien nom.
func (n *Node) RenameDevice(ref, name string) (proto.DeviceInfo, error) {
	d, err := n.opts.Devices.Rename(ref, name)
	if err != nil {
		if errors.Is(err, pairing.ErrUnknownDevice) || errors.Is(err, pairing.ErrAmbiguousDevice) {
			return proto.DeviceInfo{}, deviceError(err)
		}
		return proto.DeviceInfo{}, errorf(proto.CodeBadRequest, "%v", err)
	}
	return n.deviceInfo(d), nil
}

// RemoteStatus implémente local.Admin.
func (n *Node) RemoteStatus() *proto.RemoteStatus {
	relays, servers := n.currentRelays()
	st := &proto.RemoteStatus{
		Name: n.opts.Name, Rendezvous: servers,
		ConfiguredRelays: n.opts.Relays, ConfiguredRendezvous: n.opts.Rendezvous, RelaySites: n.siteStatus(),
	}
	for _, d := range n.opts.Devices.List() {
		if d.Authorized() {
			st.Devices++
		}
	}
	if n.tr == nil {
		if n.err != nil {
			st.Error = n.err.Error()
		} else {
			st.Error = "accès distant arrêté"
		}
		for _, r := range relays {
			st.Relays = append(st.Relays, proto.RelayStatus{Addr: r})
		}
		return st
	}
	h := n.tr.Host()
	st.PeerID = string(n.tr.LocalPeer())
	for _, a := range h.Network().ListenAddresses() {
		st.Listen = append(st.Listen, a.String())
	}
	st.Addrs = n.tr.Addrs()
	for _, r := range relays {
		rs := proto.RelayStatus{Addr: r}
		if infos, err := libp2p.PeerInfos([]string{r}); err == nil && len(infos) == 1 {
			if id, err := peer.Decode(string(infos[0].ID)); err == nil {
				rs.Connected = len(h.Network().ConnsToPeer(id)) > 0
				rs.Reserved = hasCircuit(st.Addrs, id.String())
			}
		}
		st.Relays = append(st.Relays, rs)
	}
	var regs map[transport.PeerID]rendezvous.Registration
	if n.rdv != nil {
		regs = n.rdv.Registrations()
	}
	for _, r := range servers {
		rs := proto.RendezvousStatus{Addr: r}
		if infos, err := libp2p.PeerInfos([]string{r}); err == nil && len(infos) == 1 {
			if reg, ok := regs[infos[0].ID]; ok {
				at := reg.At.UTC()
				rs.At = &at
				rs.Registered = reg.Err == nil
				if reg.Err != nil {
					rs.Error = reg.Err.Error()
				}
			}
		}
		st.RendezvousStatus = append(st.RendezvousStatus, rs)
	}
	st.Pairing = n.pair != nil && n.pair.Current() != nil
	n.mu.Lock()
	var connected []string
	for id := range n.streams {
		connected = append(connected, id)
	}
	n.mu.Unlock()
	for _, id := range connected {
		if d, ok := n.opts.Devices.Authorized(id); ok {
			st.Connected = append(st.Connected, n.deviceInfo(d))
		}
	}
	return st
}

// procedure est une procédure d'appairage ouverte par un client local.
type procedure struct {
	n       *Node
	offer   *pairing.Offer
	desc    pairing.Descriptor
	updates chan proto.PairUpdate
	// ctx borne les annonces de l'offre (mDNS, rendez-vous).
	ctx    context.Context
	cancel context.CancelFunc
	device chan pairing.Device
}

// StartPairing implémente local.Admin.
func (n *Node) StartPairing(ttl time.Duration, attempts int) (local.Pairing, error) {
	if n.tr == nil {
		return nil, n.errUnavailable()
	}
	if n.pair == nil {
		// Hôte démarré, service d'appairage non enregistré.
		return nil, errorf(proto.CodeRemoteUnavailable, "service d'appairage indisponible")
	}
	_, rendezvous := n.currentRelays()
	relays := n.deviceRelays()
	desc := pairing.Descriptor{
		PeerID: string(n.tr.LocalPeer()), Name: n.opts.Name,
		Addrs:      n.sharedAddrs(relays),
		Relays:     relays,
		Rendezvous: phoneAddrs(rendezvous, n.opts.ShareLocalAddrs),
	}
	payload, err := pairing.MarshalDescriptor(desc)
	if err != nil {
		return nil, errorf(proto.CodeInternal, "%v", err)
	}
	p := &procedure{n: n, desc: desc, updates: make(chan proto.PairUpdate, 16), device: make(chan pairing.Device, 1)}
	offer, err := n.pair.Offer(pairing.OfferOptions{
		Payload: payload, TTL: ttl, Attempts: attempts,
		Accept: func(peer transport.PeerID, info []byte) error {
			d, err := n.opts.Devices.Add(string(peer), pairing.UnmarshalDeviceInfo(info).Name)
			if err != nil {
				return err
			}
			p.device <- d
			n.opts.Logger.Info("appareil appairé", "device", d.Name, "peer", d.ID)
			return nil
		},
	})
	if err != nil {
		if errors.Is(err, pairing.ErrBusy) {
			if o := n.pair.Current(); o != nil {
				return nil, errorf(proto.CodePairingBusy, "%v : arrêtez l'autre teskatl pair (Ctrl-C) ou attendez %s, l'heure où son code expire", err, o.Expires.Local().Format(time.TimeOnly))
			}
			return nil, errorf(proto.CodePairingBusy, "%v", err)
		}
		return nil, errorf(proto.CodeBadRequest, "%v", err)
	}
	p.offer = offer
	ctx, cancel := context.WithCancel(n.ctx)
	p.ctx, p.cancel = ctx, cancel
	// La machine s'annonce sous le canal du code, pour un appareil qui n'a
	// que le code (saisie manuelle).
	ns := offer.Code.Namespace()
	if n.md != nil {
		if err := n.md.Advertise(ctx, ns); err != nil {
			n.opts.Logger.Warn("annonce mDNS de l'appairage impossible", "err", err)
		}
	}
	if n.rdv != nil {
		go func() {
			if err := n.rdv.Advertise(ctx, ns); err != nil {
				n.opts.Logger.Warn("annonce de l'appairage au rendez-vous impossible", "err", err)
			}
		}()
	}
	n.opts.Logger.Info("appairage ouvert", "channel", offer.Code.Channel, "expires", offer.Expires, "attempts", offer.Attempts)
	// Les annonces cessent avec l'offre, sans attendre que la progression
	// soit lue : un lecteur lent ne les laisse pas actives.
	go func() {
		select {
		case <-offer.Done():
		case <-ctx.Done():
		}
		cancel()
	}()
	go p.run()
	return p, nil
}

func (p *procedure) run() {
	defer close(p.updates)
	defer p.cancel()
	send := func(ev pairing.Event) {
		switch ev.Kind {
		case pairing.EventAttempt:
			p.updates <- proto.PairUpdate{State: proto.PairInProgress, Remaining: p.offer.Remaining()}
		case pairing.EventFailed:
			msg := "code incorrect ou échange interrompu"
			if ev.Err != nil {
				msg = ev.Err.Error()
			}
			p.updates <- proto.PairUpdate{State: proto.PairAttemptFailed, Remaining: ev.Remaining, Message: msg}
		}
	}
	for {
		select {
		case ev := <-p.offer.Events():
			send(ev)
			continue
		case <-p.offer.Done():
		}
		break
	}
	// Les événements arrivés avant la fin passent d'abord.
	for drained := false; !drained; {
		select {
		case ev := <-p.offer.Events():
			send(ev)
		default:
			drained = true
		}
	}
	res := p.offer.Result()
	u := proto.PairUpdate{Remaining: p.offer.Remaining()}
	switch {
	case res.Err == nil:
		u.State = proto.PairSucceeded
		select {
		case d := <-p.device:
			info := p.n.deviceInfo(d)
			u.Device = &info
		default:
		}
	case errors.Is(res.Err, pairing.ErrExhausted):
		u.State, u.Message = proto.PairFailed, res.Err.Error()
	case errors.Is(res.Err, pairing.ErrExpired):
		u.State, u.Message = proto.PairExpired, res.Err.Error()
	default:
		u.State, u.Message = proto.PairCancelled, res.Err.Error()
	}
	p.n.opts.Logger.Info("appairage terminé", "state", u.State)
	p.updates <- u
}

// Offer implémente local.Pairing.
func (p *procedure) Offer() proto.PairOffer {
	code := p.offer.Code.String()
	return proto.PairOffer{
		Code: code, Invite: compactInvite(p.desc, code).String(),
		Expires: p.offer.Expires, Attempts: p.offer.Attempts,
		Machine: p.desc.Name, PeerID: p.desc.PeerID,
	}
}

// Updates implémente local.Pairing.
func (p *procedure) Updates() <-chan proto.PairUpdate { return p.updates }

// Cancel implémente local.Pairing.
func (p *procedure) Cancel() { p.offer.Cancel() }
