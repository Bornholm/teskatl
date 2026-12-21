package testadapter

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/conformance"
	"github.com/bornholm/teskatl/proto"
)

// Une instruction qui arrive pendant que le tour se termine est jouée, et
// non oubliée dans la file.
func TestPromptDuringIdleTransitionIsPlayed(t *testing.T) {
	env := conformance.NewEnv(t)
	a, err := Connect(context.Background(), Config{Socket: env.Socket, Cwd: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var once sync.Once
	a.hookBeforeIdle = func(x *Adapter) {
		once.Do(func() {
			x.onPrompt(&proto.Prompt{CommandID: "late", Content: proto.TextContent("tardive")})
		})
	}
	go a.Run(context.Background())

	c := env.Dial(t)
	sub, err := c.Subscribe(context.Background(), a.SessionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	acks, err := c.Prompt(proto.Prompt{CommandID: "first", SessionID: a.SessionID, Content: proto.TextContent("première")})
	if err != nil {
		t.Fatal(err)
	}
	for range acks {
	}
	ended := 0
	timeout := time.After(3 * time.Second)
	for ended < 2 {
		select {
		case rec := <-sub.Records():
			if rec.Event.Kind == proto.EventTurnEnded {
				ended++
			}
		case <-timeout:
			t.Fatalf("%d tours joués sur 2 : l'instruction tardive est perdue", ended)
		}
	}
}
