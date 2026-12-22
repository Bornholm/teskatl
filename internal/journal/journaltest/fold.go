package journaltest

import (
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/bornholm/teskatl/proto"
)

// Fold replie des événements comme le fait l'application (Timeline.kt) et rend
// l'état des messages et des appels d'outils, dans l'ordre de leur début.
func Fold(events []proto.Event) string {
	type item struct{ kind, id, text, status string }
	items := map[string]*item{}
	var order []string
	for _, ev := range events {
		switch ev.Kind {
		case proto.EventMessageStarted:
			k := "m" + ev.MessageID
			if items[k] != nil {
				continue
			}
			items[k] = &item{kind: "message", id: ev.MessageID, text: text(ev.Content), status: "streaming"}
			order = append(order, k)
		case proto.EventMessageDelta:
			if m := items["m"+ev.MessageID]; m != nil && m.status == "streaming" && ev.Part != proto.PartThought {
				m.text += ev.Text
			}
		case proto.EventMessageEnded:
			if m := items["m"+ev.MessageID]; m != nil {
				for _, c := range ev.Content {
					if c.Type == proto.ContentText {
						m.text = text(ev.Content)
						break
					}
				}
				m.status = ev.Status
			}
		case proto.EventTurnEnded:
			for _, m := range items {
				if m.status == "streaming" {
					m.status = "closed"
				}
			}
		case proto.EventToolCallStarted:
			k := "t" + ev.ToolCall.ID
			if items[k] == nil {
				order = append(order, k)
			}
			items[k] = &item{kind: "tool", id: ev.ToolCall.ID, text: ev.ToolCall.Output, status: ev.ToolCall.Status}
		case proto.EventToolCallUpdated, proto.EventToolCallEnded:
			c := items["t"+ev.ToolCall.ID]
			if c == nil {
				continue
			}
			if ev.ToolCall.Output != "" {
				c.text = ev.ToolCall.Output
			}
			if ev.ToolCall.Status != "" {
				c.status = ev.ToolCall.Status
			}
		}
	}
	var b strings.Builder
	for _, k := range order {
		fmt.Fprintf(&b, "%+v\n", *items[k])
	}
	return b.String()
}

func text(cs []proto.Content) string {
	var out []string
	for _, c := range cs {
		if c.Type == proto.ContentText {
			out = append(out, c.Text)
		}
	}
	return strings.Join(out, "\n")
}

// Hard rend un journal difficile de turns tours : messages entrelacés avec des
// appels parallèles, réflexion avec et sans contenu final, fins sans texte,
// messages et appels jamais finis, mises à jour avec et sans sortie. La même
// graine donne le même journal.
func Hard(turns int, seed uint64) []proto.Event {
	rnd := rand.New(rand.NewPCG(seed, 1))
	var out []proto.Event
	add := func(ev proto.Event) { out = append(out, ev) }
	words := func(n int) string {
		var b strings.Builder
		for range n {
			fmt.Fprintf(&b, "mot%d ", rnd.IntN(500))
		}
		return b.String()
	}
	for n := range turns {
		turn := fmt.Sprintf("t%d", n)
		add(proto.Event{Kind: proto.EventTurnStarted, TurnID: turn})
		type message struct{ text, thought string }
		messages := map[string]*message{}
		tools := map[string]bool{}
		var ids []string
		for i := range 1 + rnd.IntN(4) {
			id := fmt.Sprintf("%s.m%d", turn, i)
			add(proto.Event{Kind: proto.EventMessageStarted, TurnID: turn, MessageID: id, Role: proto.RoleAgent, Key: id})
			messages[id] = &message{}
			ids = append(ids, id)
			call := fmt.Sprintf("%s.c%d", turn, i)
			for range rnd.IntN(60) {
				id := ids[rnd.IntN(len(ids))]
				m := messages[id]
				switch rnd.IntN(12) {
				case 0:
					if !tools[call] {
						tools[call] = true
						add(proto.Event{Kind: proto.EventToolCallStarted, TurnID: turn, ToolCall: &proto.ToolCall{ID: call, Name: "bash", Status: proto.ToolInProgress}})
					}
				case 1:
					if tools[call] {
						c := &proto.ToolCall{ID: call}
						if rnd.IntN(3) > 0 {
							c.Output = words(20)
							c.Truncated = rnd.IntN(4) == 0
						} else {
							c.Status = proto.ToolInProgress
						}
						add(proto.Event{Kind: proto.EventToolCallUpdated, TurnID: turn, ToolCall: c})
					}
				case 2, 3:
					s := words(3)
					m.thought += s
					add(proto.Event{Kind: proto.EventMessageDelta, TurnID: turn, MessageID: id, Part: proto.PartThought, Text: s})
				default:
					s := words(3)
					m.text += s
					add(proto.Event{Kind: proto.EventMessageDelta, TurnID: turn, MessageID: id, Part: proto.PartText, Text: s})
				}
			}
			if tools[call] && rnd.IntN(5) > 0 {
				c := &proto.ToolCall{ID: call, Status: proto.ToolCompleted}
				if rnd.IntN(3) > 0 {
					c.Output = words(40)
				}
				add(proto.Event{Kind: proto.EventToolCallEnded, TurnID: turn, ToolCall: c, Key: call})
			}
			if rnd.IntN(3) == 0 {
				continue // ce message finit plus tard, ou jamais
			}
			end := func(id string) {
				m := messages[id]
				ev := proto.Event{Kind: proto.EventMessageEnded, TurnID: turn, MessageID: id, Role: proto.RoleAgent, Status: proto.MessageComplete, Key: id}
				switch rnd.IntN(6) {
				case 0: // interruption : la fin ne redit rien
					ev.Status = proto.MessageCancelled
				case 1: // la réflexion n'est pas redite
					ev.Content = proto.TextContent(m.text)
				default:
					ev.Content = append([]proto.Content{{Type: proto.ContentThought, Text: m.thought}}, proto.TextContent(m.text)...)
				}
				add(ev)
			}
			k := rnd.IntN(len(ids))
			end(ids[k])
			ids = append(ids[:k:k], ids[k+1:]...)
			if len(ids) == 0 {
				ids = nil
				continue
			}
		}
		add(proto.Event{Kind: proto.EventTurnEnded, TurnID: turn, StopReason: proto.StopEndTurn})
	}
	return out
}
