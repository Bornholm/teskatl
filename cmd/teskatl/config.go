package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/bornholm/teskatl/internal/store"
)

// listFlag est une option répétable ; une valeur peut aussi lister
// plusieurs éléments séparés par des virgules.
type listFlag struct {
	values []string
	set    bool
}

func (l *listFlag) String() string { return strings.Join(l.values, ",") }

func (l *listFlag) Set(s string) error {
	l.set = true
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			l.values = append(l.values, v)
		}
	}
	return nil
}

// daemonConfig est le fichier de configuration de l'accès distant. Les
// options de la ligne de commande le remplacent champ par champ.
type daemonConfig struct {
	// Name est le nom proposé de la machine (nom d'hôte par défaut).
	Name string `json:"name,omitempty"`
	// Listen : adresses d'écoute libp2p (QUIC et TCP sur des ports libres
	// par défaut).
	Listen []string `json:"listen,omitempty"`
	// Relays : relais Circuit v2, multiaddrs terminées par /p2p/<id> ou
	// sites (https://) qui les donnent.
	Relays []string `json:"relays,omitempty"`
	// Rendezvous : serveurs de rendez-vous, mêmes formes.
	Rendezvous []string `json:"rendezvous,omitempty"`
	// MDNS : annonce sur le réseau local (vrai par défaut).
	MDNS *bool `json:"mdns,omitempty"`
	// Remote : accès distant (vrai par défaut).
	Remote *bool `json:"remote,omitempty"`
}

// stateDir rend le répertoire du fichier d'état : l'identité et la
// configuration de l'accès distant y vivent aussi.
func stateDir(statePath string) string { return filepath.Dir(statePath) }

// defaultConfigPath rend le fichier de configuration par défaut, à côté du
// fichier d'état.
func defaultConfigPath(statePath string) string {
	return filepath.Join(stateDir(statePath), "config.json")
}

// relayCachePath rend le fichier où le démon garde les réponses des sites de
// relais.
func relayCachePath(statePath string) string {
	return filepath.Join(stateDir(statePath), "relays.json")
}

// loadConfig lit un fichier de configuration ; un fichier absent donne une
// configuration vide, sauf s'il a été demandé explicitement.
func loadConfig(path string, explicit bool) (daemonConfig, error) {
	var cfg daemonConfig
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if f := unknownFields(b); len(f) > 0 {
		return cfg, fmt.Errorf("%s : champ inconnu : %s", path, strings.Join(f, ", "))
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("%s : %w", path, err)
	}
	return cfg, nil
}

// unknownFields rend les champs de b absents de daemonConfig, comparés sans
// la casse comme le fait encoding/json. Un JSON illisible n'en a pas : le
// décodage dira l'erreur.
func unknownFields(b []byte) []string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil {
		return nil
	}
	t := reflect.TypeFor[daemonConfig]()
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		for k := range fields {
			if strings.EqualFold(k, name) {
				delete(fields, k)
			}
		}
	}
	return slices.Sorted(maps.Keys(fields))
}

// clientStateDir rend le répertoire d'état par défaut du client distant :
// $TESKATL_CLIENT_STATE, sinon client/ à côté du fichier d'état du démon.
func clientStateDir() string {
	if d := os.Getenv("TESKATL_CLIENT_STATE"); d != "" {
		return d
	}
	return filepath.Join(stateDir(store.DefaultPath()), "client")
}
