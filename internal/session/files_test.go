package session

import (
	"sync"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

// fakeFiles rend une pièce jointe connue, refuse les autres.
type fakeFiles map[string]proto.FileInfo

func (f fakeFiles) Attachment(sessionID, id string) (proto.FileInfo, error) {
	info, ok := f[id]
	if !ok || info.SessionID != sessionID {
		return proto.FileInfo{}, &Error{Code: proto.CodeUnknownFile, Message: "fichier inconnu : " + id}
	}
	info.Path = "/state/files/" + id
	return info, nil
}

func fileHello(agentSession string, caps ...string) proto.Hello {
	h := hello(agentSession)
	h.Capabilities = append(h.Capabilities, caps...)
	return h
}

func filePrompt(cmd, sessionID, fileID string, text string) proto.Prompt {
	content := []proto.Content{{Type: proto.ContentFile, File: &proto.FileInfo{ID: fileID}}}
	if text != "" {
		content = append([]proto.Content{{Type: proto.ContentText, Text: text}}, content...)
	}
	return proto.Prompt{CommandID: cmd, SessionID: sessionID, Content: content}
}

func TestPromptWithAttachment(t *testing.T) {
	files := fakeFiles{}
	r := newRegistry(t, Options{Files: files})
	a := &fakeAdapter{}
	s, _, _ := r.Open(fileHello("x", proto.CapFileUpload), a)
	files["f-1"] = proto.FileInfo{ID: "f-1", Name: "a.txt", Size: 3, SHA256: "abc", State: proto.FileVerified, SessionID: s.ID}

	// Un fichier seul est une instruction (F08-08).
	l := collect()
	r.Submit(filePrompt("c1", s.ID, "f-1", ""), proto.Origin{Kind: proto.OriginClient}, l.notify)
	if got := l.statuses(); !equal(got, []string{"received"}) {
		t.Fatalf("accusés %v : %+v", got, l.last())
	}
	ps := a.prompts()
	if len(ps) != 1 {
		t.Fatalf("%d instructions transmises", len(ps))
	}
	f := ps[0].Content[0].File
	if f == nil || f.Name != "a.txt" || f.Path != "/state/files/f-1" || f.SHA256 != "abc" {
		t.Fatalf("pièce jointe transmise : %+v", f)
	}

	// Un fichier inconnu, ou d'une autre session, est rejeté.
	l = collect()
	r.Submit(filePrompt("c2", s.ID, "f-2", "regarde"), proto.Origin{}, l.notify)
	if last := l.last(); last.Status != proto.AckRejected || last.Code != proto.CodeUnknownFile {
		t.Fatalf("pièce jointe inconnue : %+v", last)
	}
	l = collect()
	r.Submit(proto.Prompt{CommandID: "c3", SessionID: s.ID, Content: []proto.Content{{Type: proto.ContentFile}}}, proto.Origin{}, l.notify)
	if last := l.last(); last.Code != proto.CodeBadRequest {
		t.Fatalf("pièce jointe vide : %+v", last)
	}
	if n := len(a.prompts()); n != 1 {
		t.Fatalf("%d instructions transmises après les rejets", n)
	}
}

// Une session qui ne déclare pas file_upload ne reçoit aucun fichier.
func TestAttachmentNeedsCapability(t *testing.T) {
	files := fakeFiles{}
	r := newRegistry(t, Options{Files: files})
	a := &fakeAdapter{}
	s, _, _ := r.Open(hello("x"), a)
	files["f-1"] = proto.FileInfo{ID: "f-1", SessionID: s.ID}
	l := collect()
	r.Submit(filePrompt("c1", s.ID, "f-1", "x"), proto.Origin{}, l.notify)
	if last := l.last(); last.Code != proto.CodeCapabilityMissing {
		t.Fatalf("accusé %+v", last)
	}
	if err := r.CheckUpload(s.ID, proto.DirectionToAgent); codeOf(err, "") != proto.CodeCapabilityMissing {
		t.Fatalf("envoi vers l'agent : %v", err)
	}
	// La machine peut offrir un fichier aux clients de toute session vivante.
	if err := r.CheckUpload(s.ID, proto.DirectionToClient); err != nil {
		t.Fatalf("offre de la machine : %v", err)
	}
	if err := r.CheckOffer(s.ID, a); codeOf(err, "") != proto.CodeCapabilityMissing {
		t.Fatalf("offre de l'agent : %v", err)
	}
	r.End(s.ID, a, proto.EndClosed)
	if err := r.CheckUpload(s.ID, proto.DirectionToClient); codeOf(err, "") != proto.CodeSessionEnded {
		t.Fatalf("session terminée : %v", err)
	}
	// Sans stockage de fichiers, aucune pièce jointe.
	r2 := newRegistry(t, Options{})
	s2, _, _ := r2.Open(fileHello("y", proto.CapFileUpload), &fakeAdapter{})
	l = collect()
	r2.Submit(filePrompt("c1", s2.ID, "f-1", "x"), proto.Origin{}, l.notify)
	if last := l.last(); last.Code != proto.CodeCapabilityMissing {
		t.Fatalf("sans stockage : %+v", last)
	}
}

// Un fichier offert est journalisé dans le tour en cours, avec sa clé ; un
// adaptateur ne peut pas l'émettre lui-même.
func TestPublishFile(t *testing.T) {
	r := newRegistry(t, Options{})
	a := &fakeAdapter{}
	s, _, _ := r.Open(fileHello("x", proto.CapFileOffer), a)
	must(t, r.CheckOffer(s.ID, a))
	if err := r.CheckOffer(s.ID, &fakeAdapter{}); codeOf(err, "") != proto.CodeSessionUnavailable {
		t.Fatalf("offre d'un autre adaptateur : %v", err)
	}
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventTurnStarted, TurnID: "t1"}))
	must(t, r.PublishFile(s.ID, proto.FileInfo{ID: "f-9", Name: "r.md", Path: "/secret/path"}, proto.Origin{Kind: proto.OriginAgent}))
	if err := r.Publish(s.ID, a, proto.Event{Kind: proto.EventFileOffered}); codeOf(err, "") != proto.CodeBadRequest {
		t.Fatalf("file_offered émis par l'adaptateur : %v", err)
	}
	sub, err := r.Subscribe(s.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	recs := backlog(t, sub)
	last := recs[len(recs)-1].Event
	if last.Kind != proto.EventFileOffered || last.TurnID != "t1" || last.Key != "f-9" || last.File.Path != "" || last.Origin.Kind != proto.OriginAgent {
		t.Fatalf("événement %+v %+v", last, last.File)
	}
}

// holdingFiles compte les pièces jointes tenues.
type holdingFiles struct {
	fakeFiles
	mu   sync.Mutex
	held map[string]int
}

func (f *holdingFiles) Hold(id string) func() {
	f.mu.Lock()
	f.held[id]++
	f.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			f.held[id]--
			f.mu.Unlock()
		})
	}
}

func (f *holdingFiles) count(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.held[id]
}

// Une pièce jointe reste tenue de l'acceptation de l'instruction à
// l'accusé de l'adaptateur : elle ne peut pas expirer avant d'avoir été
// copiée. Un rejet la rend tout de suite.
func TestAttachmentHeldUntilAck(t *testing.T) {
	files := &holdingFiles{fakeFiles: fakeFiles{}, held: map[string]int{}}
	r := newRegistry(t, Options{Files: files})
	a := &fakeAdapter{}
	s, _, _ := r.Open(fileHello("x", proto.CapFileUpload), a)
	files.fakeFiles["f-1"] = proto.FileInfo{ID: "f-1", State: proto.FileVerified, SessionID: s.ID}

	r.Submit(filePrompt("c1", s.ID, "f-1", ""), proto.Origin{}, collect().notify)
	if n := files.count("f-1"); n != 1 {
		t.Fatalf("pièce jointe tenue %d fois après l'acceptation", n)
	}
	// La même commande renvoyée ne la tient pas une seconde fois.
	r.Submit(filePrompt("c1", s.ID, "f-1", ""), proto.Origin{}, collect().notify)
	if n := files.count("f-1"); n != 1 {
		t.Fatalf("pièce jointe tenue %d fois après un renvoi", n)
	}
	must(t, r.Ack(s.ID, a, proto.CommandAck{CommandID: "c1", Status: proto.AckAccepted}))
	if n := files.count("f-1"); n != 0 {
		t.Fatalf("pièce jointe tenue %d fois après l'accusé", n)
	}
	// Rejet par la session (réorientation sans la capacité) : rendue.
	p := filePrompt("c2", s.ID, "f-1", "")
	p.Delivery = proto.DeliverySteer
	r.Submit(p, proto.Origin{}, collect().notify)
	if n := files.count("f-1"); n != 0 {
		t.Fatalf("pièce jointe tenue %d fois après un rejet", n)
	}
	// Fin de la session : les commandes en attente rendent les leurs.
	r.Submit(filePrompt("c3", s.ID, "f-1", ""), proto.Origin{}, collect().notify)
	r.End(s.ID, a, proto.EndClosed)
	if n := files.count("f-1"); n != 0 {
		t.Fatalf("pièce jointe tenue %d fois après la fin de la session", n)
	}
}
