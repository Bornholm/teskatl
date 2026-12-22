package session

import (
	"time"

	"github.com/bornholm/teskatl/proto"
)

// openedAt rend une copie du dialogue, datée par le démon.
func openedAt(p *proto.LocalPrompt, now time.Time) *proto.LocalPrompt {
	if p == nil {
		return nil
	}
	cp := *p
	now = now.UTC()
	cp.OpenedAt = &now
	return &cp
}

// adoptLocalPrompt reprend le dialogue local annoncé à une reconnexion : il
// fait foi. Sur le même flux (replay), l'adaptateur renvoie lui-même les
// événements que le démon a manqués. Sur un autre, un écart est journalisé
// ici, pour les clients qui ne suivent que les événements.
func (r *Registry) adoptLocalPrompt(e *entry, p *proto.LocalPrompt, replay bool) {
	had := e.info.LocalPrompt != nil
	if p == nil || !had {
		e.info.LocalPrompt = openedAt(p, r.opts.Now())
	}
	if replay || had == (p != nil) {
		return
	}
	ev := proto.Event{Kind: proto.EventLocalPromptClosed, Origin: &proto.Origin{Kind: proto.OriginDaemon}}
	if p != nil {
		ev.Kind, ev.LocalPrompt = proto.EventLocalPromptOpened, e.info.LocalPrompt
	}
	r.append(e, ev, nil)
}
