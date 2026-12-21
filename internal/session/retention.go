package session

import (
	"time"

	"github.com/bornholm/teskatl/proto"
)

// Valeurs par défaut de la rétention.
const (
	// DefaultMaxAge : un événement est gardé trente jours.
	DefaultMaxAge = 30 * 24 * time.Hour
	// DefaultMaxBytes : le journal d'une session garde au plus 32 Mio
	// d'événements encodés, quelques milliers de tours d'un agent bavard.
	DefaultMaxBytes = 32 << 20
	// DefaultEndedTTL : une session terminée est effacée quatorze jours
	// après sa dernière activité.
	DefaultEndedTTL = 14 * 24 * time.Hour
	// DefaultPurgeInterval : la purge passe toutes les dix minutes.
	DefaultPurgeInterval = 10 * time.Minute
	// DefaultMaxKeys : une session retient au plus 50 000 clés d'historique,
	// quelques Mio, soit environ 25 000 messages ou appels d'outils (une clé
	// par début et une par fin).
	DefaultMaxKeys = 50_000
)

// Retention borne la conservation des journaux (F12-13). Une valeur nulle
// prend la valeur par défaut ; une valeur négative lève la borne.
type Retention struct {
	// MaxAge est l'âge au-delà duquel un événement est purgé.
	MaxAge time.Duration
	// MaxBytes borne la taille du journal d'une session.
	MaxBytes int64
	// EndedTTL est le délai après lequel une session terminée est effacée,
	// avec son journal.
	EndedTTL time.Duration
	// Interval sépare deux purges automatiques. Négatif : aucune purge
	// automatique, Purge s'appelle à la main.
	Interval time.Duration
	// MaxKeys borne le nombre de clés d'historique retenues par session.
	// Seules les clés d'événements déjà purgés sont oubliées, les plus
	// anciennes d'abord : celles du journal conservé restent, quitte à
	// dépasser la borne.
	//
	// Compromis : les clés servent à ne pas réimporter l'historique que
	// l'adaptateur renvoie à chaque raccordement (F12-06), y compris pour
	// des entrées dont le journal a été purgé. Les garder toutes ferait
	// croître le fichier d'état sans borne ; en oublier rend possible le
	// réimport, en fin de journal, des entrées les plus anciennes d'une
	// conversation qui en compte plus que la borne. La borne par défaut
	// dépasse de loin une conversation ordinaire.
	MaxKeys int
}

func (r *Retention) defaults() {
	if r.MaxAge == 0 {
		r.MaxAge = DefaultMaxAge
	}
	if r.MaxBytes == 0 {
		r.MaxBytes = DefaultMaxBytes
	}
	if r.EndedTTL == 0 {
		r.EndedTTL = DefaultEndedTTL
	}
	if r.Interval == 0 {
		r.Interval = DefaultPurgeInterval
	}
	if r.MaxKeys == 0 {
		r.MaxKeys = DefaultMaxKeys
	}
}

func (r *Registry) retentionLoop() {
	t := time.NewTicker(r.opts.Retention.Interval)
	defer t.Stop()
	for {
		r.Purge()
		select {
		case <-r.stop:
			return
		case <-t.C:
		}
	}
}

// Purge applique la rétention : elle efface les sessions terminées depuis
// trop longtemps et raccourcit les journaux trop vieux ou trop gros.
func (r *Registry) Purge() {
	r.purging.Lock()
	defer r.purging.Unlock()
	r.mu.Lock()
	ids := make([]string, 0, len(r.sessions))
	for id := range r.sessions {
		ids = append(ids, id)
	}
	r.mu.Unlock()
	for _, id := range ids {
		if err := r.purgeSession(id); err != nil {
			r.opts.Logger.Error("purge du journal impossible", "session", id, "err", err)
		}
	}
}

func (r *Registry) purgeSession(id string) error {
	ret := r.opts.Retention
	now := r.opts.Now()
	r.mu.Lock()
	e, ok := r.sessions[id]
	if !ok || r.closed {
		r.mu.Unlock()
		return nil
	}
	if e.info.State == proto.StateEnded && ret.EndedTTL > 0 && now.Sub(e.info.LastActivity) > ret.EndedTTL {
		defer r.mu.Unlock()
		return r.deleteSession(e)
	}
	r.mu.Unlock()

	// Le journal avant la coupe ne change plus : la recherche se fait hors
	// du verrou, seule la coupe elle-même touche au stockage.
	cut, forced, err := r.cutPoint(id, now)
	if err != nil {
		return err
	}
	if cut != 0 {
		if err := r.opts.Store.Trim(id, cut); err != nil {
			return err
		}
		r.mu.Lock()
		if e, ok := r.sessions[id]; ok && e.info.FirstSeq < cut {
			e.info.FirstSeq = cut
		}
		r.mu.Unlock()
		if forced {
			r.opts.Logger.Warn("journal coupé au milieu d'un message resté ouvert", "session", id, "first_seq", cut)
		} else {
			r.opts.Logger.Debug("journal purgé", "session", id, "first_seq", cut)
		}
	}
	if ret.MaxKeys > 0 {
		first, _, err := r.opts.Store.Bounds(id)
		if err != nil {
			return err
		}
		n, err := r.opts.Store.PruneKeys(id, ret.MaxKeys, first)
		if err != nil {
			return err
		}
		if n > 0 {
			r.opts.Logger.Info("clés d'historique oubliées", "session", id, "keys", n)
		}
	}
	return nil
}

// deleteSession efface une session terminée, sous le verrou.
func (r *Registry) deleteSession(e *entry) error {
	id := e.info.ID
	if err := r.opts.Store.DeleteSession(id); err != nil {
		return err
	}
	delete(r.sessions, id)
	key := agentKey{e.info.Agent.Name, e.info.AgentSessionID}
	if r.active[key] == id {
		delete(r.active, key)
	}
	for s := range e.subs {
		r.dropSub(e, s, errorf(proto.CodeUnknownSession, "session %s effacée après son délai de conservation", id))
	}
	r.opts.Logger.Info("session terminée effacée", "session", id)
	return nil
}

// cutPoint rend le premier numéro à garder pour respecter la rétention, ou
// 0 s'il n'y a rien à purger.
//
// La coupe tombe entre deux messages : jamais après le début d'un message ou
// d'un appel d'outil dont la suite est gardée. Elle recule donc au besoin
// jusqu'au début du message en cours, quitte à garder un peu plus que la
// borne : un client ne reçoit pas les derniers fragments d'un message sans
// son début (F12-15).
//
// Un message peut rester ouvert indéfiniment (adaptateur qui n'envoie plus
// sa fin sans se déconnecter). Ce recul est donc borné : quand ce qu'il
// garderait dépasse deux fois la borne de taille, ou remonte au-delà de deux
// fois la borne d'âge, la coupe se fait quand même à la borne (forced). Un
// client qui reprend avant la coupe reçoit alors la lacune (Subscribed.Gap).
//
// Les tailles viennent du stockage, sans réencodage.
func (r *Registry) cutPoint(id string, now time.Time) (cut uint64, forced bool, err error) {
	ret := r.opts.Retention
	st := r.opts.Store
	first, last, err := st.Bounds(id)
	if err != nil || first == 0 || first > last {
		return 0, false, err
	}
	size, err := st.Size(id)
	if err != nil {
		return 0, false, err
	}
	var cutoff, hardCutoff time.Time
	if ret.MaxAge > 0 {
		cutoff = now.Add(-ret.MaxAge)
		hardCutoff = now.Add(-2 * ret.MaxAge)
	}
	tooBig := func(remaining int64) bool { return ret.MaxBytes > 0 && remaining > ret.MaxBytes }
	tooOld := func(t time.Time) bool { return !cutoff.IsZero() && t.Before(cutoff) }
	// held : garder depuis le point sûr dépasserait la borne dure.
	held := func(safeRemaining int64, safeTime time.Time) bool {
		return (ret.MaxBytes > 0 && safeRemaining > 2*ret.MaxBytes) ||
			(!hardCutoff.IsZero() && safeTime.Before(hardCutoff))
	}

	head, err := st.ReadSized(id, first-1, 1)
	if err != nil || len(head) == 0 {
		return 0, false, err
	}
	if !tooBig(size) && !tooOld(head[0].Time) {
		return 0, false, nil
	}

	open := map[string]bool{}
	safe := first // dernier point de coupe sûr rencontré
	safeRemaining, safeTime := size, head[0].Time
	remaining := size
	next := first
	for next <= last {
		recs, err := st.ReadSized(id, next-1, 512)
		if err != nil {
			return 0, false, err
		}
		if len(recs) == 0 {
			break
		}
		for _, rec := range recs {
			if len(open) == 0 {
				safe, safeRemaining, safeTime = rec.Seq, remaining, rec.Time
			}
			if !tooBig(remaining) && !tooOld(rec.Time) {
				// Cible atteinte : tout ce qui précède peut partir.
				if safe < rec.Seq && held(safeRemaining, safeTime) {
					return rec.Seq, true, nil
				}
				return keepFrom(safe, first), false, nil
			}
			remaining -= rec.Size
			track(open, rec.Event)
			next = rec.Seq + 1
		}
	}
	// Tout le journal est à purger.
	if len(open) == 0 {
		return keepFrom(next, first), false, nil
	}
	if held(safeRemaining, safeTime) {
		return next, true, nil
	}
	return keepFrom(safe, first), false, nil
}

func keepFrom(safe, first uint64) uint64 {
	if safe <= first {
		return 0
	}
	return safe
}

// track tient l'ensemble des messages et appels d'outils ouverts.
func track(open map[string]bool, ev proto.Event) {
	switch ev.Kind {
	case proto.EventMessageStarted:
		open["m:"+ev.MessageID] = true
	case proto.EventMessageEnded:
		delete(open, "m:"+ev.MessageID)
	case proto.EventToolCallStarted:
		if ev.ToolCall != nil {
			open["t:"+ev.ToolCall.ID] = true
		}
	case proto.EventToolCallEnded:
		if ev.ToolCall != nil {
			delete(open, "t:"+ev.ToolCall.ID)
		}
	case proto.EventTurnEnded, proto.EventSessionEnded:
		// Un message resté ouvert ne finira plus : un adaptateur a pu
		// disparaître en plein message.
		clear(open)
	case proto.EventStateChanged:
		if ev.State == proto.StateIdle || ev.State == proto.StateEnded {
			clear(open)
		}
	}
}
