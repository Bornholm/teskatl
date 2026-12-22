// Package relayurl trouve un relais à partir de l'adresse de son site : il
// lit le document /.well-known/teskatl.json, qui donne les multiaddrs du
// relais et du rendez-vous. Le démon, la CLI et le cœur mobile s'en servent.
//
// Le site est un annuaire de confiance. Son certificat prouve que le
// document vient bien de ce site, pas à qui est le relais : l'identité du
// relais est celle que le document donne, et qui tient le site (ou un hôte
// vers lequel il redirige) choisit le relais. Il ne lit pas pour autant les
// sessions, chiffrées de bout en bout ; il voit qui se connecte et peut
// refuser de relayer. Il faut donc donner un site qu'on tient ou à qui on se
// fie. HTTPS est obligatoire, sauf vers la boucle locale : sans lui,
// n'importe qui sur le trajet serait cet annuaire. Il n'y a pas d'option pour un réseau privé sans
// TLS : une multiaddr, qui porte l'identité du relais, y convient et ne se
// falsifie pas en route.
package relayurl

import (
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"

	"golang.org/x/net/idna"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
)

// WellKnownPath est le chemin du document.
const WellKnownPath = "/.well-known/teskatl.json"

// maxInput borne une adresse saisie.
const maxInput = 2048

// IsURL dit si s, déjà validée par Parse, désigne un site plutôt qu'une
// multiaddr.
func IsURL(s string) bool { return strings.Contains(s, "://") }

// Parse lit une adresse de relais : multiaddr terminée par /p2p/<id>, URL
// https, ou nom de site (https implicite). Elle rend la forme gardée dans
// la configuration.
func Parse(input string) (string, error) {
	s := strings.TrimSpace(input)
	switch {
	case s == "":
		return "", errorf(CodeBadAddress, "adresse vide")
	case len(s) > maxInput:
		return "", errorf(CodeBadAddress, "adresse trop longue")
	case strings.HasPrefix(s, "/"):
		if _, err := libp2p.PeerInfos([]string{s}); err != nil {
			return "", errorf(CodeBadAddress, "%v", err)
		}
		return s, nil
	}
	implicit := !strings.Contains(s, "://")
	if implicit {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", errorf(CodeBadAddress, "adresse %q illisible", input)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	host := u.Hostname()
	switch {
	case u.Scheme != "https" && u.Scheme != "http":
		return "", errorf(CodeBadAddress, "adresse %q : attendu https:// ou une multiaddr", input)
	case host == "":
		return "", errorf(CodeBadAddress, "adresse %q sans nom de site", input)
	case u.User != nil, u.RawQuery != "", u.ForceQuery, u.Fragment != "":
		return "", errorf(CodeBadAddress, "adresse %q : ni identifiants, ni ?…, ni #…", input)
	}
	if net.ParseIP(host) == nil {
		ascii, err := idna.Lookup.ToASCII(strings.TrimSuffix(host, "."))
		if err != nil || ascii == "" {
			return "", errorf(CodeBadAddress, "nom de site %q invalide", host)
		}
		// Un mot seul est plus souvent une faute de frappe (id de pair,
		// option) qu'un nom de machine.
		if implicit && u.Port() == "" && ascii != "localhost" && !strings.Contains(ascii, ".") {
			return "", errorf(CodeBadAddress, "%q n'est ni un nom de site ni une multiaddr terminée par /p2p/<id>", input)
		}
		host = ascii
	}
	if u.Scheme == "http" && !isLoopback(host) {
		return "", errorf(CodeBadAddress, "adresse %q : https obligatoire, sans certificat, n'importe qui sur le trajet choisirait le relais ; sans TLS, donner la multiaddr du relais", input)
	}
	port := u.Port()
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", errorf(CodeBadAddress, "port %q invalide", port)
		}
	}
	if port == "443" && u.Scheme == "https" || port == "80" && u.Scheme == "http" {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + strings.ToLower(host) + "]"
	}
	if port != "" {
		host += ":" + port
	}
	p := path.Clean("/" + u.Path)
	if p == "/" || p == WellKnownPath {
		p = ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: host, Path: p}).String(), nil
}

// ParseList valide une liste et rend ses formes canoniques, sans doublon.
func ParseList(list []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, s := range list {
		c, err := Parse(s)
		if err != nil {
			return nil, err
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out, nil
}

// documentURL rend l'URL du document d'un site : le chemin well-known, à la
// racine ou sous le chemin donné, ou le fichier lui-même s'il finit par
// .json.
func documentURL(site string) string {
	if strings.HasSuffix(site, ".json") {
		if u, err := url.Parse(site); err == nil && u.Path != "" {
			return site
		}
	}
	return site + WellKnownPath
}

func isLoopback(host string) bool {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
