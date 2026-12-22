package relayhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const id = "/p2p/12D3KooWBysjcDyzknsx8AxBhxnngJCk5hPvSCMxnx7BKNbyevrK"

func get(t *testing.T, in Info, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, nil)
	r.Host = "evil.example.net"
	w := httptest.NewRecorder()
	Handler(func() Info { return in }).ServeHTTP(w, r)
	return w
}

func TestInfoAddresses(t *testing.T) {
	in := NewInfo("ID", "v1.2.3", nil,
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
	if want := []string{"/ip4/192.168.1.5/udp/4002/quic-v1" + id, "/ip4/192.168.1.5/tcp/4002" + id}; !slices.Equal(in.PrivateAddresses, want) {
		t.Fatalf("privées : %v", in.PrivateAddresses)
	}
	if want := "teskatl relay add " + in.Addresses[0]; in.Commands.RelayAdd != want {
		t.Fatalf("%+v", in.Commands)
	}
	if in.Source != repository+"/tree/v1.2.3" {
		t.Fatal(in.Source)
	}
	if s := sourceURL("v1.2.3-4-gabcdef0"); s != repository {
		t.Fatal(s)
	}
}

func TestPage(t *testing.T) {
	in := NewInfo("PEER", "v1.2.3", []Service{{"Rendezvous", "/x/1"}}, []string{"/dns4/relay.example.org/tcp/4002" + id}, nil)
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

	private := NewInfo("PEER", "dev", nil, nil, []string{"/ip4/192.168.1.5/tcp/4002" + id})
	if b := get(t, private, "GET", "/").Body.String(); !strings.Contains(b, "knows no public address") || !strings.Contains(b, "relay add /ip4/192.168.1.5") {
		t.Errorf("adresses privées seules :\n%s", b)
	}
	none := NewInfo("PEER", "dev", nil, nil, []string{"/ip4/127.0.0.1/tcp/4002" + id})
	if b := get(t, none, "GET", "/").Body.String(); !strings.Contains(b, "knows no address") || strings.Contains(b, "relay add") || strings.Contains(b, "127.0.0.1") {
		t.Errorf("sans adresse :\n%s", b)
	}
}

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
	in := NewInfo("PEER", "dev", nil, nil, nil)
	var out map[string]any
	w := get(t, in, "GET", "/info.json")
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%v %v", err, w.Header())
	}
	if out["peer_id"] != "PEER" || out["addresses"] == nil {
		t.Fatalf("%v", out)
	}
	for _, tc := range []struct {
		method, path string
		code         int
	}{
		{"GET", "/healthz", 200}, {"HEAD", "/", 200}, {"HEAD", "/info.json", 200}, {"GET", "/autre", 404},
		{"POST", "/", http.StatusMethodNotAllowed}, {"DELETE", "/info.json", http.StatusMethodNotAllowed}, {"OPTIONS", "/healthz", http.StatusMethodNotAllowed},
	} {
		w := get(t, in, tc.method, tc.path)
		if w.Code != tc.code || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s %s : %d", tc.method, tc.path, w.Code)
		}
	}
}
