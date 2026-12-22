package clientapi

import (
	"context"
	"io"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/proto"
)

// AnnounceFile annonce un fichier à écrire dans une session, désignée par
// son identifiant ou un préfixe. Avec f.ID, il reprend un envoi : la réponse
// donne l'octet où reprendre (Received).
func (c *Client) AnnounceFile(ctx context.Context, ref string, f proto.FileInfo) (proto.FileInfo, error) {
	m, err := c.request(ctx, func(id string) proto.Message {
		return &proto.FileAnnounce{ID: id, SessionID: ref, File: f}
	}, nil)
	if err != nil {
		return proto.FileInfo{}, err
	}
	return m.(*proto.FileStatus).File, nil
}

// WriteChunk écrit un morceau du fichier annoncé f, dans sa session
// (files.ChunkWriter).
func (c *Client) WriteChunk(ctx context.Context, f proto.FileInfo, offset int64, data []byte) (proto.FileInfo, error) {
	m, err := c.request(ctx, func(id string) proto.Message {
		return &proto.FileWrite{ID: id, SessionID: f.SessionID, FileID: f.ID, Offset: offset, Data: data}
	}, nil)
	if err != nil {
		return proto.FileInfo{}, err
	}
	return m.(*proto.FileStatus).File, nil
}

// ReadChunk lit un morceau du fichier vérifié f, dans sa session
// (files.ChunkReader).
func (c *Client) ReadChunk(ctx context.Context, f proto.FileInfo, offset int64, n int) ([]byte, bool, error) {
	m, err := c.request(ctx, func(id string) proto.Message {
		return &proto.FileRead{ID: id, SessionID: f.SessionID, FileID: f.ID, Offset: offset, Length: n}
	}, nil)
	if err != nil {
		return nil, false, err
	}
	d := m.(*proto.FileData)
	return d.Data, d.EOF, nil
}

// Files rend les fichiers d'une session, dans les deux sens.
func (c *Client) Files(ctx context.Context, ref string) ([]proto.FileInfo, error) {
	m, err := c.request(ctx, func(id string) proto.Message { return &proto.ListFiles{ID: id, SessionID: ref} }, nil)
	if err != nil {
		return nil, err
	}
	return m.(*proto.Files).Files, nil
}

// Upload annonce un fichier dans une session et l'écrit par morceaux depuis
// r. f donne le nom, la taille, l'empreinte, le type et le sens. Rend le
// fichier vérifié, ou l'erreur du démon (taille, quota, empreinte...).
func (c *Client) Upload(ctx context.Context, ref string, r io.ReaderAt, f proto.FileInfo) (proto.FileInfo, error) {
	info, err := c.AnnounceFile(ctx, ref, f)
	if err != nil {
		return info, err
	}
	return files.Send(ctx, c, info, r, files.ChunkSize, nil)
}
