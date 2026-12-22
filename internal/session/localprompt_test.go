package session

import (
	"testing"

	"github.com/bornholm/teskatl/proto"
)

func TestLocalPromptFollowsAdapter(t *testing.T) {
	r := newRegistry(t, Options{})
	open := func(stream string, p *proto.LocalPrompt) (proto.SessionInfo, *fakeAdapter) {
		t.Helper()
		h := hello("x")
		h.Stream, h.LocalPrompt = stream, p
		a := &fakeAdapter{}
		s, _, err := r.Open(h, a)
		must(t, err)
		return s, a
	}
	s, a := open("s1", nil)
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventTurnStarted, TurnID: "t1"}))
	if err := r.Publish(s.ID, a, proto.Event{Kind: proto.EventLocalPromptOpened}); err == nil {
		t.Fatal("dialogue sans description accepté")
	}
	must(t, r.Publish(s.ID, a, proto.Event{Kind: proto.EventLocalPromptOpened, LocalPrompt: &proto.LocalPrompt{Kind: proto.PromptSelect, Title: "Lequel ?"}}))
	got, _ := r.Get(s.ID)
	if got.LocalPrompt == nil || got.LocalPrompt.Title != "Lequel ?" || got.LocalPrompt.OpenedAt == nil || got.State != proto.StateRunning {
		t.Fatalf("session %+v", got)
	}
	// Une autre instance de l'adaptateur, sans dialogue : il est clos, dans
	// le journal aussi.
	_, b := open("s2", nil)
	if got, _ = r.Get(s.ID); got.LocalPrompt != nil {
		t.Fatalf("session %+v", got)
	}
	recs, err := r.opts.Store.Read(s.ID, 0, 1000)
	must(t, err)
	closed := false
	for _, rec := range recs {
		closed = closed || rec.Event.Kind == proto.EventLocalPromptClosed
	}
	if !closed {
		t.Fatal("fermeture absente du journal")
	}
	// La fin de la session le retire.
	must(t, r.Publish(s.ID, b, proto.Event{Kind: proto.EventLocalPromptOpened, LocalPrompt: &proto.LocalPrompt{Kind: proto.PromptOther}}))
	r.End(s.ID, b, proto.EndClosed)
	if got, _ = r.Get(s.ID); got.LocalPrompt != nil {
		t.Fatalf("session terminée %+v", got)
	}
}
