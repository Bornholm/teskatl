package main

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/bornholm/teskatl/proto"
)

const devicesUsage = `Usage : teskatl devices <list|revoke|rename> [options]
  list [--all] [--json]   liste les appareils autorisés (--all : révoqués aussi)
  revoke <appareil>       révoque un appareil et coupe ses connexions
  rename <appareil> <nom> renomme un appareil
Un appareil se désigne par son identité, un préfixe ou un suffixe de
celle-ci, ou son nom.`

func runDevices(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, devicesUsage)
		return exitUsage
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "-h", "--help", "help":
		fmt.Println(devicesUsage)
		return exitOK
	case "list", "ls":
		return devicesList(args)
	case "revoke":
		return deviceChange("revoke", "<appareil>", 1, args, func(id string, a []string) proto.Message {
			return &proto.RevokeDevice{ID: id, Device: a[0]}
		})
	case "rename":
		return deviceChange("rename", "<appareil> <nom>", 2, args, func(id string, a []string) proto.Message {
			return &proto.RenameDevice{ID: id, Device: a[0], Name: a[1]}
		})
	}
	fmt.Fprintf(os.Stderr, "teskatl devices : sous-commande inconnue : %s\n\n%s\n", sub, devicesUsage)
	return exitUsage
}

func devicesList(args []string) int {
	fs, socket := newFlags("devices list", "")
	all := fs.Bool("all", false, "inclure les appareils révoqués")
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
	m, err := c.Request(ctx, func(id string) proto.Message { return &proto.ListDevices{ID: id} })
	if err != nil {
		return fail(err)
	}
	list := m.(*proto.Devices).Devices
	shown := make([]proto.DeviceInfo, 0, len(list))
	for _, d := range list {
		if *all || d.RevokedAt == nil {
			shown = append(shown, d)
		}
	}
	if *asJSON {
		return printJSON(shown)
	}
	if len(shown) == 0 {
		fmt.Fprintln(os.Stderr, "Aucun appareil. Pour en appairer un : teskatl pair")
		return exitOK
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "APPAREIL\tNOM\tÉTAT\tAPPAIRÉ\tDERNIÈRE CONNEXION")
	for _, d := range shown {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", d.ID, d.Name, deviceState(d), d.PairedAt.Local().Format(time.DateTime), lastSeen(d))
	}
	tw.Flush()
	return exitOK
}

func deviceState(d proto.DeviceInfo) string {
	switch {
	case d.RevokedAt != nil:
		return "révoqué le " + d.RevokedAt.Local().Format(time.DateTime)
	case d.Connected && d.Path == "relayed":
		return "connecté (relais)"
	case d.Connected && d.Path == "direct":
		return "connecté (direct)"
	case d.Connected:
		return "connecté"
	}
	return "autorisé"
}

func lastSeen(d proto.DeviceInfo) string {
	if d.LastSeen == nil {
		return "-"
	}
	return since(*d.LastSeen)
}

func deviceChange(name, argsUsage string, n int, args []string, build func(id string, a []string) proto.Message) int {
	fs, socket := newFlags("devices "+name, argsUsage)
	if code, stop := parse(fs, args); stop {
		return code
	}
	if fs.NArg() != n {
		fs.Usage()
		return exitUsage
	}
	c, err := dial(*socket)
	if err != nil {
		return fail(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m, err := c.Request(ctx, func(id string) proto.Message { return build(id, fs.Args()) })
	if err != nil {
		return fail(err)
	}
	d := m.(*proto.DeviceMsg).Device
	switch name {
	case "revoke":
		fmt.Printf("Appareil révoqué : %s (%s). Ses connexions sont coupées ; un nouvel appairage lui sera nécessaire.\n", d.Name, d.ID)
	default:
		fmt.Printf("Appareil renommé : %s (%s)\n", d.Name, d.ID)
	}
	return exitOK
}
