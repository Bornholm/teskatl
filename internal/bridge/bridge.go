// Package bridge relie au démon un adaptateur qui ne sait pas tenir lui-même
// une connexion : il parle le contrat local (package proto) sur son entrée et
// sa sortie standard, une ligne par message, et le pont fait le reste.
//
// L'adaptateur écrit "hello", puis ses "event", "history", "approval_request",
// "approval_result", "command_ack", "models", "file_offer" et "bye", sans les
// numéroter. Le pont tire le flux, numérote, garde de quoi renvoyer après une coupure (ERR-01),
// regroupe les fragments de texte, tient l'annonce à jour, se reconnecte et
// démarre le démon s'il manque. Il écrit sur la sortie ce que le démon envoie
// à l'adaptateur, et un message "bridge" quand la connexion change d'état.
//
// Le pont dépose lui-même les fichiers joints à une instruction dans la boîte
// de réception du répertoire de travail : l'adaptateur reçoit leur chemin
// absolu dans FileInfo.Path. Quand il accepte l'instruction, le pont publie les
// "file_received" ; s'il la refuse, il retire les fichiers.
//
// Un "file_offer" porte un chemin absolu, tel que l'agent le donne : le pont
// résout ses liens et donne la taille. Sans démon, il est refusé aussitôt ;
// après une coupure, il est renvoyé.
//
// Plusieurs conversations peuvent se suivre sur un même pont : "bye" termine
// la session, et le "hello" suivant en ouvre une autre, sur un autre flux. La
// fin de l'entrée ferme la connexion sans terminer la session, sauf si un
// "bye" l'a précédée.
//
// L'adaptateur envoie l'historique à chaque ouverture, sans savoir si le démon
// suit déjà la conversation. Le pont l'écarte quand le démon l'avait gardée
// (Welcome.resumed) : il vient alors d'une autre instance de l'adaptateur, et
// le journal contient déjà la suite.
package bridge

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// États de la connexion, dans Status.State.
const (
	Connected = "connected"
	// Unreachable : le démon ne répond pas ; le pont réessaie.
	Unreachable = "unreachable"
	// Held : un service tient le démon, et il est arrêté ; Message dit
	// comment le démarrer.
	Held = "held"
	// Refused : le démon refuse la session ; Message dit pourquoi.
	Refused = "refused"
)

// Status est le message "bridge", du pont vers l'adaptateur.
type Status struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// MessageType rend "bridge".
func (Status) MessageType() string { return "bridge" }

// Options règle un pont.
type Options struct {
	Socket string
	In     io.Reader
	Out    io.Writer
	Logger *slog.Logger
	// Start démarre le démon quand il manque ; nil pour ne jamais le faire.
	// Un message non vide dit pourquoi elle s'en abstient.
	Start func(ctx context.Context) (held string, err error)

	// Réglages des tests.
	MaxQueue      int           // messages gardés pour un renvoi
	MaxQueueBytes int           // octets gardés pour un renvoi
	Window        time.Duration // regroupement des fragments
	MinBackoff    time.Duration
	MaxBackoff    time.Duration
	StartInterval time.Duration // entre deux démarrages du démon
	HelloTimeout  time.Duration
	CloseTimeout  time.Duration // pour vider la file avant de partir
}

func (o *Options) defaults() {
	set := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.MaxQueue == 0 {
		o.MaxQueue = 5000
	}
	if o.MaxQueueBytes == 0 {
		o.MaxQueueBytes = 32 << 20
	}
	set(&o.Window, 50*time.Millisecond)
	set(&o.MinBackoff, 200*time.Millisecond)
	set(&o.MaxBackoff, 5*time.Second)
	set(&o.StartInterval, 30*time.Second)
	set(&o.HelloTimeout, 5*time.Second)
	set(&o.CloseTimeout, time.Second)
}

// Run sert l'adaptateur jusqu'à la fin de son entrée.
func Run(ctx context.Context, o Options) error {
	o.defaults()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &bridge{o: o, out: proto.NewWriter(o.Out)}
	var links sync.WaitGroup
	var cur *link
	finish := func(bye *proto.Bye) {
		if cur != nil {
			cur.close(bye)
			cur = nil
		}
	}
	// Un lecteur à part : ctx peut finir pendant une lecture.
	type read struct {
		m   proto.Message
		err error
	}
	in := make(chan read)
	go func() {
		r := proto.NewReader(o.In)
		for {
			m, err := r.Read()
			select {
			case in <- read{m, err}:
			case <-ctx.Done():
				return
			}
			if err != nil && !errors.Is(err, proto.ErrMalformed) {
				return
			}
		}
	}()
	var err error
loop:
	for {
		var next read
		select {
		case next = <-in:
		case <-ctx.Done():
			err = ctx.Err()
			break loop
		}
		if errors.Is(next.err, proto.ErrMalformed) {
			o.Logger.Warn("ligne de l'adaptateur ignorée", "err", next.err)
			continue
		}
		if next.err != nil {
			if !errors.Is(next.err, io.EOF) {
				err = next.err
			}
			break
		}
		switch m := next.m.(type) {
		case *proto.Hello:
			finish(nil)
			l := newLink(b, *m)
			links.Go(func() { l.run(ctx) })
			cur = l
		case *proto.Bye:
			finish(m)
		default:
			if cur == nil {
				o.Logger.Warn("message sans session ignoré", "type", m.MessageType())
				continue
			}
			cur.push(m)
		}
	}
	finish(nil)
	links.Wait()
	return err
}

// bridge est ce que partagent les sessions successives d'un pont.
type bridge struct {
	o   Options
	out *proto.Writer

	mu        sync.Mutex
	status    Status
	lastStart time.Time
}

func (b *bridge) send(m proto.Message) {
	if err := b.out.Write(m); err != nil {
		b.o.Logger.Debug("adaptateur injoignable", "err", err)
	}
}

// report dit à l'adaptateur l'état de la connexion, quand il change.
func (b *bridge) report(s Status) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s == b.status {
		return
	}
	b.status = s
	b.o.Logger.Info("connexion", "state", s.State, "message", s.Message)
	b.send(&s)
}

// start démarre le démon, au plus une fois par StartInterval.
func (b *bridge) start(ctx context.Context) {
	b.mu.Lock()
	due := b.o.Start != nil && (b.lastStart.IsZero() || time.Since(b.lastStart) >= b.o.StartInterval)
	if due {
		b.lastStart = time.Now()
	}
	b.mu.Unlock()
	if !due {
		return
	}
	held, err := b.o.Start(ctx)
	switch {
	case err != nil:
		b.report(Status{State: Unreachable, Message: "démarrage du démon impossible : " + err.Error()})
	case held != "":
		b.report(Status{State: Held, Message: held})
	default:
		b.o.Logger.Info("démon démarré")
	}
}
