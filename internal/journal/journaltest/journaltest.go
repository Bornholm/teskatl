// Package journaltest vérifie, dans les tests, qu'un journal reçu est entier
// alors que ses numéros peuvent avoir des trous (voir internal/journal).
package journaltest

import (
	"fmt"

	"github.com/bornholm/teskatl/internal/journal"
	"github.com/bornholm/teskatl/proto"
)

// Holes vérifie une suite d'événements reçue après le curseur after : des
// numéros croissants, sans doublon, et aucun trou que la suite n'explique pas
// (fin d'un message avec son contenu, mise à jour ou fin d'un appel d'outil).
func Holes(recs []proto.Record, after uint64) error {
	explained := 0
	for i, r := range recs {
		ev := r.Event
		switch ev.Kind {
		case proto.EventMessageEnded:
			if len(ev.Content) > 0 {
				explained = i + 1
			}
		case proto.EventToolCallUpdated, proto.EventToolCallEnded:
			explained = i + 1
		}
	}
	for i, r := range recs {
		if r.Seq <= after {
			return fmt.Errorf("position %d : numéro %d après %d, doublon", i, r.Seq, after)
		}
		if r.Seq != after+1 && i >= explained {
			return fmt.Errorf("position %d : numéro %d après %d, trou inexpliqué", i, r.Seq, after)
		}
		after = r.Seq
	}
	return nil
}

// Same vérifie que got est le journal full, rangé en tout ou partie : il n'y
// manque que des événements que leur suite remplace. got peut continuer
// au-delà de full.
func Same(full, got []proto.Record) error {
	events := make([]proto.Event, len(full))
	for i, r := range full {
		events[i] = r.Event
	}
	drop, _ := journal.Superseded(events)
	n := 0
	for i, r := range full {
		if n < len(got) && got[n].Seq == r.Seq {
			if got[n].Event.Kind != r.Event.Kind {
				return fmt.Errorf("événement %d devenu %s au lieu de %s", r.Seq, got[n].Event.Kind, r.Event.Kind)
			}
			n++
			continue
		}
		if !drop[i] {
			return fmt.Errorf("événement %d (%s) absent", r.Seq, r.Event.Kind)
		}
	}
	return nil
}
