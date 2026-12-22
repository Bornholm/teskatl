package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

func userMessage(cmd, text string) proto.Event {
	ev := proto.Event{Kind: proto.EventMessageStarted, Role: proto.RoleUser, Content: proto.TextContent(text)}
	if cmd != "" {
		ev.Origin = &proto.Origin{Kind: proto.OriginClient, CommandID: cmd}
	}
	return ev
}

// Le message d'une instruction peut précéder son accusé « accepted » :
// attach doit quand même quitter à la fin du tour.
func TestTrackerMessageBeforeAck(t *testing.T) {
	for _, cmd := range []string{"c1", ""} {
		var tr commandTracker
		tr.sent("c1", "bonjour")
		tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckReceived})
		tr.event(userMessage(cmd, "bonjour"))
		tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted})
		if tr.settled() {
			t.Fatalf("%q : réglé avant la fin du tour", cmd)
		}
		tr.event(proto.Event{Kind: proto.EventTurnEnded})
		if !tr.settled() {
			t.Fatalf("%q : attach ne quitterait jamais : %+v", cmd, tr)
		}
	}
}

func TestTrackerAckBeforeMessage(t *testing.T) {
	var tr commandTracker
	tr.sent("c1", "x")
	tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted})
	if tr.settled() {
		t.Fatal("réglé avant le message")
	}
	tr.event(userMessage("c1", "x"))
	tr.event(proto.Event{Kind: proto.EventTurnEnded})
	if !tr.settled() {
		t.Fatal("non réglé après le tour")
	}
}

func TestTrackerRejected(t *testing.T) {
	var tr commandTracker
	tr.sent("c1", "x")
	tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckRejected})
	if !tr.settled() {
		t.Fatal("rejet non réglé")
	}
}

// Un message de même texte venu d'ailleurs (interface locale, autre client)
// n'est pas attribué à une commande encore sans accusé.
func TestTrackerTextMatchIgnoresForeignMessages(t *testing.T) {
	for _, origin := range []*proto.Origin{
		{Kind: proto.OriginLocalUI},
		{Kind: proto.OriginClient, Client: "autre"},
	} {
		var tr commandTracker
		tr.sent("c1", "bonjour")
		tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckReceived})
		ev := userMessage("", "bonjour")
		ev.Origin = origin
		tr.event(ev)
		if tr.seen["c1"] || tr.inTurn {
			t.Fatalf("%+v : message étranger attribué à la commande en attente", origin)
		}
		// La commande rejetée ensuite est réglée : attach peut quitter.
		tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckRejected})
		if !tr.settled() {
			t.Fatalf("%+v : non réglé après le rejet", origin)
		}
	}
	// Une commande acceptée peut recevoir un message client sans
	// identifiant, mais jamais un message de l'interface locale.
	var tr commandTracker
	tr.sent("c1", "x")
	tr.ack(proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted})
	local := userMessage("", "x")
	local.Origin = &proto.Origin{Kind: proto.OriginLocalUI}
	tr.event(local)
	if tr.inTurn {
		t.Fatal("message de l'interface locale attribué à la commande acceptée")
	}
	client := userMessage("", "x")
	client.Origin = &proto.Origin{Kind: proto.OriginClient}
	tr.event(client)
	tr.event(proto.Event{Kind: proto.EventTurnEnded})
	if !tr.settled() {
		t.Fatal("commande acceptée non réglée après son tour")
	}
}

// Après une lacune, le curseur passe au dernier événement purgé ; un journal
// entièrement purgé est rattrapé d'emblée.
func TestAfterGap(t *testing.T) {
	cases := []struct {
		cursor, first, last, want uint64
	}{
		{0, 10, 20, 9},   // lacune ordinaire
		{0, 21, 20, 20},  // tout purgé : rattrapé
		{15, 10, 20, 15}, // curseur déjà dans le journal
		{0, 0, 0, 0},     // journal jamais écrit
	}
	for _, c := range cases {
		got := afterGap(c.cursor, proto.SessionInfo{FirstSeq: c.first, LastSeq: c.last})
		if got != c.want {
			t.Errorf("afterGap(%d, %d-%d) = %d, attendu %d", c.cursor, c.first, c.last, got, c.want)
		}
	}
}

// Un refus définitif (session inconnue, effacée par la rétention) arrête la
// reprise au lieu de réessayer sans fin.
func TestReconnectStopsOnDefinitiveRefusal(t *testing.T) {
	env := conformance.NewEnv(t)
	type result struct {
		stopped bool
		err     error
	}
	res := make(chan result, 1)
	go func() {
		_, _, stopped, err := reconnect(socketDialer(env.Socket), "inconnue", 0, make(chan os.Signal), func(string) {})
		res <- result{stopped, err}
	}()
	select {
	case r := <-res:
		var re *local.RemoteError
		if r.stopped || !errors.As(r.err, &re) || re.Code != proto.CodeUnknownSession {
			t.Fatalf("reprise : arrêt %v, erreur %v", r.stopped, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("la reprise réessaie sans fin sur une session inconnue")
	}
}

// Tant que le démon reste injoignable, la reprise le dit périodiquement, et
// un signal l'arrête.
func TestReconnectNotifiesWhileWaiting(t *testing.T) {
	old := waitNotice
	waitNotice = 50 * time.Millisecond
	defer func() { waitNotice = old }()
	socket := filepath.Join(t.TempDir(), "absent.sock")
	notes := make(chan string, 16)
	sigs := make(chan os.Signal, 1)
	done := make(chan bool, 1)
	go func() {
		_, _, stopped, _ := reconnect(socketDialer(socket), "s", 0, sigs, func(m string) { notes <- m })
		done <- stopped
	}()
	select {
	case m := <-notes:
		if !strings.Contains(m, "toujours en attente du démon") {
			t.Fatalf("rappel : %q", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("aucun rappel pendant l'attente")
	}
	sigs <- os.Interrupt
	select {
	case stopped := <-done:
		if !stopped {
			t.Fatal("arrêt non signalé")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("le signal n'arrête pas la reprise")
	}
}

// Un journal entièrement purgé ne bloque pas attach : la lacune est
// signalée, le curseur recalé, et attach rend la main en fin de saisie.
func TestAttachFullyPurgedJournalExits(t *testing.T) {
	env := conformance.NewEnvWith(t, session.Options{Retention: session.Retention{MaxBytes: 1, Interval: -1}})
	a, err := testadapter.Connect(context.Background(), testadapter.Config{Socket: env.Socket, Cwd: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	env.Registry.Purge()
	info, _ := env.Registry.Get(a.SessionID)
	if info.FirstSeq != info.LastSeq+1 {
		t.Fatalf("journal non vidé : %d-%d", info.FirstSeq, info.LastSeq)
	}
	type result struct {
		out  string
		code int
	}
	res := make(chan result, 1)
	go func() {
		out, code := capture(t, "", "attach", "--socket", env.Socket, "--json", a.SessionID)
		res <- result{out, code}
	}()
	select {
	case r := <-res:
		if r.code != exitOK || !strings.Contains(r.out, `"gap":true`) {
			t.Fatalf("attach : %d\n%s", r.code, r.out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("attach ne rend pas la main sur un journal entièrement purgé")
	}
	if got, ok := loadCursor(a.SessionID); !ok || got != info.LastSeq {
		t.Fatalf("curseur enregistré %d, attendu %d", got, info.LastSeq)
	}
}

// --resume reprend au curseur enregistré, y compris avec un préfixe.
func TestAttachResumeWithPrefix(t *testing.T) {
	env := conformance.NewEnv(t)
	a, err := testadapter.Connect(context.Background(), testadapter.Config{Socket: env.Socket, Cwd: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for i := 0; i < 5; i++ {
		a.Emit(proto.Event{Kind: proto.EventSessionUpdated, Title: fmt.Sprint(i)})
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if info, _ := env.Registry.Get(a.SessionID); info.LastSeq >= 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("événements non journalisés")
		}
		time.Sleep(10 * time.Millisecond)
	}
	saveCursor(a.SessionID, 4)
	out, code := capture(t, "", "attach", "--socket", env.Socket, "--json", "--resume", a.SessionID[:6])
	if code != exitOK {
		t.Fatalf("attach --resume : %d", code)
	}
	recs := records(t, out)
	if len(recs) == 0 || recs[0].Seq != 5 {
		t.Fatalf("reprise : %+v", recs)
	}
}

// Le rappel de reprise ne s'écrit que sur un terminal : une sortie
// redirigée n'en reçoit pas.
func TestAttachNoReminderWithoutTerminal(t *testing.T) {
	env := conformance.NewEnv(t)
	a, err := testadapter.Connect(context.Background(), testadapter.Config{Socket: env.Socket, Cwd: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	_, code := capture(t, "", "attach", "--socket", env.Socket, a.SessionID)
	os.Stderr = old
	w.Close()
	b, _ := io.ReadAll(r)
	if code != exitOK {
		t.Fatalf("attach : %d", code)
	}
	if strings.Contains(string(b), "Pour reprendre") {
		t.Fatalf("rappel écrit sur une sortie d'erreur redirigée : %q", b)
	}
}

// --resume sans session résolue le dit, au lieu de rejouer en silence.
func TestResumeRefFailures(t *testing.T) {
	list := []proto.SessionInfo{{ID: "abc123"}, {ID: "abd456"}}
	if id, err := matchRef(list, "abc"); err != nil || id != "abc123" {
		t.Fatalf("%q %v", id, err)
	}
	for _, ref := range []string{"ab", "zz"} {
		_, err := matchRef(list, ref)
		if err == nil {
			t.Fatalf("%s accepté", ref)
		}
		msg := resumeWarning(ref, 0, err)
		if !strings.Contains(msg, "--resume ignoré") || !strings.Contains(msg, ref) {
			t.Fatalf("avertissement : %q", msg)
		}
	}
}
