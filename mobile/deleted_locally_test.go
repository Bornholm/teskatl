package mobile

import (
	"os"
	"path/filepath"
	"testing"
)

// Un fichier reçu puis effacé du téléphone reste dans la liste, en
// deleted_locally, y compris après réouverture du cœur, et se récupère de
// nouveau tant que la machine l'a. Un second retrait l'ôte de la liste.
func TestReceivedFileDeletedLocally(t *testing.T) {
	d := newDaemon(t)
	rec, tr := newRecorder(), newTransferRecorder()
	dir := t.TempDir()
	c := openCore(t, dir, rec)
	c.SetTransferListener(tr)
	m := pair(t, c, d)
	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	_, content := randomFile(t, d.cwd, "rapport.bin", 50<<10)
	if _, err := c.SendInstruction(m.ID, d.session, "cmd-offer", "offer rapport.bin", "", ""); err != nil {
		t.Fatal(err)
	}
	var offered transferView
	tr.wait(t, "fichier offert", func(all map[string]transferView) bool {
		for _, v := range all {
			if v.Direction == DirectionToClient && v.Name == "rapport.bin" {
				offered = v
				return true
			}
		}
		return false
	})
	dest := t.TempDir()
	if _, err := c.DownloadFile(m.ID, offered.ID, dest); err != nil {
		t.Fatal(err)
	}
	got := tr.waitState(t, offered.ID, TransferVerified, TransferFailed)
	if got.State != TransferVerified {
		t.Fatalf("récupération : %+v", got)
	}
	if err := c.RemoveTransfer(offered.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(got.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("fichier local non effacé : %v", err)
	}
	js, err := c.Transfer(offered.ID)
	if err != nil {
		t.Fatalf("trace perdue : %v", err)
	}
	if v := decode[transferView](t, js); v.State != TransferDeletedLocally || v.LocalPath != "" || v.Deleted {
		t.Fatalf("trace : %s", js)
	}

	// La trace survit à la réouverture, et le fichier se récupère encore.
	c.Close()
	c = openCore(t, dir, rec)
	c.SetTransferListener(tr)
	js, err = c.Transfer(offered.ID)
	if err != nil || decode[transferView](t, js).State != TransferDeletedLocally {
		t.Fatalf("après réouverture : %s %v", js, err)
	}
	rec.wait(t, "connexion", func() bool { return connected(rec, m.ID) })
	if _, err := c.DownloadFile(m.ID, offered.ID, dest); err != nil {
		t.Fatal(err)
	}
	again := tr.waitState(t, offered.ID, TransferVerified, TransferFailed)
	if b, err := os.ReadFile(again.LocalPath); again.State != TransferVerified || err != nil || shaOf(b) != shaOf(content) {
		t.Fatalf("seconde récupération : %+v %v", again, err)
	}
	if filepath.Dir(again.LocalPath) != dest {
		t.Fatalf("chemin : %s", again.LocalPath)
	}

	// Effacé de nouveau puis retiré : la trace disparaît.
	if err := c.RemoveTransfer(offered.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveTransfer(offered.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Transfer(offered.ID); CodeOf(errText(err)) != CodeUnknownTransfer {
		t.Fatalf("trace retirée : %v", err)
	}
}
