package bridge

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/proto"
)

// placed est un fichier déposé : ce que les clients en voient, avec son chemin
// relatif, et son chemin absolu.
type placed struct {
	file proto.FileInfo
	abs  string
}

// placeFiles dépose les fichiers d'une instruction et y met leur chemin
// absolu. En cas d'échec, aucun ne reste ; errStop si la session se ferme.
func (l *link) placeFiles(p *proto.Prompt) error {
	var done []placed
	for _, c := range p.Content {
		if c.Type != proto.ContentFile || c.File == nil {
			continue
		}
		rel, abs, err := files.PlaceInInbox(l.hello.Cwd, *c.File)
		if err != nil {
			remove(done)
			return err
		}
		c.File.Path = abs
		f := proto.FileInfo{ID: c.File.ID, Name: c.File.Name, Size: c.File.Size, MimeType: c.File.MimeType, SHA256: c.File.SHA256, Path: rel}
		done = append(done, placed{f, abs})
	}
	if len(done) == 0 {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		remove(done)
		return errStop
	}
	if l.placed == nil {
		l.placed = map[string][]placed{}
	}
	l.placed[p.CommandID] = done
	return nil
}

// settleFiles annonce ou retire les fichiers d'une instruction accusée.
func (l *link) settleFiles(a *proto.CommandAck) {
	done := l.placed[a.CommandID]
	delete(l.placed, a.CommandID)
	if a.Status != proto.AckAccepted {
		remove(done)
		return
	}
	for _, f := range done {
		l.enqueue(&proto.EventMsg{Event: proto.Event{Kind: proto.EventFileReceived, File: &f.file, Key: "file-" + f.file.ID}})
	}
}

func remove(list []placed) {
	for _, f := range list {
		_ = os.Remove(f.abs)
	}
}

// offerTTL borne les renvois d'une offre. L'adaptateur attend un peu plus : un
// fichier dont il a annoncé l'échec à l'agent ne doit pas partir ensuite.
const offerTTL = 20 * time.Second

// offer est un fichier offert aux clients, en attente de son résultat.
type offer struct {
	msg  proto.FileOffer
	sent bool // sur la connexion en cours
	// expires : passé cet instant, une reconnexion ne la renvoie plus.
	expires time.Time
}

// offer contrôle le fichier que l'agent offre et le met en attente d'envoi.
func (l *link) offer(m proto.FileOffer) {
	expires := time.Now().Add(offerTTL)
	l.mu.Lock()
	cwd, online := l.hello.Cwd, l.online
	l.mu.Unlock()
	if !online {
		l.refuse(m.OfferID, proto.CodeSessionUnavailable, "le démon Teskatl ne répond pas")
		return
	}
	path, size, sum, err := checkOffer(cwd, m.Path)
	if err != nil {
		l.refuse(m.OfferID, err.Code, err.Message)
		return
	}
	if m.Name == "" {
		m.Name = filepath.Base(m.Path)
	}
	m.Path, m.Size, m.SHA256 = path, size, sum
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		l.refuse(m.OfferID, proto.CodeSessionEnded, "la session est terminée")
		return
	}
	l.offers = append(l.offers, &offer{msg: m, expires: expires})
	l.signal()
}

func (l *link) refuse(id, code, message string) {
	l.b.send(&proto.FileOfferResult{OfferID: id, Status: proto.AckRejected, Code: code, Message: message})
}

// offered oublie une offre dont le résultat est arrivé.
func (l *link) offered(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.offers = slices.DeleteFunc(l.offers, func(o *offer) bool { return o.msg.OfferID == id })
}

// checkOffer rend le chemin réel d'un fichier, sa taille et son empreinte. Un chemin du
// répertoire de travail qu'un lien mène ailleurs est refusé : ce que la
// personne a lu dans l'appel de l'agent ne dirait pas quel fichier part.
func checkOffer(cwd, path string) (real string, size int64, sum string, refusal *files.Error) {
	fail := func(code, message string) (string, int64, string, *files.Error) {
		return "", 0, "", &files.Error{Code: code, Message: message}
	}
	if !filepath.IsAbs(path) {
		return fail(proto.CodeBadRequest, "chemin relatif : "+path)
	}
	path = filepath.Clean(path)
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fail(proto.CodeUnknownFile, "fichier introuvable ou illisible : "+path)
	}
	root, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		root = cwd
	}
	if (within(cwd, path) || within(root, path)) && !within(root, real) {
		return fail(proto.CodePathRefused, path+" passe par un lien et désigne "+real+" : redonne ce chemin pour l'envoyer")
	}
	st, err := os.Stat(real)
	if err != nil {
		return fail(proto.CodeUnknownFile, "fichier introuvable ou illisible : "+path)
	}
	if !st.Mode().IsRegular() {
		return fail(proto.CodeNotRegularFile, path+" n'est pas un fichier ordinaire")
	}
	f, err := os.Open(real)
	if err != nil {
		return fail(proto.CodeUnknownFile, "fichier introuvable ou illisible : "+path)
	}
	defer f.Close()
	if size, sum, err = files.Digest(f); err != nil {
		return fail(proto.CodeUnknownFile, "fichier illisible : "+path)
	}
	return real, size, sum, nil
}

// within indique que path est sous dir.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}
