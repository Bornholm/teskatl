package pairing

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/bornholm/teskatl/internal/p2p/discovery"
	"github.com/bornholm/teskatl/internal/p2p/wire"
)

// Descriptor décrit une machine à un appareil : ce qu'il lui faut pour la
// retrouver ensuite. La machine le remet chiffré à la fin de l'appairage ;
// le QR code en porte aussi un extrait, en clair.
type Descriptor struct {
	PeerID string `cbor:"1,keyasint"`
	// Name est le nom proposé de la machine.
	Name string `cbor:"2,keyasint,omitempty"`
	// Addrs : adresses de la machine au moment de l'appairage, directes ou
	// de circuit (multiaddrs terminées par /p2p/<id>).
	Addrs []string `cbor:"3,keyasint,omitempty"`
	// Relays : relais où la machine réserve un circuit.
	Relays []string `cbor:"4,keyasint,omitempty"`
	// Rendezvous : serveurs de rendez-vous où la machine s'inscrit.
	Rendezvous []string `cbor:"5,keyasint,omitempty"`
}

// DeviceInfo est ce que l'appareil remet à la machine.
type DeviceInfo struct {
	// Name est le nom proposé de l'appareil.
	Name string `cbor:"1,keyasint,omitempty"`
}

// Invite est le contenu du QR code : de quoi joindre la machine une fois et
// le code de la procédure.
type Invite struct {
	Machine Descriptor `cbor:"1,keyasint"`
	Code    string     `cbor:"2,keyasint"`
}

// InvitePrefix ouvre la forme texte d'une invitation.
const InvitePrefix = "teskatl1:"

// maxInvite borne une invitation décodée.
const maxInvite = 4 << 10

// ErrBadInvite signale un contenu de QR code illisible.
var ErrBadInvite = errors.New("contenu de QR code illisible")

// MarshalDescriptor encode une description.
func MarshalDescriptor(d Descriptor) ([]byte, error) { return wire.Marshal(d) }

// UnmarshalDescriptor décode une description.
func UnmarshalDescriptor(b []byte) (Descriptor, error) {
	var d Descriptor
	if err := wire.Unmarshal(b, &d); err != nil {
		return Descriptor{}, fmt.Errorf("description de machine illisible : %w", err)
	}
	if d.PeerID == "" {
		return Descriptor{}, errors.New("description de machine sans identité")
	}
	return d, nil
}

// MarshalDeviceInfo encode la description d'un appareil.
func MarshalDeviceInfo(d DeviceInfo) ([]byte, error) { return wire.Marshal(d) }

// UnmarshalDeviceInfo décode la description d'un appareil. Une description
// illisible donne une description vide : seul le nom en dépend.
func UnmarshalDeviceInfo(b []byte) DeviceInfo {
	var d DeviceInfo
	if wire.Unmarshal(b, &d) != nil {
		return DeviceInfo{}
	}
	return d
}

// String rend la forme texte, à mettre dans le QR code.
func (i Invite) String() string {
	b, err := wire.Marshal(i)
	if err != nil {
		return ""
	}
	return InvitePrefix + base64.RawURLEncoding.EncodeToString(b)
}

// IsInvite indique si s a la forme d'une invitation plutôt que d'un code.
func IsInvite(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), InvitePrefix)
}

// ParseInvite lit le contenu d'un QR code.
func ParseInvite(s string) (Invite, Code, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, InvitePrefix) {
		return Invite{}, Code{}, ErrBadInvite
	}
	raw := strings.TrimPrefix(s, InvitePrefix)
	if base64.RawURLEncoding.DecodedLen(len(raw)) > maxInvite {
		return Invite{}, Code{}, fmt.Errorf("%w : trop long", ErrBadInvite)
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return Invite{}, Code{}, fmt.Errorf("%w : %v", ErrBadInvite, err)
	}
	var inv Invite
	if err := wire.Unmarshal(b, &inv); err != nil {
		return Invite{}, Code{}, fmt.Errorf("%w : %v", ErrBadInvite, err)
	}
	if inv.Machine.PeerID == "" {
		return Invite{}, Code{}, fmt.Errorf("%w : identité absente", ErrBadInvite)
	}
	code, err := ParseCode(inv.Code)
	if err != nil {
		return Invite{}, Code{}, err
	}
	return inv, code, nil
}

// MachineNamespace est l'espace de noms sous lequel une machine s'inscrit
// au rendez-vous, pour rester joignable quand ses adresses changent.
func MachineNamespace(peerID string) discovery.Namespace {
	return discovery.Namespace("teskatl-machine-1-" + peerID)
}

// LocalNamespace est l'espace de noms mDNS des machines sur le réseau
// local.
const LocalNamespace discovery.Namespace = "teskatl-machines-1"
