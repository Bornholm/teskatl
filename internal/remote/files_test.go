package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/remote/client"
	"github.com/bornholm/teskatl/internal/testadapter"
	"github.com/bornholm/teskatl/proto"
)

// Fichiers par l'accès distant : flux /teskatl/file/1, mêmes limites que
// le socket local.

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// fileFixture : une machine dont la session a un vrai répertoire de
// travail, et un appareil appairé.
func fileFixture(t *testing.T, ff fixtureFiles) (*fixture, *client.Client) {
	t.Helper()
	if ff.cwd == "" {
		ff.cwd = t.TempDir()
	}
	f := newFixtureWith(t, Options{}, ff)
	c := newClient(t, "Pixel", client.Options{})
	f.pairClient(t, c)
	return f, c
}

// remoteCode rend le code d'une erreur du démon.
func remoteCode(err error) string {
	var re *clientapi.RemoteError
	if errors.As(err, &re) {
		return re.Code
	}
	var fe *files.Error
	if errors.As(err, &fe) {
		return fe.Code
	}
	return ""
}

// Un fichier monte vers l'agent par le flux de fichiers, puis l'agent en
// offre un que l'appareil récupère, empreinte vérifiée. Le flux de session
// refuse les requêtes de fichiers.
func TestRemoteFileBothWays(t *testing.T) {
	f, c := fileFixture(t, fixtureFiles{})
	conn := dial(t, c, "poste")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sub, err := conn.Subscribe(ctx, f.session, 0)
	if err != nil {
		t.Fatal(err)
	}

	content := []byte("secret-" + hex.EncodeToString(randomBytes(t, 8)) + "\n")
	var steps []int64
	info, err := conn.Upload(ctx, f.session, bytes.NewReader(content), proto.FileInfo{
		Name: "note.txt", Size: int64(len(content)), SHA256: sum(content), Direction: proto.DirectionToAgent,
	}, func(i proto.FileInfo) { steps = append(steps, i.Received) })
	if err != nil {
		t.Fatal(err)
	}
	if info.State != proto.FileVerified || info.SHA256 != sum(content) || len(steps) < 2 || steps[len(steps)-1] != int64(len(content)) {
		t.Fatalf("envoi : %+v, progression %v", info, steps)
	}
	ch, err := conn.Prompt(proto.Prompt{CommandID: "c-file", SessionID: f.session, Content: []proto.Content{
		{Type: proto.ContentText, Text: "read"}, {Type: proto.ContentFile, File: &proto.FileInfo{ID: info.ID}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if a := final(t, ch); a.Status != proto.AckAccepted {
		t.Fatalf("accusé : %+v", a)
	}

	out := []byte("rapport distant " + hex.EncodeToString(randomBytes(t, 8)) + "\n")
	if err := os.WriteFile(filepath.Join(f.cwd, "out.txt"), out, 0o644); err != nil {
		t.Fatal(err)
	}
	ch, err = conn.Prompt(proto.Prompt{CommandID: "c-offer", SessionID: f.session, Content: proto.TextContent("offer out.txt")})
	if err != nil {
		t.Fatal(err)
	}
	final(t, ch)
	var received, offered *proto.FileInfo
	var reply strings.Builder
	timeout := time.After(15 * time.Second)
	for received == nil || offered == nil {
		select {
		case rec := <-sub.Records():
			ev := rec.Event
			switch {
			case ev.Kind == proto.EventFileReceived && ev.File != nil:
				received = ev.File
			case ev.Kind == proto.EventFileOffered && ev.File != nil:
				offered = ev.File
			case ev.Kind == proto.EventMessageEnded && ev.Role == proto.RoleAgent:
				for _, ct := range ev.Content {
					reply.WriteString(ct.Text)
				}
			}
		case <-timeout:
			t.Fatalf("fichiers attendus : reçu %v, offert %v", received, offered)
		}
	}
	if received.ID != info.ID || !strings.Contains(reply.String(), strings.TrimSpace(string(content))) {
		t.Fatalf("fichier reçu par l'agent : %+v, réponse %q", received, reply.String())
	}
	part := filepath.Join(t.TempDir(), "out.part")
	var last int64
	if err := conn.Download(ctx, *offered, part, func(n int64) { last = n }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(part)
	if !bytes.Equal(got, out) || sum(got) != offered.SHA256 || last != int64(len(out)) {
		t.Fatalf("fichier récupéré : %q (empreinte %s, annoncée %s)", got, sum(got), offered.SHA256)
	}
	list, err := conn.FileList(ctx, f.session)
	if err != nil || len(list) != 2 {
		t.Fatalf("liste : %+v %v", list, err)
	}

	// Sur le flux de session, les fichiers sont refusés.
	_, err = conn.Client.Files(ctx, f.session)
	if remoteCode(err) != proto.CodeBadRequest || !strings.Contains(err.Error(), proto.ProtocolFile) {
		t.Fatalf("liste sur le flux de session : %v", err)
	}
}

// Empreinte fausse, taille dépassée et quota valent pour un appareil comme
// pour un client local.
func TestRemoteFileRefusals(t *testing.T) {
	f, c := fileFixture(t, fixtureFiles{maxSize: 64 << 10, quota: 100 << 10})
	conn := dial(t, c, "poste")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	content := randomBytes(t, 40<<10)
	bad := sum([]byte("autre chose"))
	_, err := conn.Upload(ctx, f.session, bytes.NewReader(content), proto.FileInfo{
		Name: "faux.bin", Size: int64(len(content)), SHA256: bad, Direction: proto.DirectionToAgent,
	}, nil)
	if remoteCode(err) != proto.CodeChecksumMismatch {
		t.Fatalf("empreinte fausse : %v", err)
	}

	big := randomBytes(t, 65<<10)
	_, err = conn.Upload(ctx, f.session, bytes.NewReader(big), proto.FileInfo{
		Name: "gros.bin", Size: int64(len(big)), SHA256: sum(big), Direction: proto.DirectionToAgent,
	}, nil)
	if remoteCode(err) != proto.CodeFileTooLarge {
		t.Fatalf("taille dépassée : %v", err)
	}

	// Deux fichiers de 40 Kio tiennent dans le quota de 100 Kio, pas trois
	// (le fichier faux a été effacé).
	for i := range 3 {
		b := randomBytes(t, 40<<10)
		_, err := conn.Upload(ctx, f.session, bytes.NewReader(b), proto.FileInfo{
			Name: "q.bin", Size: int64(len(b)), SHA256: sum(b), Direction: proto.DirectionToAgent,
		}, nil)
		if i < 2 && err != nil {
			t.Fatalf("fichier %d : %v", i, err)
		}
		if i == 2 && remoteCode(err) != proto.CodeQuotaExceeded {
			t.Fatalf("quota : %v", err)
		}
	}

	// Lecture d'un fichier inconnu.
	if err := files.Fetch(ctx, mustFiles(t, conn), proto.FileInfo{ID: "f-inconnu", SessionID: f.session, Size: 1}, &bytes.Buffer{}, 0); remoteCode(err) != proto.CodeUnknownFile {
		t.Fatalf("fichier inconnu : %v", err)
	}
}

func mustFiles(t *testing.T, conn *client.Conn) *clientapi.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	fc, err := conn.Files(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return fc
}

// cutReader coupe le lien une fois, après after octets lus.
type cutReader struct {
	r     *bytes.Reader
	after int64
	cut   func()
	once  sync.Once
}

func (c *cutReader) ReadAt(p []byte, off int64) (int, error) {
	if off >= c.after {
		c.once.Do(c.cut)
	}
	return c.r.ReadAt(p, off)
}

// Envoi et récupération reprennent après une coupure du lien, à l'octet
// où ils en étaient : rien n'est renvoyé depuis le début.
func TestRemoteFileResumeAfterCut(t *testing.T) {
	f, c := fileFixture(t, fixtureFiles{maxSize: 8 << 20})
	l, err := c.Link("poste", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := l.WaitState(ctx, client.LinkDirect); err != nil {
		t.Fatal(err)
	}

	content := randomBytes(t, 3<<20)
	var suspended atomic.Int32
	var mu sync.Mutex
	var received []int64
	r := &cutReader{r: bytes.NewReader(content), after: 1 << 20, cut: l.Drop}
	info, err := l.Upload(ctx, f.session, r, proto.FileInfo{
		Name: "gros.bin", Size: int64(len(content)), SHA256: sum(content), Direction: proto.DirectionToClient,
	}, client.TransferHooks{
		Progress: func(i proto.FileInfo) {
			mu.Lock()
			received = append(received, i.Received)
			mu.Unlock()
		},
		Suspended: func(error) { suspended.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.State != proto.FileVerified || suspended.Load() != 1 {
		t.Fatalf("envoi : %+v, coupures %d", info, suspended.Load())
	}
	// Après la coupure, l'annonce de reprise rend un point de reprise non
	// nul : la suite part de là.
	resumedAt := int64(-1)
	for i := 1; i < len(received); i++ {
		if received[i] < received[i-1] {
			t.Fatalf("progression en arrière : %v", received)
		}
		if received[i] == received[i-1] && received[i] > 0 {
			resumedAt = received[i]
		}
	}
	if resumedAt < 1<<20-files.ChunkSize {
		t.Fatalf("pas de reprise au point de coupure : %v", received)
	}

	// Récupération du même fichier, coupée en route.
	part := filepath.Join(t.TempDir(), "gros.part")
	cut := sync.Once{}
	suspended.Store(0)
	err = l.Download(ctx, info, part, client.TransferHooks{
		Progress: func(i proto.FileInfo) {
			if i.Received >= 1<<20 {
				cut.Do(l.Drop)
			}
		},
		Suspended: func(error) { suspended.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(part)
	if !bytes.Equal(got, content) || suspended.Load() != 1 {
		t.Fatalf("récupération : %d octets, coupures %d", len(got), suspended.Load())
	}

	// Un partiel faux (empreinte fausse au bout) est effacé et signalé.
	if err := os.WriteFile(part, bytes.Repeat([]byte{0}, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	err = l.Download(ctx, info, part, client.TransferHooks{})
	if remoteCode(err) != proto.CodeChecksumMismatch {
		t.Fatalf("partiel faux : %v", err)
	}
	if _, err := os.Stat(part); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partiel faux conservé")
	}
}

// slowReader ralentit chaque lecture et signale la première.
type slowReader struct {
	r       *bytes.Reader
	delay   time.Duration
	started chan struct{}
	once    sync.Once
}

func (s *slowReader) ReadAt(p []byte, off int64) (int, error) {
	s.once.Do(func() { close(s.started) })
	time.Sleep(s.delay)
	return s.r.ReadAt(p, off)
}

// La révocation coupe le flux de fichiers d'un appareil et efface son
// envoi inachevé, qui ne peut plus reprendre.
func TestRevokeDuringTransfer(t *testing.T) {
	f, c := fileFixture(t, fixtureFiles{maxSize: 8 << 20})
	conn := dial(t, c, "poste")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	content := randomBytes(t, 4<<20)
	r := &slowReader{r: bytes.NewReader(content), delay: 50 * time.Millisecond, started: make(chan struct{})}
	var fileID atomic.Value
	done := make(chan error, 1)
	go func() {
		_, err := conn.Upload(ctx, f.session, r, proto.FileInfo{
			Name: "long.bin", Size: int64(len(content)), SHA256: sum(content), Direction: proto.DirectionToAgent,
		}, func(i proto.FileInfo) {
			fileID.Store(i.ID)
		})
		done <- err
	}()
	<-r.started
	time.Sleep(200 * time.Millisecond)
	id, _ := fileID.Load().(string)
	if id == "" {
		t.Fatal("envoi non annoncé")
	}
	if info, err := f.env.Files.Get(id); err != nil || info.Received == 0 {
		t.Fatalf("envoi commencé : %+v %v", info, err)
	}
	if _, err := f.node.RevokeDevice("Pixel"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, client.ErrUnreachable) {
			t.Fatalf("envoi après révocation : %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("envoi toujours en cours après la révocation")
	}
	if _, err := f.env.Files.Get(id); remoteCode(err) != proto.CodeUnknownFile {
		t.Fatalf("envoi inachevé conservé : %v", err)
	}
	if _, err := c.Dial(ctx, "poste"); !errors.Is(err, client.ErrUnauthorized) {
		t.Fatalf("reconnexion : %v", err)
	}
}

// Pendant un gros envoi sur le flux de fichiers, une instruction et ses
// accusés passent sur le flux de session sans attendre la fin de l'envoi.
func TestLargeTransferDoesNotDelayCommands(t *testing.T) {
	f, c := fileFixture(t, fixtureFiles{maxSize: 64 << 20})
	conn := dial(t, c, "poste")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sub, err := conn.Subscribe(ctx, f.session, 0)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for range sub.Records() {
		}
	}()
	content := randomBytes(t, 32<<20)
	r := &slowReader{r: bytes.NewReader(content), delay: 10 * time.Millisecond, started: make(chan struct{})}
	var uploaded atomic.Int64
	done := make(chan error, 1)
	go func() {
		_, err := conn.Upload(ctx, f.session, r, proto.FileInfo{
			Name: "gros.bin", Size: int64(len(content)), SHA256: sum(content), Direction: proto.DirectionToAgent,
		}, func(i proto.FileInfo) { uploaded.Store(i.Received) })
		done <- err
	}()
	<-r.started
	time.Sleep(300 * time.Millisecond)
	for i := range 3 {
		before := uploaded.Load()
		start := time.Now()
		ch, err := conn.Prompt(proto.Prompt{CommandID: "pendant-" + string(rune('a'+i)), SessionID: f.session, Content: proto.TextContent("pendant l'envoi")})
		if err != nil {
			t.Fatal(err)
		}
		var received time.Duration
		for a := range ch {
			if a.Status == proto.AckReceived {
				received = time.Since(start)
			}
		}
		elapsed := time.Since(start)
		after := uploaded.Load()
		if after >= int64(len(content)) {
			t.Fatalf("l'envoi s'est terminé avant l'accusé (%s) : test sans objet", elapsed)
		}
		if received > time.Second || elapsed > 3*time.Second {
			t.Fatalf("accusés retardés pendant l'envoi : reçu en %s, accepté en %s (envoi de %d à %d octets)", received, elapsed, before, after)
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("envoi inachevé")
	}
}

// Par le flux de fichiers aussi, un fichier d'une autre session n'est ni
// lisible ni inscriptible depuis une session qui le vise.
func TestRemoteFileOtherSession(t *testing.T) {
	f, c := fileFixture(t, fixtureFiles{})
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan *testadapter.Adapter, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		testadapter.Serve(ctx, testadapter.Config{Socket: f.env.Socket, Cwd: t.TempDir(), AgentSessionID: "autre"}, func(a *testadapter.Adapter) { ready <- a })
	}()
	t.Cleanup(func() { cancel(); <-done })
	var other string
	select {
	case a := <-ready:
		other = a.SessionID
	case <-time.After(10 * time.Second):
		t.Fatal("seconde session absente")
	}
	conn := dial(t, c, "poste")
	tctx, tcancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer tcancel()
	content := []byte("à l'autre session")
	info, err := conn.Upload(tctx, other, bytes.NewReader(content), proto.FileInfo{
		Name: "x.txt", Size: int64(len(content)), SHA256: sum(content), Direction: proto.DirectionToClient,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	fc := mustFiles(t, conn)
	foreign := info
	foreign.SessionID = f.session
	if _, _, err := fc.ReadChunk(tctx, foreign, 0, 8); remoteCode(err) != proto.CodeUnknownFile {
		t.Fatalf("lecture depuis une autre session : %v", err)
	}
	partial, err := fc.AnnounceFile(tctx, other, proto.FileInfo{Name: "p.txt", Size: int64(len(content)), SHA256: sum(content), Direction: proto.DirectionToClient})
	if err != nil {
		t.Fatal(err)
	}
	partial.SessionID = f.session
	if _, err := fc.WriteChunk(tctx, partial, 0, content); remoteCode(err) != proto.CodeUnknownFile {
		t.Fatalf("écriture depuis une autre session : %v", err)
	}
}
