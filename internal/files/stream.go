package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"

	"github.com/bornholm/teskatl/proto"
)

// ChunkWriter écrit un morceau du fichier annoncé f (f.ID, dans la session
// f.SessionID), à un décalage donné, et rend l'état du fichier. Le
// stockage du démon l'implémente, le client du contrat aussi (socket local
// et flux distant).
type ChunkWriter interface {
	WriteChunk(ctx context.Context, f proto.FileInfo, offset int64, data []byte) (proto.FileInfo, error)
}

// ChunkReader lit au plus n octets du fichier vérifié f (f.ID, dans la
// session f.SessionID), à un décalage donné. eof signale la fin du
// fichier.
type ChunkReader interface {
	ReadChunk(ctx context.Context, f proto.FileInfo, offset int64, n int) (data []byte, eof bool, err error)
}

// WriteChunk implémente ChunkWriter. Un fichier d'une autre session que
// f.SessionID (si elle est donnée) est inconnu.
func (s *Store) WriteChunk(_ context.Context, f proto.FileInfo, offset int64, data []byte) (proto.FileInfo, error) {
	if _, err := s.InSession(f.SessionID, f.ID); err != nil {
		return proto.FileInfo{}, err
	}
	info, _, err := s.WriteAt(f.ID, offset, data)
	return info, err
}

// ReadChunk implémente ChunkReader, avec le même contrôle de session.
func (s *Store) ReadChunk(_ context.Context, f proto.FileInfo, offset int64, n int) ([]byte, bool, error) {
	if _, err := s.InSession(f.SessionID, f.ID); err != nil {
		return nil, false, err
	}
	return s.ReadAt(f.ID, offset, n)
}

// InSession rend un fichier s'il appartient à la session sessionID (toute
// session si elle est vide), et unknown_file sinon : un fichier d'une
// autre session n'existe pas pour qui ne la vise pas.
func (s *Store) InSession(sessionID, id string) (proto.FileInfo, error) {
	info, err := s.Get(id)
	if err != nil {
		return info, err
	}
	if sessionID != "" && info.SessionID != sessionID {
		return proto.FileInfo{}, errorf(proto.CodeUnknownFile, "fichier inconnu dans cette session : %s", id)
	}
	return info, nil
}

// Send écrit le contenu de r dans le fichier annoncé info, à partir de
// info.Received (reprise), par morceaux de chunk octets. Il suit le point
// de reprise que rend chaque écriture et rend l'état final : vérifié, ou
// une *Error si le destinataire a rejeté le contenu (empreinte, taille).
// progress, s'il est fourni, reçoit le nombre d'octets reçus.
func Send(ctx context.Context, w ChunkWriter, info proto.FileInfo, r io.ReaderAt, chunk int, progress func(int64)) (proto.FileInfo, error) {
	if chunk <= 0 || chunk > MaxChunk {
		chunk = ChunkSize
	}
	if info.State == proto.FileVerified {
		return info, nil
	}
	buf := make([]byte, chunk)
	offset := info.Received
	for {
		if err := ctx.Err(); err != nil {
			return info, err
		}
		n := int(min(int64(chunk), info.Size-offset))
		k, err := r.ReadAt(buf[:n], offset)
		if err != nil && !(errors.Is(err, io.EOF) && k == n) {
			return info, fmt.Errorf("lecture du fichier à envoyer : %w", err)
		}
		st, err := w.WriteChunk(ctx, info, offset, buf[:k])
		if err != nil {
			return info, err
		}
		info = st
		if progress != nil {
			progress(st.Received)
		}
		switch st.State {
		case proto.FileVerified:
			return st, nil
		case proto.FileFailed, proto.FileRefused, proto.FileExpired:
			return st, &Error{Code: st.Code, Message: fmt.Sprintf("fichier %s %s : %s", st.Name, st.State, st.Error)}
		}
		if st.Received <= offset && k > 0 {
			return st, errorf(proto.CodeBadOffset, "le destinataire n'avance pas : %d octets reçus", st.Received)
		}
		offset = st.Received
		if offset >= info.Size {
			return st, errorf(proto.CodeSizeMismatch, "fichier complet mais non vérifié : %s", st.State)
		}
	}
}

// Fetch lit tout le fichier vérifié info par morceaux et l'écrit dans w, en
// contrôlant taille et empreinte. Une empreinte fausse rend une *Error
// checksum_mismatch : ce qui a été écrit dans w ne doit pas servir.
func Fetch(ctx context.Context, rd ChunkReader, info proto.FileInfo, w io.Writer, chunk int) error {
	return FetchFrom(ctx, rd, info, w, 0, sha256.New(), chunk, nil)
}

// FetchFrom poursuit la lecture d'un fichier vérifié à partir de l'octet
// offset : h contient déjà l'empreinte des offset premiers octets (ceux
// d'une récupération coupée). Il écrit la suite dans w, puis contrôle
// taille et empreinte du tout. progress, s'il est fourni, reçoit le nombre
// d'octets lus depuis le début du fichier.
func FetchFrom(ctx context.Context, rd ChunkReader, info proto.FileInfo, w io.Writer, offset int64, h hash.Hash, chunk int, progress func(int64)) error {
	if chunk <= 0 || chunk > MaxChunk {
		chunk = ChunkSize
	}
	if offset < 0 || offset > info.Size {
		return errorf(proto.CodeBadOffset, "reprise à %d pour un fichier de %d octets", offset, info.Size)
	}
	for offset < info.Size || info.Size == 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, eof, err := rd.ReadChunk(ctx, info, offset, chunk)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
		h.Write(data)
		offset += int64(len(data))
		if offset > info.Size {
			return errorf(proto.CodeSizeMismatch, "plus de %d octets reçus", info.Size)
		}
		if progress != nil && len(data) > 0 {
			progress(offset)
		}
		if eof {
			break
		}
		if len(data) == 0 {
			return errorf(proto.CodeSizeMismatch, "lecture vide avant la fin du fichier")
		}
	}
	if offset != info.Size {
		return errorf(proto.CodeSizeMismatch, "%d octets reçus, %d annoncés", offset, info.Size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); info.SHA256 != "" && got != info.SHA256 {
		return errorf(proto.CodeChecksumMismatch, "empreinte reçue %s, annoncée %s", got, info.SHA256)
	}
	return nil
}

// FetchToPart récupère un fichier vérifié dans le fichier partiel part,
// en reprenant après ce qu'il contient déjà (récupération coupée). Un
// partiel plus long que le fichier est recommencé. Au retour sans erreur,
// part contient le fichier entier, taille et empreinte vérifiées ; sur une
// empreinte fausse, part est effacé (rien de faux ne doit servir à une
// reprise). progress reçoit le nombre d'octets présents dans part.
func FetchToPart(ctx context.Context, rd ChunkReader, info proto.FileInfo, part string, chunk int, progress func(int64)) error {
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	have, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if have > info.Size {
		if err := f.Truncate(0); err != nil {
			return err
		}
		h.Reset()
		have = 0
	}
	if _, err := f.Seek(have, io.SeekStart); err != nil {
		return err
	}
	if progress != nil {
		progress(have)
	}
	err = FetchFrom(ctx, rd, info, f, have, h, chunk, progress)
	var fe *Error
	if errors.As(err, &fe) && (fe.Code == proto.CodeChecksumMismatch || fe.Code == proto.CodeSizeMismatch) {
		f.Close()
		os.Remove(part)
		return err
	}
	if err != nil {
		return err
	}
	return f.Sync()
}

// Digest calcule la taille et l'empreinte SHA-256 d'un contenu.
func Digest(r io.Reader) (size int64, sha string, err error) {
	h := sha256.New()
	size, err = io.Copy(h, r)
	return size, hex.EncodeToString(h.Sum(nil)), err
}
