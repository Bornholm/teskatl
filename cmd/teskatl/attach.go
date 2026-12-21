package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/privdir"
	"github.com/bornholm/teskatl/internal/store"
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
	from := fs.Uint64("from", 0, "rejouer le journal après ce numéro de séquence (curseur)")
	resume := fs.Bool("resume", false, "reprendre après le dernier événement affiché par un attach précédent")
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
	defer func() {
		if c != nil {
			c.Close()
		}
	}()
	// --resume : le curseur enregistré est lu avant de s'abonner, pour ne
	// pas faire rejouer au démon ce qui a déjà été affiché.
	cursor := *from
	target := ref
	if *resume {
		if id, ok := resolveRef(c, ref); ok {
			target = id
			if saved, ok := loadCursor(id); ok && saved > cursor {
				cursor = saved
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	sub, err := c.Subscribe(ctx, target, cursor)
	cancel()
	if err != nil {
		return fail(err)
	}
	info := sub.Session

	out := newRenderer(os.Stdout, useColor(os.Stdout))
	if !*asJSON {
		out.header(info)
		if isTerminal(os.Stdin) {
			out.line(ansiDim, "%s", attachHelp)
		}
	}
	// Le curseur est le dernier événement affiché : il est enregistré pour
	// --resume et rappelé à la sortie.
	defer func() {
		saveCursor(info.ID, cursor)
		if !*asJSON {
			out.endLine()
		}
		// Le rappel ne sert qu'à une personne devant son terminal.
		if !*asJSON && isTerminal(os.Stderr) {
			fmt.Fprintf(os.Stderr, "Dernier événement affiché : %d. Pour reprendre : teskatl attach %s --from %d\n", cursor, info.ID, cursor)
		}
	}()
	// gap signale une lacune et recale le curseur sur le premier événement
	// conservé : la partie purgée n'est plus à attendre ni à redemander.
	gap := func(s *local.ClientSubscription) {
		if !s.Gap {
			return
		}
		if *asJSON {
			jsonLine(os.Stdout, &proto.Subscribed{Session: s.Session, Gap: true})
		} else {
			out.line(ansiYellow, "… historique incomplet : les événements %d à %d ne sont plus conservés, le journal reprend à %d", cursor+1, s.Session.FirstSeq-1, s.Session.FirstSeq)
		}
		cursor = afterGap(cursor, s.Session)
		saveCursor(info.ID, cursor)
	}
	gap(sub)

	lines := readInstructions(os.Stdin)
	acks := make(chan proto.CommandAck, 16)
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)

	state := info.State
	var cmds commandTracker
	inputClosed := false
	// caughtUp : le journal connu à l'abonnement est affiché.
	until := sub.Session.LastSeq
	caughtUp := until <= cursor

	for {
		if inputClosed && caughtUp && cmds.settled() && state != proto.StateRunning {
			return exitOK
		}
		select {
		case <-sigs:
			return exitOK

		case rec, ok := <-sub.Records():
			if !ok {
				err := sub.Err()
				if !retryable(err) {
					return fail(fmt.Errorf("abonnement interrompu : %v", err))
				}
				// Coupure : réabonnement depuis le curseur, sans trou ni
				// doublon (F12-08 à F12-12).
				if !*asJSON {
					out.line(ansiDim, "· abonnement interrompu (%v) : reprise après %d", err, cursor)
				}
				c.Close()
				var stopped bool
				c, sub, stopped, err = reconnect(*socket, info.ID, cursor, sigs, func(msg string) {
					if *asJSON {
						fmt.Fprintf(os.Stderr, "teskatl : %s\n", msg)
					} else {
						out.line(ansiDim, "· %s", msg)
					}
				})
				if stopped {
					return exitOK
				}
				if err != nil {
					return fail(fmt.Errorf("reprise de la session %s impossible : %w", info.ID, err))
				}
				gap(sub)
				until = sub.Session.LastSeq
				caughtUp = until <= cursor
				continue
			}
			if rec.Seq <= cursor {
				// Déjà affiché (F12-12).
				continue
			}
			cursor = rec.Seq
			if rec.Seq >= until {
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
				out.line(ansiRed, "instruction non envoyée : %v", err)
				continue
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

// retryable indique une erreur après laquelle un réabonnement avec le
// curseur reprend le fil : abonné trop lent, rejeu rattrapé par la purge,
// démon perdu ou qui redémarre. Les autres refus sont définitifs : session
// inconnue (effacée par la rétention), version non supportée, requête
// refusée.
func retryable(err error) bool {
	var re *local.RemoteError
	if errors.As(err, &re) {
		return re.Code == proto.CodeLagging || re.Code == proto.CodeCursorExpired
	}
	return errors.Is(err, local.ErrDaemonUnreachable) || errors.Is(err, context.DeadlineExceeded)
}

// afterGap rend le curseur après une lacune : le dernier événement purgé.
// Un journal entièrement purgé (FirstSeq = LastSeq+1) est ainsi rattrapé.
func afterGap(cursor uint64, s proto.SessionInfo) uint64 {
	if s.FirstSeq > 0 && s.FirstSeq-1 > cursor {
		return s.FirstSeq - 1
	}
	return cursor
}

// resolveRef trouve l'identifiant complet d'une session à partir d'un
// identifiant ou d'un préfixe sans ambiguïté.
func resolveRef(c *local.Client, ref string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := c.Sessions(ctx)
	if err != nil {
		return "", false
	}
	found := ""
	for _, s := range list {
		if s.ID == ref {
			return s.ID, true
		}
		if ref != "" && strings.HasPrefix(s.ID, ref) {
			if found != "" {
				return "", false
			}
			found = s.ID
		}
	}
	return found, found != ""
}

// resubscribe ouvre une connexion et s'abonne après le curseur.
func resubscribe(socket, id string, cursor uint64) (*local.Client, *local.ClientSubscription, error) {
	c, err := dial(socket)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sub, err := c.Subscribe(ctx, id, cursor)
	if err != nil {
		c.Close()
		return nil, nil, err
	}
	return c, sub, nil
}

// waitNotice sépare deux rappels pendant une attente de reconnexion.
var waitNotice = 10 * time.Second

// reconnect se réabonne avec un délai croissant tant que l'erreur est
// passagère (le démon peut redémarrer), en le rappelant par notify toutes
// les waitNotice. Il rend l'erreur d'un refus définitif, et stopped sur un
// signal d'arrêt.
func reconnect(socket, id string, cursor uint64, sigs <-chan os.Signal, notify func(string)) (c *local.Client, sub *local.ClientSubscription, stopped bool, err error) {
	delay := 100 * time.Millisecond
	start := time.Now()
	next := start.Add(waitNotice)
	for {
		c, sub, err := resubscribe(socket, id, cursor)
		if err == nil {
			return c, sub, false, nil
		}
		if !retryable(err) {
			return nil, nil, false, err
		}
		if now := time.Now(); !now.Before(next) {
			notify(fmt.Sprintf("toujours en attente du démon depuis %s (%v) ; Ctrl-C pour quitter", now.Sub(start).Round(time.Second), err))
			next = now.Add(waitNotice)
		}
		select {
		case <-sigs:
			return nil, nil, true, nil
		case <-time.After(delay):
		}
		delay = min(delay*2, 3*time.Second)
	}
}

// cursorPath rend le fichier où attach garde son curseur pour une session,
// à côté du fichier d'état du démon.
func cursorPath(id string) string {
	return filepath.Join(filepath.Dir(store.DefaultPath()), "cursors", id)
}

func loadCursor(id string) (uint64, bool) {
	b, err := os.ReadFile(cursorPath(id))
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n, err == nil
}

func saveCursor(id string, cursor uint64) {
	if cursor == 0 {
		return
	}
	p := cursorPath(id)
	// Mêmes garanties que le répertoire d'état : à l'utilisateur seul.
	if err := store.PrepareDir(filepath.Dir(filepath.Dir(p))); err != nil {
		return
	}
	if err := privdir.Ensure(filepath.Dir(p)); err != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, []byte(strconv.FormatUint(cursor, 10)+"\n"), 0o600) == nil {
		_ = os.Rename(tmp, p)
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
			// se rabat sur le texte, avec prudence (voir byText).
			id = t.byText(contentText(ev.Content, false), ev.Origin)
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

// byText attribue par son texte un message utilisateur sans identifiant de
// commande. Un message dont l'origine est connue et n'est pas un client
// (l'interface locale de l'agent, par exemple) n'est jamais le nôtre. Une
// commande encore sans accusé ne reçoit un message que s'il ne porte aucune
// origine : sinon un message tapé ailleurs avec le même texte lui serait
// attribué à tort.
func (t *commandTracker) byText(text string, origin *proto.Origin) string {
	if origin != nil && origin.Kind != proto.OriginClient {
		return ""
	}
	for id, s := range t.unseen {
		if s == text {
			return id
		}
	}
	if origin != nil {
		return ""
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
