package relayhttp

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bornholm/teskatl/internal/relayurl"
)

const id = "/p2p/12D3KooWBysjcDyzknsx8AxBhxnngJCk5hPvSCMxnx7BKNbyevrK"

func get(t *testing.T, in Info, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, nil)
	r.Host = "evil.example.net"
	w := httptest.NewRecorder()
	Handler(func() Info { return in }, slog.New(slog.DiscardHandler)).ServeHTTP(w, r)
	return w
}

func TestInfoAddresses(t *testing.T) {
	in := NewInfo("ID", "v1.2.3", "", nil,
		[]string{"/dns4/relay.example.org/tcp/4002" + id, "/dns4/relay.example.org/udp/4002/quic-v1" + id},
		[]string{
			"/dns4/relay.example.org/tcp/4002" + id,
			"/ip4/127.0.0.1/tcp/4002" + id, "/ip6/::1/tcp/4002" + id, "/ip6/fe80::1/tcp/4002" + id,
			"/ip4/192.168.1.5/tcp/4002" + id, "/ip4/192.168.1.5/udp/4002/quic-v1" + id,
			"/ip6/2606:4700::1/udp/4002/quic-v1" + id, "/ip4/1.1.1.1/udp/4002/quic-v1" + id,
		})
	if want := []string{
		"/dns4/relay.example.org/udp/4002/quic-v1" + id, "/dns4/relay.example.org/tcp/4002" + id,
		"/ip4/1.1.1.1/udp/4002/quic-v1" + id, "/ip6/2606:4700::1/udp/4002/quic-v1" + id,
	}; !slices.Equal(in.Addresses, want) {
		t.Fatalf("publiques : %v", in.Addresses)
	}
	if len(in.PrivateAddresses) != 0 {
		t.Fatalf("réseau interne montré par un relais public : %v", in.PrivateAddresses)
	}
	lan := []string{"/ip4/192.168.1.5/tcp/4002" + id, "/ip4/192.168.1.5/udp/4002/quic-v1" + id}
	if got := NewInfo("ID", "dev", "", nil, nil, lan).PrivateAddresses; !slices.Equal(got, []string{lan[1], lan[0]}) {
		t.Fatalf("privées : %v", got)
	}
	if want := "teskatl relay add " + in.Addresses[0]; in.Commands.RelayAdd != want {
		t.Fatalf("%+v", in.Commands)
	}
	site := NewInfo("ID", "v1.2.3", "https://relay.example.org", nil, []string{in.Addresses[0]}, nil)
	if c := site.Commands; c.RelayAdd != "teskatl relay add https://relay.example.org" || c.Init != "teskatl init --relay https://relay.example.org --rendezvous https://relay.example.org" {
		t.Fatalf("%+v", c)
	}
	if in.Source != repository+"/tree/v1.2.3" {
		t.Fatal(in.Source)
	}
	if s := sourceURL("v1.2.3-4-gabcdef0"); s != repository {
		t.Fatal(s)
	}
}

func TestPage(t *testing.T) {
	in := NewInfo("PEER", "v1.2.3", "", []Service{{"Rendezvous", "/x/1"}}, []string{"/dns4/relay.example.org/tcp/4002" + id}, nil)
	w := get(t, in, "GET", "/")
	body := w.Body.String()
	for _, want := range []string{
		in.Commands.RelayAdd, in.Commands.Init, "PEER", "v1.2.3", "/x/1", docsURL, in.Source, "AGPL-3.0-or-later",
		// Le style et le script partent tels que leur empreinte les attend.
		"<style>" + pageCSS + "</style>", "<script>" + pageJS + "</script>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page sans %q", want)
		}
	}
	if strings.Contains(body, "evil") {
		t.Error("en-tête Host repris")
	}
	h := w.Header()
	if p := h.Get("Content-Security-Policy"); !strings.Contains(p, "default-src 'none'") || strings.Contains(p, "unsafe") || !strings.Contains(p, hash(pageJS)) {
		t.Errorf("CSP : %s", p)
	}
	if h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("en-têtes : %v", h)
	}
	if strings.Contains(body, "knows no") {
		t.Error("avertissement inutile")
	}

	private := NewInfo("PEER", "dev", "", nil, nil, []string{"/ip4/192.168.1.5/tcp/4002" + id})
	if b := get(t, private, "GET", "/").Body.String(); !strings.Contains(b, "knows no public address") || !strings.Contains(b, "relay add /ip4/192.168.1.5") {
		t.Errorf("adresses privées seules :\n%s", b)
	}
	none := NewInfo("PEER", "dev", "", nil, nil, []string{"/ip4/127.0.0.1/tcp/4002" + id})
	if b := get(t, none, "GET", "/").Body.String(); !strings.Contains(b, "knows no address") || strings.Contains(b, "relay add") || strings.Contains(b, "127.0.0.1") {
		t.Errorf("sans adresse :\n%s", b)
	}
}

func TestCached(t *testing.T) {
	n := 0
	f := func() Info { n++; return Info{} }
	hour, none := cached(time.Hour, f), cached(0, f)
	hour()
	hour()
	if n != 1 {
		t.Fatalf("%d calculs dans l'intervalle", n)
	}
	none()
	none()
	if n != 3 {
		t.Fatalf("%d calculs, l'intervalle étant passé", n)
	}
}

// Serve qui s'arrête de lui-même se voit au journal ; Close, non.
func TestServeErrorLogged(t *testing.T) {
	for _, broken := range []bool{true, false} {
		logs := make(chan string, 8)
		logger := slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) { logs <- string(p); return len(p), nil }), nil))
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := serve(ln, http.NotFoundHandler(), logger)
		if broken {
			ln.Close()
			select {
			case l := <-logs:
				if !strings.Contains(l, "page d'information arrêtée") {
					t.Fatal(l)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("arrêt non journalisé")
			}
		}
		srv.Close()
		select {
		case l := <-logs:
			t.Fatalf("journal après Close : %s", l)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestPageEscapes(t *testing.T) {
	const x = `"><script>alert(1)</script>`
	in := Info{PeerID: x, Version: x, Services: []Service{{x, x}}, Addresses: []string{x}, PrivateAddresses: []string{x},
		Commands: &Commands{x, x}, Documentation: "javascript:alert(1)", Source: x, License: x}
	b := get(t, in, "GET", "/").Body.String()
	if strings.Contains(b, "<script>alert") || strings.Contains(b, "javascript:") {
		t.Fatalf("contenu non échappé :\n%s", b)
	}
}

func TestRoutes(t *testing.T) {
	in := NewInfo("PEER", "dev", "", nil, nil, nil)
	if w := get(t, in, "GET", relayurl.WellKnownPath); w.Code != http.StatusNotFound {
		t.Fatalf("document sans adresse : %d", w.Code)
	}
	var many []string
	for i := range 20 {
		many = append(many, fmt.Sprintf("/dns4/r%d.example.org/tcp/4002%s", i, id))
	}
	in = NewInfo("PEER", "dev", "", nil, many, nil)
	var doc relayurl.Document
	w := get(t, in, "GET", relayurl.WellKnownPath)
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%v %v", err, w.Header())
	}
	if doc.Version != 1 || !slices.Equal(doc.Relays, many[:relayurl.MaxAddrs]) || !slices.Equal(doc.Rendezvous, doc.Relays) {
		t.Fatalf("%+v", doc)
	}
	for _, tc := range []struct {
		method, path string
		code         int
	}{
		{"GET", "/healthz", 200}, {"HEAD", "/", 200}, {"HEAD", relayurl.WellKnownPath, 200}, {"GET", "/autre", 404},
		{"POST", "/", http.StatusMethodNotAllowed}, {"GET", "/info.json", 404}, {"DELETE", relayurl.WellKnownPath, http.StatusMethodNotAllowed}, {"OPTIONS", "/healthz", http.StatusMethodNotAllowed},
	} {
		w := get(t, in, tc.method, tc.path)
		if w.Code != tc.code || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s %s : %d", tc.method, tc.path, w.Code)
		}
	}
}
