package mobile

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// Fichiers par la façade, de bout en bout contre un démon dans le
// processus : envoi joint à une instruction ou seul, fichier offert
// récupéré avec son empreinte, états persistants, coupure et reprise,
// annulation, empreinte fausse.

type transferRecorder struct {
	mu     sync.Mutex
	last   map[string]transferView
	states map[string][]string
}

func newTransferRecorder() *transferRecorder {
	return &transferRecorder{last: map[string]transferView{}, states: map[string][]string{}}
}

func (r *transferRecorder) OnTransfer(js string) {
	var v transferView
	_ = decodeInto(js, &v)
	r.mu.Lock()
	r.last[v.ID] = v
	if st := r.states[v.ID]; len(st) == 0 || st[len(st)-1] != v.State {
		r.states[v.ID] = append(st, v.State)
	}
	r.mu.Unlock()
}

func (r *transferRecorder) get(id string) (transferView, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last[id], slices.Clone(r.states[id])
}

// wait attend qu'un transfert remplisse cond.
func (r *transferRecorder) wait(t *testing.T, what string, cond func(map[string]transferView) bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		r.mu.Lock()
		ok := cond(r.last)
		r.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			r.mu.Lock()
			t.Fatalf("attente trop longue : %s (%+v)", what, r.states)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r *transferRecorder) waitState(t *testing.T, id string, states ...string) transferView {
	t.Helper()
	r.wait(t, id+" en "+strings.Join(states, "|"), func(m map[string]transferView) bool {
		return slices.Contains(states, m[id].State)
	})
	v, _ := r.get(id)
	return v
}

func decodeInto(js string, v any) error {
	return jsonUnmarshal([]byte(js), v)
}

func shaOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func randomFile(t *testing.T, dir, name string, n int) (string, []byte) {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p, b
}

func waitCommand(t *testing.T, rec *recorder, id string, states ...string) commandView {
	t.Helper()
	rec.wait(t, "commande "+id+" en "+strings.Join(states, "|"), func() bool {
		return slices.Contains(states, rec.commands[id].State)
	})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.commands[id]
}

// Un fichier part vers l'agent joint à une instruction, un autre seul ;
// l'agent en offre un que le téléphone récupère, empreinte vérifiée. Les
// transferts et leurs états survivent à la fermeture du cœur.
func TestFilesEndToEnd(t *testing.T) {
	d := newDaemon(t)
	rec, tr := newRecorder(), newTransferRecorder()
	dir := t.TempDir()
	c := openCore(t, dir, rec)
	c.SetTransferListener(tr)
	m := pair(t, c, d)
	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	local := t.TempDir()
	note, content := randomFile(t, local, "note.bin", 300<<10)

	js, err := c.SendFile(m.ID, d.session, note, "", "")
	if err != nil {
		t.Fatal(err)
	}
	up := decode[transferView](t, js)
	if up.State != TransferQueued || up.Direction != DirectionToAgent || up.Name != "note.bin" || up.Size != int64(len(content)) || up.SHA256 != shaOf(content) {
		t.Fatalf("envoi créé : %s", js)
	}
	js, err = c.SendInstructionWithFiles(m.ID, d.session, "cmd-file", "voici le fichier", "", "", `["`+up.ID+`"]`)
	if err != nil {
		t.Fatal(err)
	}
	if cmd := decode[commandView](t, js); cmd.State != CommandQueued || !slices.Equal(cmd.Attachments, []string{up.ID}) {
		t.Fatalf("instruction : %s", js)
	}
	done := tr.waitState(t, up.ID, TransferVerified, TransferFailed)
	if done.State != TransferVerified || done.FileID == "" || done.Transferred != up.Size || done.CommandID != "cmd-file" {
		t.Fatalf("envoi : %+v", done)
	}
	waitCommand(t, rec, "cmd-file", CommandAccepted)
	inbox := filepath.Join(d.cwd, ".teskatl", "inbox", "note.bin")
	if b, err := os.ReadFile(inbox); err != nil || !bytes.Equal(b, content) {
		t.Fatalf("fichier déposé pour l'agent : %v", err)
	}
	// Un transfert joint ne peut ni être retiré ni joint ailleurs tant que
	// l'instruction n'est pas partie ; après, il peut.
	if _, err := c.SendInstructionWithFiles(m.ID, d.session, "cmd-dup", "", "", "", `["`+up.ID+`"]`); CodeOf(errText(err)) != CodeTransferInUse {
		t.Fatalf("transfert joint deux fois : %v", err)
	}

	// Un fichier seul : une instruction sans texte.
	solo, soloContent := randomFile(t, local, "seul.txt", 10)
	js, _ = c.SendFile(m.ID, d.session, solo, "renomme.txt", "text/plain")
	soloT := decode[transferView](t, js)
	if _, err := c.SendInstructionWithFiles(m.ID, d.session, "cmd-solo", "", "", "", `["`+soloT.ID+`"]`); err != nil {
		t.Fatal(err)
	}
	waitCommand(t, rec, "cmd-solo", CommandAccepted)
	if b, err := os.ReadFile(filepath.Join(d.cwd, ".teskatl", "inbox", "renomme.txt")); err != nil || !bytes.Equal(b, soloContent) {
		t.Fatalf("fichier seul : %v", err)
	}
	if _, err := c.SendInstructionWithFiles(m.ID, d.session, "cmd-vide", " ", "", "", "[]"); CodeOf(errText(err)) != CodeBadRequest {
		t.Fatalf("instruction vide : %v", err)
	}

	// L'agent offre un fichier : il devient un transfert offered.
	_, outContent := randomFile(t, d.cwd, "rapport.bin", 200<<10)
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
	if offered.State != TransferOffered || offered.FileID == "" || offered.SHA256 != shaOf(outContent) {
		t.Fatalf("offre : %+v", offered)
	}
	dest := t.TempDir()
	if _, err := c.DownloadFile(m.ID, offered.ID, filepath.Join(dest, "absent", "x")); CodeOf(errText(err)) != CodeDestinationRefused {
		t.Fatalf("destination impossible : %v", err)
	}
	if _, err := c.DownloadFile(m.ID, offered.ID, dest); err != nil {
		t.Fatal(err)
	}
	got := tr.waitState(t, offered.ID, TransferVerified, TransferFailed)
	if got.State != TransferVerified || got.LocalPath != filepath.Join(dest, "rapport.bin") {
		t.Fatalf("récupération : %+v", got)
	}
	if b, err := os.ReadFile(got.LocalPath); err != nil || shaOf(b) != offered.SHA256 {
		t.Fatalf("fichier récupéré : %v", err)
	}
	// Une seconde récupération vers le même répertoire n'écrase rien.
	if _, err := c.DownloadFile(m.ID, offered.ID, dest); err != nil {
		t.Fatal(err)
	}
	tr.wait(t, "seconde récupération", func(all map[string]transferView) bool {
		return all[offered.ID].LocalPath == filepath.Join(dest, "rapport (1).bin")
	})
	var u storageView
	js, _ = c.StorageUsage()
	if u = decode[storageView](t, js); u.FilesBytes < int64(len(outContent)) {
		t.Fatalf("place des fichiers : %+v", u)
	}

	// Les transferts et leurs états survivent à la fermeture.
	c.Close()
	c2 := openCore(t, dir, nil)
	js, err = c2.Transfers(m.ID, d.session)
	if err != nil {
		t.Fatal(err)
	}
	list := decode[[]transferView](t, js)
	if len(list) != 3 {
		t.Fatalf("transferts gardés : %s", js)
	}
	for _, v := range list {
		if v.State != TransferVerified {
			t.Fatalf("état gardé : %+v", v)
		}
	}
	if err := c2.RemoveTransfer(offered.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "rapport (1).bin")); !os.IsNotExist(err) {
		t.Fatal("fichier récupéré non effacé")
	}
	// Le fichier reçu effacé garde sa trace ; un second retrait l'ôte.
	if js, err := c2.Transfer(offered.ID); err != nil || decode[transferView](t, js).State != TransferDeletedLocally {
		t.Fatalf("trace du fichier effacé : %s %v", js, err)
	}
	if err := c2.RemoveTransfer(offered.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c2.Transfer(offered.ID); CodeOf(errText(err)) != CodeUnknownTransfer {
		t.Fatalf("transfert retiré : %v", err)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Une coupure du lien suspend un envoi et une récupération, qui reprennent
// seuls où ils en étaient. Une annulation fait échouer l'instruction qui
// attendait la pièce jointe ; ResumeTransfer relance. Une empreinte
// fausse ne laisse aucun fichier.
func TestFilesCutResumeCancel(t *testing.T) {
	const size = 48 << 20
	d := newDaemonWith(t, 64<<20)
	rec, tr := newRecorder(), newTransferRecorder()
	c := openCore(t, t.TempDir(), rec)
	c.SetTransferListener(tr)
	m := pair(t, c, d)
	if err := c.Follow(m.ID, d.session); err != nil {
		t.Fatal(err)
	}
	local := t.TempDir()

	// Coupure pendant un envoi.
	big, _ := randomFile(t, local, "gros.bin", size)
	js, err := c.SendFile(m.ID, d.session, big, "", "")
	if err != nil {
		t.Fatal(err)
	}
	up := decode[transferView](t, js)
	tr.waitState(t, up.ID, TransferInProgress)
	c.SetNetworkAvailable(false)
	c.SetNetworkAvailable(true)
	v := tr.waitState(t, up.ID, TransferVerified, TransferFailed)
	if _, states := tr.get(up.ID); v.State != TransferVerified || !slices.Contains(states, TransferSuspended) {
		t.Fatalf("envoi après coupure : %+v, états %v", v, states)
	}

	// Coupure pendant une récupération.
	_, outContent := randomFile(t, d.cwd, "sortie.bin", size)
	if _, err := c.SendInstruction(m.ID, d.session, "cmd-offer", "offer sortie.bin", "", ""); err != nil {
		t.Fatal(err)
	}
	var offered transferView
	tr.wait(t, "fichier offert", func(all map[string]transferView) bool {
		for _, x := range all {
			if x.Name == "sortie.bin" {
				offered = x
				return true
			}
		}
		return false
	})
	dest := t.TempDir()
	if _, err := c.DownloadFile(m.ID, offered.ID, filepath.Join(dest, "copie.bin")); err != nil {
		t.Fatal(err)
	}
	tr.waitState(t, offered.ID, TransferInProgress)
	c.SetNetworkAvailable(false)
	c.SetNetworkAvailable(true)
	v = tr.waitState(t, offered.ID, TransferVerified, TransferFailed)
	if _, states := tr.get(offered.ID); v.State != TransferVerified || !slices.Contains(states, TransferSuspended) {
		t.Fatalf("récupération après coupure : %+v, états %v", v, states)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "copie.bin")); shaOf(b) != shaOf(outContent) {
		t.Fatal("contenu récupéré différent")
	}

	// Annulation d'un envoi joint à une instruction.
	other, _ := randomFile(t, local, "autre.bin", size)
	js, _ = c.SendFile(m.ID, d.session, other, "", "")
	att := decode[transferView](t, js)
	if _, err := c.SendInstructionWithFiles(m.ID, d.session, "cmd-att", "avec pièce jointe", "", "", `["`+att.ID+`"]`); err != nil {
		t.Fatal(err)
	}
	if err := c.CancelTransfer(att.ID); err != nil {
		t.Fatal(err)
	}
	if v := tr.waitState(t, att.ID, TransferCancelled, TransferVerified); v.State != TransferCancelled {
		t.Skipf("envoi terminé avant l'annulation : %+v", v)
	}
	cmd := waitCommand(t, rec, "cmd-att", CommandFailed)
	if cmd.Failure == nil || cmd.Failure.Code != CodeAttachmentFailed || cmd.Undeliverable {
		t.Fatalf("instruction à la pièce jointe annulée : %+v", cmd)
	}
	if err := c.CancelTransfer(att.ID); CodeOf(errText(err)) != CodeBadRequest {
		t.Fatalf("seconde annulation : %v", err)
	}
	if _, err := c.ResumeTransfer(att.ID); err != nil {
		t.Fatal(err)
	}
	tr.waitState(t, att.ID, TransferVerified)
	// La commande échouée se relance avec sa pièce jointe, vérifiée.
	js, err = c.RetryCommand("cmd-att", "cmd-att-2")
	if err != nil {
		t.Fatal(err)
	}
	waitCommand(t, rec, "cmd-att-2", CommandAccepted)

	// Empreinte fausse à la récupération : le contenu gardé par la machine
	// est altéré.
	_, small := randomFile(t, d.cwd, "petit.bin", 1000)
	if _, err := c.SendInstruction(m.ID, d.session, "cmd-offer-2", "offer petit.bin", "", ""); err != nil {
		t.Fatal(err)
	}
	var petit transferView
	tr.wait(t, "second fichier offert", func(all map[string]transferView) bool {
		for _, x := range all {
			if x.Name == "petit.bin" {
				petit = x
				return true
			}
		}
		return false
	})
	altered := append([]byte(nil), small...)
	altered[0] ^= 0xff
	if err := os.WriteFile(filepath.Join(d.env.Files.Dir(), petit.FileID), altered, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DownloadFile(m.ID, petit.ID, dest); err != nil {
		t.Fatal(err)
	}
	v = tr.waitState(t, petit.ID, TransferFailed, TransferVerified)
	if v.State != TransferFailed || v.Failure == nil || v.Failure.Code != proto.CodeChecksumMismatch || v.LocalPath != "" {
		t.Fatalf("empreinte fausse : %+v", v)
	}
	if _, err := os.Stat(filepath.Join(dest, "petit.bin")); !os.IsNotExist(err) {
		t.Fatal("fichier faux mis en place")
	}
}

var jsonUnmarshal = json.Unmarshal

// Une relance qui échoue (pièce jointe annulée) ne perd pas la commande
// d'origine : elle reste, avec son texte, relançable plus tard.
func TestRetryFailureKeepsCommand(t *testing.T) {
	d := newDaemonWith(t, 64<<20)
	rec, tr := newRecorder(), newTransferRecorder()
	c := openCore(t, t.TempDir(), rec)
	c.SetTransferListener(tr)
	m := pair(t, c, d)
	big, _ := randomFile(t, t.TempDir(), "gros.bin", 48<<20)
	js, err := c.SendFile(m.ID, d.session, big, "", "")
	if err != nil {
		t.Fatal(err)
	}
	att := decode[transferView](t, js)
	if _, err := c.SendInstructionWithFiles(m.ID, d.session, "cmd-a", "texte précieux", "", "", `["`+att.ID+`"]`); err != nil {
		t.Fatal(err)
	}
	if err := c.CancelTransfer(att.ID); err != nil {
		t.Fatal(err)
	}
	if v := tr.waitState(t, att.ID, TransferCancelled, TransferVerified); v.State != TransferCancelled {
		t.Skipf("envoi terminé avant l'annulation : %+v", v)
	}
	waitCommand(t, rec, "cmd-a", CommandFailed)
	if _, err := c.RetryCommand("cmd-a", "cmd-b"); CodeOf(errText(err)) != CodeAttachmentFailed {
		t.Fatalf("relance avec une pièce jointe annulée : %v", err)
	}
	js, err = c.Commands(m.ID, d.session)
	if err != nil {
		t.Fatal(err)
	}
	list := decode[[]commandView](t, js)
	if len(list) != 1 || list[0].ID != "cmd-a" || list[0].Text != "texte précieux" {
		t.Fatalf("commande perdue après une relance en échec : %s", js)
	}
	// Une fois la pièce jointe relancée, la relance réussit et remplace la
	// commande.
	if _, err := c.ResumeTransfer(att.ID); err != nil {
		t.Fatal(err)
	}
	tr.waitState(t, att.ID, TransferVerified)
	if _, err := c.RetryCommand("cmd-a", "cmd-b"); err != nil {
		t.Fatal(err)
	}
	waitCommand(t, rec, "cmd-b", CommandAccepted)
	js, _ = c.Commands(m.ID, d.session)
	if list := decode[[]commandView](t, js); len(list) != 1 || list[0].ID != "cmd-b" {
		t.Fatalf("commandes après la relance : %s", js)
	}
}
