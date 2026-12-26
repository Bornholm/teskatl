package session

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bornholm/teskatl/proto"
)

// Modèle et niveau de raisonnement. Le registre demande la liste à
// l'adaptateur quand un client la veut, la filtre et la découpe, et transmet
// les changements. Il ne garde que ce que la session utilise.

const (
	// modelsTimeout borne l'attente de la liste.
	modelsTimeout = 10 * time.Second
	maxModels     = 5000
	maxLevels     = 32
)

// modelsCall est une demande de liste en cours auprès d'un adaptateur ; les
// clients qui la veulent en même temps la partagent.
type modelsCall struct {
	id   string
	done chan struct{}
	list []proto.ModelInfo
	// timer borne l'attente ; endModels l'arrête.
	timer *time.Timer
	err   error
}

// ListModels rend une page des modèles d'une session. L'appel attend la
// réponse de l'adaptateur, modelsTimeout au plus.
func (r *Registry) ListModels(q proto.ListModels) (*proto.Models, error) {
	r.mu.Lock()
	e, ok := r.sessions[q.SessionID]
	if !ok {
		r.mu.Unlock()
		return nil, errorf(proto.CodeUnknownSession, "session inconnue : %s", q.SessionID)
	}
	if r.closed {
		r.mu.Unlock()
		return nil, errorf(proto.CodeSessionUnavailable, "le démon s'arrête")
	}
	if code, msg := checkLive(e); code != "" {
		r.mu.Unlock()
		return nil, errorf(code, "%s", msg)
	}
	if !e.info.HasCapability(proto.CapModels) {
		r.mu.Unlock()
		return nil, errorf(proto.CodeCapabilityMissing, "la session ne déclare pas la capacité %s", proto.CapModels)
	}
	call, a := e.models, e.adapter
	first := call == nil
	if first {
		r.modelsN++
		call = &modelsCall{id: "models-" + strconv.FormatUint(r.modelsN, 10), done: make(chan struct{})}
		e.models = call
		call.timer = time.AfterFunc(modelsTimeout, func() {
			r.finishModels(e, call, nil, errorf(proto.CodeCommandTimeout, "l'agent n'a pas donné ses modèles à temps"))
		})
	}
	r.mu.Unlock()
	if first {
		if err := a.Send(&proto.ListModels{ID: call.id}); err != nil {
			r.finishModels(e, call, nil, errorf(proto.CodeSessionUnavailable, "transmission à l'adaptateur impossible : %v", err))
		}
	}
	<-call.done
	if call.err != nil {
		return nil, call.err
	}
	return page(call.list, q), nil
}

// page filtre et découpe une liste.
func page(list []proto.ModelInfo, q proto.ListModels) *proto.Models {
	limit := q.Limit
	if limit <= 0 {
		limit = proto.DefaultModelsLimit
	}
	limit = min(limit, proto.MaxModelsLimit)
	offset := max(q.Offset, 0)
	out := &proto.Models{ID: q.ID, Models: []proto.ModelInfo{}, Offset: offset}
	for _, m := range list {
		if !m.Matches(q.Query) {
			continue
		}
		if out.Total >= offset && len(out.Models) < limit {
			out.Models = append(out.Models, m)
		}
		out.Total++
	}
	return out
}

// finishModels rend le résultat d'une demande à ceux qui l'attendent.
func (r *Registry) finishModels(e *entry, call *modelsCall, list []proto.ModelInfo, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e.endModels(call, list, err)
}

func (e *entry) endModels(call *modelsCall, list []proto.ModelInfo, err error) {
	if call == nil || e.models != call {
		return
	}
	e.models = nil
	call.timer.Stop()
	call.list, call.err = list, err
	close(call.done)
}

// Models reçoit la liste d'un adaptateur. Une réponse que personne n'attend
// plus est ignorée.
func (r *Registry) Models(sessionID string, a Adapter, m proto.Models) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.current(sessionID, a)
	if err != nil {
		return err
	}
	if e.models == nil || e.models.id != m.ID {
		return nil
	}
	list := make([]proto.ModelInfo, 0, min(len(m.Models), maxModels))
	for _, mi := range m.Models {
		if mi.ID == "" || len(mi.ID) > maxLine || clip(mi.ID, maxLine, false) != mi.ID {
			continue
		}
		if len(list) == maxModels {
			break
		}
		mi.Name, mi.Provider = clip(mi.Name, maxID, false), clip(mi.Provider, maxID, false)
		mi.Context = max(mi.Context, 0)
		// Le modèle courant est celui de la session.
		mi.Current = mi.ID == e.info.Model
		list = append(list, mi)
	}
	e.endModels(e.models, list, nil)
	return nil
}

// SetModel soumet un changement de modèle. Les accusés passent par notify,
// comme pour Submit ; la session ne change qu'à réception du
// session_updated de l'adaptateur.
func (r *Registry) SetModel(p proto.SetModel, origin proto.Origin, notify Notify) {
	out := p
	out.SessionID, out.Origin = "", &origin
	r.submit(submission{
		sessionID: p.SessionID, commandID: p.CommandID, notify: notify, out: &out,
		check: func(e *entry) (string, string, *proto.Resolution) {
			if strings.TrimSpace(p.Model) == "" {
				return proto.CodeBadRequest, "changement sans modèle", nil
			}
			code, msg := checkSetting(e, proto.CapModels)
			return code, msg, nil
		},
	})
}

// SetReasoning soumet un changement de niveau de raisonnement.
func (r *Registry) SetReasoning(p proto.SetReasoning, origin proto.Origin, notify Notify) {
	out := p
	out.SessionID, out.Origin = "", &origin
	r.submit(submission{
		sessionID: p.SessionID, commandID: p.CommandID, notify: notify, out: &out,
		check: func(e *entry) (string, string, *proto.Resolution) {
			if code, msg := checkSetting(e, proto.CapReasoning); code != "" {
				return code, msg, nil
			}
			if e.info.Reasoning == nil || !slices.Contains(e.info.Reasoning.Levels, p.Level) {
				return proto.CodeUnknownLevel, "le modèle courant n'accepte pas ce niveau de raisonnement", nil
			}
			return "", "", nil
		},
	})
}

// SetTitle soumet un changement de titre, aux mêmes conditions que SetModel.
func (r *Registry) SetTitle(p proto.SetTitle, origin proto.Origin, notify Notify) {
	out := p
	out.SessionID, out.Origin = "", &origin
	out.Title = strings.TrimSpace(line(p.Title))
	r.submit(submission{
		sessionID: p.SessionID, commandID: p.CommandID, notify: notify, out: &out,
		check: func(e *entry) (string, string, *proto.Resolution) {
			if out.Title == "" {
				return proto.CodeBadRequest, "titre vide", nil
			}
			if utf8.RuneCountInString(out.Title) > proto.MaxTitle {
				return proto.CodeBadRequest, "titre trop long", nil
			}
			code, msg := checkSetting(e, proto.CapTitle)
			return code, msg, nil
		},
	})
}

func checkSetting(e *entry, capability string) (code, msg string) {
	if code, msg := checkLive(e); code != "" {
		return code, msg
	}
	if !e.info.HasCapability(capability) {
		return proto.CodeCapabilityMissing, "la session ne déclare pas la capacité " + capability
	}
	return "", ""
}

// cleanReasoning borne un réglage du raisonnement ; nil pour un modèle qui
// n'en a pas.
func cleanReasoning(in *proto.Reasoning) *proto.Reasoning {
	if in == nil {
		return nil
	}
	out := &proto.Reasoning{Level: in.Level}
	for _, l := range in.Levels {
		if validID(l) && len(out.Levels) < maxLevels && !slices.Contains(out.Levels, l) {
			out.Levels = append(out.Levels, l)
		}
	}
	if len(out.Levels) == 0 || !slices.Contains(out.Levels, in.Level) {
		return nil
	}
	return out
}
