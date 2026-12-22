package conformance

import (
	"testing"

	"github.com/bornholm/teskatl/proto"
)

// localPrompt joue une instruction qui ouvre un dialogue dans l'interface
// locale (Options.LocalPrompt) : il est signalé, dans la session et dans le
// journal, puis fermé avant la fin du tour.
func localPrompt(t *testing.T, s *scenario) {
	start := len(s.col.all)
	s.prompt(t, s.opts.LocalPrompt)
	opened := s.col.until(t, s.opts.Timeout, "ouverture du dialogue", kindIs(proto.EventLocalPromptOpened)).Event.LocalPrompt
	if opened == nil || opened.Kind == "" || opened.Title == "" || opened.OpenedAt == nil {
		t.Fatalf("dialogue mal décrit : %+v", opened)
	}
	if info, _ := s.env.Registry.Get(s.info.ID); info.LocalPrompt == nil || info.LocalPrompt.Title != opened.Title || info.State != proto.StateRunning {
		t.Errorf("dialogue absent de la session, à l'état %s : %+v", info.State, info.LocalPrompt)
	}
	s.col.until(t, s.opts.Timeout, "fin du tour", kindIs(proto.EventTurnEnded))
	n := map[string]int{}
	for _, r := range s.col.all[start:] {
		n[r.Event.Kind]++
	}
	if n[proto.EventLocalPromptOpened] != 1 || n[proto.EventLocalPromptClosed] != 1 {
		t.Errorf("%d ouvertures et %d fermetures, une de chaque attendue", n[proto.EventLocalPromptOpened], n[proto.EventLocalPromptClosed])
	}
	if info, _ := s.env.Registry.Get(s.info.ID); info.LocalPrompt != nil {
		t.Errorf("dialogue encore signalé : %+v", info.LocalPrompt)
	}
}
