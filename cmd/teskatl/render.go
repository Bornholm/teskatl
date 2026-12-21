package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/bornholm/teskatl/proto"
)

// renderer affiche les événements d'une session pour un humain. Il ne
// connaît que le modèle commun et ignore les types qu'il ne connaît pas.
type renderer struct {
	w     io.Writer
	color bool
	// midLine indique une ligne de fragments en cours, sans saut final.
	midLine bool
	// streamed retient les messages dont des fragments ont été affichés, et
	// la partie du dernier fragment.
	streamed map[string]string
	current  string
	tools    map[string]string
}

func newRenderer(w io.Writer, color bool) *renderer {
	return &renderer{w: w, color: color, streamed: map[string]string{}, tools: map[string]string{}}
}

const (
	ansiDim    = "\x1b[2m"
	ansiBold   = "\x1b[1m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
	ansiReset  = "\x1b[0m"
)

func (r *renderer) paint(style, s string) string {
	if !r.color || style == "" {
		return s
	}
	return style + s + ansiReset
}

// endLine termine une ligne de fragments en cours.
func (r *renderer) endLine() {
	if r.midLine {
		fmt.Fprintln(r.w)
		r.midLine = false
	}
	r.current = ""
}

func (r *renderer) line(style, format string, args ...any) {
	r.endLine()
	fmt.Fprintln(r.w, r.paint(style, fmt.Sprintf(format, args...)))
}

func (r *renderer) header(s proto.SessionInfo) {
	agent := s.Agent.Name
	if s.Agent.Version != "" {
		agent += " " + s.Agent.Version
	}
	r.line(ansiBold, "Session %s · %s · %s", s.ID, agent, shortPath(s.Cwd))
	details := []string{"état : " + stateLabel(s.State)}
	if s.Model != "" {
		details = append(details, "modèle : "+s.Model)
	}
	if len(s.Capabilities) > 0 {
		details = append(details, "capacités : "+strings.Join(s.Capabilities, ", "))
	}
	r.line(ansiDim, "%s", strings.Join(details, " · "))
}

func contentText(cs []proto.Content, withThoughts bool) string {
	var parts []string
	for _, c := range cs {
		switch c.Type {
		case proto.ContentText:
			parts = append(parts, c.Text)
		case proto.ContentImage:
			parts = append(parts, "[image "+c.MimeType+"]")
		case proto.ContentThought:
			if withThoughts {
				parts = append(parts, "(réflexion) "+c.Text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func originLabel(o *proto.Origin) string {
	if o == nil {
		return ""
	}
	switch o.Kind {
	case proto.OriginLocalUI:
		return " [interface locale]"
	case proto.OriginClient:
		if o.Client != "" {
			return " [" + o.Client + "]"
		}
		return " [client]"
	}
	return ""
}

// record affiche un événement.
func (r *renderer) record(rec proto.Record) {
	ev := rec.Event
	switch ev.Kind {
	case proto.EventStateChanged:
		r.line(ansiDim, "· %s", stateLabel(ev.State))
	case proto.EventSessionEnded:
		r.line(ansiBold, "■ session terminée (%s)", ev.Reason)
	case proto.EventSessionLinked:
		if ev.Link != nil {
			target := ev.Link.SessionID
			if target == "" {
				target = ev.Link.AgentSessionID
			}
			r.line(ansiDim, "· liée à %s (%s)", target, ev.Link.Relation)
		}
	case proto.EventSessionUpdated:
		if ev.Model != "" {
			r.line(ansiDim, "· modèle : %s", ev.Model)
		}
		if ev.Title != "" {
			r.line(ansiDim, "· titre : %s", ev.Title)
		}
	case proto.EventTurnStarted:
		r.line(ansiDim, "── tour %s", ev.TurnID)
	case proto.EventTurnEnded:
		msg := "── fin du tour (" + ev.StopReason + ")"
		style := ansiDim
		if ev.Error != "" {
			msg += " : " + ev.Error
			style = ansiRed
		}
		r.line(style, "%s", msg)
	case proto.EventMessageStarted:
		if ev.Role == proto.RoleUser {
			r.line(ansiCyan, "› %s%s", indent(contentText(ev.Content, false)), originLabel(ev.Origin))
		}
	case proto.EventMessageDelta:
		r.delta(ev)
	case proto.EventMessageEnded:
		r.messageEnded(ev)
	case proto.EventToolCallStarted:
		if ev.ToolCall != nil {
			r.tools[ev.ToolCall.ID] = ev.ToolCall.Name
			r.line(ansiYellow, "⚙ %s %s", ev.ToolCall.Name, clip(string(ev.ToolCall.Arguments), 160))
		}
	case proto.EventToolCallEnded:
		if ev.ToolCall != nil {
			name := r.tools[ev.ToolCall.ID]
			if ev.ToolCall.Status == proto.ToolFailed {
				r.line(ansiRed, "  ✗ %s : %s", name, clip(firstLine(ev.ToolCall.Output), 160))
			} else {
				r.line(ansiGreen, "  ✓ %s %s", name, clip(firstLine(ev.ToolCall.Output), 120))
			}
		}
	case proto.EventHistoryGap:
		if ev.Missing > 0 {
			r.line(ansiYellow, "… %d événements manquants", ev.Missing)
		} else {
			r.line(ansiYellow, "… événements manquants")
		}
	default:
		// Type inconnu : ignoré (F20-11).
	}
}

func (r *renderer) delta(ev proto.Event) {
	if ev.Text == "" {
		return
	}
	part := ev.Part
	if part == "" {
		part = proto.PartText
	}
	key := ev.MessageID + "/" + part
	if r.current != key {
		r.endLine()
		if part == proto.PartThought {
			fmt.Fprint(r.w, r.paint(ansiDim, "(réflexion) "))
		} else {
			fmt.Fprint(r.w, r.paint(ansiBold, "● "))
		}
		r.current = key
	}
	style := ""
	if part == proto.PartThought {
		style = ansiDim
	}
	fmt.Fprint(r.w, r.paint(style, ev.Text))
	// Un fragment qui finit par un saut de ligne laisse la ligne close, mais
	// le message continue sans nouveau préfixe.
	r.midLine = !strings.HasSuffix(ev.Text, "\n")
	r.streamed[ev.MessageID] = part
}

func (r *renderer) messageEnded(ev proto.Event) {
	if ev.Role == proto.RoleUser {
		return
	}
	_, streamed := r.streamed[ev.MessageID]
	delete(r.streamed, ev.MessageID)
	if !streamed {
		// Sans fragments, le contenu final s'affiche en une fois.
		if text := contentText(ev.Content, false); text != "" {
			r.line("", "● %s", indent(text))
		}
	} else {
		r.endLine()
	}
	switch ev.Status {
	case proto.MessageCancelled:
		r.line(ansiYellow, "  (message interrompu)")
	case proto.MessageError:
		r.line(ansiRed, "  (erreur : %s)", ev.Error)
	}
}

func (r *renderer) ack(a proto.CommandAck) {
	switch a.Status {
	case proto.AckReceived:
		r.line(ansiDim, "  instruction reçue par le démon")
	case proto.AckAccepted:
		r.line(ansiDim, "  instruction acceptée par l'agent")
	case proto.AckRejected:
		r.line(ansiRed, "  instruction rejetée : %s (%s)", a.Message, a.Code)
	}
}

func indent(s string) string {
	return strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n  ")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// jsonLine écrit un message du contrat sur une ligne.
func jsonLine(w io.Writer, m proto.Message) {
	b, err := proto.Marshal(m)
	if err != nil {
		b, _ = json.Marshal(map[string]string{"type": "error", "message": err.Error()})
	}
	fmt.Fprintf(w, "%s\n", b)
}
