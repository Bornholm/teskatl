package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/p2p/transport"
	"github.com/bornholm/teskatl/proto"
)

// Fichiers. Les requêtes de fichiers passent par un flux /teskatl/file/1
// à part, ouvert à la première d'entre elles : un gros transfert ne
// retarde ni les événements ni les accusés du flux de session. Ce flux
// n'est pas ouvert sur un circuit de relais limité, qui le couperait en
// route : sans connexion directe ni relais sans limite, l'ouverture
// attend, dans la limite du contexte.

// fileOpenTimeout borne l'ouverture du flux de fichiers quand le contexte
// n'a pas d'échéance.
const fileOpenTimeout = 20 * time.Second

// Close ferme la connexion et son flux de fichiers.
func (s *Conn) Close() error {
	s.closeFiles()
	return s.Client.Close()
}

func (s *Conn) closeFiles() {
	s.fmu.Lock()
	fc := s.files
	s.files, s.closed = nil, true
	if s.opening != nil {
		s.opening()
	}
	s.fmu.Unlock()
	if fc != nil {
		fc.Close()
	}
}

// Files rend le client du flux de fichiers de la connexion, ouvert au
// besoin (de nouveau, si le précédent est tombé). Ses méthodes de fichiers
// (AnnounceFile, WriteChunk, ReadChunk, Files, Upload) sont celles du
// client local.
func (s *Conn) Files(ctx context.Context) (*clientapi.Client, error) {
	if fc, ok, err := s.currentFiles(); ok || err != nil {
		return fc, err
	}
	s.omu.Lock()
	defer s.omu.Unlock()
	// Une autre ouverture a pu aboutir pendant l'attente.
	if fc, ok, err := s.currentFiles(); ok || err != nil {
		return fc, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, fileOpenTimeout)
		defer cancel()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.fmu.Lock()
	if s.closed {
		s.fmu.Unlock()
		return nil, fmt.Errorf("%w : connexion fermée", ErrUnreachable)
	}
	s.opening = cancel
	s.fmu.Unlock()
	defer func() {
		s.fmu.Lock()
		s.opening = nil
		s.fmu.Unlock()
	}()
	fc, err := s.openFiles(ctx)
	if err != nil {
		return nil, err
	}
	s.fmu.Lock()
	defer s.fmu.Unlock()
	if s.closed {
		fc.Close()
		return nil, fmt.Errorf("%w : connexion fermée", ErrUnreachable)
	}
	s.files = fc
	return fc, nil
}

// currentFiles rend le flux de fichiers ouvert, s'il y en a un vivant ;
// une erreur si la connexion est fermée.
func (s *Conn) currentFiles() (*clientapi.Client, bool, error) {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	if s.closed {
		return nil, false, fmt.Errorf("%w : connexion fermée", ErrUnreachable)
	}
	if s.files != nil {
		select {
		case <-s.files.Done():
			s.files = nil
		default:
			return s.files, true, nil
		}
	}
	return nil, false, nil
}

// openFiles ouvre le flux de fichiers et y fait la poignée de main.
func (s *Conn) openFiles(ctx context.Context) (*clientapi.Client, error) {
	st, err := s.c.tr.OpenStream(ctx, transport.PeerID(s.machine), proto.ProtocolFile)
	if err != nil {
		return nil, fmt.Errorf("%w : flux de fichiers : %v", ErrUnreachable, err)
	}
	mc := &streamConn{st: st, r: proto.NewFrameReader(st), w: proto.NewFrameWriter(st), timeout: 30 * time.Second}
	fc, err := clientapi.Handshake(ctx, mc, s.c.opts.ClientName, s.c.opts.Version)
	if err != nil {
		var re *clientapi.RemoteError
		if errors.As(err, &re) && re.Code == proto.CodeUnauthorized {
			return nil, fmt.Errorf("%w : %s", ErrUnauthorized, re.Message)
		}
		return nil, err
	}
	return fc, nil
}

// Upload annonce un fichier dans une session (ref : identifiant ou
// préfixe) et l'écrit par morceaux depuis r. Avec f.ID, il reprend un
// envoi coupé à l'octet que la machine a reçu. progress, s'il est fourni,
// reçoit l'état du fichier après l'annonce puis après chaque morceau :
// son ID, à garder pour une reprise, et Received.
func (s *Conn) Upload(ctx context.Context, ref string, r io.ReaderAt, f proto.FileInfo, progress func(proto.FileInfo)) (proto.FileInfo, error) {
	fc, err := s.Files(ctx)
	if err != nil {
		return f, err
	}
	info, err := fc.AnnounceFile(ctx, ref, f)
	if err != nil {
		return f, err
	}
	if progress != nil {
		progress(info)
	}
	cur := info
	return files.Send(ctx, fc, info, r, files.ChunkSize, func(n int64) {
		if progress != nil {
			cur.Received = n
			progress(cur)
		}
	})
}

// Download récupère un fichier vérifié de la machine dans le fichier
// partiel part, en reprenant après ce qu'il contient (files.FetchToPart).
// Au retour sans erreur, part contient le fichier, taille et empreinte
// vérifiées.
func (s *Conn) Download(ctx context.Context, info proto.FileInfo, part string, progress func(int64)) error {
	fc, err := s.Files(ctx)
	if err != nil {
		return err
	}
	return files.FetchToPart(ctx, fc, info, part, files.ChunkSize, progress)
}

// FileList rend les fichiers d'une session, dans les deux sens.
func (s *Conn) FileList(ctx context.Context, ref string) ([]proto.FileInfo, error) {
	fc, err := s.Files(ctx)
	if err != nil {
		return nil, err
	}
	return fc.Files(ctx, ref)
}

// TransferHooks suit un transfert à travers les coupures du lien. Les
// fonctions sont facultatives et appelées depuis la goroutine du
// transfert.
type TransferHooks struct {
	// Progress reçoit l'état du fichier : après l'annonce (ID à garder
	// pour une reprise) puis après chaque morceau (Received).
	Progress func(proto.FileInfo)
	// Suspended signale une coupure : le transfert attend la reconnexion
	// pour reprendre où la machine en est.
	Suspended func(err error)
}

// transient : une coupure, après laquelle le transfert peut reprendre.
func transient(err error) bool {
	return errors.Is(err, ErrUnreachable)
}

// retryPause sépare deux reprises d'un transfert sur un lien qui semble
// établi mais ne répond pas.
var retryPause = 500 * time.Millisecond

// waitConn rend la connexion établie, en attendant le lien.
func (l *Link) waitConn(ctx context.Context) (*Conn, error) {
	for {
		if conn, err := l.current(); err == nil {
			select {
			case <-conn.Done():
			default:
				return conn, nil
			}
		}
		l.mu.Lock()
		ch := l.changed
		l.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-l.ctx.Done():
			return nil, errors.New("lien fermé")
		case <-time.After(retryPause):
		}
	}
}

// Upload envoie un fichier dans une session de la machine et rend le
// fichier vérifié. Il survit aux coupures : après chacune, il attend la
// reconnexion et reprend à l'octet que la machine a reçu. f.ID, s'il est
// donné, reprend un envoi commencé ailleurs (après un redémarrage du
// client). Un refus de la machine (taille, quota, empreinte, session) est
// définitif et rendu tel quel ; ctx borne le tout.
func (l *Link) Upload(ctx context.Context, ref string, r io.ReaderAt, f proto.FileInfo, h TransferHooks) (proto.FileInfo, error) {
	for {
		conn, err := l.waitConn(ctx)
		if err != nil {
			return f, err
		}
		info, err := conn.Upload(ctx, ref, r, f, func(i proto.FileInfo) {
			if i.ID != "" {
				f.ID = i.ID
			}
			if h.Progress != nil {
				h.Progress(i)
			}
		})
		if err == nil {
			return info, nil
		}
		if !transient(err) || ctx.Err() != nil {
			return info, err
		}
		if h.Suspended != nil {
			h.Suspended(err)
		}
		if !l.pause(ctx) {
			return f, ctx.Err()
		}
	}
}

// Download récupère un fichier vérifié de la machine dans le fichier
// partiel part, à travers les coupures : après chacune, il reprend après
// les octets déjà écrits dans part. Au retour sans erreur, part contient
// le fichier, taille et empreinte vérifiées. Une empreinte fausse efface
// part et rend checksum_mismatch.
func (l *Link) Download(ctx context.Context, info proto.FileInfo, part string, h TransferHooks) error {
	for {
		conn, err := l.waitConn(ctx)
		if err != nil {
			return err
		}
		err = conn.Download(ctx, info, part, func(n int64) {
			if h.Progress != nil {
				p := info
				p.Received = n
				h.Progress(p)
			}
		})
		if err == nil {
			return nil
		}
		if !transient(err) || ctx.Err() != nil {
			return err
		}
		if h.Suspended != nil {
			h.Suspended(err)
		}
		if !l.pause(ctx) {
			return ctx.Err()
		}
	}
}

// Files rend les fichiers d'une session de la machine.
func (l *Link) Files(ctx context.Context, ref string) ([]proto.FileInfo, error) {
	conn, err := l.current()
	if err != nil {
		return nil, err
	}
	return conn.FileList(ctx, ref)
}

// pause attend un peu avant une reprise ; false si ctx ou le lien est
// fermé.
func (l *Link) pause(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-l.ctx.Done():
		return false
	case <-time.After(retryPause):
		return true
	}
}
