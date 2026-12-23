package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"rsc.io/qr"

	"github.com/bornholm/teskatl/proto"
)

// Page web d'un appairage (teskatl pair --web) : le QR code en image, le
// code court et l'état de la procédure.
//
// Le QR code porte le code d'appairage : qui voit la page peut appairer son
// téléphone. Le serveur n'écoute que sur la boucle locale, à une adresse
// aléatoire. Cette adresse passe dans les arguments du navigateur, visibles
// des autres comptes de la machine : sous Linux, une connexion d'un autre
// compte est donc refusée (peerAllowed) ; partout, la page appartient au
// premier navigateur qui l'ouvre, par un cookie.

//go:embed pairweb.html
var pairPageSource string

var pairPage = template.Must(template.New("pair").Parse(pairPageSource))

const pairCookie = "teskatl_pair"

// pairWebLinger laisse à la page le temps de lire l'issue de l'appairage.
const pairWebLinger = 2 * time.Second

type pairWeb struct {
	// URL est l'adresse à ouvrir.
	URL string

	offer proto.PairOffer
	png   []byte
	// dense : trop de modules pour la largeur ordinaire de la page.
	dense bool
	path  string
	srv   *http.Server
	// allowed dit si le client d'une connexion peut voir la page.
	allowed func(client, server netip.AddrPort) bool

	mu      sync.Mutex
	owner   string // cookie du navigateur qui a ouvert la page, ou ""
	state   pairWebState
	final   bool
	read    chan struct{} // fermé quand la page a lu l'état final
	readEnd sync.Once
}

// pairWebState est ce que la page relit chaque seconde.
type pairWebState struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

func randomToken() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// startPairWeb sert la page d'une offre jusqu'à Close.
func startPairWeb(offer proto.PairOffer) (*pairWeb, error) {
	code, err := qr.Encode(offer.Invite, qr.M)
	if err != nil {
		// L'invitation d'un démon d'avant la v0.1.1 peut ne tenir qu'au
		// niveau de correction le plus bas, celui du terminal.
		code, err = qr.Encode(offer.Invite, qr.L)
	}
	if err != nil {
		return nil, err
	}
	code.Scale = 8
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	w := &pairWeb{
		offer: offer, png: code.PNG(), dense: code.Size > 100, path: "/" + randomToken() + "/",
		allowed: peerAllowed, read: make(chan struct{}),
		state: pairWebState{State: "waiting", Message: "En attente du téléphone…"},
	}
	w.URL = "http://" + l.Addr().String() + w.path
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+w.path+"{$}", w.servePage)
	mux.HandleFunc("GET "+w.path+"qr.png", w.serveQR)
	mux.HandleFunc("GET "+w.path+"state", w.serveState)
	w.srv = &http.Server{Handler: w.guard(mux), ReadHeaderTimeout: 5 * time.Second}
	go w.srv.Serve(l)
	return w, nil
}

// guard refuse les connexions d'un autre compte et les noms d'hôte
// étrangers (DNS rebinding), et interdit de garder les réponses.
func (w *pairWeb) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h := rw.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		server, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		if server == nil || r.Host != server.String() {
			http.Error(rw, "Hôte inattendu.", http.StatusForbidden)
			return
		}
		to, err1 := netip.ParseAddrPort(server.String())
		from, err2 := netip.ParseAddrPort(r.RemoteAddr)
		if err1 != nil || err2 != nil || !w.allowed(from, to) {
			http.Error(rw, "Cette page est réservée au compte qui a lancé teskatl pair.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(rw, r)
	})
}

// owns dit si la requête vient du navigateur qui a ouvert la page.
func (w *pairWeb) owns(r *http.Request) bool {
	c, err := r.Cookie(pairCookie)
	w.mu.Lock()
	defer w.mu.Unlock()
	return err == nil && w.owner != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(w.owner)) == 1
}

func (w *pairWeb) servePage(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(rw, "Méthode refusée.", http.StatusMethodNotAllowed)
		return
	}
	if !w.owns(r) {
		w.mu.Lock()
		taken := w.owner != ""
		if !taken {
			w.owner = randomToken()
			// Un cookie vaut pour tous les ports de l'hôte : le chemin
			// aléatoire le garde de ce qui écoute ailleurs.
			http.SetCookie(rw, &http.Cookie{Name: pairCookie, Value: w.owner, Path: w.path, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		}
		w.mu.Unlock()
		if taken {
			http.Error(rw, "Cette page est déjà ouverte dans un autre navigateur. Si ce n'est pas le vôtre, arrêtez teskatl pair (Ctrl-C) et relancez-le.", http.StatusForbidden)
			return
		}
	}
	nonce := randomToken()
	rw.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; connect-src 'self'; style-src 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	pairPage.Execute(rw, map[string]any{
		"Nonce": nonce, "Machine": w.offer.Machine, "Code": w.offer.Code, "Dense": w.dense,
		// Le temps restant, et non l'heure de fin, pour la page.
		"Left": max(0, int(time.Until(w.offer.Expires).Seconds())),
	})
}

func (w *pairWeb) serveQR(rw http.ResponseWriter, r *http.Request) {
	if !w.owns(r) {
		http.Error(rw, "Accès refusé.", http.StatusForbidden)
		return
	}
	rw.Header().Set("Content-Type", "image/png")
	rw.Write(w.png)
}

func (w *pairWeb) serveState(rw http.ResponseWriter, r *http.Request) {
	if !w.owns(r) {
		http.Error(rw, "Accès refusé.", http.StatusForbidden)
		return
	}
	w.mu.Lock()
	st, final := w.state, w.final
	w.mu.Unlock()
	rw.Header().Set("Content-Type", "application/json")
	json.NewEncoder(rw).Encode(st)
	if final {
		w.readEnd.Do(func() { close(w.read) })
	}
}

// Update montre une étape de l'appairage.
func (w *pairWeb) Update(u proto.PairUpdate) {
	st := pairWebState{State: u.State}
	final := true
	switch u.State {
	case proto.PairInProgress:
		st.Message, final = "Un appareil présente le code…", false
	case proto.PairAttemptFailed:
		st.Message, final = fmt.Sprintf("Essai manqué. Essais restants avec le même code : %d.", u.Remaining), false
	case proto.PairSucceeded:
		st.Message = "Appareil appairé."
		if u.Device != nil {
			st.Message = "Appareil appairé : " + u.Device.Name
		}
	case proto.PairFailed:
		st.Message = "Essais épuisés. Relancez teskatl pair pour un nouveau code."
	case proto.PairExpired:
		st.Message = "Code expiré. Relancez teskatl pair pour un nouveau code."
	default:
		st.State, st.Message = proto.PairCancelled, "Appairage annulé."
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.final {
		w.state, w.final = st, final
	}
}

// Close arrête le serveur, après avoir laissé à une page ouverte le temps
// de lire l'issue. Sans issue connue, l'appairage est annulé.
func (w *pairWeb) Close() {
	w.Update(proto.PairUpdate{State: proto.PairCancelled})
	w.mu.Lock()
	opened := w.owner != ""
	w.mu.Unlock()
	if opened {
		select {
		case <-w.read:
		case <-time.After(pairWebLinger):
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if w.srv.Shutdown(ctx) != nil {
		w.srv.Close()
	}
}

// errNoBrowser : pas de session graphique où ouvrir un navigateur.
var errNoBrowser = errors.New("pas de session graphique")

// openBrowser ouvre url dans le navigateur de l'utilisateur, sans attendre
// sa fermeture. Une variable, pour les tests.
var openBrowser = func(url string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	} else if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		// xdg-open ouvrirait un navigateur en mode texte dans ce terminal.
		return errNoBrowser
	}
	cmd := exec.Command(name, url)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
