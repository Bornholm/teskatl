package remote

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/remote/client"
	"github.com/bornholm/teskatl/proto"
)

// Un appareil retire son propre appairage : la machine confirme, coupe
// tous ses flux, et l'appareil oublie la machine. Les autres appareils ne
// sont pas touchés.
func TestRevokeSelf(t *testing.T) {
	f := newFixture(t, Options{})
	a := newClient(t, "tel-A", client.Options{})
	b := newClient(t, "tel-B", client.Options{})
	f.pairClient(t, a)
	f.pairClient(t, b)
	ca, cb := dial(t, a, "poste"), dial(t, b, "poste")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	fc, err := ca.Files(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d, err := a.Unpair(ctx, "poste")
	if err != nil {
		t.Fatal(err)
	}
	if d.RevokedAt == nil || d.ID != a.PeerID() {
		t.Fatalf("appareil révoqué : %+v", d)
	}
	select {
	case <-ca.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("flux de session de l'appareil révoqué toujours ouvert")
	}
	if _, err := a.Machine("poste"); !errors.Is(err, client.ErrUnknownMachine) {
		t.Fatalf("machine toujours connue : %v", err)
	}
	for _, dev := range f.node.Devices() {
		if dev.ID == b.PeerID() && dev.RevokedAt != nil {
			t.Fatal("l'autre appareil a été révoqué")
		}
	}
	if _, err := cb.Sessions(ctx); err != nil {
		t.Fatalf("l'autre appareil est coupé : %v", err)
	}
	select {
	case <-fc.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("flux de fichiers de l'appareil révoqué toujours ouvert")
	}
}

// Les autres requêtes d'administration restent refusées à un appareil.
func TestDeviceAdminRefused(t *testing.T) {
	f := newFixture(t, Options{})
	a := newClient(t, "tel-A", client.Options{})
	f.pairClient(t, a)
	ca := dial(t, a, "poste")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, m := range []func(string) proto.Message{
		func(id string) proto.Message { return &proto.ListDevices{ID: id} },
		func(id string) proto.Message { return &proto.RevokeDevice{ID: id, Device: "tel-A"} },
		func(id string) proto.Message { return &proto.RenameDevice{ID: id, Device: "tel-A", Name: "x"} },
		func(id string) proto.Message { return &proto.PairStart{ID: id} },
	} {
		rctx, rcancel := context.WithTimeout(ctx, time.Second)
		_, err := ca.Request(rctx, m)
		rcancel()
		var re *clientapi.RemoteError
		if err == nil || errors.As(err, &re) && re.Code != proto.CodeBadRequest {
			t.Fatalf("requête d'administration acceptée : %v", err)
		}
	}
	if devs := f.node.Devices(); len(devs) != 1 || devs[0].RevokedAt != nil || devs[0].Name != "tel-A" {
		t.Fatalf("appareils : %+v", devs)
	}
}
