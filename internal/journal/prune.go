// Package journal range un journal d'événements numérotés dans deux
// compartiments bbolt : les événements récents, un par clé, et les anciens,
// réunis en blocs compressés.
//
// Le démon (internal/store) et le téléphone (mobile) s'en servent tous deux.
// Le paquet ne connaît des valeurs que leur champ "event" : chacun garde sa
// propre enveloppe.
//
// En passant dans un bloc, le journal perd ce que la suite remplace : les
// fragments d'un message terminé, dont la fin porte le texte, et les mises à
// jour d'un appel d'outil suivies d'une plus récente ou de sa fin. Les numéros
// ont donc des trous. Ils sont volontaires, et un bloc garde le premier et le
// dernier numéro qu'il couvre : un trou ne se confond pas avec une purge.
package journal

import (
	"encoding/json"

	"github.com/bornholm/teskatl/proto"
)

// Entry est un événement gardé : son numéro et sa valeur encodée.
type Entry struct {
	Seq   uint64
	Value []byte
}

// toolSeen dit ce que la suite du journal redonne d'un appel d'outil.
type toolSeen struct{ ended, output, truncated, status bool }

// messageSeen dit ce que la fin d'un message porte.
type messageSeen struct{ text, thought bool }

// Superseded marque les événements que la suite de la liste remplace : replié
// sans eux, le journal donne le même état, y compris pour un lecteur qui en a
// déjà reçu une partie. pending est le rang du premier fragment dont le
// message peut encore finir, len(events) s'il n'y en a pas : il est trop tôt
// pour décider de son sort.
func Superseded(events []proto.Event) (drop []bool, pending int) {
	drop = make([]bool, len(events))
	pending = len(events)
	messages := map[string]messageSeen{}
	tools := map[string]toolSeen{}
	over := false
	for i := len(events) - 1; i >= 0; i-- {
		ev := &events[i]
		switch ev.Kind {
		case proto.EventTurnEnded, proto.EventSessionEnded:
			over = true
		case proto.EventStateChanged:
			over = over || ev.State == proto.StateIdle || ev.State == proto.StateEnded
		case proto.EventMessageStarted:
			delete(messages, ev.MessageID)
		case proto.EventMessageEnded:
			var m messageSeen
			for _, c := range ev.Content {
				m.text = m.text || c.Type == proto.ContentText && c.Text != ""
				m.thought = m.thought || c.Type == proto.ContentThought && c.Text != ""
			}
			messages[ev.MessageID] = m
		case proto.EventMessageDelta:
			m, ended := messages[ev.MessageID]
			if !ended && !over {
				pending = i
			}
			// Une fin sans texte (interruption, erreur) laisse aux
			// fragments ce qu'eux seuls portent.
			replaced := m.text
			if ev.Part == proto.PartThought {
				replaced = m.thought
			}
			drop[i] = replaced && ev.Key == "" && ev.Extra == nil
		case proto.EventToolCallStarted:
			if ev.ToolCall != nil {
				delete(tools, ev.ToolCall.ID)
			}
		case proto.EventToolCallEnded:
			if c := ev.ToolCall; c != nil {
				tools[c.ID] = toolSeen{ended: true, output: c.Output != "", status: true}
			}
		case proto.EventToolCallUpdated:
			c := ev.ToolCall
			if c == nil {
				continue
			}
			t := tools[c.ID]
			plain := c.Name == "" && c.Title == "" && c.Arguments == nil && ev.Key == "" && ev.Extra == nil
			drop[i] = plain && (c.Output == "" || t.output) && (c.Status == "" || t.status) &&
				(!c.Truncated || t.ended || t.truncated)
			t.output = t.output || c.Output != ""
			t.status = t.status || c.Status != ""
			t.truncated = t.truncated || c.Truncated
			tools[c.ID] = t
		}
	}
	return drop, pending
}

// eventOf lit l'événement d'une valeur. Une valeur illisible n'a pas de type :
// elle est gardée telle quelle, et c'est sa lecture qui le signalera.
func eventOf(v []byte) proto.Event {
	var x struct {
		Event proto.Event `json:"event"`
	}
	if json.Unmarshal(v, &x) != nil {
		return proto.Event{}
	}
	return x.Event
}
