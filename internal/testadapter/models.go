package testadapter

import (
	"slices"

	"github.com/bornholm/teskatl/proto"
)

// models sont les modèles scénarisés. Le dernier est connu mais sans
// authentification : il n'est pas listé.
var models = []proto.ModelInfo{
	{ID: "scripted/echo", Name: "Echo", Provider: "scripted", Images: true, Reasoning: true, Context: 200000, Favorite: true},
	{ID: "scripted/mini", Name: "Mini", Provider: "scripted", Context: 32000},
}

const lockedModel = "scripted/locked"

var levels = []string{"off", "low", "high"}

func (a *Adapter) onListModels(m *proto.ListModels) {
	_ = a.w.Write(&proto.Models{ID: m.ID, Models: models, Total: len(models)})
}

func (a *Adapter) onSetModel(m *proto.SetModel) {
	reject := func(code, msg string) {
		_ = a.w.Write(&proto.CommandAck{CommandID: m.CommandID, Status: proto.AckRejected, Code: code, Message: msg})
	}
	if m.Model == lockedModel {
		reject(proto.CodeModelUnavailable, "pas d'authentification pour ce modèle")
		return
	}
	i := slices.IndexFunc(models, func(mi proto.ModelInfo) bool { return mi.ID == m.Model })
	if i < 0 {
		reject(proto.CodeUnknownModel, "modèle inconnu : "+m.Model)
		return
	}
	st := a.state
	st.mu.Lock()
	changed := st.model != m.Model
	st.model = m.Model
	st.level = "low"
	st.mu.Unlock()
	if changed {
		a.publishModel(m.Origin, m.CommandID)
	}
	_ = a.w.Write(&proto.CommandAck{CommandID: m.CommandID, Status: proto.AckAccepted})
}

func (a *Adapter) onSetReasoning(m *proto.SetReasoning) {
	st := a.state
	st.mu.Lock()
	known := st.reasoning() != nil && slices.Contains(levels, m.Level)
	if known {
		st.level = m.Level
	}
	st.mu.Unlock()
	if !known {
		_ = a.w.Write(&proto.CommandAck{CommandID: m.CommandID, Status: proto.AckRejected, Code: proto.CodeUnknownLevel, Message: "niveau inconnu"})
		return
	}
	a.publishModel(m.Origin, m.CommandID)
	_ = a.w.Write(&proto.CommandAck{CommandID: m.CommandID, Status: proto.AckAccepted})
}

func (a *Adapter) onSetTitle(m *proto.SetTitle) {
	o := proto.Origin{Kind: proto.OriginClient}
	if m.Origin != nil {
		o = *m.Origin
	}
	o.CommandID = m.CommandID
	_ = a.Emit(proto.Event{Kind: proto.EventSessionUpdated, Title: m.Title, Origin: &o})
	_ = a.w.Write(&proto.CommandAck{CommandID: m.CommandID, Status: proto.AckAccepted})
}

func (a *Adapter) publishModel(origin *proto.Origin, commandID string) {
	st := a.state
	st.mu.Lock()
	ev := proto.Event{Kind: proto.EventSessionUpdated, Model: st.model, Reasoning: st.reasoning(), Capabilities: st.caps(a.cfg.Capabilities)}
	st.mu.Unlock()
	if ev.Reasoning == nil {
		ev.Reasoning = &proto.Reasoning{Levels: []string{}}
	}
	o := proto.Origin{Kind: proto.OriginClient}
	if origin != nil {
		o = *origin
	}
	o.CommandID = commandID
	ev.Origin = &o
	_ = a.Emit(ev)
}

func (st *sessionState) info() proto.ModelInfo {
	for _, m := range models {
		if m.ID == st.model {
			return m
		}
	}
	return proto.ModelInfo{}
}

func (st *sessionState) reasoning() *proto.Reasoning {
	if !st.info().Reasoning {
		return nil
	}
	return &proto.Reasoning{Level: st.level, Levels: levels}
}

// caps rend les capacités, dont "images" selon le modèle.
func (st *sessionState) caps(base []string) []string {
	out := slices.Clone(base)
	if slices.Contains(base, proto.CapModels) && st.info().Images {
		out = append(out, proto.CapImages)
	}
	return out
}
