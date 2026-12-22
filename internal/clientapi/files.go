package clientapi

import (
	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// noFiles refuse une requête de fichier quand le démon n'en garde pas.
var noFiles = &session.Error{Code: proto.CodeCapabilityMissing, Message: "le démon ne garde pas de fichiers"}

// fileRequest sert une requête de fichier d'un client. Elle rend faux si le
// message n'en est pas une.
func fileRequest(c Conn, m proto.Message, opts Options) bool {
	st := opts.Files
	reg := opts.Registry
	fail := func(id string, err error) {
		_ = c.Send(&proto.Error{ID: id, Code: CodeOf(err), Message: err.Error()})
	}
	noFiles := noFiles
	if opts.FilesElsewhere != "" {
		noFiles = &session.Error{Code: proto.CodeBadRequest, Message: "les fichiers passent par " + opts.FilesElsewhere}
	}
	announced := func(info proto.FileInfo) {
		if opts.OnFile != nil {
			opts.OnFile(info)
		}
	}
	switch m := m.(type) {
	case *proto.FileAnnounce:
		if st == nil {
			fail(m.ID, noFiles)
			return true
		}
		id, err := reg.Resolve(m.SessionID)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		if m.File.ID != "" {
			// Reprise : l'état du fichier, dont l'octet où reprendre.
			info, err := st.Get(m.File.ID)
			if err == nil && info.SessionID != id {
				err = &session.Error{Code: proto.CodeUnknownFile, Message: "fichier inconnu dans cette session : " + m.File.ID}
			}
			if err != nil {
				fail(m.ID, err)
				return true
			}
			announced(info)
			_ = c.Send(&proto.FileStatus{ID: m.ID, File: info})
			return true
		}
		if err := reg.CheckUpload(id, m.File.Direction); err != nil {
			fail(m.ID, err)
			return true
		}
		info, err := st.Create(id, m.File)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		announced(info)
		opts.Logger.Debug("fichier annoncé", "session", id, "file", info.ID, "size", info.Size, "direction", info.Direction)
		_ = c.Send(&proto.FileStatus{ID: m.ID, File: info})

	case *proto.FileWrite:
		if st == nil {
			fail(m.ID, noFiles)
			return true
		}
		// Le fichier doit appartenir à la session visée, être un envoi
		// annoncé, et la session doit toujours recevoir des fichiers.
		id, err := reg.Resolve(m.SessionID)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		cur, err := st.InSession(id, m.FileID)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		if err := reg.CheckUpload(id, cur.Direction); err != nil {
			fail(m.ID, err)
			return true
		}
		info, verified, err := st.WriteAt(m.FileID, m.Offset, m.Data)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		if verified && info.Direction == proto.DirectionToClient {
			// Un fichier de la machine, offert aux clients de la session.
			if err := reg.PublishFile(info.SessionID, info, opts.Origin); err != nil {
				fail(m.ID, err)
				return true
			}
		}
		if verified {
			opts.Logger.Info("fichier reçu et vérifié", "session", info.SessionID, "file", info.ID, "size", info.Size)
		}
		_ = c.Send(&proto.FileStatus{ID: m.ID, File: info})

	case *proto.FileRead:
		if st == nil {
			fail(m.ID, noFiles)
			return true
		}
		id, err := reg.Resolve(m.SessionID)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		if _, err := st.InSession(id, m.FileID); err != nil {
			fail(m.ID, err)
			return true
		}
		data, eof, err := st.ReadAt(m.FileID, m.Offset, m.Length)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		_ = c.Send(&proto.FileData{ID: m.ID, FileID: m.FileID, Offset: m.Offset, Data: data, EOF: eof})

	case *proto.ListFiles:
		if st == nil {
			fail(m.ID, noFiles)
			return true
		}
		id, err := reg.Resolve(m.SessionID)
		if err != nil {
			fail(m.ID, err)
			return true
		}
		list := st.List(id)
		if list == nil {
			list = []proto.FileInfo{}
		}
		_ = c.Send(&proto.Files{ID: m.ID, Files: list})

	default:
		return false
	}
	return true
}
