// Package files garde les fichiers qui circulent entre les clients et les
// sessions : ceux qu'un client envoie à un agent, ceux qu'un agent (ou la
// machine) offre aux clients.
//
// Le stockage vit dans un répertoire privé du démon. Chaque fichier y a un
// nom tiré au hasard : le nom fourni par l'émetteur n'est qu'une donnée,
// assainie, qui ne sert jamais de chemin dans ce répertoire. Un fichier en
// cours d'écriture reste dans un fichier « .part » ; il ne prend son nom
// définitif qu'après vérification de sa taille et de son empreinte : rien
// de partiel n'est jamais présenté (RG-017, F14-15).
//
// L'écriture et la lecture se font par morceaux, à un décalage donné
// (WriteAt, ReadAt) : la même interface sert au contrat local et servira au
// protocole distant. Un envoi interrompu reprend à l'octet Received, y
// compris après un redémarrage du démon.
package files

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/privdir"
	"github.com/bornholm/teskatl/proto"
)

// Valeurs par défaut. La taille maximale reste à confirmer par la mesure
// sur relais (DO-09) : 64 Mio laissent passer captures, journaux et
// archives courantes sans monopoliser un relais à 1 Mio/s plus d'une minute.
const (
	DefaultMaxSize    = 64 << 20
	DefaultQuota      = 1 << 30
	DefaultTTL        = 7 * 24 * time.Hour
	DefaultPartialTTL = 24 * time.Hour
	// MaxChunk borne un morceau écrit ou lu en une fois.
	MaxChunk = 1 << 20
	// ChunkSize est la taille des morceaux qu'emploient Send et Fetch.
	ChunkSize = 256 << 10
)

// Error est une erreur de fichier, avec un code stable du contrat.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// ErrorCode rend le code du contrat.
func (e *Error) ErrorCode() string { return e.Code }

func errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Options règle un stockage.
type Options struct {
	// Dir est le répertoire du stockage, créé en 0700.
	Dir string
	// MaxSize borne la taille d'un fichier ; négatif : sans limite.
	MaxSize int64
	// Quota borne la place prise par tous les fichiers ; négatif : sans
	// limite.
	Quota int64
	// TTL est la durée de conservation d'un fichier vérifié ; négatif :
	// sans limite.
	TTL time.Duration
	// PartialTTL est la durée après laquelle un envoi sans nouvelle
	// écriture est abandonné, et un échec oublié.
	PartialTTL time.Duration
	// FreeSpace rend l'espace disque disponible dans un répertoire ; par
	// défaut, celui du système de fichiers (si le système le permet).
	FreeSpace func(dir string) (int64, error)
	Now       func() time.Time
	NewID     func() string
	Logger    *slog.Logger
}

// Store est le stockage des fichiers. Il est sûr en accès concurrent.
type Store struct {
	opts Options

	mu    sync.Mutex
	files map[string]*entry
}

type entry struct {
	// io sérialise les écritures, la vérification et la suppression d'un
	// fichier.
	io      sync.Mutex
	info    proto.FileInfo
	touched time.Time
	// held compte les instructions acceptées qui joignent ce fichier et
	// n'ont pas encore été accusées par l'adaptateur : tant qu'il est
	// positif, la conservation ne touche pas au fichier.
	held int
}

// Open ouvre ou crée le stockage et recharge les fichiers qu'il contient.
// Un envoi interrompu par l'arrêt du démon reprend à la taille de son
// fichier partiel.
func Open(opts Options) (*Store, error) {
	if opts.Dir == "" {
		return nil, errors.New("stockage de fichiers sans répertoire")
	}
	if opts.MaxSize == 0 {
		opts.MaxSize = DefaultMaxSize
	}
	if opts.Quota == 0 {
		opts.Quota = DefaultQuota
	}
	if opts.TTL == 0 {
		opts.TTL = DefaultTTL
	}
	if opts.PartialTTL <= 0 {
		opts.PartialTTL = DefaultPartialTTL
	}
	if opts.FreeSpace == nil {
		opts.FreeSpace = freeSpace
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.NewID == nil {
		opts.NewID = newID
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	// Le répertoire n'est qu'au démon : son contenu vient de clients et
	// d'agents, et d'autres comptes n'ont pas à le lire.
	if err := privdir.Ensure(opts.Dir); err != nil {
		return nil, err
	}
	s := &Store{opts: opts, files: map[string]*entry{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "f-" + hex.EncodeToString(b[:])
}

// Dir rend le répertoire du stockage.
func (s *Store) Dir() string { return s.opts.Dir }

// MaxSize rend la taille maximale d'un fichier, négative sans limite.
func (s *Store) MaxSize() int64 { return s.opts.MaxSize }

func (s *Store) metaPath(id string) string { return filepath.Join(s.opts.Dir, id+".json") }
func (s *Store) partPath(id string) string { return filepath.Join(s.opts.Dir, id+".part") }
func (s *Store) dataPath(id string) string { return filepath.Join(s.opts.Dir, id) }

// load relit les descriptions enregistrées.
func (s *Store) load() error {
	names, err := filepath.Glob(filepath.Join(s.opts.Dir, "f-*.json"))
	if err != nil {
		return err
	}
	now := s.opts.Now()
	for _, p := range names {
		b, err := os.ReadFile(p)
		if err != nil {
			s.opts.Logger.Warn("description de fichier illisible", "path", p, "err", err)
			continue
		}
		var info proto.FileInfo
		if err := json.Unmarshal(b, &info); err != nil || info.ID == "" || info.ID+".json" != filepath.Base(p) {
			s.opts.Logger.Warn("description de fichier invalide, ignorée", "path", p)
			continue
		}
		e := &entry{info: info, touched: now}
		switch info.State {
		case proto.FileAnnounced, proto.FileInProgress:
			// Le fichier partiel fait foi : c'est ce qui est écrit.
			e.info.Received = 0
			if fi, err := os.Stat(s.partPath(info.ID)); err == nil {
				e.info.Received = min(fi.Size(), info.Size)
				if fi.Size() > info.Size {
					_ = os.Truncate(s.partPath(info.ID), info.Size)
				}
			}
			e.info.State = proto.FileAnnounced
			if e.info.Received > 0 {
				e.info.State = proto.FileInProgress
			}
		case proto.FileVerified:
			if _, err := os.Stat(s.dataPath(info.ID)); err != nil {
				e.info.State = proto.FileExpired
				e.info.Received = 0
			}
		}
		s.files[info.ID] = e
	}
	s.sweep()
	return nil
}

// sweep efface, à l'ouverture, ce qu'un arrêt brutal a pu laisser sans
// description valable : contenus, fichiers partiels, descriptions
// temporaires (« .json.tmp ») dont l'identifiant n'est pas connu, et toute
// description temporaire. Seuls les noms du stockage (« f-… ») sont
// regardés ; un fichier partiel d'un fichier vérifié, ou un contenu d'un
// fichier qui n'est pas vérifié, sont effacés aussi.
func (s *Store) sweep() {
	names, err := os.ReadDir(s.opts.Dir)
	if err != nil {
		s.opts.Logger.Warn("balayage du stockage impossible", "err", err)
		return
	}
	for _, d := range names {
		name := d.Name()
		if !strings.HasPrefix(name, "f-") || d.IsDir() {
			continue
		}
		var keep bool
		switch {
		case strings.HasSuffix(name, ".json.tmp"):
		case strings.HasSuffix(name, ".json"):
			// Les descriptions illisibles sont laissées au diagnostic.
			keep = true
		case strings.HasSuffix(name, ".part"):
			e, ok := s.files[strings.TrimSuffix(name, ".part")]
			keep = ok && (e.info.State == proto.FileAnnounced || e.info.State == proto.FileInProgress)
		default:
			e, ok := s.files[name]
			keep = ok && e.info.State == proto.FileVerified
		}
		if keep {
			continue
		}
		if err := os.Remove(filepath.Join(s.opts.Dir, name)); err != nil {
			s.opts.Logger.Warn("orphelin du stockage non effacé", "path", name, "err", err)
		} else {
			s.opts.Logger.Info("orphelin du stockage effacé", "path", name)
		}
	}
}

// save enregistre la description d'un fichier, sans Received : la taille du
// fichier partiel en tient lieu.
func (s *Store) save(info proto.FileInfo) {
	info.Received = 0
	info.Path = ""
	b, err := json.Marshal(info)
	if err == nil {
		tmp := s.metaPath(info.ID) + ".tmp"
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, s.metaPath(info.ID))
		}
	}
	if err != nil {
		s.opts.Logger.Error("enregistrement d'une description de fichier impossible", "file", info.ID, "err", err)
	}
}

// used rend la place réservée par les fichiers conservés, sous le verrou.
func (s *Store) used() int64 {
	var n int64
	for _, e := range s.files {
		switch e.info.State {
		case proto.FileAnnounced, proto.FileInProgress, proto.FileVerified:
			n += e.info.Size
		}
	}
	return n
}

// Usage rend la place réservée par les fichiers conservés.
func (s *Store) Usage() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.used()
}

// admit vérifie qu'un fichier de cette taille peut être reçu : taille
// maximale, quota, espace disque (ERR-12). Sous le verrou.
func (s *Store) admit(size int64) error {
	if size < 0 {
		return errorf(proto.CodeBadRequest, "taille négative")
	}
	if s.opts.MaxSize >= 0 && size > s.opts.MaxSize {
		return errorf(proto.CodeFileTooLarge, "le fichier fait %s, la machine accepte au plus %s", FormatSize(size), FormatSize(s.opts.MaxSize))
	}
	if s.opts.Quota >= 0 && s.used()+size > s.opts.Quota {
		s.expireLocked(s.opts.Now(), nil)
		if s.used()+size > s.opts.Quota {
			return errorf(proto.CodeQuotaExceeded, "stockage des fichiers plein : %s occupés sur %s", FormatSize(s.used()), FormatSize(s.opts.Quota))
		}
	}
	if free, err := s.opts.FreeSpace(s.opts.Dir); err == nil && free >= 0 && size > free {
		return errorf(proto.CodeNoSpace, "espace disque insuffisant : %s libres pour %s", FormatSize(free), FormatSize(size))
	}
	return nil
}

// checkDigest vérifie une empreinte SHA-256 en hexadécimal et la rend en
// minuscules.
func checkDigest(d string) (string, error) {
	d = strings.ToLower(strings.TrimSpace(d))
	if len(d) != sha256.Size*2 {
		return "", errorf(proto.CodeBadRequest, "empreinte SHA-256 absente ou mal formée")
	}
	if _, err := hex.DecodeString(d); err != nil {
		return "", errorf(proto.CodeBadRequest, "empreinte SHA-256 mal formée")
	}
	return d, nil
}

// MimeType rend le type d'un fichier : celui donné s'il est bien formé,
// sinon celui qu'indique l'extension du nom, sinon application/octet-stream.
func MimeType(given, name string) string {
	if given != "" {
		if mt, _, err := mime.ParseMediaType(given); err == nil {
			return mt
		}
	}
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); t != "" {
		if mt, _, err := mime.ParseMediaType(t); err == nil {
			return mt
		}
	}
	return "application/octet-stream"
}

// Create annonce un fichier qu'un client va écrire par morceaux. Le nom est
// assaini, le type deviné s'il manque, l'empreinte exigée. Le fichier est
// refusé s'il dépasse la taille maximale, le quota ou l'espace disque.
func (s *Store) Create(sessionID string, f proto.FileInfo) (proto.FileInfo, error) {
	digest, err := checkDigest(f.SHA256)
	if err != nil {
		return proto.FileInfo{}, err
	}
	switch f.Direction {
	case "":
		f.Direction = proto.DirectionToAgent
	case proto.DirectionToAgent, proto.DirectionToClient:
	default:
		return proto.FileInfo{}, errorf(proto.CodeBadRequest, "sens de transfert inconnu : %q", f.Direction)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.admit(f.Size); err != nil {
		return proto.FileInfo{}, err
	}
	now := s.opts.Now().UTC()
	name := SanitizeName(f.Name)
	info := proto.FileInfo{
		ID: s.uniqueID(), Name: name, Size: f.Size, MimeType: MimeType(f.MimeType, name), SHA256: digest,
		Direction: f.Direction, State: proto.FileAnnounced, Caption: strings.TrimSpace(f.Caption),
		SessionID: sessionID, CreatedAt: &now,
	}
	pf, err := os.OpenFile(s.partPath(info.ID), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return proto.FileInfo{}, errorf(proto.CodeInternal, "création du fichier impossible : %v", err)
	}
	pf.Close()
	s.files[info.ID] = &entry{info: info, touched: now}
	s.save(info)
	return info, nil
}

func (s *Store) uniqueID() string {
	for {
		id := s.opts.NewID()
		if _, ok := s.files[id]; !ok {
			return id
		}
	}
}

func (s *Store) lookup(id string) (*entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.files[id]
	if !ok {
		return nil, errorf(proto.CodeUnknownFile, "fichier inconnu : %s", id)
	}
	return e, nil
}

// Get rend la description d'un fichier.
func (s *Store) Get(id string) (proto.FileInfo, error) {
	e, err := s.lookup(id)
	if err != nil {
		return proto.FileInfo{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return e.info, nil
}

// WriteAt écrit un morceau d'un fichier annoncé. Le morceau commence au plus
// à l'octet Received : un morceau renvoyé après une coupure est réécrit, un
// morceau qui laisserait un trou est refusé (bad_offset). Quand la taille
// annoncée est atteinte, l'empreinte est vérifiée : verified vaut vrai si le
// fichier vient de passer à l'état vérifié. Un écart d'empreinte supprime le
// contenu reçu (ERR-11).
func (s *Store) WriteAt(id string, offset int64, data []byte) (info proto.FileInfo, verified bool, err error) {
	e, err := s.lookup(id)
	if err != nil {
		return info, false, err
	}
	e.io.Lock()
	defer e.io.Unlock()
	s.mu.Lock()
	cur := e.info
	s.mu.Unlock()
	switch cur.State {
	case proto.FileAnnounced, proto.FileInProgress:
	case proto.FileVerified:
		if offset+int64(len(data)) <= cur.Size {
			// Un dernier morceau renvoyé : le fichier est déjà vérifié.
			return cur, false, nil
		}
		return cur, false, errorf(proto.CodeSizeMismatch, "le fichier %s est complet (%d octets)", id, cur.Size)
	default:
		return cur, false, errorf(proto.CodeFileUnavailable, "le fichier %s ne reçoit plus d'écriture : %s", id, cur.State)
	}
	if len(data) > MaxChunk {
		return cur, false, errorf(proto.CodeBadRequest, "morceau de %d octets, au plus %d", len(data), MaxChunk)
	}
	if offset < 0 || offset > cur.Received {
		return cur, false, errorf(proto.CodeBadOffset, "morceau à l'octet %d, reprise attendue au plus à %d", offset, cur.Received)
	}
	if offset+int64(len(data)) > cur.Size {
		return cur, false, errorf(proto.CodeSizeMismatch, "le contenu dépasse la taille annoncée (%d octets)", cur.Size)
	}
	if len(data) > 0 {
		f, err := os.OpenFile(s.partPath(id), os.O_WRONLY, 0)
		if err != nil {
			return cur, false, errorf(proto.CodeInternal, "écriture impossible : %v", err)
		}
		_, err = f.WriteAt(data, offset)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return cur, false, errorf(proto.CodeInternal, "écriture impossible : %v", err)
		}
	}
	now := s.opts.Now()
	s.mu.Lock()
	e.touched = now
	if end := offset + int64(len(data)); end > e.info.Received {
		e.info.Received = end
	}
	if e.info.State == proto.FileAnnounced && e.info.Received > 0 {
		e.info.State = proto.FileInProgress
		s.save(e.info)
	}
	cur = e.info
	s.mu.Unlock()
	if cur.Received < cur.Size {
		return cur, false, nil
	}
	return s.verify(e)
}

// verify contrôle un fichier complet, sous e.io : empreinte du contenu
// écrit, puis passage à l'état vérifié, ou suppression du contenu.
func (s *Store) verify(e *entry) (proto.FileInfo, bool, error) {
	s.mu.Lock()
	id, want := e.info.ID, e.info.SHA256
	s.mu.Unlock()
	got, n, err := digestFile(s.partPath(id))
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		return e.info, false, errorf(proto.CodeInternal, "vérification impossible : %v", err)
	}
	if n != e.info.Size || got != want {
		_ = os.Remove(s.partPath(id))
		e.info.State, e.info.Received = proto.FileFailed, 0
		if n != e.info.Size {
			e.info.Code, e.info.Error = proto.CodeSizeMismatch, fmt.Sprintf("%d octets reçus, %d annoncés", n, e.info.Size)
		} else {
			e.info.Code, e.info.Error = proto.CodeChecksumMismatch, "empreinte du contenu reçu différente de l'empreinte annoncée : contenu supprimé"
		}
		s.save(e.info)
		return e.info, false, nil
	}
	if err := os.Rename(s.partPath(id), s.dataPath(id)); err != nil {
		return e.info, false, errorf(proto.CodeInternal, "vérification impossible : %v", err)
	}
	e.info.State = proto.FileVerified
	s.save(e.info)
	return e.info, true, nil
}

func digestFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// ReadAt lit au plus n octets d'un fichier vérifié, à partir de offset.
// eof vaut vrai quand la lecture atteint la fin du fichier.
func (s *Store) ReadAt(id string, offset int64, n int) (data []byte, eof bool, err error) {
	e, err := s.lookup(id)
	if err != nil {
		return nil, false, err
	}
	s.mu.Lock()
	info := e.info
	s.mu.Unlock()
	if info.State != proto.FileVerified {
		return nil, false, errorf(proto.CodeFileUnavailable, "le fichier %s n'est pas disponible : %s", id, info.State)
	}
	if n <= 0 || n > MaxChunk {
		n = MaxChunk
	}
	if offset < 0 || offset > info.Size {
		return nil, false, errorf(proto.CodeBadOffset, "lecture à l'octet %d d'un fichier de %d octets", offset, info.Size)
	}
	f, err := os.Open(s.dataPath(id))
	if err != nil {
		return nil, false, errorf(proto.CodeFileUnavailable, "le fichier %s n'est plus lisible : %v", id, err)
	}
	defer f.Close()
	buf := make([]byte, min(int64(n), info.Size-offset))
	k, err := f.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, errorf(proto.CodeInternal, "lecture impossible : %v", err)
	}
	return buf[:k], offset+int64(k) >= info.Size, nil
}

// Attachment rend un fichier vérifié envoyé à l'agent de la session, avec
// le chemin local de son contenu, pour le remettre à l'adaptateur.
func (s *Store) Attachment(sessionID, id string) (proto.FileInfo, error) {
	info, err := s.Get(id)
	if err != nil {
		return info, err
	}
	switch {
	case info.SessionID != sessionID:
		return proto.FileInfo{}, errorf(proto.CodeFileUnavailable, "le fichier %s n'appartient pas à cette session", id)
	case info.Direction != proto.DirectionToAgent:
		return proto.FileInfo{}, errorf(proto.CodeFileUnavailable, "le fichier %s n'est pas destiné à l'agent", id)
	case info.State != proto.FileVerified:
		return proto.FileInfo{}, errorf(proto.CodeFileUnavailable, "le fichier %s n'est pas vérifié : %s", id, info.State)
	}
	info.Path = s.dataPath(id)
	info.Received = 0
	return info, nil
}

// List rend les fichiers d'une session, des plus anciens aux plus récents.
func (s *Store) List(sessionID string) []proto.FileInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []proto.FileInfo
	for _, e := range s.files {
		if e.info.SessionID == sessionID {
			out = append(out, e.info)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].CreatedAt, out[j].CreatedAt
		if a != nil && b != nil && !a.Equal(*b) {
			return a.Before(*b)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Remove supprime un fichier et sa description. Il attend la fin d'une
// écriture ou d'une vérification en cours : sinon celle-ci pourrait
// réenregistrer la description d'un fichier supprimé, qui reviendrait au
// prochain démarrage.
func (s *Store) Remove(id string) {
	e, err := s.lookup(id)
	if err != nil {
		return
	}
	e.io.Lock()
	defer e.io.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.files[id] == e {
		s.removeLocked(id)
	}
}

// Hold protège un fichier de la conservation jusqu'à l'appel de la
// fonction rendue : le registre le tient entre l'acceptation d'une
// instruction qui le joint et l'accusé de l'adaptateur, qui a alors copié
// le contenu. Un fichier inconnu n'est pas tenu.
func (s *Store) Hold(id string) (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.files[id]
	if !ok {
		return func() {}
	}
	e.held++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			e.held--
			s.mu.Unlock()
		})
	}
}

func (s *Store) removeLocked(id string) {
	if _, ok := s.files[id]; !ok {
		return
	}
	delete(s.files, id)
	for _, p := range []string{s.partPath(id), s.dataPath(id), s.metaPath(id)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.opts.Logger.Warn("suppression de fichier impossible", "path", p, "err", err)
		}
	}
}

// Cleanup applique la conservation : un fichier vérifié expire après TTL,
// un envoi sans écriture depuis PartialTTL est abandonné, un échec et une
// expiration sont oubliés après PartialTTL et TTL. Les fichiers d'une
// session pour laquelle alive rend faux sont supprimés.
func (s *Store) Cleanup(alive func(sessionID string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.opts.Now(), alive)
}

// expireLocked applique la conservation sous s.mu. L'ordre des verrous est
// e.io puis s.mu : sous s.mu, un fichier dont e.io est pris ne peut pas
// être attendu, il est passé. Ce n'est pas un refus de quota à tort : e.io
// n'est tenu que le temps d'écrire un morceau ou de vérifier un fichier
// complet, donc par un fichier actif (annoncé, en cours, ou qui devient
// vérifié à l'instant), qu'aucune règle ne retirerait ; la conservation
// suivante le verra.
func (s *Store) expireLocked(now time.Time, alive func(string) bool) {
	for id, e := range s.files {
		if e.held > 0 {
			// Joint à une instruction pas encore remise à l'agent.
			continue
		}
		if !e.io.TryLock() {
			// Une écriture est en cours : le fichier vit.
			continue
		}
		info := e.info
		created := now
		if info.CreatedAt != nil {
			created = *info.CreatedAt
		}
		drop := alive != nil && !alive(info.SessionID)
		switch info.State {
		case proto.FileAnnounced, proto.FileInProgress:
			drop = drop || now.Sub(e.touched) > s.opts.PartialTTL
		case proto.FileVerified:
			if s.opts.TTL > 0 && now.Sub(created) > s.opts.TTL && !drop {
				_ = os.Remove(s.dataPath(id))
				e.info.State, e.info.Received = proto.FileExpired, 0
				e.touched = now
				s.save(e.info)
			}
		case proto.FileFailed, proto.FileRefused:
			drop = drop || now.Sub(e.touched) > s.opts.PartialTTL
		case proto.FileExpired:
			drop = drop || (s.opts.TTL > 0 && now.Sub(e.touched) > s.opts.TTL)
		}
		e.io.Unlock()
		if drop {
			s.removeLocked(id)
		}
	}
}

// Run applique la conservation toutes les interval, jusqu'à la fermeture de
// stop.
func (s *Store) Run(interval time.Duration, alive func(string) bool, stop <-chan struct{}) {
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			s.Cleanup(alive)
		}
	}
}

// FormatSize écrit une taille en octets, Kio, Mio ou Gio.
func FormatSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f Gio", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f Mio", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f Kio", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d o", n)
}
