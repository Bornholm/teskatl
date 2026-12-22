package mobile

import (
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
