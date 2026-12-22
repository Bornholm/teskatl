package relayurl

import (
	"encoding/json"
	"strings"

	"github.com/bornholm/teskatl/internal/p2p/libp2p"
	"github.com/bornholm/teskatl/internal/p2p/netaddr"
)

// Version est la version du format. Un champ ajouté ne la change pas : un
// lecteur ignore ce qu'il ne connaît pas.
const Version = 1

// Limites d'un document.
const (
	maxDocument = 64 << 10
	// MaxAddrs borne chaque liste d'adresses.
	MaxAddrs   = 16
	maxAddrLen = 256
)

// Document est le contenu de /.well-known/teskatl.json.
type Document struct {
	Version int `json:"version"`
	// Relays : relais Circuit v2, multiaddrs terminées par /p2p/<id>.
	Relays []string `json:"relays"`
	// Rendezvous : serveurs de rendez-vous, mêmes formes.
	Rendezvous []string `json:"rendezvous"`

	// servedBy est l'URL qui a servi le document, si une redirection a mené
	// à un autre hôte.
	servedBy string
}

// ServedBy rend l'URL qui a servi le document lu par Fetch, si le site a
// redirigé vers un autre hôte ; sinon "".
func (d Document) ServedBy() string { return d.servedBy }

// parseDocument valide un document comme une saisie. Une adresse qu'une
// autre machine ne peut pas joindre (boucle locale, pont virtuel) est
// ignorée, sauf si local : un site n'a pas à faire appeler cette machine
// par elle-même.
func parseDocument(b []byte, local bool) (Document, error) {
	var d Document
	if err := json.Unmarshal(b, &d); err != nil {
		return Document{}, errorf(CodeInvalidDocument, "document illisible : %w", err)
	}
	if d.Version != Version {
		return Document{}, errorf(CodeInvalidDocument, "version %d du document non prise en charge", d.Version)
	}
	bridges := netaddr.BridgeNets()
	for _, l := range []struct {
		what string
		list *[]string
	}{{"relays", &d.Relays}, {"rendezvous", &d.Rendezvous}} {
		if len(*l.list) > MaxAddrs {
			return Document{}, errorf(CodeInvalidDocument, "%s : %d adresses, %d au plus", l.what, len(*l.list), MaxAddrs)
		}
		kept := []string{}
		seen := map[string]bool{}
		for _, a := range *l.list {
			if len(a) > maxAddrLen || strings.Contains(a, "/p2p-circuit") {
				return Document{}, errorf(CodeInvalidDocument, "%s : adresse refusée", l.what)
			}
			if _, err := libp2p.PeerInfos([]string{a}); err != nil {
				return Document{}, errorf(CodeInvalidDocument, "%s : %w", l.what, err)
			}
			if seen[a] || !local && netaddr.Unreachable(a, bridges) != "" {
				continue
			}
			seen[a] = true
			kept = append(kept, a)
		}
		*l.list = kept
	}
	if len(d.Relays)+len(d.Rendezvous) == 0 {
		return Document{}, errorf(CodeInvalidDocument, "document sans adresse utilisable")
	}
	return d, nil
}
