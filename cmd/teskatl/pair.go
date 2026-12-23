package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/bornholm/teskatl/proto"
)

func runPair(args []string) int {
	fs, socket := newFlags("pair", "")
	ttl := fs.Duration("ttl", 5*time.Minute, "durée de validité du code")
	attempts := fs.Int("attempts", 3, "nombre d'essais accordés avec ce code")
	noQR := fs.Bool("no-qr", false, "ne pas afficher le QR code")
	web := fs.Bool("web", false, "ouvrir aussi le QR code dans le navigateur, sur une page locale temporaire")
	asJSON := fs.Bool("json", false, "sortie JSONL : l'offre puis chaque étape")
	if code, stop := parse(fs, args); stop {
		return code
	}
	if *web && *asJSON {
		fmt.Fprintln(os.Stderr, "teskatl : --web et --json ne vont pas ensemble")
		return exitUsage
	}
	c, err := dial(*socket)
	if err != nil {
		return fail(err)
	}
	// Fermer la connexion annule la procédure (F02-06).
	defer c.Close()
	updates := newUpdateQueue()
	c.OnPairUpdate(updates.push)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	m, err := c.Request(ctx, func(id string) proto.Message {
		return &proto.PairStart{ID: id, TTL: int(ttl.Seconds()), Attempts: *attempts}
	})
	cancel()
	if err != nil {
		return fail(err)
	}
	offer, ok := m.(*proto.PairOffer)
	if !ok {
		return fail(fmt.Errorf("réponse inattendue : %s", m.MessageType()))
	}
	var page *pairWeb
	if *web {
		if page, err = startPairWeb(*offer); err != nil {
			fmt.Fprintf(os.Stderr, "Page web impossible : %v\n", err)
		} else {
			defer page.Close()
		}
	}
	if *asJSON {
		jsonLine(os.Stdout, offer)
	} else {
		fmt.Printf("Appairage avec la machine %q (%s)\n\n", offer.Machine, offer.PeerID)
		if !*noQR {
			if err := printQR(os.Stdout, offer.Invite); err != nil {
				fmt.Fprintf(os.Stderr, "QR code impossible : %v\n", err)
			}
			fmt.Println()
		}
		fmt.Printf("Code : %s\n", offer.Code)
		fmt.Printf("Valable jusqu'à %s, %d essais.\n", offer.Expires.Local().Format(time.TimeOnly), offer.Attempts)
		fmt.Printf("Contenu du QR code (pour teskatl remote pair) :\n%s\n\n", offer.Invite)
		switch {
		case page != nil:
			fmt.Printf("QR code en image, sur cette machine et pour un seul navigateur :\n%s\n\n", page.URL)
			if err := openBrowser(page.URL); err != nil {
				fmt.Fprintf(os.Stderr, "Navigateur non ouvert (%v) : ouvrez cette adresse vous-même.\n", err)
			}
		case !*web && !*noQR:
			fmt.Println("QR code illisible ? teskatl pair --web l'ouvre dans le navigateur.")
		}
		fmt.Println("En attente de l'appareil… (Ctrl-C annule)")
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	for {
		select {
		case <-sigs:
			if !*asJSON {
				fmt.Println("Appairage annulé.")
			}
			return exitFailure
		case <-c.Done():
			return fail(errors.New("connexion au démon perdue, procédure annulée"))
		case <-updates.ready():
			u, ok := updates.pop()
			if !ok {
				continue
			}
			if *asJSON {
				jsonLine(os.Stdout, &u)
			} else {
				printPairUpdate(u)
			}
			if page != nil {
				page.Update(u)
			}
			switch u.State {
			case proto.PairSucceeded:
				return exitOK
			case proto.PairFailed, proto.PairExpired, proto.PairCancelled:
				return exitFailure
			}
		}
	}
}

// updateQueue garde les étapes d'appairage dans l'ordre, sans en perdre :
// push est appelé par le lecteur de la connexion et ne doit pas bloquer,
// et l'état final doit toujours arriver. Les étapes d'une procédure sont
// peu nombreuses (deux par essai au plus) : la file n'a pas de borne.
type updateQueue struct {
	mu    sync.Mutex
	queue []proto.PairUpdate
	wake  chan struct{}
}

func newUpdateQueue() *updateQueue { return &updateQueue{wake: make(chan struct{}, 1)} }

func (q *updateQueue) push(u proto.PairUpdate) {
	q.mu.Lock()
	q.queue = append(q.queue, u)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// ready est prêt quand une étape attend ; pop la prend.
func (q *updateQueue) ready() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.queue) > 0 {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return q.wake
}

func (q *updateQueue) pop() (proto.PairUpdate, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.queue) == 0 {
		return proto.PairUpdate{}, false
	}
	u := q.queue[0]
	q.queue = q.queue[1:]
	return u, true
}

func printPairUpdate(u proto.PairUpdate) {
	switch u.State {
	case proto.PairInProgress:
		fmt.Println("Un appareil présente le code…")
	case proto.PairAttemptFailed:
		fmt.Printf("Essai manqué (%s) : %d essai(s) restant(s) avec le même code.\n", u.Message, u.Remaining)
	case proto.PairSucceeded:
		if u.Device != nil {
			fmt.Printf("Appareil appairé : %s (%s)\n", u.Device.Name, u.Device.ID)
		} else {
			fmt.Println("Appareil appairé.")
		}
	case proto.PairFailed:
		fmt.Println("Essais épuisés : procédure close. Relancez teskatl pair pour un nouveau code.")
	case proto.PairExpired:
		fmt.Println("Code expiré. Relancez teskatl pair pour un nouveau code.")
	case proto.PairCancelled:
		fmt.Printf("Appairage annulé (%s).\n", u.Message)
	default:
		fmt.Printf("%s %s\n", u.State, u.Message)
	}
}
