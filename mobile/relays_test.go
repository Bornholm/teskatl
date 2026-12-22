package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/relayurl"
)

const relayAddr = "/dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB"

func relaySite(t *testing.T) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"version":1,"relays":[%q],"rendezvous":[]}`, relayAddr)
	}))
	t.Cleanup(s.Close)
	return s
}

func resolve(t *testing.T, c *Core, address string) relayView {
	t.Helper()
	js, err := c.ResolveRelay(address)
	if err != nil {
		t.Fatal(err)
	}
	var v relayView
	if err := json.Unmarshal([]byte(js), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func relaysOf(t *testing.T, c *Core) []relayView {
	t.Helper()
	js, err := c.Relays()
	if err != nil {
		t.Fatal(err)
	}
	var v []relayView
	if err := json.Unmarshal([]byte(js), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestResolveRelay(t *testing.T) {
	c := openCore(t, t.TempDir(), nil)
	site := relaySite(t)
	if v := resolve(t, c, site.URL+"/"); v.Address != site.URL || v.Kind != RelayURL || v.Failure != nil || v.FetchedAt == nil ||
		len(v.Relays) != 1 || v.Relays[0] != relayAddr || len(v.Rendezvous) != 0 {
		t.Fatalf("%+v", v)
	}
	if got := relaysOf(t, c); len(got) != 0 {
		t.Fatalf("une résolution a changé les réglages : %+v", got)
	}
	if v := resolve(t, c, relayAddr); v.Kind != RelayMultiaddr || len(v.Relays) != 1 || len(v.Rendezvous) != 1 || v.Failure != nil {
		t.Fatalf("%+v", v)
	}
	tls := httptest.NewTLSServer(http.NotFoundHandler())
	defer tls.Close()
	empty := httptest.NewServer(http.NotFoundHandler())
	defer empty.Close()
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") }))
	defer html.Close()
	for in, code := range map[string]string{
		"":                         CodeRelayBadAddress,
		"http://relay.example.org": CodeRelayBadAddress,
		"https://127.0.0.1:1":      CodeRelayNoAnswer,
		tls.URL:                    CodeRelayCertificate,
		empty.URL:                  CodeRelayNoDocument,
		html.URL:                   CodeRelayInvalidDocument,
	} {
		if v := resolve(t, c, in); v.Failure == nil || v.Failure.Code != code || v.FetchedAt != nil {
			t.Errorf("%q : %+v %+v, attendu %s", in, v, v.Failure, code)
		}
	}
}

// Une redirection vers un autre hôte se voit : c'est lui qui choisit le relais.
func TestResolveRelayShowsDelegation(t *testing.T) {
	c := openCore(t, t.TempDir(), nil)
	e := relayurl.Entry{Relays: []string{relayAddr}, FetchedAt: time.Now(), ServedBy: "https://www.example.org/relay.json"}
	if v := siteView("https://example.org", e); v.ServedBy != e.ServedBy {
		t.Fatalf("%+v", v)
	}
	if v := resolve(t, c, relaySite(t).URL); v.ServedBy != "" {
		t.Fatalf("%+v", v)
	}
}

func TestOpenNamesTheBadList(t *testing.T) {
	for field, want := range map[string]string{"relays": "options : relais", "rendezvous": "options : rendez-vous"} {
		_, err := Open(t.TempDir(), "Pixel", fmt.Sprintf(`{%q:["none"]}`, field), nil)
		if err == nil || CodeOf(err.Error()) != CodeBadRequest || !strings.Contains(err.Error(), want) {
			t.Errorf("%s : %v", field, err)
		}
	}
}

// Une résolution interrompue ne passe pas pour une réussite.
func TestInterruptedResolutionFails(t *testing.T) {
	at := time.Now()
	e := relayurl.Entry{Relays: []string{relayAddr}, FetchedAt: at}
	v := resolvedView("https://relay.example.org", e, context.Canceled, true)
	if v.Failure == nil || v.Failure.Code != CodeRelayNoAnswer || v.FetchedAt == nil || len(v.Relays) != 1 || v.Rendezvous == nil {
		t.Fatalf("%+v", v)
	}
	e.Code = relayurl.CodeNameNotFound
	if v := resolvedView("https://relay.example.org", e, errors.New("x"), false); v.Failure.Code != CodeRelayNoAnswer {
		t.Fatalf("sans réseau : %+v", v.Failure)
	}
}

// Réglage à chaud, puis dernière bonne réponse relue sans réseau à la
// réouverture.
func TestSetRelays(t *testing.T) {
	dir := t.TempDir()
	c := openCore(t, dir, nil)
	site := relaySite(t)
	list := fmt.Sprintf(`[%q]`, site.URL)
	if err := c.SetRelays(list, list); err != nil {
		t.Fatal(err)
	}
	resolve(t, c, site.URL)
	if err := c.SetRelays(`["none"]`, ""); CodeOf(fmt.Sprint(err)) != CodeBadRequest {
		t.Fatalf("adresse mal formée : %v", err)
	}
	if err := c.SetRelays(`{`, ""); CodeOf(fmt.Sprint(err)) != CodeBadRequest {
		t.Fatalf("JSON illisible : %v", err)
	}
	if got := relaysOf(t, c); len(got) != 1 || got[0].Address != site.URL {
		t.Fatalf("un refus a changé les réglages : %+v", got)
	}
	c.Close()
	site.Close()

	options := strings.Replace(testOptions, "{", fmt.Sprintf(`{"relays":[%q],`, site.URL), 1)
	again, err := Open(dir, "Pixel", options, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got := relaysOf(t, again); len(got) != 1 || got[0].FetchedAt == nil || got[0].Relays[0] != relayAddr {
		t.Fatalf("hors ligne : %+v", got)
	}
	if v := resolve(t, again, site.URL); v.Failure == nil || v.Failure.Code != CodeRelayNoAnswer || len(v.Relays) != 1 || v.FetchedAt == nil {
		t.Fatalf("site arrêté : %+v", v)
	}
	if err := again.SetRelays("", ""); err != nil || len(relaysOf(t, again)) != 0 {
		t.Fatal(err)
	}
}
