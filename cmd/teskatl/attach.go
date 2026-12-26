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
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bornholm/teskatl/internal/files"
	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/internal/privdir"
	"github.com/bornholm/teskatl/internal/store"
	"github.com/bornholm/teskatl/proto"
)

const attachHelp = `Chaque ligne saisie part comme une instruction, en un bloc.
Une ligne finie par \ continue sur la suivante.
  /steer <texte>     réoriente le tour en cours (si la session le permet)
  /followup <texte>  traite l'instruction après le tour en cours
  /accept [demande]  accepte la demande d'approbation en attente
  /deny [demande]    refuse la demande d'approbation en attente
  /abort             interrompt le tour en cours (si la session le permet)
  /answer <réponse>  répond aux questions de l'agent : numéros de choix ou
                     texte, une réponse par question séparée par ;
  /decline           refuse de répondre aux questions de l'agent
  /models [recherche]  liste les modèles utilisables
  /model <modèle>    change le modèle de la session : identifiant, ou
                     recherche qui n'en garde qu'un
  /reasoning [niveau]  montre ou change le niveau de raisonnement
  /title <titre>     change le titre de la session
  /file <chemin> [texte]   envoie un fichier à l'agent, avec une instruction
  /save [fichier] [destination]   récupère un fichier offert (le dernier,
                     ou celui dont l'identifiant commence ainsi) ; rien
                     n'est écrasé
  /help              rappelle ces commandes
Une demande se désigne par son identifiant ou un préfixe ; sans précision,
/accept et /deny visent la seule demande en attente. Une décision ou une
interruption n'est jamais renvoyée après une coupure.
Fin de saisie (Ctrl-D) : attend la fin du tour en cours puis quitte.`

func runAttach(args []string) int {
	fs, socket := newFlags("attach", "<session>")
	from := fs.Uint64("from", 0, "rejouer le journal après ce numéro de séquence (curseur)")
	resume := fs.Bool("resume", false, "reprendre après le dernier événement affiché par un attach précédent")
	asJSON := fs.Bool("json", false, "sortie JSONL : événements et accusés bruts")
	rf := remoteFlags(fs)
	machine := fs.String("remote", "", "suivre la session sur une machine appairée, par libp2p (identité, préfixe ou nom de la machine)")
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

	// connect ouvre une connexion : le socket local, ou un flux vers la
	// machine distante. Les deux portent le même contrat.
	connect := socketDialer(*socket)
	cursorKey := func(id string) string { return id }
	if *machine != "" {
		rc, err := rf.open()
		if err != nil {
			return fail(err)
		}
		defer rc.Close()
		m, err := rc.Machine(*machine)
		if err != nil {
			return fail(err)
		}
		cursorKey = func(id string) string { return "remote-" + m.ID + "-" + id }
		connect = remoteDialer(rc, m, func(msg string) {
			if !*asJSON {
				fmt.Fprintf(os.Stderr, "· %s\n", msg)
			}
		})
	}
	c, err := connect()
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
		if id, err := resolveRef(c, ref); err == nil {
			target = id
			if saved, ok := loadCursor(cursorKey(id)); ok && saved > cursor {
				cursor = saved
			}
		} else if isTerminal(os.Stderr) {
			// Sans session résolue, pas de curseur : le journal est rejoué
			// depuis --from. Mieux vaut le dire que le faire en silence.
			fmt.Fprintln(os.Stderr, resumeWarning(ref, cursor, err))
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
	// pending suit les demandes d'approbation en attente, turn le tour en
	// cours : les cibles de /accept, /deny et /abort.
	pending := newApprovalSet(info.Approvals)
	turn := info.TurnID
	questions := info.Questions
	reasoning := info.Reasoning
	// offered suit les fichiers de la session, cibles de /save.
	offered := newFileSet()
	if fc, err := c.files(); err == nil {
		refreshFiles(fc, info.ID, offered)
	}
	if !*asJSON {
		out.header(info)
		for _, ap := range info.Approvals {
			name := "?"
			if ap.ToolCall != nil {
				name = ap.ToolCall.Name
			}
			out.line(ansiYellow, "en attente d'approbation : demande %s (%s)", ap.ID, name)
		}
		out.awaited(info)
		if isTerminal(os.Stdin) {
			out.line(ansiDim, "%s", attachHelp)
		}
	}
	// Le curseur est le dernier événement affiché : il est enregistré pour
	// --resume et rappelé à la sortie.
	defer func() {
		saveCursor(cursorKey(info.ID), cursor)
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
		saveCursor(cursorKey(info.ID), cursor)
	}
	gap(sub)

	lines := readInstructions(os.Stdin)
	acks := make(chan proto.CommandAck, 16)
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)

	state := info.State
	var cmds commandTracker
	// others suit les décisions et les interruptions sans accusé final.
	others := map[string]string{}
	inputClosed := false
	// caughtUp : le journal connu à l'abonnement est affiché.
	until := sub.Session.LastSeq
	caughtUp := until <= cursor

	for {
		// Un tour est en cours tant qu'il n'est pas fini, qu'il calcule ou
		// qu'il attende une décision : l'état de session seul ne suffit
		// pas, il passe à awaiting_approval au milieu du tour. Le tour d'un
		// adaptateur parti (unavailable) n'est plus attendu : sa fin
		// pourrait ne jamais venir.
		busy := (turn != "" && state != proto.StateUnavailable) || state == proto.StateRunning || state == proto.StateAwaitingApproval
		if inputClosed && caughtUp && cmds.settled() && len(others) == 0 && !busy {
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
				c, sub, stopped, err = reconnect(connect, info.ID, cursor, sigs, func(msg string) {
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
				// L'état courant fait foi : ce qui a changé pendant la
				// coupure arrive avec le rejeu.
				pending = pending.resubscribed(sub.Session.Approvals)
				turn = sub.Session.TurnID
				questions = sub.Session.Questions
				reasoning = sub.Session.Reasoning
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
			case proto.EventTurnStarted:
				turn = ev.TurnID
			case proto.EventTurnEnded:
				turn = ""
			case proto.EventApprovalRequested, proto.EventApprovalResolved:
				pending.update(ev)
			case proto.EventSessionUpdated:
				if ev.Reasoning != nil {
					reasoning = ev.Reasoning
				}
			case proto.EventQuestionAsked, proto.EventQuestionClosed:
				questions = trackQuestions(questions, ev)
			case proto.EventFileOffered:
				if ev.File != nil {
					offered.add(*ev.File)
				}
			}

		case ack := <-acks:
			kind := others[ack.CommandID]
			if *asJSON {
				jsonLine(os.Stdout, &ack)
			} else {
				out.commandAck(kind, ack)
			}
			if kind == "" {
				cmds.ack(ack)
			} else if ack.Status != proto.AckReceived {
				delete(others, ack.CommandID)
			}

		case in, ok := <-lines:
			if !ok {
				lines = nil
				inputClosed = true
				continue
			}
			act, err := parseInput(in)
			if err != nil {
				out.line(ansiRed, "%v", err)
				continue
			}
			var ch <-chan proto.CommandAck
			commandID := newCommandID()
			switch act.kind {
			case actionNone:
				continue
			case actionHelp:
				out.line(ansiDim, "%s", attachHelp)
				continue
			case actionPrompt:
				p := act.prompt
				p.SessionID, p.CommandID = info.ID, commandID
				if ch, err = c.Prompt(*p); err != nil {
					out.line(ansiRed, "instruction non envoyée : %v", err)
					continue
				}
				cmds.sent(commandID, contentText(p.Content, false))
			case actionAccept, actionDeny:
				id, err := pending.target(act.arg)
				if err != nil {
					out.line(ansiRed, "%v", err)
					continue
				}
				decision := proto.DecisionAccept
				if act.kind == actionDeny {
					decision = proto.DecisionDeny
				}
				// La décision part une fois, sur la connexion courante :
				// elle n'est jamais rejouée après une coupure (RG-022).
				if ch, err = c.Reply(proto.ApprovalReply{CommandID: commandID, SessionID: info.ID, ApprovalID: id, Decision: decision}); err != nil {
					out.line(ansiRed, "décision non envoyée : %v", err)
					continue
				}
				others[commandID] = kindDecision
			case actionFile:
				// L'envoi se fait d'abord, vérifié ; l'instruction ne part
				// qu'avec un fichier complet (F14-11).
				fc, err := c.files()
				var f proto.FileInfo
				if err == nil {
					f, err = uploadPath(fc, info.ID, act.arg, proto.DirectionToAgent, "")
				}
				if err != nil {
					out.line(ansiRed, "fichier non envoyé : %v", err)
					continue
				}
				out.line(ansiDim, "  fichier %s envoyé et vérifié : %s, sha256 %s", f.Name, files.FormatSize(f.Size), f.SHA256)
				content := []proto.Content{{Type: proto.ContentFile, File: &proto.FileInfo{ID: f.ID}}}
				if act.text != "" {
					content = append([]proto.Content{{Type: proto.ContentText, Text: act.text}}, content...)
				}
				p := proto.Prompt{CommandID: commandID, SessionID: info.ID, Content: content}
				if ch, err = c.Prompt(p); err != nil {
					out.line(ansiRed, "instruction non envoyée : %v", err)
					continue
				}
				cmds.sent(commandID, contentText(content, false))
			case actionSave:
				fc, err := c.files()
				if err != nil {
					out.line(ansiRed, "fichiers indisponibles : %v", err)
					continue
				}
				f, err := offered.target(act.arg)
				if err != nil {
					refreshFiles(fc, info.ID, offered)
					f, err = offered.target(act.arg)
				}
				if err != nil {
					out.line(ansiRed, "%v", err)
					continue
				}
				path, err := saveFile(fc, f, act.text)
				if err != nil {
					out.line(ansiRed, "fichier %s non enregistré : %v", f.Name, err)
					continue
				}
				out.line(ansiGreen, "  %s enregistré : %s (%s, empreinte vérifiée)", f.Name, path, files.FormatSize(f.Size))
				continue
			case actionModels:
				m, err := findModels(c, info.ID, act.arg, shownModels)
				if err != nil {
					out.line(ansiRed, "modèles indisponibles : %v", err)
					continue
				}
				out.models(m)
				continue
			case actionModel:
				m, err := findModels(c, info.ID, act.arg, proto.MaxModelsLimit)
				var id string
				if err == nil {
					id, err = pickModel(m, act.arg)
				}
				if err == nil {
					ch, err = c.SetModel(proto.SetModel{CommandID: commandID, SessionID: info.ID, Model: id})
				}
				if err != nil {
					out.line(ansiRed, "modèle inchangé : %v", err)
					continue
				}
				others[commandID] = kindModel
			case actionReasoning:
				if act.arg == "" {
					out.line(ansiDim, "raisonnement : %s", reasoningText(reasoning))
					continue
				}
				if ch, err = c.SetReasoning(proto.SetReasoning{CommandID: commandID, SessionID: info.ID, Level: act.arg}); err != nil {
					out.line(ansiRed, "niveau inchangé : %v", err)
					continue
				}
				others[commandID] = kindModel
			case actionTitle:
				if ch, err = c.SetTitle(proto.SetTitle{CommandID: commandID, SessionID: info.ID, Title: act.arg}); err != nil {
					out.line(ansiRed, "titre inchangé : %v", err)
					continue
				}
				others[commandID] = kindModel
			case actionAnswer, actionDecline:
				if len(questions) == 0 {
					out.line(ansiRed, "aucune question en attente")
					continue
				}
				// Les plus anciennes d'abord.
				reply := proto.QuestionReply{CommandID: commandID, SessionID: info.ID, QuestionnaireID: questions[0].ID, Decline: act.kind == actionDecline}
				if !reply.Decline {
					if reply.Answers, err = parseAnswers(questions[0], act.arg); err != nil {
						out.line(ansiRed, "%v", err)
						continue
					}
				}
				if ch, err = c.AnswerQuestions(reply); err != nil {
					out.line(ansiRed, "réponse non envoyée : %v", err)
					continue
				}
				others[commandID] = kindAnswer
			case actionAbort:
				if turn == "" {
					out.line(ansiRed, "aucun tour en cours à interrompre")
					continue
				}
				if ch, err = c.Cancel(proto.Cancel{CommandID: commandID, SessionID: info.ID, TurnID: turn}); err != nil {
					out.line(ansiRed, "interruption non envoyée : %v", err)
					continue
				}
				others[commandID] = kindCancel
			}
			go func() {
				final := false
				for a := range ch {
					acks <- a
					final = a.Status != proto.AckReceived
				}
				if !final {
					// Connexion perdue avant l'accusé final : résultat inconnu.
					acks <- proto.CommandAck{CommandID: commandID, Status: proto.AckRejected, Code: "unknown", Message: "connexion perdue avant l'accusé, résultat inconnu"}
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
func resolveRef(c *daemonConn, ref string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := c.Sessions(ctx)
	if err != nil {
		return "", fmt.Errorf("liste des sessions illisible : %w", err)
	}
	return matchRef(list, ref)
}

// matchRef trouve la session désignée par un identifiant ou un préfixe.
func matchRef(list []proto.SessionInfo, ref string) (string, error) {
	found := ""
	for _, s := range list {
		if s.ID == ref {
			return s.ID, nil
		}
		if ref != "" && strings.HasPrefix(s.ID, ref) {
			if found != "" {
				return "", fmt.Errorf("préfixe ambigu : %s", ref)
			}
			found = s.ID
		}
	}
	if found == "" {
		return "", fmt.Errorf("session inconnue : %s", ref)
	}
	return found, nil
}

// resumeWarning explique que --resume n'a pas pu lire le curseur enregistré.
func resumeWarning(ref string, cursor uint64, err error) string {
	return fmt.Sprintf("teskatl : --resume ignoré pour %s (%v) : le journal est rejoué après %d", ref, err, cursor)
}

// dialer ouvre une connexion au démon, locale ou distante.
type dialer func() (*daemonConn, error)

// socketDialer ouvre une connexion par le socket local.
func socketDialer(socket string) dialer {
	return func() (*daemonConn, error) {
		c, err := dial(socket)
		if err != nil {
			return nil, err
		}
		return socketConn(c, socket), nil
	}
}

// resubscribe ouvre une connexion et s'abonne après le curseur.
func resubscribe(connect dialer, id string, cursor uint64) (*daemonConn, *local.ClientSubscription, error) {
	c, err := connect()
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
func reconnect(connect dialer, id string, cursor uint64, sigs <-chan os.Signal, notify func(string)) (c *daemonConn, sub *local.ClientSubscription, stopped bool, err error) {
	delay := 100 * time.Millisecond
	start := time.Now()
	next := start.Add(waitNotice)
	for {
		c, sub, err := resubscribe(connect, id, cursor)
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

// Actions d'une saisie.
const (
	actionNone = iota
	actionHelp
	actionPrompt
	actionAccept
	actionDeny
	actionAbort
	actionFile
	actionSave
	actionAnswer
	actionDecline
	actionModels
	actionModel
	actionReasoning
	actionTitle
)

// Genres de commandes autres que les instructions, pour leurs accusés.
const (
	kindDecision = "decision"
	kindCancel   = "cancel"
	kindAnswer   = "answer"
	kindModel    = "model"
)

type action struct {
	kind   int
	prompt *proto.Prompt
	// arg désigne la demande visée par /accept ou /deny, le fichier de
	// /file ou celui de /save.
	arg string
	// text accompagne le fichier de /file ; c'est la destination de /save.
	text string
}

// parseInput transforme une saisie en action.
func parseInput(in string) (action, error) {
	delivery := proto.DeliveryStandard
	text := in
	if strings.HasPrefix(strings.TrimSpace(in), "/") {
		cmd, rest, _ := strings.Cut(strings.TrimSpace(in), " ")
		rest = strings.TrimSpace(rest)
		switch cmd {
		case "/steer":
			delivery, text = proto.DeliverySteer, rest
		case "/followup":
			delivery, text = proto.DeliveryFollowUp, rest
		case "/help":
			return action{kind: actionHelp}, nil
		case "/accept":
			return action{kind: actionAccept, arg: rest}, nil
		case "/deny":
			return action{kind: actionDeny, arg: rest}, nil
		case "/models":
			return action{kind: actionModels, arg: rest}, nil
		case "/model":
			if rest == "" {
				return action{}, fmt.Errorf("/model attend un modèle ; /models les liste")
			}
			return action{kind: actionModel, arg: rest}, nil
		case "/reasoning":
			return action{kind: actionReasoning, arg: rest}, nil
		case "/title":
			if rest == "" {
				return action{}, fmt.Errorf("/title attend un titre")
			}
			return action{kind: actionTitle, arg: rest}, nil
		case "/answer":
			return action{kind: actionAnswer, arg: rest}, nil
		case "/decline":
			return action{kind: actionDecline}, nil
		case "/abort":
			if rest != "" {
				return action{}, fmt.Errorf("/abort ne prend pas d'argument : il vise le tour en cours")
			}
			return action{kind: actionAbort}, nil
		case "/file":
			path, text, _ := strings.Cut(rest, " ")
			if path == "" {
				return action{}, fmt.Errorf("/file attend un chemin : /file <chemin> [texte]")
			}
			return action{kind: actionFile, arg: path, text: strings.TrimSpace(text)}, nil
		case "/save":
			id, dest, _ := strings.Cut(rest, " ")
			return action{kind: actionSave, arg: id, text: strings.TrimSpace(dest)}, nil
		default:
			// Le texte part tel quel : il peut viser une commande de l'agent.
		}
	}
	if strings.TrimSpace(text) == "" {
		return action{}, nil
	}
	return action{kind: actionPrompt, prompt: &proto.Prompt{Content: proto.TextContent(text), Delivery: delivery}}, nil
}

// approvalSet suit les demandes d'approbation en attente d'une session.
type approvalSet struct {
	order []string
	byID  map[string]proto.Approval
	// seen garde les demandes déjà tranchées vues par cet attach : un
	// préfixe les désigne aussi, et le démon répond avec leur issue.
	seen []string
}

func newApprovalSet(aps []proto.Approval) *approvalSet {
	s := &approvalSet{byID: map[string]proto.Approval{}}
	for _, ap := range aps {
		s.add(ap)
	}
	return s
}

// resubscribed rend l'ensemble après un réabonnement : les demandes en
// attente sont celles de l'instantané, qui fait foi ; les demandes tranchées
// déjà vues restent désignables par un préfixe.
func (s *approvalSet) resubscribed(aps []proto.Approval) *approvalSet {
	n := newApprovalSet(aps)
	n.seen = slices.Clone(s.seen)
	for id := range s.byID {
		// Une demande en attente avant la coupure et absente de
		// l'instantané a été tranchée pendant la coupure.
		if _, ok := n.byID[id]; !ok && !slices.Contains(n.seen, id) {
			n.seen = append(n.seen, id)
		}
	}
	return n
}

func (s *approvalSet) add(ap proto.Approval) {
	if _, ok := s.byID[ap.ID]; !ok {
		s.order = append(s.order, ap.ID)
	}
	s.byID[ap.ID] = ap
}

func (s *approvalSet) remove(id string) {
	if _, ok := s.byID[id]; !ok {
		return
	}
	delete(s.byID, id)
	for i, x := range s.order {
		if x == id {
			s.order = append(s.order[:i:i], s.order[i+1:]...)
			break
		}
	}
}

// update suit un événement d'approbation.
func (s *approvalSet) update(ev proto.Event) {
	if ev.Approval == nil {
		return
	}
	switch ev.Kind {
	case proto.EventApprovalRequested:
		s.add(*ev.Approval)
	case proto.EventApprovalResolved:
		s.remove(ev.Approval.ID)
		s.seen = append(s.seen, ev.Approval.ID)
		if len(s.seen) > 256 {
			s.seen = s.seen[1:]
		}
	}
}

// target désigne la demande visée : la seule en attente sans précision, ou
// celle dont l'identifiant commence par ref. Une référence inconnue part
// telle quelle : le démon dira si la demande est déjà tranchée.
func (s *approvalSet) target(ref string) (string, error) {
	if ref == "" {
		switch len(s.order) {
		case 0:
			return "", fmt.Errorf("aucune demande d'approbation en attente")
		case 1:
			return s.order[0], nil
		default:
			return "", fmt.Errorf("plusieurs demandes en attente, précisez laquelle : %s", strings.Join(s.order, ", "))
		}
	}
	if _, ok := s.byID[ref]; ok {
		return ref, nil
	}
	var found []string
	for _, id := range s.order {
		if strings.HasPrefix(id, ref) {
			found = append(found, id)
		}
	}
	if len(found) == 0 {
		for _, id := range s.seen {
			if strings.HasPrefix(id, ref) && !slices.Contains(found, id) {
				found = append(found, id)
			}
		}
	}
	switch len(found) {
	case 0:
		return ref, nil
	case 1:
		return found[0], nil
	default:
		return "", fmt.Errorf("préfixe ambigu : %s", strings.Join(found, ", "))
	}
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
