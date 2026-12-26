package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/proto"
)

// shortFileID rend un préfixe d'identifiant de fichier, assez pour /save.
func shortFileID(id string) string {
	s := strings.TrimPrefix(id, "f-")
	if len(s) > 8 {
		s = s[:8]
	}
	return s
}

// renderer affiche les événements d'une session pour un humain. Il ne
// connaît que le modèle commun et ignore les types qu'il ne connaît pas.
type renderer struct {
	w     io.Writer
	color bool
	// midLine indique une ligne de fragments en cours, sans saut final.
	midLine bool
	// streamed retient le texte affiché des messages dont des fragments sont
	// déjà passés.
	streamed map[string]string
	current  string
	tools    map[string]string
	// last est le dernier numéro affiché. Un trou dans les numéros vient de
	// fragments que la machine n'a pas renvoyés après une coupure : partial
	// retient les messages en cours, que leur fin complète.
	last    uint64
	partial map[string]bool
}

func newRenderer(w io.Writer, color bool) *renderer {
	return &renderer{w: w, color: color, streamed: map[string]string{}, tools: map[string]string{}, partial: map[string]bool{}}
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
	if s.Reasoning != nil {
		details = append(details, "raisonnement : "+s.Reasoning.Level)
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
		case proto.ContentFile:
			if c.File != nil {
				name := c.File.Name
				if c.File.Path != "" {
					name = c.File.Path
				}
				if name == "" {
					name = c.File.ID
				}
				parts = append(parts, "[fichier "+name+"]")
			}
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
	case proto.OriginExtension:
		return " [extension " + o.Name + "]"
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
	if r.last > 0 && rec.Seq > r.last+1 {
		for id := range r.streamed {
			r.partial[id] = true
		}
	}
	r.last = rec.Seq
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
			r.line(ansiDim, "· modèle : %s%s", ev.Model, originLabel(ev.Origin))
		}
		if ev.Reasoning != nil {
			r.line(ansiDim, "· raisonnement : %s%s", reasoningText(ev.Reasoning), originLabel(ev.Origin))
		}
		if ev.Title != "" {
			r.line(ansiDim, "· titre : %s%s", ev.Title, originLabel(ev.Origin))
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
			if ev.ToolCall.Status == proto.ToolPending {
				r.line(ansiYellow, "⏸ %s %s (en attente d'approbation)", ev.ToolCall.Name, clip(string(ev.ToolCall.Arguments), 160))
			} else {
				r.line(ansiYellow, "⚙ %s %s", ev.ToolCall.Name, clip(string(ev.ToolCall.Arguments), 160))
			}
		}
	case proto.EventToolCallUpdated:
		if ev.ToolCall != nil && ev.ToolCall.Status == proto.ToolInProgress {
			r.line(ansiYellow, "⚙ %s en cours", r.tools[ev.ToolCall.ID])
		}
	case proto.EventApprovalRequested:
		if ev.Approval != nil {
			r.approvalRequested(*ev.Approval)
		}
	case proto.EventQuestionAsked:
		if ev.Questionnaire != nil {
			r.questionnaire(*ev.Questionnaire)
		}
	case proto.EventQuestionClosed:
		if q := ev.Questionnaire; q != nil && q.Resolution != nil {
			r.questionClosed(*q)
		}
	case proto.EventTasksUpdated:
		if ev.Tasks != nil {
			r.tasks(*ev.Tasks)
		}
	case proto.EventLocalPromptOpened:
		r.line(ansiBold+ansiYellow, "⌨ réponse attendue dans le terminal de l'agent%s", promptTitle(ev.LocalPrompt))
	case proto.EventLocalPromptClosed:
		r.line(ansiDim, "· dialogue du terminal fermé")
	case proto.EventApprovalResolved:
		if ev.Approval != nil && ev.Approval.Resolution != nil {
			r.approvalResolved(*ev.Approval)
		}
	case proto.EventToolCallEnded:
		if ev.ToolCall != nil {
			name := r.tools[ev.ToolCall.ID]
			if ev.ToolCall.Status == proto.ToolRefused {
				r.line(ansiRed, "  ⊘ %s non exécuté : %s", name, clip(firstLine(ev.ToolCall.Output), 160))
			} else if ev.ToolCall.Status == proto.ToolFailed {
				r.line(ansiRed, "  ✗ %s : %s", name, clip(firstLine(ev.ToolCall.Output), 160))
			} else {
				r.line(ansiGreen, "  ✓ %s %s", name, clip(firstLine(ev.ToolCall.Output), 120))
			}
		}
	case proto.EventFileOffered:
		if f := ev.File; f != nil {
			who := "l'agent"
			if ev.Origin != nil && ev.Origin.Kind == proto.OriginClient {
				who = "la machine"
			}
			r.line(ansiBold+ansiCyan, "⇩ fichier offert par %s : %s (%s, %s)", who, f.Name, files.FormatSize(f.Size), f.MimeType)
			details := []string{"fichier " + f.ID, "sha256 " + f.SHA256}
			if f.Caption != "" {
				details = append([]string{f.Caption}, details...)
			}
			r.line(ansiCyan, "  %s · /save %s", strings.Join(details, " · "), shortFileID(f.ID))
		}
	case proto.EventFileReceived:
		if f := ev.File; f != nil {
			r.line(ansiCyan, "⇧ fichier déposé pour l'agent : %s (%s)", f.Path, files.FormatSize(f.Size))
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

// answerable dit si ce que la session attend peut encore recevoir une
// réponse : sans adaptateur, son terminal n'est peut-être plus là.
func answerable(s proto.SessionInfo) bool {
	return s.State != proto.StateUnavailable && s.State != proto.StateEnded
}

// awaited affiche ce que l'agent attend à l'ouverture d'une session.
func (r *renderer) awaited(s proto.SessionInfo) {
	if !answerable(s) {
		return
	}
	for _, q := range s.Questions {
		r.questionnaire(q)
	}
	if s.LocalPrompt != nil {
		r.line(ansiYellow, "réponse attendue dans le terminal de l'agent%s", promptTitle(s.LocalPrompt))
	}
}

// promptTitle rend le titre d'un dialogue local, précédé de sa ponctuation.
func promptTitle(p *proto.LocalPrompt) string {
	if p == nil || p.Title == "" {
		return ""
	}
	return " : " + clip(firstLine(p.Title), 160)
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
	shown := r.streamed[ev.MessageID]
	if part == proto.PartText {
		shown += ev.Text
	}
	r.streamed[ev.MessageID] = shown
}

// remaining rend ce qui suit shown dans text. Les sauts de ligne qui séparent
// les blocs du contenu final manquent aux fragments : ils sont sautés.
func remaining(text, shown string) (string, bool) {
	for shown != "" {
		switch {
		case text != "" && text[0] == shown[0]:
			text, shown = text[1:], shown[1:]
		case strings.HasPrefix(text, "\n"):
			text = text[1:]
		default:
			return "", false
		}
	}
	return text, true
}

func (r *renderer) messageEnded(ev proto.Event) {
	if ev.Role == proto.RoleUser {
		return
	}
	shown, streamed := r.streamed[ev.MessageID]
	partial := r.partial[ev.MessageID]
	if text := contentText(ev.Content, false); partial && text != "" {
		if rest, ok := remaining(text, shown); ok {
			r.delta(proto.Event{MessageID: ev.MessageID, Text: rest})
		} else {
			r.line(ansiDim, "  (suite non affichée : elle ne prolonge pas ce qui précède)")
		}
	}
	delete(r.streamed, ev.MessageID)
	delete(r.partial, ev.MessageID)
	if !streamed {
		// Sans fragments, le contenu final s'affiche en une fois.
		if text := contentText(ev.Content, false); text != "" {
			r.line("", "●%s %s", originLabel(ev.Origin), indent(text))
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
	r.commandAck("", a)
}

// commandAck affiche l'accusé d'une commande : instruction (kind vide),
// décision d'approbation ou interruption.
func (r *renderer) commandAck(kind string, a proto.CommandAck) {
	switch kind {
	case kindDecision:
		switch {
		case a.Status == proto.AckReceived:
			r.line(ansiDim, "  décision transmise")
		case a.Status == proto.AckAccepted:
			outcome := ""
			if a.Resolution != nil {
				outcome = " : " + outcomeLabel(a.Resolution.Outcome)
			}
			r.line(ansiDim, "  décision appliquée%s", outcome)
		case a.Resolution != nil:
			r.line(ansiRed, "  décision non appliquée : la demande est déjà %s", resolutionLabel(*a.Resolution))
		default:
			r.line(ansiRed, "  décision rejetée : %s (%s)", a.Message, a.Code)
		}
	case kindModel:
		switch a.Status {
		case proto.AckAccepted:
			r.line(ansiDim, "  réglage appliqué")
		case proto.AckRejected:
			r.line(ansiRed, "  réglage inchangé : %s (%s)", a.Message, a.Code)
		}
	case kindAnswer:
		switch a.Status {
		case proto.AckAccepted:
			r.line(ansiDim, "  réponse prise par l'agent")
		case proto.AckRejected:
			r.line(ansiRed, "  réponse rejetée : %s (%s)", a.Message, a.Code)
		}
	case kindCancel:
		switch a.Status {
		case proto.AckReceived:
			r.line(ansiDim, "  interruption transmise")
		case proto.AckAccepted:
			r.line(ansiDim, "  interruption appliquée par l'agent")
		case proto.AckRejected:
			r.line(ansiRed, "  interruption rejetée : %s (%s)", a.Message, a.Code)
		}
	default:
		switch a.Status {
		case proto.AckReceived:
			r.line(ansiDim, "  instruction reçue par le démon")
		case proto.AckAccepted:
			r.line(ansiDim, "  instruction acceptée par l'agent")
		case proto.AckRejected:
			r.line(ansiRed, "  instruction rejetée : %s (%s)", a.Message, a.Code)
		}
	}
}

// approvalRequested affiche une demande d'approbation et comment y répondre.
func (r *renderer) approvalRequested(ap proto.Approval) {
	name, args := "?", ""
	if ap.ToolCall != nil {
		name, args = ap.ToolCall.Name, clip(string(ap.ToolCall.Arguments), 240)
	}
	r.line(ansiBold+ansiYellow, "⚠ approbation requise : %s %s", name, args)
	source := "politique de l'adaptateur"
	if ap.Source == proto.ApprovalSourceAgent {
		source = "agent"
	}
	details := []string{"demande " + ap.ID, "origine : " + source}
	if ap.Deadline != nil {
		details = append(details, "échéance : "+ap.Deadline.Local().Format("15:04:05"))
	}
	r.line(ansiYellow, "  %s · /accept ou /deny", strings.Join(details, " · "))
}

// approvalResolved affiche l'issue d'une demande et son origine.
func (r *renderer) approvalResolved(ap proto.Approval) {
	res := ap.Resolution
	style, mark := ansiRed, "✗"
	switch res.Outcome {
	case proto.OutcomeAccepted:
		style, mark = ansiGreen, "✓"
	case proto.OutcomeExpired, proto.OutcomeCancelled:
		style, mark = ansiYellow, "⊘"
	}
	r.line(style, "%s demande %s %s", mark, ap.ID, resolutionLabel(*res))
}

// resolutionLabel dit l'issue d'une demande et qui l'a tranchée.
func resolutionLabel(res proto.Resolution) string {
	var s string
	switch res.DecidedBy.Kind {
	case proto.DeciderExpiry:
		s = outcomeLabel(res.Outcome) + " à l'échéance"
	case proto.DeciderCancellation:
		s = outcomeLabel(res.Outcome)
	default:
		s = outcomeLabel(res.Outcome) + " par " + deciderLabel(res.DecidedBy)
	}
	if res.Reason != "" {
		s += " (" + res.Reason + ")"
	}
	return s
}

func outcomeLabel(o string) string {
	switch o {
	case proto.OutcomeAccepted:
		return "acceptée"
	case proto.OutcomeDenied:
		return "refusée"
	case proto.OutcomeExpired:
		return "expirée"
	case proto.OutcomeCancelled:
		return "annulée"
	}
	return o
}

func deciderLabel(d proto.Decider) string {
	switch d.Kind {
	case proto.DeciderLocalUI:
		return "l'interface locale"
	case proto.DeciderClient:
		if d.Client != "" {
			return "le client " + d.Client
		}
		return "un client"
	case proto.DeciderExpiry:
		return "expiration"
	case proto.DeciderCancellation:
		return "annulation"
	}
	return d.Kind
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
