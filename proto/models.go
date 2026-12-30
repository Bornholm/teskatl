package proto

import "strings"

// ModelInfo décrit un modèle que l'agent peut utiliser dans une session. Il ne
// porte ni clé, ni en-tête, ni adresse de fournisseur.
type ModelInfo struct {
	// ID est opaque et propre à l'agent : la valeur à rendre dans set_model.
	// SessionInfo.Model la prend, ou celle du modèle désigné si ID est un alias.
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// Provider nomme le fournisseur.
	Provider string `json:"provider,omitempty"`
	// Images : le modèle lit les images.
	Images bool `json:"images,omitempty"`
	// Reasoning : le modèle a un niveau de raisonnement réglable, donc au
	// moins deux niveaux.
	Reasoning bool `json:"reasoning,omitempty"`
	// Context est la taille de son contexte, en jetons ; 0 si inconnue.
	Context int64 `json:"context,omitempty"`
	// Current : c'est le modèle de la session.
	Current bool `json:"current,omitempty"`
	// Favorite : la personne l'a retenu dans les réglages de l'agent.
	Favorite bool `json:"favorite,omitempty"`
}

// Matches dit si chaque mot de query figure dans l'identifiant, le nom ou le
// fournisseur, sans égard à la casse.
func (m ModelInfo) Matches(query string) bool {
	all := strings.ToLower(m.ID + "\n" + m.Name + "\n" + m.Provider)
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(all, word) {
			return false
		}
	}
	return true
}

// Reasoning est le réglage du raisonnement du modèle courant.
type Reasoning struct {
	// Level est le niveau en vigueur, l'une des valeurs de Levels.
	Level string `json:"level"`
	// Levels sont les niveaux que le modèle accepte, du plus faible au plus
	// fort. L'agent les nomme : un client les montre tels quels.
	Levels []string `json:"levels"`
}

// Bornes d'une page de modèles.
const (
	DefaultModelsLimit = 100
	MaxModelsLimit     = 500
)

// ListModels demande les modèles utilisables dans une session. D'un client
// vers le démon, avec une recherche et une page ; du démon vers
// l'adaptateur, avec le seul ID : l'adaptateur rend toute la liste, le démon
// filtre et découpe.
type ListModels struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id,omitempty"`
	// Query garde les modèles dont l'identifiant, le nom ou le fournisseur
	// contient chacun de ses mots.
	Query  string `json:"query,omitempty"`
	Offset int    `json:"offset,omitempty"`
	// Limit borne la page : DefaultModelsLimit par défaut, MaxModelsLimit au
	// plus.
	Limit int `json:"limit,omitempty"`
}

// Models répond à ListModels : le modèle courant, puis ceux que la personne a
// retenus, puis les autres. L'adaptateur donne cet ordre.
type Models struct {
	ID     string      `json:"id"`
	Models []ModelInfo `json:"models"`
	// Total compte les modèles qui répondent à la recherche, toutes pages
	// comprises.
	Total  int `json:"total"`
	Offset int `json:"offset,omitempty"`
}

// SetModel change le modèle d'une session, pour elle seule sauf capacité
// "model_default". Un client la vise sur une session ; le démon la transmet à
// l'adaptateur sans SessionID.
// Pendant un tour, la réponse en cours finit avec l'ancien modèle et le
// nouveau sert dès la requête suivante. L'adaptateur publie session_updated,
// avec son origine, puis accuse : unknown_model, ou model_unavailable si
// l'agent n'a pas de quoi s'en servir (authentification).
type SetModel struct {
	CommandID string `json:"command_id"`
	SessionID string `json:"session_id,omitempty"`
	// Model est un ModelInfo.ID.
	Model string `json:"model"`
	// Origin est fixé par le démon.
	Origin *Origin `json:"origin,omitempty"`
}

// SetReasoning change le niveau de raisonnement d'une session, comme
// SetModel. Level est l'une des valeurs de SessionInfo.Reasoning.Levels ;
// une autre est rejetée (unknown_level).
type SetReasoning struct {
	CommandID string  `json:"command_id"`
	SessionID string  `json:"session_id,omitempty"`
	Level     string  `json:"level"`
	Origin    *Origin `json:"origin,omitempty"`
}

// SetTitle change le titre d'une session, que l'agent garde avec elle. Un
// client la vise sur une session ; le démon la transmet à l'adaptateur sans
// SessionID. L'adaptateur publie session_updated, avec son origine, puis
// accuse. Si l'agent ne se renomme qu'entre deux tours, l'accusé dit que la
// commande est prise, et session_updated suit la fin du tour.
type SetTitle struct {
	CommandID string `json:"command_id"`
	SessionID string `json:"session_id,omitempty"`
	// Title tient sur une ligne ; le démon le nettoie et refuse un titre
	// vide ou de plus de MaxTitle caractères.
	Title string `json:"title"`
	// Origin est fixé par le démon.
	Origin *Origin `json:"origin,omitempty"`
}

// MaxTitle borne le titre qu'un client donne à une session, en caractères.
const MaxTitle = 200

func (SetTitle) MessageType() string     { return TypeSetTitle }
func (ListModels) MessageType() string   { return TypeListModels }
func (Models) MessageType() string       { return TypeModels }
func (SetModel) MessageType() string     { return TypeSetModel }
func (SetReasoning) MessageType() string { return TypeSetReasoning }
