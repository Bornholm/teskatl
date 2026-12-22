package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/bornholm/teskatl/proto"
)

func runStatus(args []string) int {
	fs, socket := newFlags("status", "")
	asJSON := fs.Bool("json", false, "sortie JSON")
	if code, stop := parse(fs, args); stop {
		return code
	}
	c, err := dial(*socket)
	if err != nil {
		return fail(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := c.Status(ctx)
	if err != nil {
		return fail(err)
	}
	if *asJSON {
		return printJSON(st)
	}
	fmt.Printf("Démon      : en marche, pid %d, version %s\n", st.PID, st.Version)
	fmt.Printf("Socket     : %s\n", st.Socket)
	fmt.Printf("Démarré    : %s (%s)\n", st.StartedAt.Local().Format(time.DateTime), since(st.StartedAt))
	fmt.Printf("Contrat    : version %d\n", st.ProtocolVersion)
	fmt.Printf("Sessions   : %d, dont %d non terminées\n", st.Sessions, st.ActiveSessions)
	fmt.Printf("Connexions : %d adaptateurs, %d clients\n", st.Adapters, st.Clients)
	printRemoteStatus(st.Remote)
	return exitOK
}

// printRemoteStatus décrit l'accès distant : identité, adresses, relais et
// appareils connectés.
func printRemoteStatus(r *proto.RemoteStatus) {
	if r == nil {
		fmt.Println("Distant    : désactivé (--no-remote)")
		return
	}
	if r.Error != "" {
		fmt.Printf("Distant    : indisponible (%s)\n", r.Error)
		fmt.Printf("Appareils  : %d autorisés\n", r.Devices)
		return
	}
	fmt.Printf("Distant    : machine %q, identité %s\n", r.Name, r.PeerID)
	for i, a := range r.Listen {
		label := "Écoute     :"
		if i > 0 {
			label = "            "
		}
		fmt.Printf("%s %s\n", label, a)
	}
	for i, a := range r.Addrs {
		label := "Annoncées  :"
		if i > 0 {
			label = "            "
		}
		fmt.Printf("%s %s\n", label, a)
	}
	for i, s := range r.RelaySites {
		label := "Sites      :"
		if i > 0 {
			label = "            "
		}
		fmt.Printf("%s %s (%s)\n", label, s.URL, siteState(s))
	}
	if len(r.Relays)+len(r.RelaySites) == 0 {
		fmt.Println("Relais     : aucun configuré (--relay)")
	}
	for i, rs := range r.Relays {
		label := "Relais     :"
		if i > 0 {
			label = "            "
		}
		fmt.Printf("%s %s (%s)\n", label, rs.Addr, relayState(rs))
	}
	if len(r.Rendezvous)+len(r.RelaySites) == 0 {
		fmt.Println("Rendez-vous: aucun configuré (--rendezvous)")
	}
	for i, rs := range r.RendezvousStatus {
		label := "Rendez-vous:"
		if i > 0 {
			label = "            "
		}
		fmt.Printf("%s %s (%s)\n", label, rs.Addr, rendezvousState(rs))
	}
	if r.Pairing {
		fmt.Println("Appairage  : procédure ouverte")
	}
	fmt.Printf("Appareils  : %d autorisés, %d connectés\n", r.Devices, len(r.Connected))
	for _, d := range r.Connected {
		fmt.Printf("             %s (%s), %s\n", d.Name, d.ID, deviceState(d))
	}
}

// siteState décrit la lecture d'un site de relais.
func siteState(s proto.RelaySite) string {
	if s.ServedBy != "" {
		to := s.ServedBy
		s.ServedBy = ""
		return siteState(s) + " ; redirige vers " + to
	}
	switch {
	case s.Error != "" && s.FetchedAt != nil:
		return "dernière réponse gardée, " + since(*s.FetchedAt) + " ; échec depuis : " + s.Error
	case s.Error != "":
		return "jamais lu : " + s.Error
	case s.FetchedAt == nil:
		return "pas encore lu"
	}
	return "lu " + since(*s.FetchedAt)
}

// relayState décrit la réservation chez un relais.
func relayState(rs proto.RelayStatus) string {
	switch {
	case rs.Reserved:
		return "circuit réservé"
	case rs.Connected:
		return "connecté, sans circuit annoncé"
	}
	return "injoignable"
}

// rendezvousState décrit l'inscription à un rendez-vous.
func rendezvousState(rs proto.RendezvousStatus) string {
	switch {
	case rs.At == nil:
		return "inscription en cours"
	case rs.Registered:
		return "inscrite " + since(*rs.At)
	}
	return "échec de l'inscription : " + rs.Error
}

func runSessions(args []string) int {
	fs, socket := newFlags("sessions", "")
	asJSON := fs.Bool("json", false, "sortie JSON")
	all := fs.Bool("all", false, "inclure les sessions terminées")
	rf := remoteFlags(fs)
	machine := fs.String("remote", "", "lister les sessions d'une machine appairée, par libp2p")
	if code, stop := parse(fs, args); stop {
		return code
	}
	connect := socketDialer(*socket)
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
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := c.Sessions(ctx)
	if err != nil {
		return fail(err)
	}
	shown := make([]proto.SessionInfo, 0, len(list))
	for _, s := range list {
		if *all || s.State != proto.StateEnded {
			shown = append(shown, s)
		}
	}
	if *asJSON {
		return printJSON(shown)
	}
	if len(shown) == 0 {
		fmt.Fprintln(os.Stderr, "Aucune session.")
		return exitOK
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SESSION\tAGENT\tÉTAT\tRÉPERTOIRE\tMODÈLE\tACTIVITÉ\tLIEN")
	for _, s := range shown {
		agent := s.Agent.Name
		if s.Agent.Version != "" {
			agent += " " + s.Agent.Version
		}
		state := stateLabel(s.State)
		if s.State == proto.StateEnded && s.EndReason != "" {
			state += " (" + s.EndReason + ")"
		}
		if len(s.Questions) > 0 && answerable(s) {
			state += " (question posée)"
		}
		if s.LocalPrompt != nil && answerable(s) {
			state += " (réponse attendue au terminal)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", s.ID, agent, state, shortPath(s.Cwd), dash(s.Model), since(s.LastActivity), linkLabel(s.Link))
	}
	tw.Flush()
	return exitOK
}

// linkLabel décrit le lien d'une session vers celle qu'elle suit, reprend
// ou dérive.
func linkLabel(l *proto.Link) string {
	if l == nil {
		return "-"
	}
	target := l.SessionID
	if target == "" {
		target = l.AgentSessionID + " (hors journal)"
	}
	switch l.Relation {
	case proto.RelationFollows:
		return "suit " + target
	case proto.RelationResumes:
		return "reprend " + target
	case proto.RelationForks:
		return "dérive de " + target
	}
	return l.Relation + " " + target
}

func printJSON(v any) int {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fail(err)
	}
	return exitOK
}

func stateLabel(s string) string {
	switch s {
	case proto.StateIdle:
		return "en attente"
	case proto.StateRunning:
		return "en cours"
	case proto.StateAwaitingApproval:
		return "approbation requise"
	case proto.StateUnavailable:
		return "indisponible"
	case proto.StateEnded:
		return "terminée"
	}
	return s
}

func shortPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func since(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := time.Since(t).Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("il y a %ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("il y a %dmin", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("il y a %dh", int(d.Hours()))
	}
	return t.Local().Format(time.DateOnly)
}
