package bridge

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/bornholm/teskatl/internal/local"
	"github.com/bornholm/teskatl/proto"
)

// maxAcks borne les accusés gardés pendant une coupure.
const maxAcks = 1000

// item est un message numéroté : son type, et sa ligne encodée sans numéro.
type item struct {
	typ  string
	line []byte
}

// numbered rend la ligne avec son numéro, juste après le type.
func (it item) numbered(seq uint64) []byte {
	head := len(`{"type":`) + len(strconv.Quote(it.typ)) + 1
	out := make([]byte, 0, len(it.line)+32)
	out = append(out, it.line[:head]...)
	out = append(out, `"seq":`...)
	out = strconv.AppendUint(out, seq, 10)
	out = append(out, ',')
	out = append(out, it.line[head:]...)
	return append(out, '\n')
}

// link tient la connexion d'une session. push et close viennent de
// l'adaptateur ; run connecte, écrit et lit.
type link struct {
	b *bridge

	mu    sync.Mutex
	hello proto.Hello
	// queue porte les numéros first, first+1... Un message y reste après son
	// écriture : elle ne prouve pas que le démon l'a lu.
	queue []item
	bytes int
	first uint64
	// sent est le dernier numéro écrit sur la connexion en cours, ou déjà
	// reçu du démon.
	sent uint64
	acks []*proto.CommandAck
	// models répond à la dernière demande de modèles. Le démon n'en a qu'une à
	// la fois : une réponse pas encore écrite qu'une autre remplace est périmée.
	// Une demande coupée est perdue, le client la refait.
	models *proto.Models
	// placed : fichiers déposés pour des instructions pas encore accusées.
	placed map[string][]placed
	// offers : fichiers offerts aux clients, sans résultat encore.
	offers []*offer
	// online : le démon a accueilli la connexion en cours.
	online bool
	// welcomed : le démon a accueilli ce flux au moins une fois. known : il
	// suivait alors déjà la conversation, et l'historique est écarté.
	welcomed, known bool
	// delta est le fragment qui attend la suite.
	delta   *proto.Event
	timer   *time.Timer
	closing bool
	bye     *proto.Bye

	wake   chan struct{} // quelque chose à écrire
	closed chan struct{} // close demandé
}

func newLink(b *bridge, h proto.Hello) *link {
	h.Stream = rand.Text()
	if len(h.Versions) == 0 {
		h.Versions = proto.SupportedVersions
	}
	return &link{b: b, hello: h, first: 1, wake: make(chan struct{}, 1), closed: make(chan struct{})}
}

func (l *link) signal() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// push range un message de l'adaptateur, sans jamais attendre le démon.
func (l *link) push(m proto.Message) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return
	}
	switch m := m.(type) {
	case *proto.EventMsg:
		l.track(m.Event)
		if m.Event.Kind == proto.EventMessageDelta {
			l.coalesce(m.Event)
			return
		}
		l.flushDelta()
		l.enqueue(&proto.EventMsg{Event: m.Event})
	case *proto.History:
		if l.known {
			return
		}
		l.flushDelta()
		l.enqueue(&proto.History{Events: m.Events})
	case *proto.ApprovalRequest:
		l.flushDelta()
		l.enqueue(&proto.ApprovalRequest{Approval: m.Approval})
	case *proto.ApprovalResult:
		l.flushDelta()
		l.enqueue(&proto.ApprovalResult{ApprovalID: m.ApprovalID, Resolution: m.Resolution})
	case *proto.CommandAck:
		// Un accusé suit les événements qui l'ont précédé.
		l.flushDelta()
		l.settleFiles(m)
		l.acks = slices.DeleteFunc(l.acks, func(a *proto.CommandAck) bool { return a.CommandID == m.CommandID })
		if len(l.acks) >= maxAcks {
			l.acks = l.acks[1:]
		}
		l.acks = append(l.acks, m)
	case *proto.Models:
		// La liste suit un changement de modèle déjà publié.
		l.flushDelta()
		l.models = m
	case *proto.FileOffer:
		// L'offre suit les événements qui l'ont précédée.
		l.flushDelta()
		// Lire le fichier peut durer : la suite n'attend pas.
		go l.offer(*m)
	default:
		l.b.o.Logger.Warn("message de l'adaptateur ignoré", "type", m.MessageType())
		return
	}
	l.signal()
}

// track tient l'annonce à jour : une reconnexion redit l'état courant.
func (l *link) track(ev proto.Event) {
	switch ev.Kind {
	case proto.EventTurnStarted:
		l.hello.State, l.hello.TurnID = proto.StateRunning, ev.TurnID
	case proto.EventTurnEnded:
		l.hello.State, l.hello.TurnID = "", ""
	case proto.EventSessionUpdated:
		if ev.Model != "" {
			l.hello.Model = ev.Model
		}
		if ev.Title != "" {
			l.hello.Title = ev.Title
		}
		if ev.Reasoning != nil {
			l.hello.Reasoning = ev.Reasoning
		}
		if ev.Capabilities != nil {
			l.hello.Capabilities = ev.Capabilities
		}
	}
}

// coalesce regroupe les fragments qui se suivent dans un même message : un
// modèle rapide en produit des dizaines par seconde, et chacun coûte une
// écriture durable au démon.
func (l *link) coalesce(ev proto.Event) {
	if d := l.delta; d != nil && d.MessageID == ev.MessageID && d.Part == ev.Part && d.TurnID == ev.TurnID {
		d.Text += ev.Text
		return
	}
	l.flushDelta()
	l.delta = &ev
	l.timer = time.AfterFunc(l.b.o.Window, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.flushDelta()
		l.signal()
	})
}

func (l *link) flushDelta() {
	if l.delta == nil {
		return
	}
	l.timer.Stop()
	d := l.delta
	l.delta = nil
	l.enqueue(&proto.EventMsg{Event: *d})
}

func (l *link) enqueue(m proto.Message) {
	line, err := proto.Marshal(m)
	if err != nil {
		l.b.o.Logger.Warn("message non encodable ignoré", "type", m.MessageType(), "err", err)
		return
	}
	l.queue = append(l.queue, item{m.MessageType(), line})
	l.bytes += len(line)
	for len(l.queue) > 1 && (len(l.queue) > l.b.o.MaxQueue || l.bytes > l.b.o.MaxQueueBytes) {
		l.drop(1)
	}
}

// drop retire les n plus anciens messages.
func (l *link) drop(n int) {
	for _, it := range l.queue[:n] {
		l.bytes -= len(it.line)
	}
	clear(l.queue[:n])
	l.queue = l.queue[n:]
	l.first += uint64(n)
}

// close termine la session après l'envoi de ce qui attend, avec bye s'il est
// donné. Elle n'attend pas.
func (l *link) close(bye *proto.Bye) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return
	}
	l.flushDelta()
	// Plus aucun accusé ne viendra pour ces instructions.
	for _, done := range l.placed {
		remove(done)
	}
	l.placed = nil
	for _, o := range l.offers {
		l.refuse(o.msg.OfferID, proto.CodeSessionEnded, "la session est terminée")
	}
	l.offers = nil
	l.closing, l.bye = true, bye
	close(l.closed)
}

// errStop : cette session ne se reconnectera pas.
var errStop = errors.New("bridge: fin de la session")

// run tient la connexion jusqu'à close.
func (l *link) run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Un départ a CloseTimeout pour vider la file.
	go func() {
		select {
		case <-l.closed:
			t := time.NewTimer(l.b.o.CloseTimeout)
			defer t.Stop()
			select {
			case <-t.C:
				cancel()
			case <-ctx.Done():
			}
		case <-ctx.Done():
		}
	}()
	backoff := l.b.o.MinBackoff
	for ctx.Err() == nil {
		ready, err := l.serve(ctx)
		if errors.Is(err, errStop) {
			return
		}
		// Une connexion perdue aussitôt établie n'abrège pas l'attente.
		if ready >= l.b.o.MaxBackoff {
			backoff = l.b.o.MinBackoff
		}
		l.b.o.Logger.Debug("connexion perdue", "err", err)
		if l.isClosing() && ready == 0 {
			// Le démon manque et l'agent s'en va : rien à attendre.
			return
		}
		if missing(err) && !l.isClosing() {
			l.b.start(ctx)
		}
		select {
		case <-time.After(backoff):
		case <-l.closed:
			// Une dernière tentative, tout de suite. Si elle échoue, ready
			// vaut 0 et la boucle s'arrête.
		case <-ctx.Done():
		}
		backoff = min(backoff*2, l.b.o.MaxBackoff)
	}
}

func (l *link) isClosing() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closing
}

// missing indique qu'aucun démon n'écoute.
func missing(err error) bool { return errors.Is(err, local.ErrDaemonUnreachable) }

// serve ouvre une connexion et la sert. Il rend sa durée, 0 si le démon n'a
// pas accueilli la session.
func (l *link) serve(ctx context.Context) (time.Duration, error) {
	nc, err := local.DialRaw(ctx, l.b.o.Socket)
	if err != nil {
		if !l.isClosing() {
			msg := ""
			if errors.Is(err, local.ErrUnsafeSocketDir) {
				msg = err.Error()
			}
			l.unreachable(msg)
		}
		return 0, err
	}
	defer nc.Close()
	defer context.AfterFunc(ctx, func() { nc.Close() })()

	l.mu.Lock()
	hello := l.hello
	l.mu.Unlock()
	_ = nc.SetDeadline(time.Now().Add(l.b.o.HelloTimeout))
	if err := proto.NewWriter(nc).Write(&hello); err != nil {
		return 0, err
	}
	r := proto.NewReader(nc)
	m, err := r.Read()
	if err != nil {
		return 0, fmt.Errorf("pas de réponse à l'annonce : %w", err)
	}
	_ = nc.SetDeadline(time.Time{})
	switch m := m.(type) {
	case *proto.Welcome:
		l.welcome(m)
	case *proto.Refused:
		if !l.isClosing() {
			l.b.report(Status{State: Refused, Message: fmt.Sprintf("%s (%s)", m.Message, m.Code)})
		}
		if m.Code == proto.CodeUnsupportedVersion {
			// Réessayer ne changerait rien (F20-13).
			return 0, errStop
		}
		return 0, fmt.Errorf("session refusée : %s", m.Message)
	default:
		return 0, fmt.Errorf("réponse inattendue à l'annonce : %s", m.MessageType())
	}
	start := time.Now()
	if !l.isClosing() {
		l.b.report(Status{State: Connected})
		l.b.send(m)
	}
	readErr := make(chan error, 1)
	go func() { readErr <- l.read(r) }()
	err = l.write(nc, readErr)
	nc.Close()
	l.mu.Lock()
	l.online = false
	l.mu.Unlock()
	return max(time.Since(start), 1), err
}

func (l *link) unreachable(msg string) {
	l.b.mu.Lock()
	// Un motif plus précis déjà donné reste vrai tant que rien n'a répondu.
	keep := msg == "" && (l.b.status.State == Held || l.b.status.State == Unreachable)
	l.b.mu.Unlock()
	if !keep {
		l.b.report(Status{State: Unreachable, Message: msg})
	}
}

// welcome oublie ce que le démon a journalisé. Au premier accueil d'une
// conversation qu'il suivait déjà, l'historique est écarté : aucun numéro n'est
// encore parti, la file se renumérote.
func (l *link) welcome(w *proto.Welcome) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.welcomed && w.Resumed {
		l.known = true
		l.queue = slices.DeleteFunc(l.queue, func(it item) bool {
			if it.typ != proto.TypeHistory {
				return false
			}
			l.bytes -= len(it.line)
			return true
		})
	}
	l.welcomed, l.online = true, true
	// Une offre sans résultat repart : le démon rejoue celui d'une offre déjà
	// traitée.
	l.offers = slices.DeleteFunc(l.offers, func(o *offer) bool {
		o.sent = false
		late := time.Now().After(o.expires)
		if late {
			l.refuse(o.msg.OfferID, proto.CodeSessionUnavailable, "le démon Teskatl n'a pas répondu à temps")
		}
		return late
	})
	last := l.first + uint64(len(l.queue)) - 1
	received := min(w.Received, last)
	if received >= l.first {
		l.drop(int(received - l.first + 1))
	}
	l.sent = received
}

// read transmet à l'adaptateur ce que le démon envoie.
func (l *link) read(r *proto.Reader) error {
	for {
		m, err := r.Read()
		if errors.Is(err, proto.ErrMalformed) {
			l.b.o.Logger.Warn("ligne du démon ignorée", "err", err)
			continue
		}
		if err != nil {
			return err
		}
		if l.isClosing() {
			continue
		}
		if res, ok := m.(*proto.FileOfferResult); ok {
			l.offered(res.OfferID)
		}
		if p, ok := m.(*proto.Prompt); ok {
			if err := l.placeFiles(p); errors.Is(err, errStop) {
				continue
			} else if err != nil {
				l.b.o.Logger.Warn("pièce jointe non déposée", "command", p.CommandID, "err", err)
				l.push(&proto.CommandAck{CommandID: p.CommandID, Status: proto.AckRejected, Code: proto.CodeAgentRejected, Message: "pièce jointe non déposée : " + err.Error()})
				continue
			}
		}
		l.b.send(m)
	}
}

// write écrit ce qui attend, dans l'ordre : les messages numérotés, puis les
// accusés, la liste des modèles et les offres, puis l'adieu.
func (l *link) write(nc net.Conn, readErr <-chan error) error {
	for {
		line, bye := l.next()
		if line != nil {
			if _, err := nc.Write(line); err != nil {
				return err
			}
			if bye {
				// Le démon ferme après l'avoir lu : attendre évite que le
				// processus s'arrête avec des octets en route.
				<-readErr
				return errStop
			}
			continue
		}
		if bye {
			return errStop
		}
		select {
		case <-l.wake:
		case <-l.closed:
		case err := <-readErr:
			return err
		}
	}
}

// next rend la prochaine ligne à écrire, nil s'il n'y a rien. last est vrai
// quand il n'y aura plus rien après elle.
func (l *link) next() (line []byte, last bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if end := l.first + uint64(len(l.queue)) - 1; l.sent < end {
		if l.first > l.sent+1 {
			// La file n'a plus la suite. La lacune prend le dernier numéro
			// perdu : renvoyée, elle n'est journalisée qu'une fois.
			missing := l.first - 1 - l.sent
			l.sent = l.first - 1
			return encode(&proto.EventMsg{Seq: l.sent, Event: proto.Event{Kind: proto.EventHistoryGap, Missing: int(missing)}}), false
		}
		l.sent++
		return l.queue[l.sent-l.first].numbered(l.sent), false
	}
	if len(l.acks) > 0 {
		// Un accusé perdu avec la connexion n'est pas renvoyé : le démon a
		// déjà clos la commande, au résultat inconnu, en la voyant tomber.
		a := l.acks[0]
		l.acks = l.acks[1:]
		return encode(a), false
	}
	if m := l.models; m != nil {
		l.models = nil
		return encode(m), false
	}
	for _, o := range l.offers {
		if !o.sent {
			o.sent = true
			return encode(&o.msg), false
		}
	}
	if l.closing {
		if l.bye != nil {
			return encode(l.bye), true
		}
		return nil, true
	}
	return nil, false
}

func encode(m proto.Message) []byte {
	line, err := proto.Marshal(m)
	if err != nil {
		return []byte("\n")
	}
	return append(line, '\n')
}
