package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bornholm/teskatl/proto"
)

const attachHelp = `Chaque ligne saisie part comme une instruction, en un bloc.
Une ligne finie par \ continue sur la suivante.
  /steer <texte>     réoriente le tour en cours (si la session le permet)
  /followup <texte>  traite l'instruction après le tour en cours
  /help              rappelle ces commandes
Fin de saisie (Ctrl-D) : attend la fin du tour en cours puis quitte.`

func runAttach(args []string) int {
	fs, socket := newFlags("attach", "<session>")
	from := fs.Uint64("from", 0, "rejouer le journal après ce numéro de séquence")
	asJSON := fs.Bool("json", false, "sortie JSONL : événements et accusés bruts")
	if code, stop := parse(fs, args); stop {
		return code
	}
	if fs.NArg() < 1 {
		fs.Usage()
		return exitUsage
	}
	ref := fs.Arg(0)
	// Les options peuvent suivre la session.
	if code, stop := parse(fs, fs.Args()[1:]); stop {
		return code
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return exitUsage
	}

	c, err := dial(*socket)
	if err != nil {
		return fail(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	sub, err := c.Subscribe(ctx, ref, *from)
	cancel()
	if err != nil {
		return fail(err)
	}
	info := sub.Session

	out := newRenderer(os.Stdout, useColor(os.Stdout))
	if !*asJSON {
		out.header(info)
		if sub.Gap {
			out.line(ansiYellow, "… le début du journal n'est plus disponible")
		}
		if isTerminal(os.Stdin) {
			out.line(ansiDim, "%s", attachHelp)
		}
	}

	lines := readInstructions(os.Stdin)
	acks := make(chan proto.CommandAck, 16)
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)

	state := info.State
	var cmds commandTracker
	inputClosed := false
	// caughtUp : le journal connu à l'abonnement est affiché.
	caughtUp := info.LastSeq <= *from

	for {
		if inputClosed && caughtUp && cmds.settled() && state != proto.StateRunning {
			return exitOK
		}
		select {
		case <-sigs:
			out.endLine()
			return exitOK

		case rec, ok := <-sub.Records():
			if !ok {
				out.endLine()
				return fail(fmt.Errorf("abonnement interrompu : %v", sub.Err()))
			}
			if rec.Seq >= info.LastSeq {
				caughtUp = true
			}
			if *asJSON {
				jsonLine(os.Stdout, &proto.RecordMsg{Record: rec})
			} else {
				out.record(rec)
			}
			cmds.event(rec.Event)
			switch ev := rec.Event; ev.Kind {
			case proto.EventStateChanged:
				state = ev.State
			case proto.EventSessionEnded:
				out.endLine()
				return exitOK
			}

		case ack := <-acks:
			if *asJSON {
				jsonLine(os.Stdout, &ack)
			} else {
				out.ack(ack)
			}
			cmds.ack(ack)

		case in, ok := <-lines:
			if !ok {
				lines = nil
				inputClosed = true
				continue
			}
			p, help, err := parseInstruction(in)
			if help {
				out.line(ansiDim, "%s", attachHelp)
				continue
			}
			if err != nil {
				out.line(ansiRed, "%v", err)
				continue
			}
			if p == nil {
				continue
			}
			p.SessionID = info.ID
			p.CommandID = newCommandID()
			ch, err := c.Prompt(*p)
			if err != nil {
				return fail(err)
			}
			cmds.sent(p.CommandID, contentText(p.Content, false))
			go func() {
				final := false
				for a := range ch {
					acks <- a
					final = a.Status != proto.AckReceived
				}
				if !final {
					// Connexion perdue avant l'accusé final : résultat inconnu.
					acks <- proto.CommandAck{CommandID: p.CommandID, Status: proto.AckRejected, Code: "unknown", Message: "connexion perdue avant l'accusé, résultat inconnu"}
				}
			}()
		}
	}
}

// parseInstruction transforme une saisie en instruction ; nil pour une
// saisie vide.
func parseInstruction(in string) (p *proto.Prompt, help bool, err error) {
	delivery := proto.DeliveryStandard
	text := in
	if strings.HasPrefix(strings.TrimSpace(in), "/") {
		cmd, rest, _ := strings.Cut(strings.TrimSpace(in), " ")
		switch cmd {
		case "/steer":
			delivery, text = proto.DeliverySteer, rest
		case "/followup":
			delivery, text = proto.DeliveryFollowUp, rest
		case "/help":
			return nil, true, nil
		default:
			// Le texte part tel quel : il peut viser une commande de l'agent.
		}
	}
	if strings.TrimSpace(text) == "" {
		return nil, false, nil
	}
	return &proto.Prompt{Content: proto.TextContent(text), Delivery: delivery}, false, nil
}

// readInstructions lit les saisies, une par ligne ; une ligne finie par \
// continue sur la suivante. Le canal se ferme en fin d'entrée.
func readInstructions(r io.Reader) <-chan string {
	ch := make(chan string)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		var buf []string
		for sc.Scan() {
			line := sc.Text()
			if strings.HasSuffix(line, `\`) {
				buf = append(buf, strings.TrimSuffix(line, `\`))
				continue
			}
			buf = append(buf, line)
			ch <- strings.Join(buf, "\n")
			buf = nil
		}
		if len(buf) > 0 {
			ch <- strings.Join(buf, "\n")
		}
	}()
	return ch
}

func newCommandID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "cli-" + hex.EncodeToString(b[:])
}

// isTerminal indique un terminal : un périphérique caractère qui n'est pas
// /dev/null.
func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return false
	}
	return true
}

func useColor(f *os.File) bool {
	return os.Getenv("NO_COLOR") == "" && isTerminal(f)
}

// commandTracker suit les instructions envoyées par attach jusqu'à la fin du
// tour qu'elles déclenchent. Le message d'une instruction peut apparaître
// dans le journal avant son accusé « accepted » : l'adaptateur relaie les
// deux sur des chemins distincts.
type commandTracker struct {
	// pending : commande → texte, pour les commandes sans accusé final.
	pending map[string]string
	// unseen : commandes acceptées dont le message n'est pas encore apparu.
	unseen map[string]string
	// seen : commandes encore sans accusé final dont le message est apparu.
	seen   map[string]bool
	inTurn bool // un message de nos commandes est apparu, tour non fini
}

func (t *commandTracker) init() {
	if t.pending == nil {
		t.pending, t.unseen, t.seen = map[string]string{}, map[string]string{}, map[string]bool{}
	}
}

func (t *commandTracker) sent(id, text string) {
	t.init()
	t.pending[id] = text
}

func (t *commandTracker) ack(a proto.CommandAck) {
	t.init()
	if a.Status == proto.AckReceived {
		return
	}
	text, ok := t.pending[a.CommandID]
	if !ok {
		return
	}
	delete(t.pending, a.CommandID)
	seen := t.seen[a.CommandID]
	delete(t.seen, a.CommandID)
	if a.Status == proto.AckAccepted && !seen {
		t.unseen[a.CommandID] = text
	}
}

func (t *commandTracker) event(ev proto.Event) {
	t.init()
	switch ev.Kind {
	case proto.EventTurnEnded:
		t.inTurn = false
	case proto.EventMessageStarted:
		if ev.Role != proto.RoleUser {
			return
		}
		id := ""
		if ev.Origin != nil && ev.Origin.CommandID != "" {
			id = ev.Origin.CommandID
		} else {
			// Un adaptateur qui ne relie pas le message à sa commande : on
			// se rabat sur le texte.
			id = t.byText(contentText(ev.Content, false))
		}
		if id == "" {
			return
		}
		if _, ok := t.unseen[id]; ok {
			delete(t.unseen, id)
			t.inTurn = true
		} else if _, ok := t.pending[id]; ok && !t.seen[id] {
			t.seen[id] = true
			t.inTurn = true
		}
	}
}

func (t *commandTracker) byText(text string) string {
	for id, s := range t.unseen {
		if s == text {
			return id
		}
	}
	for id, s := range t.pending {
		if s == text && !t.seen[id] {
			return id
		}
	}
	return ""
}

// settled indique qu'aucune instruction n'attend d'accusé ni de tour.
func (t *commandTracker) settled() bool {
	return len(t.pending) == 0 && len(t.unseen) == 0 && !t.inTurn
}
