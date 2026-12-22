package relayhttp

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"golang.org/x/net/netutil"

	"github.com/bornholm/teskatl/internal/relayurl"
)

var (
	//go:embed page.html
	pageHTML string
	//go:embed page.css
	pageCSS string
	//go:embed page.js
	pageJS string

	page = template.Must(template.New("page").Parse(pageHTML))
	// csp n'autorise que le style et le script de la page, par empreinte.
	csp = "default-src 'none'; style-src " + hash(pageCSS) + "; script-src " + hash(pageJS) +
		"; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// refresh sépare deux calculs des informations : elles énumèrent les
// interfaces réseau, trop pour chaque requête d'un visiteur quelconque.
const refresh = 30 * time.Second

// cached garde le résultat de f pendant ttl.
func cached(ttl time.Duration, f func() Info) func() Info {
	var (
		mu   sync.Mutex
		last Info
		at   time.Time
	)
	return func() Info {
		mu.Lock()
		defer mu.Unlock()
		if at.IsZero() || time.Since(at) >= ttl {
			last, at = f(), time.Now()
		}
		return last
	}
}

// Handler sert /, /.well-known/teskatl.json et /healthz, en GET et HEAD. info est relue au
// plus toutes les 30 secondes : les adresses changent peu. Rien ne vient de la requête, ni
// l'en-tête Host ni l'adresse du visiteur.
func Handler(info func() Info, logger *slog.Logger) http.Handler {
	info = cached(refresh, info)
	fail := func(w http.ResponseWriter, what string, err error) {
		logger.Error("page d'information : "+what, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		var b bytes.Buffer
		if err := page.Execute(&b, map[string]any{"Info": info(), "Style": template.CSS(pageCSS), "Script": template.JS(pageJS)}); err != nil {
			fail(w, "gabarit", err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b.Bytes())
	})
	mux.HandleFunc("GET "+relayurl.WellKnownPath, func(w http.ResponseWriter, _ *http.Request) {
		doc, ok := info().Document()
		if !ok {
			http.Error(w, "this relay knows no address that another machine can reach", http.StatusNotFound)
			return
		}
		b, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			fail(w, "document", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(append(b, '\n'))
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("ok\n"))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		mux.ServeHTTP(w, r)
	})
}

// maxConns borne les connexions ouvertes : la page ne doit pas prendre les
// descripteurs du relais.
const maxConns = 256

// Listen sert h sur addr jusqu'à la fermeture du serveur rendu.
func Listen(addr string, h http.Handler, logger *slog.Logger) (*http.Server, net.Addr, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	return serve(ln, h, logger), ln.Addr(), nil
}

func serve(ln net.Listener, h http.Handler, logger *slog.Logger) *http.Server {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelDebug),
	}
	go func() {
		if err := srv.Serve(netutil.LimitListener(ln, maxConns)); !errors.Is(err, http.ErrServerClosed) {
			logger.Error("page d'information arrêtée, le relais continue sans elle", "err", err)
		}
	}()
	return srv
}
