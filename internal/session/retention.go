package session

import (
	"sort"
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
	// DefaultMaxTotal : les journaux de toutes les sessions gardent ensemble
	// au plus 512 Mio d'événements encodés, soit 200 Mio environ sur le
	// disque une fois compressés.
	DefaultMaxTotal = 512 << 20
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
	// MaxBytes borne la taille du journal d'une session. Les tailles se
	// comptent en octets encodés, sans les événements que leur suite remplace
	// (Store.Pack) et avant compression : c'est ce qu'un client reçoit à sa
	// première synchronisation, et la borne ne dépend pas du compresseur.
	MaxBytes int64
	// MaxTotal borne la taille de tous les journaux ensemble. Au-delà, les
	// sessions terminées partent avant leur délai, les plus anciennes
	// d'abord ; si les autres dépassent encore la borne, chacune est ramenée
	// à une part égale.
	MaxTotal int64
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
	if r.MaxTotal == 0 {
		r.MaxTotal = DefaultMaxTotal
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
	r.Purge()
	for {
		select {
		case <-r.stop:
			return
		case id := <-r.packs:
			r.pack(id)
		case <-t.C:
			r.Purge()
		}
	}
}

// packEvery est le nombre d'événements après lequel un journal est rangé sans
// attendre la fin du tour : un tour peut durer des heures.
const packEvery = 500

// askPack demande le rangement du journal, sous le verrou : à la fin d'un tour,
// et de temps en temps pendant un long tour. Une demande qui ne trouve pas de
// place est abandonnée ; la prochaine, ou la purge, y pourvoit.
func (r *Registry) askPack(e *entry, kind string) {
	e.unpacked++
	switch kind {
	case proto.EventTurnEnded, proto.EventSessionEnded:
	case proto.EventMessageEnded, proto.EventToolCallEnded:
		if e.unpacked < packEvery {
			return
		}
	default:
		return
	}
	select {
	case r.packs <- e.info.ID:
		e.unpacked = 0
	default:
	}
}

// pack range le journal d'une session. Seule l'écriture finale retarde les
// événements des autres.
func (r *Registry) pack(id string) {
	r.purging.Lock()
	defer r.purging.Unlock()
	r.packLocked(id)
}

func (r *Registry) packLocked(id string) {
	r.mu.Lock()
	_, ok := r.sessions[id]
	ok = ok && !r.closed
	r.mu.Unlock()
	if !ok {
		return
	}
	n, err := r.opts.Store.Pack(id)
	if err != nil {
		r.opts.Logger.Error("rangement du journal impossible", "session", id, "err", err)
	} else if n > 0 {
		r.opts.Logger.Debug("journal rangé", "session", id, "dropped", n)
	}
}

// Purge applique la rétention : elle efface les sessions terminées depuis
// trop longtemps, range les journaux et raccourcit ceux qui sont trop vieux ou
// trop gros.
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
		r.packLocked(id)
		if err := r.purgeSession(id, r.opts.Retention.MaxBytes); err != nil {
			r.opts.Logger.Error("purge du journal impossible", "session", id, "err", err)
		}
	}
	r.purgeTotal()
}

// purgeTotal ramène l'ensemble des journaux sous MaxTotal.
func (r *Registry) purgeTotal() {
	limit := r.opts.Retention.MaxTotal
	if limit <= 0 {
		return
	}
	type journal struct {
		info proto.SessionInfo
		size int64
	}
	var ended, others []journal
	var total int64
	for _, info := range r.List() {
		size, err := r.opts.Store.Size(info.ID)
		if err != nil {
			continue
		}
		total += size
		if info.State == proto.StateEnded {
			ended = append(ended, journal{info, size})
		} else {
			others = append(others, journal{info, size})
		}
	}
	sort.SliceStable(ended, func(i, j int) bool { return ended[i].info.LastActivity.Before(ended[j].info.LastActivity) })
	for _, j := range ended {
		if total <= limit {
			return
		}
		r.mu.Lock()
		e, ok := r.sessions[j.info.ID]
		if !ok || r.closed {
			r.mu.Unlock()
			continue
		}
		err := r.deleteSession(e)
		r.mu.Unlock()
		if err != nil {
			r.opts.Logger.Error("effacement d'une session terminée impossible", "session", j.info.ID, "err", err)
			continue
		}
		total -= j.size
	}
	if total <= limit || len(others) == 0 {
		return
	}
	// Une part nulle voudrait dire sans borne.
	share := max(limit/int64(len(others)), 1)
	r.opts.Logger.Warn("journaux au-delà de la place totale : chacun est ramené à une part égale", "sessions", len(others), "share", share)
	for _, j := range others {
		if err := r.purgeSession(j.info.ID, share); err != nil {
			r.opts.Logger.Error("purge du journal impossible", "session", j.info.ID, "err", err)
		}
	}
}

// purgeSession applique la rétention à une session, dont le journal garde au
// plus maxBytes.
func (r *Registry) purgeSession(id string, maxBytes int64) error {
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
	cut, forced, err := r.cutPoint(id, now, maxBytes)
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
func (r *Registry) cutPoint(id string, now time.Time, maxBytes int64) (cut uint64, forced bool, err error) {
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
	tooBig := func(remaining int64) bool { return maxBytes > 0 && remaining > maxBytes }
	tooOld := func(t time.Time) bool { return !cutoff.IsZero() && t.Before(cutoff) }
	// held : garder depuis le point sûr dépasserait la borne dure.
	held := func(safeRemaining int64, safeTime time.Time) bool {
		return (maxBytes > 0 && safeRemaining > 2*maxBytes) ||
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
