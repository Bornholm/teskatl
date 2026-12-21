package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bornholm/teskatl/proto"
)

func runPair(args []string) int {
	fs, socket := newFlags("pair", "")
	ttl := fs.Duration("ttl", 5*time.Minute, "durée de validité du code")
	attempts := fs.Int("attempts", 3, "nombre d'essais accordés avec ce code")
	noQR := fs.Bool("no-qr", false, "ne pas afficher le QR code")
	asJSON := fs.Bool("json", false, "sortie JSONL : l'offre puis chaque étape")
	if code, stop := parse(fs, args); stop {
		return code
	}
	c, err := dial(*socket)
	if err != nil {
		return fail(err)
	}
	// Fermer la connexion annule la procédure (F02-06).
	defer c.Close()
	updates := make(chan proto.PairUpdate, 16)
	c.OnPairUpdate(func(u proto.PairUpdate) {
		select {
		case updates <- u:
		default:
		}
	})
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
		case u := <-updates:
			if *asJSON {
				jsonLine(os.Stdout, &u)
			} else {
				printPairUpdate(u)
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
