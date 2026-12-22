package clientapi

import (
	"fmt"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/proto"
)

// servedConn est une connexion vue du démon : les messages du client sont
// poussés sur in, les réponses arrivent sur out.
type servedConn struct{ *fakeConn }

func (c servedConn) Send(m proto.Message) error { return c.Write(m) }

// muteAdapter ne répond à rien.
type muteAdapter struct{}

func (muteAdapter) Send(proto.Message) error { return nil }
func (muteAdapter) Close() error             { return nil }

// Un client qui enchaîne les listes de modèles n'en a que quelques-unes en
// attente : les suivantes sont refusées aussitôt, et la connexion sert encore
// ses autres requêtes.
func TestModelRequestsAreBounded(t *testing.T) {
	reg, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	s, _, err := reg.Open(proto.Hello{Agent: proto.Agent{Name: "a"}, AgentSessionID: "x", Cwd: "/w", Capabilities: []string{proto.CapModels}}, muteAdapter{})
	if err != nil {
		t.Fatal(err)
	}
	c := servedConn{newFakeConn()}
	served := make(chan struct{})
	go func() {
		Serve(c, &proto.ClientHello{Versions: proto.SupportedVersions, Client: "test"}, Options{Registry: reg})
		close(served)
	}()
	<-c.out // welcome
	const asked = 10
	for i := range asked {
		c.in <- &proto.ListModels{ID: fmt.Sprint(i), SessionID: s.ID}
	}
	c.in <- &proto.ListSessions{ID: "fin"}
	busy := 0
	for {
		select {
		case m := <-c.out:
			if e, ok := m.(*proto.Error); ok && e.Code == proto.CodeBusy {
				busy++
				continue
			}
			if _, ok := m.(*proto.Sessions); !ok {
				t.Fatalf("réponse %#v", m)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("pas de réponse")
		}
		break
	}
	if busy != asked-maxModelRequests {
		t.Errorf("%d refus sur %d demandes, %d attendus", busy, asked, asked-maxModelRequests)
	}
	// La fin de la connexion n'attend pas les listes.
	c.Close()
	select {
	case <-served:
	case <-time.After(2 * time.Second):
		t.Fatal("la connexion attend ses listes")
	}
}
