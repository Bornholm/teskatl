package pairing

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Device est un appareil appairé, vu de la machine (SPEC 13.2).
type Device struct {
	// ID est l'identité réseau de l'appareil (identifiant de pair libp2p).
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	PairedAt time.Time  `json:"paired_at"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
	// RevokedAt est la date de révocation ; nil pour un appareil autorisé.
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	// NamedLocally : le nom a été choisi sur la machine (Rename). Le nom
	// annoncé par l'appareil à la connexion ne le remplace plus.
	NamedLocally bool `json:"named_locally,omitempty"`
}

// Authorized indique un appareil autorisé.
func (d Device) Authorized() bool { return d.RevokedAt == nil }

// DeviceStore garde les appareils.
type DeviceStore interface {
	LoadDevices() ([]Device, error)
	SaveDevice(Device) error
}

// Erreurs de la liste des appareils.
var (
	ErrUnknownDevice   = errors.New("appareil inconnu")
	ErrAmbiguousDevice = errors.New("désignation d'appareil ambiguë")
)

// MaxNameLen borne un nom d'appareil, en caractères.
const MaxNameLen = 64

// Devices est la liste des appareils, en mémoire et persistée.
type Devices struct {
	mu    sync.Mutex
	store DeviceStore
	byID  map[string]Device
	// saved garde la dernière connexion enregistrée de chaque appareil.
	saved map[string]time.Time
}

// seenPersistEvery espace les enregistrements de la dernière connexion :
// Seen est appelé à chaque ouverture et fermeture de flux, la valeur en
// mémoire suit chaque appel, le disque au plus une fois par intervalle.
// Un arrêt brutal perd au plus cet intervalle de précision.
const seenPersistEvery = time.Minute

// NewDevices charge la liste.
func NewDevices(store DeviceStore) (*Devices, error) {
	if store == nil {
		store = &MemoryDevices{}
	}
	list, err := store.LoadDevices()
	if err != nil {
		return nil, err
	}
	d := &Devices{store: store, byID: map[string]Device{}}
	for _, dev := range list {
		d.byID[dev.ID] = dev
	}
	return d, nil
}

// Authorized rend l'appareil s'il est autorisé.
func (d *Devices) Authorized(id string) (Device, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dev, ok := d.byID[id]
	return dev, ok && dev.Authorized()
}

// List rend les appareils, autorisés d'abord, par date d'appairage.
func (d *Devices) List() []Device {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]Device, 0, len(d.byID))
	for _, dev := range d.byID {
		out = append(out, dev)
	}
	slices.SortFunc(out, func(a, b Device) int {
		if a.Authorized() != b.Authorized() {
			if a.Authorized() {
				return -1
			}
			return 1
		}
		return a.PairedAt.Compare(b.PairedAt)
	})
	return out
}

// cleanName rend un nom lisible et borné.
func cleanName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if utf8.RuneCountInString(name) > MaxNameLen {
		name = string([]rune(name)[:MaxNameLen])
	}
	return name
}

// uniqueName rend un nom qu'aucun autre appareil autorisé ne porte.
func (d *Devices) uniqueName(id, name string) string {
	taken := func(n string) bool {
		for _, dev := range d.byID {
			if dev.ID != id && dev.Authorized() && strings.EqualFold(dev.Name, n) {
				return true
			}
		}
		return false
	}
	if !taken(name) {
		return name
	}
	for i := 2; ; i++ {
		if n := fmt.Sprintf("%s (%d)", name, i); !taken(n) {
			return n
		}
	}
}

func defaultName(id string) string {
	short := id
	if len(short) > 6 {
		short = short[len(short)-6:]
	}
	return "appareil-" + short
}

// Add autorise un appareil qui vient de s'appairer. Un appareil déjà connu,
// même révoqué, garde son entrée : pas de doublon (F02-12).
func (d *Devices) Add(id, name string) (Device, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	name = cleanName(name)
	if name == "" {
		name = defaultName(id)
	}
	dev := Device{ID: id, PairedAt: time.Now().UTC()}
	if old, ok := d.byID[id]; ok {
		dev.LastSeen = old.LastSeen
	}
	dev.Name = d.uniqueName(id, name)
	if err := d.store.SaveDevice(dev); err != nil {
		return Device{}, err
	}
	d.byID[id] = dev
	return dev, nil
}

// Resolve trouve un appareil par son identité, un préfixe ou un suffixe
// sans ambiguïté de celle-ci, ou son nom.
func (d *Devices) Resolve(ref string) (Device, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.resolve(ref)
}

func (d *Devices) resolve(ref string) (Device, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Device{}, ErrUnknownDevice
	}
	if dev, ok := d.byID[ref]; ok {
		return dev, nil
	}
	var found []Device
	for _, dev := range d.byID {
		if strings.HasPrefix(dev.ID, ref) || strings.HasSuffix(dev.ID, ref) || strings.EqualFold(dev.Name, ref) {
			found = append(found, dev)
		}
	}
	switch len(found) {
	case 0:
		return Device{}, fmt.Errorf("%w : %s", ErrUnknownDevice, ref)
	case 1:
		return found[0], nil
	}
	// Un nom partagé par un appareil révoqué et un autorisé désigne
	// l'autorisé.
	var live []Device
	for _, dev := range found {
		if dev.Authorized() {
			live = append(live, dev)
		}
	}
	if len(live) == 1 {
		return live[0], nil
	}
	return Device{}, fmt.Errorf("%w : %s", ErrAmbiguousDevice, ref)
}

// Revoke révoque un appareil. Révoquer un appareil déjà révoqué ne change
// rien.
func (d *Devices) Revoke(ref string) (Device, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dev, err := d.resolve(ref)
	if err != nil {
		return Device{}, err
	}
	if !dev.Authorized() {
		return dev, nil
	}
	now := time.Now().UTC()
	dev.RevokedAt = &now
	if err := d.store.SaveDevice(dev); err != nil {
		return Device{}, err
	}
	d.byID[dev.ID] = dev
	return dev, nil
}

// Rename renomme un appareil.
func (d *Devices) Rename(ref, name string) (Device, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dev, err := d.resolve(ref)
	if err != nil {
		return Device{}, err
	}
	name = cleanName(name)
	if name == "" {
		return Device{}, errors.New("nom vide")
	}
	dev.Name = d.uniqueName(dev.ID, name)
	dev.NamedLocally = true
	if err := d.store.SaveDevice(dev); err != nil {
		return Device{}, err
	}
	d.byID[dev.ID] = dev
	return dev, nil
}

// Announce applique le nom qu'un appareil autorisé annonce à sa connexion
// (renommé sur le téléphone depuis l'appairage). Sans effet si le nom est
// vide, déjà le sien, ou si le propriétaire de la machine a choisi un nom
// (Rename) : ce choix l'emporte. changed indique un nom modifié.
func (d *Devices) Announce(id, name string) (dev Device, changed bool, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dev, ok := d.byID[id]
	if !ok || !dev.Authorized() {
		return dev, false, ErrUnknownDevice
	}
	name = cleanName(name)
	if name == "" || dev.NamedLocally || name == dev.Name {
		return dev, false, nil
	}
	name = d.uniqueName(dev.ID, name)
	if name == dev.Name {
		return dev, false, nil
	}
	dev.Name = name
	if err := d.store.SaveDevice(dev); err != nil {
		return d.byID[id], false, err
	}
	d.byID[dev.ID] = dev
	return dev, true, nil
}

// Seen note la dernière connexion d'un appareil.
func (d *Devices) Seen(id string, at time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dev, ok := d.byID[id]
	if !ok {
		return
	}
	at = at.UTC()
	dev.LastSeen = &at
	d.byID[id] = dev
	if prev, ok := d.saved[id]; ok && at.Sub(prev) < seenPersistEvery && at.Sub(prev) >= 0 {
		return
	}
	if d.store.SaveDevice(dev) == nil {
		if d.saved == nil {
			d.saved = map[string]time.Time{}
		}
		d.saved[id] = at
	}
}

// MemoryDevices garde les appareils en mémoire (tests).
type MemoryDevices struct {
	mu   sync.Mutex
	list []Device
}

// LoadDevices implémente DeviceStore.
func (m *MemoryDevices) LoadDevices() ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.list), nil
}

// SaveDevice implémente DeviceStore.
func (m *MemoryDevices) SaveDevice(dev Device) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := slices.IndexFunc(m.list, func(d Device) bool { return d.ID == dev.ID }); i >= 0 {
		m.list[i] = dev
		return nil
	}
	m.list = append(m.list, dev)
	return nil
}
