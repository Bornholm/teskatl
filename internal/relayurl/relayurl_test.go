package relayurl

import (
	"context"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	idA   = "12D3KooWBysjcDyzknsx8AxBhxnngJCk5hPvSCMxnx7BKNbyevrK"
	idB   = "12D3KooWKWp3TjCyKGvTTvPCoFeuzK2zNe5n1d31c8CU4hMkCB9F"
	addrA = "/dns4/relay.example.org/udp/4002/quic-v1/p2p/" + idA
	addrB = "/dns4/relay.example.org/udp/4002/quic-v1/p2p/" + idB
)

func doc(addrs ...string) string {
	q := `"` + strings.Join(addrs, `","`) + `"`
	return `{"version":1,"relays":[` + q + `],"rendezvous":[` + q + `],"futur":{"x":1}}`
}

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"https://relay.example.org":            "https://relay.example.org",
		" Relay.Example.org/ ":                 "https://relay.example.org",
		"https://relay.example.org:443/":       "https://relay.example.org",
		"relay.example.org:8443":               "https://relay.example.org:8443",
		"https://example.org/teskatl/":         "https://example.org/teskatl",
		"https://example.org" + WellKnownPath:  "https://example.org",
		"https://example.org/files/relay.json": "https://example.org/files/relay.json",
		"https://bücher.example":               "https://xn--bcher-kva.example",
		"http://localhost:8080":                "http://localhost:8080",
		"http://[::1]:8080":                    "http://[::1]:8080",
		"https://192.0.2.1":                    "https://192.0.2.1",
		addrA:                                  addrA,
	} {
		if got, err := Parse(in); err != nil || got != want {
			t.Errorf("%q : %q %v", in, got, err)
		} else if again, err := Parse(got); err != nil || again != got {
			t.Errorf("%q : forme instable %q %v", in, again, err)
		}
	}
	for _, in := range []string{
		"", "none", idA, "http://relay.example.org", "http://192.168.1.5:4003", "ftp://example.org", "https://", "https://a:b@example.org",
		"https://example.org/?t=1", "https://example.org/#x", "https://exa mple.org", "example.org:99999", "/dns4/a/tcp/1", "/ip4/x", "javascript:alert(1)",
	} {
		if got, err := Parse(in); CodeOf(err) != CodeBadAddress {
			t.Errorf("%q accepté : %q %v", in, got, err)
		}
	}
	for site, want := range map[string]string{
		"https://example.org":                  "https://example.org/.well-known/teskatl.json",
		"https://example.org/teskatl":          "https://example.org/teskatl/.well-known/teskatl.json",
		"https://example.org/files/relay.json": "https://example.org/files/relay.json",
		"https://relay.json":                   "https://relay.json/.well-known/teskatl.json",
	} {
		if got := documentURL(site); got != want {
			t.Errorf("%s : %s", site, got)
		}
	}
}

// site est un serveur TLS local dont la réponse change.
type site struct {
	*httptest.Server
	handler atomic.Value
	hits    atomic.Int32
	last    atomic.Value
}

func newSite(t *testing.T, h http.HandlerFunc) *site {
	t.Helper()
	s := &site{}
	s.handler.Store(h)
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		s.last.Store(r.Header.Clone())
		s.handler.Load().(http.HandlerFunc)(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *site) resolver() *Resolver {
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	return &Resolver{Roots: pool, Timeout: time.Second}
}

func reply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != WellKnownPath {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}
}

func TestFetch(t *testing.T) {
	s := newSite(t, reply(doc(addrA)))
	d, err := s.resolver().Fetch(t.Context(), s.URL)
	if err != nil || !slices.Equal(d.Relays, []string{addrA}) || !slices.Equal(d.Rendezvous, []string{addrA}) {
		t.Fatalf("%+v %v", d, err)
	}
	h := s.last.Load().(http.Header)
	if h.Get("User-Agent") != "teskatl" || h.Get("Accept") != "application/json" || h.Get("Connection") != "close" || len(h) != 3 {
		t.Fatalf("en-têtes envoyés : %v", h)
	}
}

func TestFetchFailures(t *testing.T) {
	many := make([]string, MaxAddrs+1)
	for i := range many {
		many[i] = fmt.Sprintf("/dns4/r%d.example.org/tcp/4002/p2p/%s", i, idA)
	}
	for name, tc := range map[string]struct {
		h    http.HandlerFunc
		code string
	}{
		"absent":        {http.NotFound, CodeNoDocument},
		"panne":         {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }, CodeNoAnswer},
		"trop lent":     {func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, CodeNoAnswer},
		"trop gros":     {reply(doc(addrA) + strings.Repeat(" ", maxDocument)), CodeInvalidDocument},
		"HTML":          {reply("<!DOCTYPE html>"), CodeInvalidDocument},
		"vide":          {reply("{}"), CodeInvalidDocument},
		"sans adresse":  {reply(`{"version":1}`), CodeInvalidDocument},
		"autre version": {reply(strings.Replace(doc(addrA), `"version":1`, `"version":2`, 1)), CodeInvalidDocument},
		"sans identité": {reply(doc("/dns4/relay.example.org/tcp/4002")), CodeInvalidDocument},
		"URL":           {reply(doc("https://ailleurs.example")), CodeInvalidDocument},
		"trop":          {reply(doc(many...)), CodeInvalidDocument},
		"vers http":     {func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://127.0.0.1:1/x", 302) }, CodeNoDocument},
		"en boucle":     {func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, r.URL.Path, 302) }, CodeNoDocument},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, tc.h)
			if _, err := s.resolver().Fetch(t.Context(), s.URL); CodeOf(err) != tc.code {
				t.Fatalf("%q, attendu %s : %v", CodeOf(err), tc.code, err)
			}
			if name == "en boucle" && s.hits.Load() != maxRedirects+1 {
				t.Fatalf("%d requêtes", s.hits.Load())
			}
		})
	}
	// Certificat d'une autorité inconnue, puis valable pour un autre nom.
	s := newSite(t, reply(doc(addrA)))
	if _, err := (&Resolver{}).Fetch(t.Context(), s.URL); CodeOf(err) != CodeCertificate {
		t.Fatalf("autorité inconnue : %v", err)
	}
	if _, err := s.resolver().Fetch(t.Context(), strings.Replace(s.URL, "127.0.0.1", "localhost", 1)); CodeOf(err) != CodeCertificate {
		t.Fatalf("autre nom : %v", err)
	}
	url := s.URL
	s.Close()
	if _, err := (&Resolver{}).Fetch(t.Context(), url); CodeOf(err) != CodeNoAnswer {
		t.Fatalf("site arrêté : %v", err)
	}
	// Un serveur sans TLS n'a pas de certificat à présenter.
	plain := httptest.NewServer(reply(doc(addrA)))
	defer plain.Close()
	if _, err := (&Resolver{}).Fetch(t.Context(), strings.Replace(plain.URL, "http:", "https:", 1)); CodeOf(err) != CodeCertificate {
		t.Fatalf("sans TLS : %v", err)
	}
	if _, err := (&Resolver{}).Fetch(t.Context(), "https://teskatl.invalid"); !Transient(err) {
		t.Fatalf("nom inexistant : %v", err)
	}
}

func TestFetchRedirect(t *testing.T) {
	target := newSite(t, reply(doc(addrB)))
	s := newSite(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL+WellKnownPath, 301) })
	d, err := s.resolver().Fetch(t.Context(), s.URL)
	if err != nil || d.Relays[0] != addrB {
		t.Fatalf("%+v %v", d, err)
	}
	if h := target.last.Load().(http.Header); h.Get("Referer") != "" {
		t.Fatalf("Referer envoyé : %v", h)
	}
}

// Rediriger, c'est déléguer : la réponse dit quel site l'a servie. Chaque
// saut présente son propre certificat, valable pour son propre nom.
func TestRedirectIsDelegation(t *testing.T) {
	target := newSite(t, reply(doc(addrB)))
	s := newSite(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/ailleurs/teskatl.json", http.StatusFound)
	})
	target.handler.Store(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, doc(addrB)) }))
	dir := NewDirectory("", s.resolver())
	e, err := dir.Refresh(t.Context(), s.URL)
	if err != nil || e.ServedBy != target.URL+"/ailleurs/teskatl.json" {
		t.Fatalf("%+v %v", e, err)
	}
	// Même hôte : rien à signaler.
	s.handler.Store(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == WellKnownPath {
			http.Redirect(w, r, "/autre.json", http.StatusFound)
			return
		}
		fmt.Fprint(w, doc(addrB))
	}))
	if e, err = dir.Refresh(t.Context(), s.URL); err != nil || e.ServedBy != "" {
		t.Fatalf("%+v %v", e, err)
	}
	// La cible n'a pas de certificat pour le nom vers lequel on redirige,
	// ou l'autorité de son certificat est inconnue : refus, même si celui du
	// premier site est bon.
	s.handler.Store(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(target.URL, "127.0.0.1", "localhost", 1), http.StatusFound)
	}))
	if _, err := dir.Refresh(t.Context(), s.URL); CodeOf(err) != CodeCertificate {
		t.Fatalf("certificat du second saut non vérifié : %v", err)
	}
}

// Un site distant ne fait pas appeler la machine par elle-même.
func TestDocumentLocalAddrs(t *testing.T) {
	loop := "/ip4/127.0.0.1/tcp/4002/p2p/" + idA
	d, err := parseDocument([]byte(doc(loop, addrA)), false)
	if err != nil || !slices.Equal(d.Relays, []string{addrA}) {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err := parseDocument([]byte(doc(loop)), false); CodeOf(err) != CodeInvalidDocument {
		t.Fatal(err)
	}
	if _, err := parseDocument([]byte(doc(loop)), true); err != nil {
		t.Fatal(err)
	}
}

// Changement d'identité, panne, document invalide, retour, redémarrage.
func TestDirectory(t *testing.T) {
	s := newSite(t, reply(doc(addrA)))
	path := filepath.Join(t.TempDir(), "relays.json")
	d := NewDirectory(path, s.resolver())
	if err := d.Keep(s.URL, addrB); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Refresh(t.Context(), s.URL); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	good := d.Get(s.URL)

	for _, h := range []http.HandlerFunc{http.NotFound, reply(`{"version":1,"relays":[]}`), reply("")} {
		s.handler.Store(h)
		e, err := d.Refresh(t.Context(), s.URL)
		if err == nil || e.Code == "" || !slices.Equal(e.Relays, []string{addrA}) || !e.FetchedAt.Equal(good.FetchedAt) || !e.CheckedAt.After(good.CheckedAt) {
			t.Fatalf("%+v %v", e, err)
		}
	}

	// Une autre instance, sans réseau, repart de la dernière bonne réponse.
	again := NewDirectory(path, &Resolver{})
	if r, v := again.Expand([]string{addrB, s.URL}, []string{s.URL}); !slices.Equal(r, []string{addrB, addrA}) || !slices.Equal(v, []string{addrA}) {
		t.Fatalf("%v %v", r, v)
	}

	s.handler.Store(reply(doc(addrB)))
	e, err := d.Refresh(t.Context(), s.URL)
	if err != nil || e.Code != "" || !slices.Equal(e.Relays, []string{addrB}) || len(e.RetiredRelays) != 1 || e.RetiredRelays[0].Addr != addrA {
		t.Fatalf("%+v %v", e, err)
	}
	s.handler.Store(reply(doc(addrA)))
	if e, _ = d.Refresh(t.Context(), s.URL); len(e.RetiredRelays) != 1 || e.RetiredRelays[0].Addr != addrB {
		t.Fatalf("retour de l'ancienne adresse : %+v", e)
	}

	// Un arrêt n'apprend rien ; un site oublié quitte le disque.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if d.Refresh(ctx, s.URL); d.Get(s.URL).Error != "" {
		t.Fatalf("%+v", d.Get(s.URL))
	}
	if err := d.Keep(addrA); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("fichier gardé : %v", err)
	}
	// Un site non retenu se résout sans rien enregistrer.
	if _, err := d.Refresh(t.Context(), s.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("résolution à la demande enregistrée")
	}
}

func TestRetire(t *testing.T) {
	now := time.Now()
	old := []Retired{{"a", now.Add(-time.Second)}, {"b", now.Add(time.Hour)}}
	got := retire(old, []string{"b", "c"}, []string{"d"}, now)
	if len(got) != 2 || got[0] != old[1] || got[1].Addr != "c" || !got[1].Until.Equal(now.Add(Retention)) {
		t.Fatalf("%+v", got)
	}
}

// Une adresse retirée sert encore 7 jours, redémarrage compris, puis plus du
// tout ; au-delà de MaxAddrs, les plus anciennes partent.
func TestRetentionExpires(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	s := newSite(t, reply(doc(addrA)))
	path := filepath.Join(t.TempDir(), "relays.json")
	d := NewDirectoryAt(path, s.resolver(), clock)
	if err := d.Keep(s.URL); err != nil {
		t.Fatal(err)
	}
	d.Refresh(t.Context(), s.URL)
	s.handler.Store(reply(doc(addrB)))
	if _, err := d.Refresh(t.Context(), s.URL); err != nil {
		t.Fatal(err)
	}

	now = now.Add(Retention - time.Second)
	again := NewDirectoryAt(path, s.resolver(), clock)
	for _, x := range []*Directory{d, again} {
		if e := x.Get(s.URL); len(e.RetiredRelays) != 1 || e.RetiredRelays[0].Addr != addrA || len(e.RetiredRendezvous) != 1 {
			t.Fatalf("retirée trop tôt : %+v", e)
		}
	}
	now = now.Add(time.Second)
	for _, x := range []*Directory{d, again, NewDirectoryAt(path, s.resolver(), clock)} {
		if e := x.Get(s.URL); len(e.RetiredRelays)+len(e.RetiredRendezvous) != 0 || !slices.Equal(e.Relays, []string{addrB}) {
			t.Fatalf("encore utilisée : %+v", e)
		}
	}

	addr := func(i int) string { return fmt.Sprintf("/dns4/r%d.example.org/tcp/4002/p2p/%s", i, idA) }
	for i := range MaxAddrs + 3 {
		now = now.Add(time.Minute)
		s.handler.Store(reply(doc(addr(i))))
		if _, err := d.Refresh(t.Context(), s.URL); err != nil {
			t.Fatal(err)
		}
	}
	e := NewDirectoryAt(path, s.resolver(), clock).Get(s.URL)
	if n := len(e.RetiredRelays); n != MaxAddrs || e.RetiredRelays[n-1].Addr != addr(MaxAddrs+1) || e.RetiredRelays[0].Addr != addr(2) {
		t.Fatalf("%d gardées : %+v", n, e.RetiredRelays)
	}
}

// Un site gardé jamais résolu s'écrit avec des listes vides, pas null.
func TestUnresolvedEntryOnDisk(t *testing.T) {
	s := newSite(t, http.NotFound)
	path := filepath.Join(t.TempDir(), "relays.json")
	d := NewDirectory(path, s.resolver())
	d.Keep(s.URL)
	d.Refresh(t.Context(), s.URL)
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "null") || !strings.Contains(string(b), `"relays": []`) {
		t.Fatalf("%s", b)
	}
}

// Les sites essayés sans être retenus ne s'accumulent pas.
func TestUnkeptEntriesAreBounded(t *testing.T) {
	s := newSite(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, doc(addrA)) })
	d := NewDirectory("", s.resolver())
	d.Keep(s.URL)
	d.Refresh(t.Context(), s.URL)
	for i := range 3 * maxUnkept {
		if e, err := d.Refresh(t.Context(), fmt.Sprintf("%s/%d", s.URL, i)); err != nil || len(e.Relays) != 1 {
			t.Fatal(err)
		}
	}
	if n := len(d.entries); n != maxUnkept+1 {
		t.Fatalf("%d entrées", n)
	}
	if e := d.Get(s.URL); e.FetchedAt.IsZero() {
		t.Fatal("site retenu oublié")
	}
	if e := d.Get(fmt.Sprintf("%s/%d", s.URL, 3*maxUnkept-1)); e.FetchedAt.IsZero() {
		t.Fatal("dernier site essayé oublié")
	}
}

func TestReadFileDamaged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relays.json")
	for _, b := range []string{"", "{", `[{"url":"http://a.example","relays":["x"]},{"url":"https://a.example","relays":["x"]}]`} {
		os.WriteFile(path, []byte(b), 0o600)
		if got := ReadFile(path); len(got) != 0 {
			t.Errorf("%q : %+v", b, got)
		}
	}
}
