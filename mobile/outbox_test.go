package mobile

import (
	"net"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// silentSession ouvre sur la machine une session dont l'adaptateur reçoit
// les instructions sans jamais les accuser.
func silentSession(t *testing.T, d *daemon) string {
	t.Helper()
	nc, err := net.Dial("unix", d.env.Socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	w, r := proto.NewWriter(nc), proto.NewReader(nc)
	w.Write(&proto.Hello{Versions: proto.SupportedVersions, Agent: proto.Agent{Name: "muet", Version: "1"}, Cwd: t.TempDir(), AgentSessionID: "muet"})
	m, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			if _, err := r.Read(); err != nil {
				return
			}
		}
	}()
	return m.(*proto.Welcome).SessionID
}

const shortAckOptions = `{"listen_addrs":["/ip4/127.0.0.1/tcp/0"],"mdns":false,"session_poll_ms":100,"command_timeout_ms":300}`

// Une commande partie dont l'accusé final n'arrive jamais est renvoyée
// sous le même identifiant un nombre borné de fois, puis rendue à
// l'utilisateur en état unknown, supprimable et relançable.
func TestCommandWithoutFinalAckBecomesUnknown(t *testing.T) {
	d := newDaemon(t)
	sid := silentSession(t, d)
	rec := newRecorder()
	c, err := Open(t.TempDir(), "Pixel", shortAckOptions, rec)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	m := pair(t, c, d)
	rec.wait(t, "session muette", func() bool {
		for _, s := range rec.sessions[m.ID] {
			if s.ID == sid {
				return true
			}
		}
		return false
	})
	if _, err := c.SendInstruction(m.ID, sid, "cmd-muette", "bonjour", "", ""); err != nil {
		t.Fatal(err)
	}
	cmd := waitCommand(t, rec, "cmd-muette", CommandUnknown)
	if cmd.Attempts != maxSendAttempts || cmd.Failure == nil || cmd.Failure.Code != CodeResultUnknown {
		t.Fatalf("commande : %+v", cmd)
	}
	if err := c.DeleteCommand("cmd-muette"); err != nil {
		t.Fatalf("commande inconnue non supprimable : %v", err)
	}
}

// Une commande partie sans accusé final, sur une machine qui ne revient
// pas, est rendue en état unknown après un délai.
func TestCommandInFlightExpiresOffline(t *testing.T) {
	d := newDaemon(t)
	sid := silentSession(t, d)
	rec := newRecorder()
	c, err := Open(t.TempDir(), "Pixel", `{"listen_addrs":["/ip4/127.0.0.1/tcp/0"],"mdns":false,"session_poll_ms":100,"command_timeout_ms":2000}`, rec)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	m := pair(t, c, d)
	rec.wait(t, "session muette", func() bool {
		for _, s := range rec.sessions[m.ID] {
			if s.ID == sid {
				return true
			}
		}
		return false
	})
	if _, err := c.SendInstruction(m.ID, sid, "cmd-perdue", "bonjour", "", ""); err != nil {
		t.Fatal(err)
	}
	waitCommand(t, rec, "cmd-perdue", CommandReceived)
	start := time.Now()
	d.stop()
	cmd := waitCommand(t, rec, "cmd-perdue", CommandUnknown)
	if cmd.Failure == nil || cmd.Failure.Code != CodeResultUnknown || cmd.Attempts >= maxSendAttempts {
		t.Fatalf("commande : %+v", cmd)
	}
	t.Logf("rendue après %s", time.Since(start))
}

// Un transfert commencé sur une machine qui ne revient pas est rendu à
// l'utilisateur (failed) après un délai, puis se relance.
func TestTransferStalledOfflineFails(t *testing.T) {
	d := newDaemonWith(t, 64<<20)
	rec, tr := newRecorder(), newTransferRecorder()
	c, err := Open(t.TempDir(), "Pixel", `{"listen_addrs":["/ip4/127.0.0.1/tcp/0"],"mdns":false,"session_poll_ms":100,"command_timeout_ms":1000}`, rec)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetTransferListener(tr)
	m := pair(t, c, d)
	big, _ := randomFile(t, t.TempDir(), "gros.bin", 48<<20)
	js, err := c.SendFile(m.ID, d.session, big, "", "")
	if err != nil {
		t.Fatal(err)
	}
	up := decode[transferView](t, js)
	tr.waitState(t, up.ID, TransferInProgress)
	d.stop()
	v := tr.waitState(t, up.ID, TransferFailed, TransferVerified)
	if v.State != TransferFailed || v.Failure == nil || v.Failure.Code != CodeMachineUnreachable {
		t.Skipf("envoi fini avant la coupure : %+v", v)
	}
	d.start(t)
	if _, err := c.ResumeTransfer(up.ID); err != nil {
		t.Fatal(err)
	}
	if v := tr.waitState(t, up.ID, TransferVerified); v.Transferred != up.Size {
		t.Fatalf("relance : %+v", v)
	}
}

// Une interruption en attente sur une session qui disparaît de la liste
// est close : l'interface ne garde pas un tour « en cours
// d'interruption ».
func TestInterruptingClearedWhenSessionGone(t *testing.T) {
	rec := newRecorder()
	c := openCore(t, t.TempDir(), rec)
	ml := &machineLink{c: c, id: "m", follows: map[string]*follow{}, interrupting: map[string]string{"s1": "t1", "s2": "t2"}}
	ml.setSessions([]sessionView{{MachineID: "m", SessionInfo: proto.SessionInfo{ID: "s2", State: proto.StateRunning, TurnID: "t2"}}})
	rec.wait(t, "fin de l'interruption", func() bool {
		turn, ok := rec.interrupting["m/s1"]
		return ok && turn == ""
	})
	if got := ml.interruptingTurn("s2"); got != "t2" {
		t.Fatalf("interruption de la session présente perdue : %q", got)
	}
}

// slowListener tient chaque rappel de pairage un moment.
type slowListener struct {
	*recorder
	mu   sync.Mutex
	last time.Time
}

func (s *slowListener) OnPairingStep(step string) {
	time.Sleep(300 * time.Millisecond)
	s.mu.Lock()
	s.last = time.Now()
	s.mu.Unlock()
}

// Close attend la fin du rappel en cours : aucun rappel ne s'exécute après
// son retour.
func TestCloseWaitsForCallback(t *testing.T) {
	l := &slowListener{recorder: newRecorder()}
	c, err := Open(t.TempDir(), "Pixel", testOptions, l)
	if err != nil {
		t.Fatal(err)
	}
	c.disp.post(func(l Listener) { l.OnPairingStep("x") })
	time.Sleep(50 * time.Millisecond)
	c.Close()
	returned := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last.IsZero() || l.last.After(returned) {
		t.Fatalf("rappel fini à %v, Close rendu à %v", l.last, returned)
	}
}

// Le marqueur de trou est écrit tout de suite : un abonnement arrêté juste
// après ne le perd pas.
func TestGapMarkerSurvivesStop(t *testing.T) {
	c := openCore(t, t.TempDir(), newRecorder())
	ml := &machineLink{c: c, id: "m", follows: map[string]*follow{}, interrupting: map[string]string{}}
	fo := &follow{ml: ml, session: "s"}
	sub := &followSub{fo: fo, cursor: 3}
	sub.OnSubscribed(proto.SessionInfo{ID: "s", FirstSeq: 10, LastSeq: 12}, true)
	sub.stop()
	c.wr.flush(c)
	if seq, err := c.st.lastSeq("m", "s"); err != nil || seq != 9 {
		t.Fatalf("marqueur de trou perdu : dernier numéro %d, %v", seq, err)
	}
}

// Au redémarrage, la liste des sessions gardée est la même que celle de la
// machine : la première relève doit tout de même publier la machine, avec
// sa date de relève et ses compteurs.
func TestFirstSyncAfterReopenPublishesMachine(t *testing.T) {
	d := newDaemon(t)
	sid := silentSession(t, d)
	dir := t.TempDir()
	rec := newRecorder()
	c, err := Open(dir, "Pixel", shortAckOptions, rec)
	if err != nil {
		t.Fatal(err)
	}
	m := pair(t, c, d)
	rec.wait(t, "session", func() bool {
		for _, s := range rec.sessions[m.ID] {
			if s.ID == sid {
				return true
			}
		}
		return false
	})
	c.Close()
	rec2 := newRecorder()
	c2, err := Open(dir, "Pixel", shortAckOptions, rec2)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	rec2.wait(t, "machine relevée", func() bool {
		for _, v := range rec2.machines {
			if v.ID == m.ID && v.LastSync != nil && v.ActiveSessions >= 1 {
				return true
			}
		}
		return false
	})
}
