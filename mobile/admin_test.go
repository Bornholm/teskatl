package mobile

import (
	"testing"
)

// Le téléphone retire son propre appairage : la machine le révoque, puis
// le téléphone oublie la machine.
func TestRequestRevocation(t *testing.T) {
	d := newDaemon(t)
	rec := newRecorder()
	c := openCore(t, t.TempDir(), rec)
	m := pair(t, c, d)
	rec.wait(t, "connexion", func() bool { return connected(rec, m.ID) })
	if err := c.RequestRevocation(m.ID); err != nil {
		t.Fatal(err)
	}
	dev, ok := d.devices.Authorized(c.DeviceID())
	if ok {
		t.Fatalf("appareil toujours autorisé : %+v", dev)
	}
	if js, err := c.Machines(); err != nil || js != "[]" {
		t.Fatalf("machines : %s %v", js, err)
	}
	if err := c.RequestRevocation(m.ID); err == nil || CodeOf(err.Error()) != CodeUnknownMachine {
		t.Fatalf("seconde demande : %v", err)
	}
}

// Hors ligne, la révocation n'a pas lieu et la machine reste connue.
func TestRequestRevocationOffline(t *testing.T) {
	d := newDaemon(t)
	rec := newRecorder()
	c := openCore(t, t.TempDir(), rec)
	m := pair(t, c, d)
	rec.wait(t, "connexion", func() bool { return connected(rec, m.ID) })
	d.stop()
	rec.wait(t, "déconnexion", func() bool { return !connected(rec, m.ID) })
	if err := c.RequestRevocation(m.ID); err == nil || CodeOf(err.Error()) != CodeMachineUnreachable {
		t.Fatalf("hors ligne : %v", err)
	}
	if _, ok := d.devices.Authorized(c.DeviceID()); !ok {
		t.Fatal("appareil révoqué hors ligne")
	}
}
