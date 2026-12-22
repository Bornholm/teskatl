package mobile

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/remote/client"
	"github.com/bornholm/teskatl/proto"
)

// Fichiers. Un transfert (transfer) est gardé sur le téléphone avec son
// état et sa progression : il survit à une coupure du lien, où il attend
// la reconnexion (suspended) puis reprend à l'octet où il en était, et à
// la fermeture du cœur, où il reprend à la prochaine ouverture.
//
// Envoi : SendFile prend un fichier local, en calcule l'empreinte et
// l'envoie vers la machine (sens to_agent) ; la machine en vérifie taille
// et empreinte. Le fichier ne parvient à l'agent que joint à une
// instruction (SendInstructionWithFiles), seule ou avec un texte.
//
// Réception : un fichier offert par l'agent dans une session suivie
// devient un transfert offered ; DownloadFile le récupère vers un chemin
// donné, vérifie taille et empreinte, et ne met le fichier en place
// qu'une fois vérifié, sans jamais rien écraser.
//
// Les octets passent par le flux de fichiers de la machine
// (/teskatl/file/1), à part du flux de session : un gros transfert ne
// retarde ni les événements ni les commandes.

// TransferListener reçoit les changements des transferts. Kotlin
// l'implémente ; il se règle par SetTransferListener, à côté du Listener.
// Les rappels viennent du même fil que ceux du Listener, dans l'ordre, et
// ne doivent pas bloquer.
type TransferListener interface {
	// OnTransfer donne l'état d'un transfert (transfer) après chaque
	// changement : création, état, progression (au plus quelques fois par
	// seconde), retrait (deleted).
	OnTransfer(transferJSON string)
}

// SetTransferListener remplace le récepteur des transferts (nil : aucun).
func (c *Core) SetTransferListener(l TransferListener) { c.disp.setTransferListener(l) }

// Raisons d'arrêt d'un transfert en cours, hors de son issue propre.
const (
	stopCancelled = "cancelled"
	stopClosing   = "closing"
	stopForgotten = "forgotten"
	stopRemoved   = "removed"
	// stopStalled : coupé trop longtemps ou trop souvent sans progrès, le
	// transfert est rendu à l'utilisateur (failed), qui peut le relancer.
	stopStalled = "stalled"
)

// stallWatch applique aux transferts la règle des commandes sans accusé :
// un transfert jamais commencé attend en file la connexion ; un transfert
// commencé puis coupé reprend seul, mais au plus maxSendAttempts coupures
// de suite sans progrès, et pas plus de deux délais d'accusé de suite
// sans connexion. Au-delà, il échoue (failed) et ResumeTransfer le
// relance là où il en était.
type stallWatch struct {
	mu    sync.Mutex
	cuts  int
	since time.Time
	best  int64
}

func (w *stallWatch) progress(n int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if n > w.best || w.since.IsZero() {
		w.best, w.cuts, w.since = max(n, w.best), 0, time.Time{}
	}
}

// cut note une coupure ; vrai si le transfert doit être abandonné.
func (w *stallWatch) cut() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cuts++
	if w.since.IsZero() {
		w.since = time.Now()
	}
	return w.cuts > maxSendAttempts
}

// stalled dit si le transfert est coupé depuis plus de limit.
func (w *stallWatch) stalled(limit time.Duration) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.since.IsZero() && time.Since(w.since) > limit
}

// runningTransfer est un transfert en cours dans une goroutine.
type runningTransfer struct {
	cancel context.CancelFunc
	done   chan struct{}

	mu      sync.Mutex
	stopped string
}

func newTransferID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "t-" + hex.EncodeToString(b)
}

func activeTransfer(state string) bool {
	return state == TransferQueued || state == TransferInProgress || state == TransferSuspended
}

func (c *Core) partPath(id string) string {
	return filepath.Join(c.dir, "transfers", id+".part")
}

func (c *Core) emitTransfer(t *transferView) {
	js := mustJSON(t)
	c.disp.postTransfer(func(l TransferListener) { l.OnTransfer(js) })
}

// setTransfer applique change à un transfert gardé, le garde et le
// diffuse s'il a changé.
func (c *Core) setTransfer(id string, change func(*transferView) bool) (*transferView, error) {
	c.tmu.Lock()
	t, err := c.st.transfer(id)
	if err != nil || t == nil || !change(t) {
		c.tmu.Unlock()
		return t, err
	}
	t.UpdatedAt = time.Now().UTC()
	err = c.st.putTransfer(t)
	c.tmu.Unlock()
	if err == nil {
		c.emitTransfer(t)
	}
	return t, err
}

func (c *Core) transferByID(id string) (*transferView, error) {
	t, err := c.st.transfer(id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, errorf(CodeUnknownTransfer, "transfert inconnu : %s", id)
	}
	return t, nil
}

// SendFile envoie un fichier local du téléphone vers une session de la
// machine et rend le transfert créé (transfer), en état queued. path est
// un fichier lisible, privé à l'application de préférence (une copie faite
// à la réception du partage) : il doit rester en place et inchangé jusqu'à
// la vérification. name (nom de base de path si vide) et mimeType (déduit
// du nom si vide) sont présentés à la machine, qui assainit le nom.
//
// L'envoi part dès que la machine est connectée et reprend seul après une
// coupure ; ses états arrivent par OnTransfer. Le fichier ne parvient à
// l'agent que joint à une instruction : SendInstructionWithFiles, avec ou
// sans texte. Un refus de la machine (taille, quota, capacité de la
// session) rend le transfert failed, avec son motif.
func (c *Core) SendFile(machineID, sessionID, path, name, mimeType string) (string, error) {
	if _, err := c.linkOf(machineID); err != nil {
		return "", err
	}
	if sessionID == "" {
		return "", errorf(CodeBadRequest, "session manquante")
	}
	if path == "" {
		return "", errorf(CodeBadRequest, "fichier manquant")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errorf(CodeSourceUnavailable, "%v", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return "", errorf(CodeSourceUnavailable, "%s n'est pas un fichier ordinaire", path)
	}
	size, sha, err := files.Digest(f)
	if err != nil {
		return "", errorf(CodeSourceUnavailable, "lecture de %s : %v", path, err)
	}
	if strings.TrimSpace(name) == "" {
		name = filepath.Base(path)
	}
	now := time.Now().UTC()
	t := &transferView{
		ID: newTransferID(), MachineID: machineID, SessionID: sessionID, Direction: DirectionToAgent,
		Name: name, Size: size, MimeType: files.MimeType(mimeType, name), SHA256: sha,
		State: TransferQueued, SourcePath: path, CreatedAt: now, UpdatedAt: now,
	}
	c.tmu.Lock()
	err = c.st.putTransfer(t)
	c.tmu.Unlock()
	if err != nil {
		return "", err
	}
	c.emitTransfer(t)
	c.startTransfer(t.ID)
	return mustJSON(t), nil
}

// DownloadFile récupère un fichier offert par l'agent (transferID, un
// transfert to_client) vers dest : un répertoire existant, où le fichier
// prend son nom (assaini, suffixé s'il est pris), ou un chemin de fichier
// qui n'existe pas encore, dans un répertoire existant. Rien n'est écrasé.
// Rend le transfert (transfer), en état queued ; la récupération reprend
// seule après une coupure. Le fichier n'est mis en place (local_path)
// qu'une fois taille et empreinte vérifiées ; une empreinte fausse rend le
// transfert failed (checksum_mismatch) sans rien laisser. Un transfert en
// cours est rendu tel quel. machineID peut être vide.
func (c *Core) DownloadFile(machineID, transferID, dest string) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	if strings.TrimSpace(dest) == "" {
		return "", errorf(CodeBadRequest, "destination manquante")
	}
	t, err := c.transferByID(transferID)
	if err != nil {
		return "", err
	}
	if machineID != "" && t.MachineID != machineID {
		return "", errorf(CodeUnknownTransfer, "transfert inconnu sur cette machine : %s", transferID)
	}
	if t.Direction != DirectionToClient {
		return "", errorf(CodeBadRequest, "seul un fichier offert par la machine se récupère")
	}
	if activeTransfer(t.State) {
		return mustJSON(t), nil
	}
	if err := checkDest(dest); err != nil {
		return "", err
	}
	t, err = c.setTransfer(transferID, func(t *transferView) bool {
		t.State, t.DestPath, t.Failure, t.LocalPath = TransferQueued, dest, nil, ""
		return true
	})
	if err != nil {
		return "", err
	}
	c.startTransfer(transferID)
	return mustJSON(t), nil
}

// checkDest contrôle une destination de récupération.
func checkDest(dest string) error {
	st, err := os.Stat(dest)
	switch {
	case err == nil && st.IsDir():
		return nil
	case err == nil:
		return errorf(CodeDestinationRefused, "%s existe déjà : rien n'est écrasé", dest)
	case !errors.Is(err, os.ErrNotExist):
		return errorf(CodeDestinationRefused, "%v", err)
	}
	if st, err := os.Stat(filepath.Dir(dest)); err != nil || !st.IsDir() {
		return errorf(CodeDestinationRefused, "répertoire absent : %s", filepath.Dir(dest))
	}
	return nil
}

// CancelTransfer annule un transfert en cours (queued, in_progress,
// suspended) : il passe à cancelled, une récupération partielle est
// effacée. Une instruction qui l'attendait échoue (attachment_failed).
// ResumeTransfer le relance.
func (c *Core) CancelTransfer(transferID string) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	t, err := c.transferByID(transferID)
	if err != nil {
		return err
	}
	if !activeTransfer(t.State) {
		return errorf(CodeBadRequest, "aucun transfert en cours (état %s)", t.State)
	}
	if cancelCheckedHook != nil {
		cancelCheckedHook(transferID)
	}
	if !c.stopTransfer(transferID, stopCancelled) {
		// Pas de goroutine (cœur en cours de fermeture) : l'état suffit.
		c.finishCancelled(transferID)
	}
	// Un transfert arrivé à son terme pendant l'annulation garde son issue :
	// l'appelant l'apprend comme s'il avait été fini avant l'appel.
	if t, err := c.transferByID(transferID); err == nil && t.State != TransferCancelled {
		return errorf(CodeBadRequest, "aucun transfert en cours (état %s)", t.State)
	}
	return nil
}

// cancelCheckedHook, pour les tests : appelé entre la vérification de
// l'état et l'arrêt du transfert.
var cancelCheckedHook func(id string)

// finishCancelled marque annulé un transfert encore actif. Un transfert
// arrivé à son terme entre-temps (vérifié, échoué) garde son issue : son
// fichier est bel et bien sur la machine ou sur le téléphone.
func (c *Core) finishCancelled(id string) {
	cancelled := false
	t, _ := c.setTransfer(id, func(t *transferView) bool {
		if !activeTransfer(t.State) {
			return false
		}
		t.State, t.Failure = TransferCancelled, nil
		cancelled = true
		return true
	})
	if !cancelled {
		return
	}
	if t != nil && t.Direction == DirectionToClient {
		os.Remove(c.partPath(id))
	}
	c.pokeMachine(t)
}

// ResumeTransfer relance un transfert échoué ou annulé (failed,
// cancelled) et rend son état (transfer). Un envoi reprend à l'octet que
// la machine a gardé, s'il l'a encore ; une récupération, après ce qui est
// déjà écrit.
func (c *Core) ResumeTransfer(transferID string) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	t, err := c.transferByID(transferID)
	if err != nil {
		return "", err
	}
	if t.State != TransferFailed && t.State != TransferCancelled {
		return "", errorf(CodeBadRequest, "seul un transfert échoué ou annulé se relance (état %s)", t.State)
	}
	if t.Direction == DirectionToClient && t.DestPath == "" {
		return "", errorf(CodeBadRequest, "récupération sans destination : DownloadFile")
	}
	t, err = c.setTransfer(transferID, func(t *transferView) bool {
		t.State, t.Failure = TransferQueued, nil
		return true
	})
	if err != nil {
		return "", err
	}
	c.startTransfer(transferID)
	return mustJSON(t), nil
}

// RemoveTransfer retire un transfert de la liste, en l'arrêtant s'il est
// en cours ; une récupération partielle est effacée, et avec
// deleteLocalFile le fichier récupéré aussi. Un envoi joint à une
// instruction pas encore partie ne peut pas l'être (transfer_in_use).
// OnTransfer reçoit le transfert avec deleted à vrai. Exception : un
// fichier reçu (vérifié) effacé avec deleteLocalFile garde sa trace, en
// deleted_locally, et DownloadFile le récupère de nouveau ; un second
// RemoveTransfer le retire. Seul le téléphone
// est touché : un envoi vérifié reste sur la machine, où il appartient à
// la session (les autres clients le voient) jusqu'à son expiration.
func (c *Core) RemoveTransfer(transferID string, deleteLocalFile bool) error {
	if err := c.checkOpen(); err != nil {
		return err
	}
	t, err := c.transferByID(transferID)
	if err != nil {
		return err
	}
	if t.CommandID != "" {
		cmd, err := c.st.command(t.CommandID)
		if err != nil {
			return err
		}
		if cmd != nil && pendingState(cmd.State) {
			return errorf(CodeTransferInUse, "joint à l'instruction %s, pas encore partie", cmd.ID)
		}
	}
	if deleteLocalFile && t.Direction == DirectionToClient && t.State == TransferVerified {
		// Un fichier reçu effacé du téléphone garde sa trace : il se
		// récupère de nouveau tant que la machine l'a.
		return c.deleteReceivedLocally(t)
	}
	c.stopTransfer(transferID, stopRemoved)
	os.Remove(c.partPath(transferID))
	if deleteLocalFile && t.LocalPath != "" {
		if err := os.Remove(t.LocalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			c.log.Warn("fichier récupéré non effacé", "path", t.LocalPath, "err", err)
		}
	}
	c.tmu.Lock()
	err = c.st.deleteTransfers(func(x *transferView) bool { return x.ID == transferID })
	c.tmu.Unlock()
	if err != nil {
		return err
	}
	t.Deleted = true
	c.emitTransfer(t)
	return nil
}

// deleteReceivedLocally efface le fichier reçu et passe le transfert en
// deleted_locally.
func (c *Core) deleteReceivedLocally(t *transferView) error {
	// Transition gardée d'abord : un changement d'état concurrent (nouvelle
	// récupération, second retrait) laisse le fichier en place.
	var path, state string
	_, err := c.setTransfer(t.ID, func(x *transferView) bool {
		state = x.State
		if x.State != TransferVerified {
			return false
		}
		path = x.LocalPath
		x.State, x.LocalPath, x.Failure = TransferDeletedLocally, "", nil
		return true
	})
	if err != nil {
		return err
	}
	if state != TransferVerified {
		return errorf(CodeBadRequest, "fichier reçu non vérifié (état %s)", state)
	}
	if path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			// Le fichier est toujours là : le transfert redevient vérifié,
			// avec son chemin, s'il n'a pas changé entre-temps.
			c.setTransfer(t.ID, func(x *transferView) bool {
				if x.State != TransferDeletedLocally || x.LocalPath != "" {
					return false
				}
				x.State, x.LocalPath = TransferVerified, path
				return true
			})
			return errorf(CodeDestinationRefused, "fichier récupéré non effacé : %v", err)
		}
	}
	return nil
}

// Transfers rend les transferts d'une session (tableau de transfer), dans
// les deux sens, du plus ancien au plus récent, avec leur état et leur
// progression. sessionID vide : toutes les sessions de la machine ;
// machineID vide aussi : tous les transferts. Fonctionne hors ligne.
func (c *Core) Transfers(machineID, sessionID string) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	list, err := c.st.transfers(func(t *transferView) bool {
		return (machineID == "" || t.MachineID == machineID) && (sessionID == "" || t.SessionID == sessionID)
	})
	if err != nil {
		return "", err
	}
	return mustJSON(list), nil
}

// Transfer rend un transfert (transfer).
func (c *Core) Transfer(transferID string) (string, error) {
	if err := c.checkOpen(); err != nil {
		return "", err
	}
	t, err := c.transferByID(transferID)
	if err != nil {
		return "", err
	}
	return mustJSON(t), nil
}

// offered garde un fichier offert dans une session suivie, une fois par
// fichier de la machine.
func (c *Core) offered(machineID, sessionID string, f proto.FileInfo, at time.Time) {
	if f.ID == "" || f.Direction != proto.DirectionToClient {
		return
	}
	c.tmu.Lock()
	known, err := c.st.transfers(func(t *transferView) bool { return t.MachineID == machineID && t.FileID == f.ID })
	if err != nil || len(known) > 0 {
		c.tmu.Unlock()
		return
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	t := &transferView{
		ID: newTransferID(), MachineID: machineID, SessionID: sessionID, Direction: DirectionToClient,
		FileID: f.ID, Name: f.Name, Size: f.Size, MimeType: f.MimeType, SHA256: f.SHA256, Caption: f.Caption,
		State: TransferOffered, CreatedAt: at.UTC(), UpdatedAt: time.Now().UTC(),
	}
	err = c.st.putTransfer(t)
	c.tmu.Unlock()
	if err != nil {
		c.log.Warn("fichier offert non gardé", "file", f.ID, "err", err)
		return
	}
	c.emitTransfer(t)
}

// filesBytes mesure les fichiers récupérés encore présents et les
// récupérations partielles.
func (c *Core) filesBytes() int64 {
	var n int64
	list, _ := c.st.transfers(func(t *transferView) bool { return t.LocalPath != "" && t.State == TransferVerified })
	for _, t := range list {
		if st, err := os.Stat(t.LocalPath); err == nil {
			n += st.Size()
		}
	}
	parts, _ := filepath.Glob(filepath.Join(c.dir, "transfers", "*.part"))
	for _, p := range parts {
		if st, err := os.Stat(p); err == nil {
			n += st.Size()
		}
	}
	return n
}

// --- Exécution ---------------------------------------------------------------

// resumeTransfers relance, à l'ouverture, les transferts restés en cours.
func (c *Core) resumeTransfers() {
	list, err := c.st.transfers(func(t *transferView) bool { return activeTransfer(t.State) })
	if err != nil {
		c.log.Warn("transferts illisibles", "err", err)
		return
	}
	for _, t := range list {
		if t.State == TransferInProgress {
			// Rien ne passe avant la connexion.
			c.setTransfer(t.ID, func(t *transferView) bool { t.State = TransferSuspended; return true })
		}
		c.startTransfer(t.ID)
	}
}

// startTransfer lance un transfert dans sa goroutine, s'il n'y est pas.
func (c *Core) startTransfer(id string) {
	c.tmu.Lock()
	if c.tclosed || c.running[id] != nil {
		c.tmu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(c.ctx)
	rt := &runningTransfer{cancel: cancel, done: make(chan struct{})}
	c.running[id] = rt
	c.wg.Add(1)
	c.tmu.Unlock()
	go func() {
		defer c.wg.Done()
		defer close(rt.done)
		defer func() {
			c.tmu.Lock()
			if c.running[id] == rt {
				delete(c.running, id)
			}
			c.tmu.Unlock()
		}()
		defer cancel()
		c.runTransfer(ctx, rt, id)
	}()
}

// stopTransfer arrête la goroutine d'un transfert pour la raison why et
// l'attend ; false s'il n'y en avait pas.
func (c *Core) stopTransfer(id, why string) bool {
	c.tmu.Lock()
	rt := c.running[id]
	c.tmu.Unlock()
	if rt == nil {
		return false
	}
	rt.mu.Lock()
	if rt.stopped == "" {
		rt.stopped = why
	}
	rt.mu.Unlock()
	rt.cancel()
	<-rt.done
	return true
}

// stopTransfers arrête les transferts en cours qui satisfont keep.
func (c *Core) stopTransfers(keep func(*transferView) bool, why string) {
	c.tmu.Lock()
	ids := make([]string, 0, len(c.running))
	for id := range c.running {
		ids = append(ids, id)
	}
	c.tmu.Unlock()
	for _, id := range ids {
		if t, err := c.st.transfer(id); err == nil && t != nil && !keep(t) {
			continue
		}
		c.stopTransfer(id, why)
	}
}

// pokeMachine relance la file d'envoi de la machine d'un transfert : une
// instruction peut attendre sa pièce jointe.
func (c *Core) pokeMachine(t *transferView) {
	if t == nil || t.Direction != DirectionToAgent {
		return
	}
	if ml, err := c.linkOf(t.MachineID); err == nil {
		ml.poke()
	}
}

// progressEvery espace les enregistrements et les rappels de progression.
var progressEvery = 250 * time.Millisecond

func (c *Core) runTransfer(ctx context.Context, rt *runningTransfer, id string) {
	t, err := c.st.transfer(id)
	if err != nil || t == nil || !activeTransfer(t.State) {
		return
	}
	var final func(*transferView)
	watch := &stallWatch{best: t.Transferred}
	if t.State == TransferSuspended {
		watch.since = time.Now()
	}
	stall := func() {
		rt.mu.Lock()
		if rt.stopped == "" {
			rt.stopped = stopStalled
		}
		rt.mu.Unlock()
		rt.cancel()
	}
	go func() {
		tick := time.NewTicker(max(c.cmdTO/4, 50*time.Millisecond))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if watch.stalled(2 * c.cmdTO) {
					stall()
					return
				}
			}
		}
	}()
	err = func() error {
		ml, err := c.linkOf(t.MachineID)
		if err != nil {
			return err
		}
		var last time.Time
		hooks := client.TransferHooks{
			Progress: func(i proto.FileInfo) {
				watch.progress(i.Received)
				now := time.Now()
				newID := t.Direction == DirectionToAgent && i.ID != "" && i.ID != t.FileID
				if !newID && now.Sub(last) < progressEvery && i.Received < t.Size {
					return
				}
				last = now
				t, _ = c.setTransfer(id, func(x *transferView) bool {
					if newID {
						x.FileID = i.ID
					}
					x.State, x.Transferred, x.Failure = TransferInProgress, i.Received, nil
					return true
				})
				if t == nil {
					t = &transferView{}
				}
			},
			Suspended: func(err error) {
				if watch.cut() {
					stall()
				}
				t, _ = c.setTransfer(id, func(x *transferView) bool {
					x.State, x.Failure = TransferSuspended, failureOf(err)
					return true
				})
				if t == nil {
					t = &transferView{}
				}
			},
		}
		if t.Direction == DirectionToAgent {
			info, err := c.upload(ctx, ml, t, hooks)
			if err != nil {
				return err
			}
			final = func(x *transferView) {
				x.State, x.FileID, x.Transferred, x.Failure = TransferVerified, info.ID, info.Size, nil
			}
			return nil
		}
		path, err := c.download(ctx, ml, t, hooks)
		if err != nil {
			return err
		}
		final = func(x *transferView) {
			x.State, x.LocalPath, x.Transferred, x.Failure = TransferVerified, path, x.Size, nil
		}
		return nil
	}()
	rt.mu.Lock()
	stopped := rt.stopped
	rt.mu.Unlock()
	// Un transfert arrivé à son terme garde son issue, même arrêté juste
	// après.
	switch {
	case err == nil:
	case stopped == stopCancelled:
		c.finishCancelled(id)
		return
	case stopped == stopStalled:
		done, _ := c.setTransfer(id, func(x *transferView) bool {
			x.State = TransferFailed
			x.Failure = &failure{Code: CodeMachineUnreachable, Message: "transfert coupé trop longtemps : relancer par resumeTransfer"}
			if x.Direction == DirectionToAgent && x.Transferred >= x.Size {
				// Tout est parti, la vérification n'est pas revenue.
				x.Failure.Code = CodeResultUnknown
			}
			return true
		})
		c.pokeMachine(done)
		return
	case stopped != "" || ctx.Err() != nil:
		// Fermeture, oubli ou retrait : l'état reste tel quel.
		return
	}
	done, _ := c.setTransfer(id, func(x *transferView) bool {
		if err != nil {
			x.State, x.Failure = TransferFailed, failureOf(err)
		} else {
			final(x)
		}
		return true
	})
	c.pokeMachine(done)
}

// upload envoie la source d'un transfert. Une machine qui ne connaît plus
// l'envoi commencé (effacé après un long arrêt) le reprend du début.
func (c *Core) upload(ctx context.Context, ml *machineLink, t *transferView, hooks client.TransferHooks) (proto.FileInfo, error) {
	f, err := os.Open(t.SourcePath)
	if err != nil {
		return proto.FileInfo{}, errorf(CodeSourceUnavailable, "%v", err)
	}
	defer f.Close()
	info := proto.FileInfo{
		ID: t.FileID, Name: t.Name, Size: t.Size, SHA256: t.SHA256, MimeType: t.MimeType,
		Caption: t.Caption, Direction: proto.DirectionToAgent,
	}
	got, err := ml.link.Upload(ctx, t.SessionID, f, info, hooks)
	if err != nil && info.ID != "" && codeOf(err) == proto.CodeUnknownFile {
		info.ID = ""
		got, err = ml.link.Upload(ctx, t.SessionID, f, info, hooks)
	}
	return got, err
}

// download récupère le fichier d'un transfert dans son partiel, puis le
// met en place à sa destination. Rend le chemin écrit.
func (c *Core) download(ctx context.Context, ml *machineLink, t *transferView, hooks client.TransferHooks) (string, error) {
	part := c.partPath(t.ID)
	if err := os.MkdirAll(filepath.Dir(part), 0o700); err != nil {
		return "", errorf(CodeStorage, "%v", err)
	}
	info := proto.FileInfo{ID: t.FileID, SessionID: t.SessionID, Name: t.Name, Size: t.Size, SHA256: t.SHA256}
	if err := ml.link.Download(ctx, info, part, hooks); err != nil {
		return "", err
	}
	return placeFile(part, t.DestPath, t.Name)
}

// placeFile met le fichier vérifié part en place dans dest (répertoire ou
// chemin de fichier), sans rien écraser, et rend le chemin écrit.
func placeFile(part, dest, name string) (string, error) {
	st, err := os.Stat(dest)
	inDir := err == nil && st.IsDir()
	if !inDir {
		if err == nil {
			return "", errorf(CodeDestinationRefused, "%s existe déjà : rien n'est écrasé", dest)
		}
		if err := placeOnce(part, dest); err != nil {
			if errors.Is(err, os.ErrExist) {
				return "", errorf(CodeDestinationRefused, "%s existe déjà : rien n'est écrasé", dest)
			}
			return "", errorf(CodeDestinationRefused, "%v", err)
		}
		return dest, nil
	}
	base := files.SanitizeName(name)
	for i := 0; i < 1000; i++ {
		target := filepath.Join(dest, suffixed(base, i))
		err := placeOnce(part, target)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", errorf(CodeDestinationRefused, "%v", err)
		}
		return target, nil
	}
	return "", errorf(CodeDestinationRefused, "trop de fichiers nommés %s dans %s", base, dest)
}

// placeOnce met part en target s'il n'existe pas (os.ErrExist sinon) :
// par un lien, ou par une copie exclusive si les deux chemins ne sont pas
// sur le même système de fichiers. part est ensuite effacé.
func placeOnce(part, target string) error {
	err := os.Link(part, target)
	if err == nil {
		os.Remove(part)
		return nil
	}
	if errors.Is(err, os.ErrExist) {
		return err
	}
	src, err := os.Open(part)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		os.Remove(target)
		return err
	}
	if err := dst.Sync(); err != nil {
		dst.Close()
		os.Remove(target)
		return err
	}
	if err := dst.Close(); err != nil {
		os.Remove(target)
		return err
	}
	os.Remove(part)
	return nil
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

// --- Pièces jointes ------------------------------------------------------------

// parseTransferIDs lit un tableau JSON d'identifiants de transferts
// (chaîne vide : aucun).
func parseTransferIDs(js string) ([]string, error) {
	if strings.TrimSpace(js) == "" {
		return nil, nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(js), &ids); err != nil {
		return nil, errorf(CodeBadRequest, "pièces jointes : tableau JSON d'identifiants attendu : %v", err)
	}
	seen := map[string]bool{}
	out := ids[:0]
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

// checkAttachments vérifie des pièces jointes pour une instruction ; c.tmu
// est tenu. Rend vrai si toutes sont déjà vérifiées. Une pièce jointe de
// la commande replaces (relance) est libre pour commandID.
func (c *Core) checkAttachments(machineID, sessionID, commandID, replaces string, ids []string) (bool, error) {
	ready := true
	for _, id := range ids {
		t, err := c.transferByID(id)
		if err != nil {
			return false, err
		}
		switch {
		case t.MachineID != machineID || t.SessionID != sessionID:
			return false, errorf(CodeBadRequest, "pièce jointe %s destinée à une autre session", id)
		case t.Direction != DirectionToAgent:
			return false, errorf(CodeBadRequest, "pièce jointe %s : pas un envoi du téléphone", id)
		case t.CommandID != "" && t.CommandID != commandID && (replaces == "" || t.CommandID != replaces):
			return false, errorf(CodeTransferInUse, "pièce jointe %s déjà jointe à l'instruction %s", id, t.CommandID)
		case t.State == TransferFailed || t.State == TransferCancelled:
			return false, errorf(CodeAttachmentFailed, "pièce jointe %s en état %s", id, t.State)
		}
		ready = ready && t.State == TransferVerified
	}
	return ready, nil
}

// bindAttachments rattache des transferts à une instruction (commandID
// vide : les détache) ; c.tmu est tenu.
func (c *Core) bindAttachments(ids []string, commandID string) []*transferView {
	var changed []*transferView
	for _, id := range ids {
		t, err := c.st.transfer(id)
		if err != nil || t == nil || t.CommandID == commandID {
			continue
		}
		t.CommandID, t.UpdatedAt = commandID, time.Now().UTC()
		if c.st.putTransfer(t) == nil {
			changed = append(changed, t)
		}
	}
	return changed
}

// releaseAttachments détache les pièces jointes d'une instruction retirée.
func (c *Core) releaseAttachments(cmd *commandView) {
	if len(cmd.Attachments) == 0 {
		return
	}
	c.tmu.Lock()
	changed := c.bindAttachments(cmd.Attachments, "")
	c.tmu.Unlock()
	for _, t := range changed {
		c.emitTransfer(t)
	}
}

// attachmentContent rend les blocs de contenu des pièces jointes d'une
// instruction : ready faux tant que l'une n'est pas vérifiée, f le motif
// si l'une a échoué, a été annulée ou retirée.
func (c *Core) attachmentContent(cmd *commandView) (content []proto.Content, ready bool, f *failure) {
	for _, id := range cmd.Attachments {
		t, err := c.st.transfer(id)
		if err != nil {
			return nil, false, nil
		}
		switch {
		case t == nil:
			return nil, false, &failure{Code: CodeAttachmentFailed, Message: "pièce jointe retirée : " + id}
		case t.State == TransferFailed || t.State == TransferCancelled:
			msg := fmt.Sprintf("pièce jointe %s : %s", t.Name, t.State)
			if t.Failure != nil {
				msg += " (" + t.Failure.Code + ")"
			}
			return nil, false, &failure{Code: CodeAttachmentFailed, Message: msg}
		case t.State != TransferVerified:
			return nil, false, nil
		}
		content = append(content, proto.Content{Type: proto.ContentFile, File: &proto.FileInfo{ID: t.FileID}})
	}
	return content, true, nil
}
