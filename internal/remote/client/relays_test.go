package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// silentSite ne répond jamais ; asked reçoit chaque requête.
func silentSite(t *testing.T) (url string, asked chan struct{}) {
	t.Helper()
	asked = make(chan struct{}, 8)
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(s.Close)
	return s.URL, asked
}

func newTestClient(t *testing.T, relays ...string) *Client {
	t.Helper()
	c, err := New(Options{StateDir: t.TempDir(), DeviceName: "Pixel", ListenAddrs: []string{"/ip4/127.0.0.1/tcp/0"}, Relays: relays, Rendezvous: relays})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Close interrompt et attend une résolution demandée par l'application :
// rien n'écrit plus le cache ensuite. Après Close, aucune ne part.
func TestCloseWaitsForResolveSite(t *testing.T) {
	site, asked := silentSite(t)
	c := newTestClient(t)
	done := make(chan error, 1)
	go func() {
		_, err := c.ResolveSite(context.Background(), site)
		done <- err
	}()
	<-asked
	start := time.Now()
	c.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("résolution interrompue sans erreur")
		}
	case <-time.After(time.Second):
		t.Fatal("résolution encore en cours après Close")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("arrêt en %s", d)
	}
	if _, err := c.ResolveSite(context.Background(), site); err == nil || len(asked) != 0 {
		t.Fatalf("résolution après Close : %v, %d requêtes", err, len(asked))
	}
}

// Une recherche en cours s'arrête avec le client, sans attendre ses 10 s.
func TestCloseEndsPairSearch(t *testing.T) {
	site, asked := silentSite(t)
	// Un rendez-vous mort, en plus : sans lui, la recherche n'a rien à
	// attendre une fois le site abandonné.
	c := newTestClient(t, site, "/ip4/127.0.0.1/tcp/1/p2p/12D3KooWBysjcDyzknsx8AxBhxnngJCk5hPvSCMxnx7BKNbyevrK")
	done := make(chan error, 1)
	go func() {
		_, err := c.Pair(context.Background(), "482-cactus-violon-sable")
		done <- err
	}()
	select {
	case <-asked:
	case err := <-done:
		t.Fatalf("recherche non lancée : %v", err)
	}
	c.Close()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("recherche encore en cours après Close")
	}
}
