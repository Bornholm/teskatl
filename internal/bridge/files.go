package bridge

import (
	"os"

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
