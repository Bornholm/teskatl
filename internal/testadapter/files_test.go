package testadapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/proto"
)

// toolOutputs rend la sortie des appels send_to_phone terminés.
func toolOutputs(recs []proto.Record) []proto.ToolCall {
	var out []proto.ToolCall
	for _, r := range recs {
		if r.Event.Kind == proto.EventToolCallEnded && r.Event.ToolCall != nil && strings.HasPrefix(r.Event.ToolCall.ID, "call-offer-") {
			out = append(out, *r.Event.ToolCall)
		}
	}
	return out
}

func offered(recs []proto.Record) []proto.FileInfo {
	var out []proto.FileInfo
	for _, r := range recs {
		if r.Event.Kind == proto.EventFileOffered {
			out = append(out, *r.Event.File)
		}
	}
	return out
}

func sendText(t *testing.T, env *conformance.Env, sessionID, text string) {
	t.Helper()
	c := env.Dial(t)
	acks, err := c.Prompt(proto.Prompt{CommandID: "c-" + text, SessionID: sessionID, Content: proto.TextContent(text)})
	if err != nil {
		t.Fatal(err)
	}
	for range acks {
	}
}

// L'agent ne peut offrir qu'un fichier ordinaire de son répertoire de
// travail, liens résolus : rien d'autre n'est transmis, et l'agent apprend
// le motif du refus (F15-03, F15-15).
func TestOfferOutsideWorkdirRefused(t *testing.T) {
	env := conformance.NewEnv(t)
	cwd := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	os.WriteFile(secret, []byte("secret"), 0o600)
	os.Symlink(secret, filepath.Join(cwd, "lien.txt"))
	os.Mkdir(filepath.Join(cwd, "rep"), 0o700)
	os.WriteFile(filepath.Join(cwd, "gros.bin"), make([]byte, 2048), 0o600)
	a := <-serve(t, env, Config{Cwd: cwd, MaxOffer: 1024})

	for i, arg := range []string{secret, "../" + filepath.Base(outside) + "/secret.txt", "lien.txt", "rep", "gros.bin"} {
		sendText(t, env, a.SessionID, "offer "+arg)
		recs := waitTurnEnd(t, env, a.SessionID, i+1)
		outs := toolOutputs(recs)
		if len(outs) != i+1 || outs[i].Status != proto.ToolFailed {
			t.Fatalf("offre de %s : %+v", arg, outs)
		}
	}
	outs := toolOutputs(journal(t, env, a.SessionID))
	for i, want := range []string{proto.CodePathRefused, proto.CodePathRefused, proto.CodePathRefused, proto.CodeNotRegularFile, proto.CodeFileTooLarge} {
		if !strings.Contains(outs[i].Output, want) {
			t.Errorf("offre %d : motif %q, attendu %s", i, outs[i].Output, want)
		}
	}
	if got := offered(journal(t, env, a.SessionID)); len(got) != 0 {
		t.Fatalf("fichiers offerts malgré les refus : %+v", got)
	}
	if n := len(env.Files.List(a.SessionID)); n != 0 {
		t.Fatalf("%d fichiers copiés par le démon", n)
	}
}

// Une session qui ne déclare pas file_offer ne peut rien offrir : le démon
// refuse, avec le motif, même si l'adaptateur essaie.
func TestOfferWithoutCapabilityRefused(t *testing.T) {
	env := conformance.NewEnv(t)
	cwd := t.TempDir()
	os.WriteFile(filepath.Join(cwd, "a.txt"), []byte("a"), 0o600)
	a := <-serve(t, env, Config{Cwd: cwd, Capabilities: []string{proto.CapStreaming}})
	sendText(t, env, a.SessionID, "offer a.txt")
	outs := toolOutputs(waitTurnEnd(t, env, a.SessionID, 1))
	if len(outs) != 1 || outs[0].Status != proto.ToolFailed || !strings.Contains(outs[0].Output, proto.CodeCapabilityMissing) {
		t.Fatalf("offre sans capacité : %+v", outs)
	}
	if got := offered(journal(t, env, a.SessionID)); len(got) != 0 {
		t.Fatalf("fichier offert sans capacité : %+v", got)
	}
}

// Un fichier offert dans un tour apparaît dans ce tour, et le démon refuse
// un fichier plus gros que sa limite même si l'adaptateur l'accepte.
func TestOfferInTurnAndDaemonLimit(t *testing.T) {
	env := conformance.NewEnv(t)
	cwd := t.TempDir()
	os.WriteFile(filepath.Join(cwd, "petit.txt"), []byte("petit"), 0o600)
	os.WriteFile(filepath.Join(cwd, "gros.bin"), make([]byte, conformance.MaxFileSize+1), 0o600)
	a := <-serve(t, env, Config{Cwd: cwd})
	sendText(t, env, a.SessionID, "offer petit.txt")
	recs := waitTurnEnd(t, env, a.SessionID, 1)
	var turn string
	for _, r := range recs {
		if r.Event.Kind == proto.EventTurnStarted {
			turn = r.Event.TurnID
		}
		if r.Event.Kind == proto.EventFileOffered && r.Event.TurnID != turn {
			t.Errorf("fichier offert hors de son tour : %q, tour %q", r.Event.TurnID, turn)
		}
	}
	if got := offered(recs); len(got) != 1 || got[0].Name != "petit.txt" {
		t.Fatalf("offre : %+v", got)
	}
	sendText(t, env, a.SessionID, "offer gros.bin")
	outs := toolOutputs(waitTurnEnd(t, env, a.SessionID, 2))
	if len(outs) != 2 || !strings.Contains(outs[1].Output, proto.CodeFileTooLarge) {
		t.Fatalf("limite du démon : %+v", outs)
	}
}
