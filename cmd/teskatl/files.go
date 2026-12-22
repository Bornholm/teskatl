package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/proto"
)

// fileTimeout borne un envoi ou une récupération de fichier.
const fileTimeout = 5 * time.Minute

// fileClient porte les requêtes de fichiers : une connexion du socket
// local, ou le flux de fichiers (/teskatl/file/1) d'une machine appairée.
type fileClient interface {
	files.ChunkReader
	files.ChunkWriter
	AnnounceFile(ctx context.Context, ref string, f proto.FileInfo) (proto.FileInfo, error)
	Files(ctx context.Context, ref string) ([]proto.FileInfo, error)
}

// daemonConn est une connexion au démon, locale ou distante, et sa
// connexion de fichiers, à part : un gros transfert ne retarde pas les
// événements ni les accusés de la connexion principale.
type daemonConn struct {
	*local.Client
	// openFiles ouvre la connexion de fichiers.
	openFiles func(ctx context.Context) (fileClient, error)
	// closeFiles, s'il est fourni, ferme la connexion de fichiers.
	closeFiles func()
}

// Close ferme la connexion et sa connexion de fichiers.
func (d *daemonConn) Close() error {
	if d.closeFiles != nil {
		d.closeFiles()
	}
	return d.Client.Close()
}

// files rend la connexion de fichiers, ouverte au besoin.
func (d *daemonConn) files() (fileClient, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return d.openFiles(ctx)
}

// socketConn enveloppe une connexion du socket local ; sa connexion de
// fichiers est une seconde connexion au socket, ouverte au premier
// fichier.
func socketConn(c *local.Client, socket string) *daemonConn {
	var (
		mu sync.Mutex
		fc *local.Client
	)
	return &daemonConn{
		Client: c,
		openFiles: func(ctx context.Context) (fileClient, error) {
			mu.Lock()
			defer mu.Unlock()
			if fc != nil {
				select {
				case <-fc.Done():
					fc = nil
				default:
					return fc, nil
				}
			}
			var err error
			if fc, err = local.Dial(ctx, socket, "teskatl-cli", version); err != nil {
				return nil, err
			}
			return fc, nil
		},
		closeFiles: func() {
			mu.Lock()
			defer mu.Unlock()
			if fc != nil {
				fc.Close()
				fc = nil
			}
		},
	}
}

// uploadPath envoie un fichier de la machine dans une session : vers l'agent
// (to_agent) ou offert aux clients (to_client). Le nom présenté est celui
// du fichier ; le démon l'assainit.
func uploadPath(c fileClient, ref, path, direction, caption string) (proto.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return proto.FileInfo{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return proto.FileInfo{}, err
	}
	if !st.Mode().IsRegular() {
		return proto.FileInfo{}, fmt.Errorf("%s n'est pas un fichier ordinaire", path)
	}
	size, sha, err := files.Digest(f)
	if err != nil {
		return proto.FileInfo{}, err
	}
	if size != st.Size() {
		return proto.FileInfo{}, fmt.Errorf("%s a changé pendant la lecture", path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), fileTimeout)
	defer cancel()
	info, err := c.AnnounceFile(ctx, ref, proto.FileInfo{
		Name: filepath.Base(path), Size: size, SHA256: sha, Direction: direction, Caption: caption,
	})
	if err != nil {
		return info, err
	}
	return files.Send(ctx, c, info, f, files.ChunkSize, nil)
}

// chmodFile donne ses droits au fichier récupéré (remplacé par les tests).
var chmodFile = os.Chmod

// saveFile récupère un fichier vérifié dans dest : un répertoire (le nom du
// fichier, assaini, y est pris), ou un chemin de fichier qui n'existe pas.
// Rien n'est écrasé : un nom pris dans un répertoire reçoit un suffixe. Le
// contenu est écrit à côté, vérifié, puis mis en place : aucun fichier
// partiel ni faux ne reste. Rend le chemin écrit.
func saveFile(c fileClient, info proto.FileInfo, dest string) (string, error) {
	if dest == "" {
		dest = "."
	}
	dir, name := dest, files.SanitizeName(info.Name)
	if st, err := os.Stat(dest); err != nil || !st.IsDir() {
		if err == nil {
			return "", fmt.Errorf("%s existe déjà : rien n'est écrasé", dest)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		dir, name = filepath.Dir(dest), filepath.Base(dest)
	}
	tmp, err := os.CreateTemp(dir, ".teskatl-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	ctx, cancel := context.WithTimeout(context.Background(), fileTimeout)
	defer cancel()
	err = files.Fetch(ctx, c, info, tmp, files.ChunkSize)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	// Les droits d'un fichier ordinaire, et non ceux, privés, du fichier
	// temporaire. Un échec n'est pas passé sous silence : rien n'est mis
	// en place.
	if err := chmodFile(tmp.Name(), 0o644); err != nil {
		return "", fmt.Errorf("droits du fichier : %w", err)
	}
	for i := 0; i < 1000; i++ {
		target := filepath.Join(dir, suffixed(name, i))
		err := os.Link(tmp.Name(), target)
		if errors.Is(err, os.ErrExist) {
			if dir != dest {
				// Un chemin de fichier explicite n'est jamais renommé.
				return "", fmt.Errorf("%s existe déjà : rien n'est écrasé", target)
			}
			continue
		}
		if err != nil {
			return "", err
		}
		return target, nil
	}
	return "", fmt.Errorf("trop de fichiers nommés %s dans %s", name, dir)
}

// suffixed rend « nom », puis « nom (1).ext », « nom (2).ext »...
func suffixed(name string, i int) string {
	if i == 0 {
		return name
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" {
		base, ext = name, ""
	}
	return fmt.Sprintf("%s (%d)%s", base, i, ext)
}

// fileSet suit les fichiers d'une session vus par attach, pour désigner
// celui que /save récupère.
type fileSet struct {
	order []string
	byID  map[string]proto.FileInfo
}

func newFileSet() *fileSet { return &fileSet{byID: map[string]proto.FileInfo{}} }

func (s *fileSet) add(f proto.FileInfo) {
	if f.ID == "" {
		return
	}
	if _, ok := s.byID[f.ID]; !ok {
		s.order = append(s.order, f.ID)
	}
	s.byID[f.ID] = f
}

// target désigne un fichier offert : le dernier sans précision, sinon celui
// dont l'identifiant commence par ref.
func (s *fileSet) target(ref string) (proto.FileInfo, error) {
	var found []proto.FileInfo
	for i := len(s.order) - 1; i >= 0; i-- {
		f := s.byID[s.order[i]]
		if f.Direction != proto.DirectionToClient {
			continue
		}
		if ref == "" {
			return f, nil
		}
		if f.ID == ref {
			return f, nil
		}
		if strings.HasPrefix(f.ID, ref) || strings.HasPrefix(strings.TrimPrefix(f.ID, "f-"), ref) {
			found = append(found, f)
		}
	}
	switch len(found) {
	case 0:
		if ref == "" {
			return proto.FileInfo{}, fmt.Errorf("aucun fichier offert dans cette session")
		}
		return proto.FileInfo{}, fmt.Errorf("aucun fichier offert ne correspond à %s", ref)
	case 1:
		return found[0], nil
	default:
		return proto.FileInfo{}, fmt.Errorf("préfixe ambigu : %s", ref)
	}
}

// refreshFiles complète l'ensemble par la liste du démon : un fichier
// offert avant le curseur de l'abonnement reste récupérable.
func refreshFiles(c fileClient, id string, set *fileSet) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := c.Files(ctx, id)
	if err != nil {
		return
	}
	for _, f := range list {
		if f.State == proto.FileVerified {
			set.add(f)
		}
	}
}

func runSend(args []string) int {
	fs, socket := newFlags("send", "<session> <fichier>")
	caption := fs.String("caption", "", "légende du fichier")
	toAgent := fs.Bool("to-agent", false, "envoyer le fichier à l'agent, dans sa boîte de réception, au lieu de l'offrir aux clients")
	text := fs.String("text", "", "avec --to-agent : instruction qui accompagne le fichier")
	if code, stop := parse(fs, args); stop {
		return code
	}
	rest := fs.Args()
	if len(rest) >= 2 {
		// Les options peuvent suivre les arguments.
		if code, stop := parse(fs, rest[2:]); stop {
			return code
		}
		if fs.NArg() > 0 {
			fs.Usage()
			return exitUsage
		}
	}
	if len(rest) < 2 {
		fs.Usage()
		return exitUsage
	}
	ref, path := rest[0], rest[1]
	c, err := dial(*socket)
	if err != nil {
		return fail(err)
	}
	defer c.Close()
	direction := proto.DirectionToClient
	if *toAgent {
		direction = proto.DirectionToAgent
	}
	info, err := uploadPath(c, ref, path, direction, *caption)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%s %s (%s) · sha256 %s\n", info.ID, info.Name, files.FormatSize(info.Size), info.SHA256)
	if !*toAgent {
		fmt.Println("offert aux clients de la session")
		return exitOK
	}
	content := []proto.Content{{Type: proto.ContentFile, File: &proto.FileInfo{ID: info.ID}}}
	if strings.TrimSpace(*text) != "" {
		content = append([]proto.Content{{Type: proto.ContentText, Text: *text}}, content...)
	}
	acks, err := c.Prompt(proto.Prompt{CommandID: newCommandID(), SessionID: info.SessionID, Content: content})
	if err != nil {
		return fail(err)
	}
	var last proto.CommandAck
	for a := range acks {
		last = a
	}
	switch last.Status {
	case proto.AckAccepted:
		fmt.Println("remis à l'agent")
		return exitOK
	case proto.AckRejected:
		fmt.Fprintf(os.Stderr, "teskatl : fichier non remis : %s (%s)\n", last.Message, last.Code)
	default:
		fmt.Fprintln(os.Stderr, "teskatl : connexion perdue avant l'accusé, résultat inconnu")
	}
	return exitFailure
}
