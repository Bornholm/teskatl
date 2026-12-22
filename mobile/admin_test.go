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

// Un nouveau nom du téléphone est annoncé à la machine à la connexion
// suivante.
func TestSetDeviceName(t *testing.T) {
	d := newDaemon(t)
	rec := newRecorder()
	c := openCore(t, t.TempDir(), rec)
	m := pair(t, c, d)
	rec.wait(t, "connexion", func() bool { return connected(rec, m.ID) })
	if err := c.SetDeviceName("  "); err == nil || CodeOf(err.Error()) != CodeBadRequest {
		t.Fatalf("nom vide : %v", err)
	}
	if err := c.SetDeviceName("Pixel 9"); err != nil {
		t.Fatal(err)
	}
	if st := decode[statusView](t, c.Status()); st.DeviceName != "Pixel 9" {
		t.Fatalf("état : %+v", st)
	}
	d.stop()
	rec.wait(t, "déconnexion", func() bool { return !connected(rec, m.ID) })
	d.start(t)
	rec.wait(t, "reconnexion", func() bool { return connected(rec, m.ID) })
	dev, ok := d.devices.Authorized(c.DeviceID())
	if !ok || dev.Name != "Pixel 9" {
		t.Fatalf("appareil vu de la machine : %+v", dev)
	}
}
