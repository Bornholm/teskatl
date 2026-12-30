package conformance

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

func (s *scenario) setModel(t *testing.T, id string) proto.CommandAck {
	t.Helper()
	acks, err := s.client.SetModel(proto.SetModel{CommandID: newCommandID("model"), SessionID: s.info.ID, Model: id})
	if err != nil {
		t.Fatal(err)
	}
	return finalAck(t, acks, s.opts.Timeout)
}

// modelChanged attend un changement publié par un client et vérifie que la
// session le porte.
func (s *scenario) modelChanged(t *testing.T, what string, match func(proto.Event) bool) proto.SessionInfo {
	t.Helper()
	rec := s.col.until(t, s.opts.Timeout, what, func(r proto.Record) bool {
		return r.Event.Kind == proto.EventSessionUpdated && match(r.Event)
	})
	if o := rec.Event.Origin; o == nil || o.Kind != proto.OriginClient || o.Client != clientName || o.CommandID == "" {
		t.Errorf("origine du changement : %+v", o)
	}
	info, _ := s.env.Registry.Get(s.info.ID)
	return info
}

// changeModel liste les modèles, en change, puis revient au premier ; si le
// modèle a un raisonnement réglable, il en change aussi.
func (s *scenario) changeModel(t *testing.T) {
	list, err := s.client.Models(context.Background(), proto.ListModels{SessionID: s.info.ID})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := s.env.Registry.Get(s.info.ID)
	i := slices.IndexFunc(list.Models, func(m proto.ModelInfo) bool { return m.Current })
	if i < 0 || list.Models[i].ID != before.Model {
		t.Fatalf("modèle courant %q absent de la liste, ou mal marqué : %+v", before.Model, list.Models)
	}
	current := list.Models[i]
	found, err := s.client.Models(context.Background(), proto.ListModels{SessionID: s.info.ID, Query: strings.ToUpper(current.ID), Limit: 1})
	if err != nil || len(found.Models) != 1 || found.Total < 1 {
		t.Errorf("recherche de %s : %+v %v", current.ID, found, err)
	}
	if ack := s.setModel(t, "aucun/modele-de-ce-nom"); ack.Status != proto.AckRejected || ack.Code != proto.CodeUnknownModel {
		t.Errorf("modèle inconnu : %+v", ack)
	}
	j := slices.IndexFunc(list.Models, func(m proto.ModelInfo) bool { return !m.Current })
	if j < 0 {
		t.Skip("un seul modèle utilisable")
	}
	for _, m := range []proto.ModelInfo{list.Models[j], current} {
		if ack := s.setModel(t, m.ID); ack.Status != proto.AckAccepted {
			t.Fatalf("%s : %+v", m.ID, ack)
		}
		info := s.modelChanged(t, "changement de modèle", func(ev proto.Event) bool { return ev.Model != "" })
		if info.Model != m.ID {
			// Un alias : la liste donne le modèle qu'il désigne.
			after, err := s.client.Models(context.Background(), proto.ListModels{SessionID: s.info.ID})
			if err != nil || !slices.ContainsFunc(after.Models, func(c proto.ModelInfo) bool { return c.Current && c.ID == info.Model }) {
				t.Errorf("%s a donné %s, absent de la liste : %+v %v", m.ID, info.Model, after, err)
			}
		}
		if info.HasCapability(proto.CapImages) != m.Images || (info.Reasoning != nil) != m.Reasoning {
			t.Errorf("session après %+v : modèle %s, raisonnement %+v, capacités %v", m, info.Model, info.Reasoning, info.Capabilities)
		}
	}
	info, _ := s.env.Registry.Get(s.info.ID)
	if info.Reasoning == nil || !info.HasCapability(proto.CapReasoning) {
		return
	}
	level := info.Reasoning.Level
	for _, l := range info.Reasoning.Levels {
		if l != info.Reasoning.Level {
			level = l
		}
	}
	for l, want := range map[string]string{"niveau-inconnu": proto.AckRejected, level: proto.AckAccepted} {
		acks, err := s.client.SetReasoning(proto.SetReasoning{CommandID: newCommandID("level"), SessionID: s.info.ID, Level: l})
		if err != nil {
			t.Fatal(err)
		}
		if ack := finalAck(t, acks, s.opts.Timeout); ack.Status != want || want == proto.AckRejected && ack.Code != proto.CodeUnknownLevel {
			t.Errorf("niveau %s : %+v", l, ack)
		}
	}
	if level == info.Reasoning.Level {
		return
	}
	info = s.modelChanged(t, "changement de niveau", func(ev proto.Event) bool { return ev.Reasoning != nil && ev.Reasoning.Level == level })
	if info.Reasoning == nil || info.Reasoning.Level != level {
		t.Errorf("niveau de la session : %+v, attendu %s", info.Reasoning, level)
	}
}

// changeTitle renomme la session deux fois ; un titre vide est refusé.
func (s *scenario) changeTitle(t *testing.T) {
	for title, want := range map[string]string{" \n": "", "Refonte du menu": "Refonte du menu", "  Été :\nla suite ": "Été : la suite"} {
		acks, err := s.client.SetTitle(proto.SetTitle{CommandID: newCommandID("title"), SessionID: s.info.ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			checkRejected(t, acks, s.opts.Timeout, proto.CodeBadRequest)
			continue
		}
		if ack := finalAck(t, acks, s.opts.Timeout); ack.Status != proto.AckAccepted {
			t.Fatalf("%q : %+v", title, ack)
		}
		if info := s.modelChanged(t, "changement de titre", func(ev proto.Event) bool { return ev.Title == want }); info.Title != want {
			t.Errorf("titre de la session : %q, attendu %q", info.Title, want)
		}
	}
}
