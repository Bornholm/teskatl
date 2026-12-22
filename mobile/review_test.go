package mobile

import (
	"testing"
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
