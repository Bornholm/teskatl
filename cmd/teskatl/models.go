package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/bornholm/teskatl/proto"
)

// shownModels est le nombre de modèles que /models affiche : au-delà, mieux
// vaut chercher.
const shownModels = 40

// findModels demande les modèles qui répondent à une recherche.
func findModels(c *daemonConn, session, query string, limit int) (*proto.Models, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return c.Models(ctx, proto.ListModels{SessionID: session, Query: query, Limit: limit})
}

// pickModel trouve le modèle que désigne ref : son identifiant, ou une
// recherche qui n'en garde qu'un. Un identifiant absent de la liste part tel
// quel : l'agent dira ce qui l'empêche.
func pickModel(m *proto.Models, ref string) (string, error) {
	for _, mi := range m.Models {
		if mi.ID == ref {
			return ref, nil
		}
	}
	switch {
	case m.Total == 1:
		return m.Models[0].ID, nil
	case m.Total == 0:
		return ref, nil
	}
	return "", fmt.Errorf("%d modèles répondent à %q : précisez (/models %s)", m.Total, ref, ref)
}

func (r *renderer) models(m *proto.Models) {
	if m.Total == 0 {
		r.line(ansiYellow, "aucun modèle")
		return
	}
	for _, mi := range m.Models {
		mark := " "
		switch {
		case mi.Current:
			mark = "▸"
		case mi.Favorite:
			mark = "★"
		}
		details := []string{}
		if mi.Name != "" {
			details = append(details, mi.Name)
		}
		if mi.Context > 0 {
			details = append(details, fmt.Sprintf("%dk", mi.Context/1000))
		}
		if mi.Images {
			details = append(details, "images")
		}
		if mi.Reasoning {
			details = append(details, "raisonnement")
		}
		style := ""
		if mi.Current {
			style = ansiBold
		}
		r.line(style, "%s %s  %s", mark, mi.ID, r.paint(ansiDim, strings.Join(details, " · ")))
	}
	if rest := m.Total - len(m.Models); rest > 0 {
		r.line(ansiDim, "… et %d autres : /models <recherche>", rest)
	}
}

// reasoningText décrit un réglage du raisonnement.
func reasoningText(re *proto.Reasoning) string {
	if re == nil || len(re.Levels) == 0 {
		return "sans réglage"
	}
	return re.Level + " (" + strings.Join(re.Levels, ", ") + ")"
}
