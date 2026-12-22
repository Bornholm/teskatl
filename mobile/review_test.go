package mobile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Un transfert arrivé à son terme garde son issue : l'annulation qui le
// rattrape (goroutine déjà finie) ne le marque pas annulé.
func TestCancelKeepsFinishedTransfer(t *testing.T) {
	c := openCore(t, t.TempDir(), newRecorder())
	if err := c.st.putTransfer(&transferView{ID: "tr-1", MachineID: "m", SessionID: "s", Direction: DirectionToAgent, State: TransferVerified, Size: 3, Transferred: 3}); err != nil {
		t.Fatal(err)
	}
	c.finishCancelled("tr-1")
	got, err := c.st.transfer("tr-1")
	if err != nil || got.State != TransferVerified {
		t.Fatalf("transfert : %+v %v", got, err)
	}
}

// Un transfert qui aboutit pendant son annulation (goroutine finie entre la
// vérification et l'arrêt) n'est pas annoncé annulé : CancelTransfer rend la
// même erreur que pour un transfert déjà fini.
func TestCancelReportsTransferFinishedMeanwhile(t *testing.T) {
	c := openCore(t, t.TempDir(), newRecorder())
	if err := c.st.putTransfer(&transferView{ID: "tr-2", MachineID: "m", SessionID: "s", Direction: DirectionToAgent, State: TransferInProgress, Size: 3}); err != nil {
		t.Fatal(err)
	}
	// La goroutine du transfert finit juste avant l'arrêt : elle n'est plus
	// dans c.running et l'état est vérifié.
	cancelCheckedHook = func(id string) {
		c.setTransfer(id, func(x *transferView) bool { x.State, x.Transferred = TransferVerified, 3; return true })
	}
	defer func() { cancelCheckedHook = nil }()
	err := c.CancelTransfer("tr-2")
	if code := codeOf(err); code != CodeBadRequest {
		t.Fatalf("annulation d'un transfert fini : %v", err)
	}
	if got, _ := c.st.transfer("tr-2"); got.State != TransferVerified {
		t.Fatalf("issue perdue : %+v", got)
	}
}

// Effacer un fichier reçu dont l'état a changé entre-temps (nouvelle
// récupération) échoue sans toucher au fichier ; vérifié, il est effacé et
// le transfert passe en deleted_locally.
func TestDeleteReceivedLocallyGuardsFirst(t *testing.T) {
	c := openCore(t, t.TempDir(), newRecorder())
	file := filepath.Join(t.TempDir(), "rapport.md")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	stale := &transferView{ID: "tr-3", MachineID: "m", SessionID: "s", Direction: DirectionToClient, State: TransferVerified, LocalPath: file, Size: 1}
	if err := c.st.putTransfer(&transferView{ID: "tr-3", MachineID: "m", SessionID: "s", Direction: DirectionToClient, State: TransferInProgress, LocalPath: file, Size: 1}); err != nil {
		t.Fatal(err)
	}
	if err := c.deleteReceivedLocally(stale); codeOf(err) != CodeBadRequest {
		t.Fatalf("effacement d'un transfert en cours : %v", err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("fichier effacé malgré l'échec : %v", err)
	}
	if err := c.st.putTransfer(stale); err != nil {
		t.Fatal(err)
	}
	if err := c.deleteReceivedLocally(stale); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("fichier gardé : %v", err)
	}
	if got, _ := c.st.transfer("tr-3"); got.State != TransferDeletedLocally || got.LocalPath != "" {
		t.Fatalf("transfert : %+v", got)
	}
}

// Un effacement qui échoue rend au transfert son état vérifié et son
// chemin : le fichier est toujours sur le téléphone.
func TestDeleteReceivedLocallyRestoresOnFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root efface malgré les droits")
	}
	c := openCore(t, t.TempDir(), newRecorder())
	dir := filepath.Join(t.TempDir(), "recus")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "rapport.md")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Répertoire en lecture seule : l'effacement échoue.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	tv := &transferView{ID: "tr-4", MachineID: "m", SessionID: "s", Direction: DirectionToClient, State: TransferVerified, LocalPath: file, Size: 1}
	if err := c.st.putTransfer(tv); err != nil {
		t.Fatal(err)
	}
	if err := c.deleteReceivedLocally(tv); codeOf(err) != CodeDestinationRefused {
		t.Fatalf("effacement impossible : %v", err)
	}
	if got, _ := c.st.transfer("tr-4"); got.State != TransferVerified || got.LocalPath != file {
		t.Fatalf("état non rétabli : %+v", got)
	}
}

// Un transfert démarré pendant la fermeture n'est pas enregistré après
// que Close a relevé les transferts à arrêter.
func TestStartTransferDuringClose(t *testing.T) {
	c := openCore(t, t.TempDir(), newRecorder())
	c.tmu.Lock()
	done := make(chan struct{})
	go func() {
		c.startTransfer("tr-x")
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	// Close marque la fermeture pendant que l'appel attend le verrou des
	// transferts.
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	markTransfersClosed(c)
	c.tmu.Unlock()
	<-done
	c.tmu.Lock()
	n := len(c.running)
	c.tmu.Unlock()
	if n != 0 {
		t.Fatalf("transfert enregistré après la fermeture : %d", n)
	}
}

// markTransfersClosed fait ce que Close fait sous tmu (l'appelant le tient).
func markTransfersClosed(c *Core) { c.tclosed = true }

// Une pièce jointe qui disparaît entre la vérification et l'envoi ne
// laisse pas l'instruction en envoi pour toujours : elle échoue.
func TestAttachmentGoneWhileSending(t *testing.T) {
	d := newDaemon(t)
	rec, tr := newRecorder(), newTransferRecorder()
	c := openCore(t, t.TempDir(), rec)
	c.SetTransferListener(tr)
	m := pair(t, c, d)
	rec.wait(t, "connexion", func() bool { return connected(rec, m.ID) })
	note, _ := randomFile(t, t.TempDir(), "note.bin", 1000)
	js, err := c.SendFile(m.ID, d.session, note, "", "")
	if err != nil {
		t.Fatal(err)
	}
	up := decode[transferView](t, js)
	tr.waitState(t, up.ID, TransferVerified)
	afterSendingHook = func(id string) {
		if id == "cmd-gone" {
			c.tmu.Lock()
			c.st.deleteTransfers(func(x *transferView) bool { return x.ID == up.ID })
			c.tmu.Unlock()
		}
	}
	defer func() { afterSendingHook = nil }()
	if _, err := c.SendInstructionWithFiles(m.ID, d.session, "cmd-gone", "voici", "", "", `["`+up.ID+`"]`); err != nil {
		t.Fatal(err)
	}
	cmd := waitCommand(t, rec, "cmd-gone", CommandFailed)
	if cmd.Failure == nil || cmd.Failure.Code != CodeAttachmentFailed {
		t.Fatalf("commande : %+v", cmd)
	}
	if err := c.DeleteCommand("cmd-gone"); err != nil {
		t.Fatalf("commande non supprimable : %v", err)
	}
}
