package proto

import (
	"fmt"
	"strings"
	"time"
)

// Questionnaire est une ou plusieurs questions que l'agent pose à la
// personne, et dont il attend la réponse. Une seule réponse, complète, le
// clôt : donnée dans l'interface locale ou par un client, la première
// l'emporte.
type Questionnaire struct {
	// ID est unique sur la machine : l'adaptateur le tire au hasard.
	ID     string `json:"id"`
	TurnID string `json:"turn_id,omitempty"`
	// ToolCallID relie le questionnaire à l'appel d'outil qui le pose.
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Questions  []Question `json:"questions"`
	// AskedAt est la date de la demande, fixée par le démon.
	AskedAt *time.Time `json:"asked_at,omitempty"`
	// Resolution est l'issue, une fois le questionnaire clos.
	Resolution *QuestionResolution `json:"resolution,omitempty"`
}

// Question est une question d'un questionnaire.
type Question struct {
	// Header est une étiquette courte.
	Header string `json:"header,omitempty"`
	Text   string `json:"text"`
	// Multiple : plusieurs choix sont permis.
	Multiple bool             `json:"multiple,omitempty"`
	Options  []QuestionOption `json:"options,omitempty"`
	// FreeText : une réponse libre est permise, à la place d'un choix, ou en
	// plus des choix si Multiple.
	FreeText bool `json:"free_text,omitempty"`
}

// QuestionOption est un choix proposé.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	// Preview : l'interface locale montre un aperçu de ce choix, que le
	// questionnaire ne transmet pas.
	Preview bool `json:"preview,omitempty"`
}

// QuestionAnswer répond à une question.
type QuestionAnswer struct {
	// Question est le rang de la question, à partir de 0.
	Question int `json:"question"`
	// Options sont les rangs des choix retenus, à partir de 0.
	Options []int `json:"options,omitempty"`
	// Text est la réponse libre.
	Text string `json:"text,omitempty"`
	// Note accompagne la réponse.
	Note string `json:"note,omitempty"`
}

// QuestionResolution est l'issue d'un questionnaire. Elle est définitive.
type QuestionResolution struct {
	// Outcome vaut "answered", "declined" (la personne n'a pas voulu
	// répondre) ou "closed" (fermé sans réponse connue).
	Outcome   string           `json:"outcome"`
	Answers   []QuestionAnswer `json:"answers,omitempty"`
	Note      string           `json:"note,omitempty"`
	DecidedBy Decider          `json:"decided_by"`
}

// Issues d'un questionnaire.
const (
	QuestionAnswered = "answered"
	QuestionDeclined = "declined"
	QuestionClosed   = "closed"
)

// QuestionReply est la réponse d'un client à un questionnaire. Un client la
// vise sur une session ; le démon la transmet à l'adaptateur sans SessionID
// et avec son origine. L'adaptateur l'accuse : "accepted" si l'agent l'a
// prise, "rejected" sinon (question_closed si une autre réponse l'a
// précédée). Une réponse est appliquée en entier ou pas du tout.
type QuestionReply struct {
	CommandID       string `json:"command_id"`
	SessionID       string `json:"session_id,omitempty"`
	QuestionnaireID string `json:"questionnaire_id"`
	// Answers répond à chaque question, une fois. Vide si Decline.
	Answers []QuestionAnswer `json:"answers,omitempty"`
	// Note accompagne l'ensemble.
	Note string `json:"note,omitempty"`
	// Decline : la personne ne veut pas répondre.
	Decline bool `json:"decline,omitempty"`
	// Origin est fixé par le démon.
	Origin *Origin `json:"origin,omitempty"`
}

func (QuestionReply) MessageType() string { return TypeQuestionReply }

// Check dit pourquoi une réponse ne convient pas au questionnaire, ou nil :
// chaque question répondue une fois, des rangs valides et distincts, un
// seul choix ou une réponse libre quand un seul est permis.
func (q Questionnaire) Check(answers []QuestionAnswer, decline bool) error {
	if decline {
		if len(answers) > 0 {
			return fmt.Errorf("un refus de répondre ne porte pas de réponse")
		}
		return nil
	}
	seen := make([]bool, len(q.Questions))
	for _, a := range answers {
		if a.Question < 0 || a.Question >= len(q.Questions) {
			return fmt.Errorf("aucune question de rang %d", a.Question)
		}
		if seen[a.Question] {
			return fmt.Errorf("question %d répondue deux fois", a.Question)
		}
		seen[a.Question] = true
		qu := q.Questions[a.Question]
		text := strings.TrimSpace(a.Text) != ""
		if text && !qu.FreeText {
			return fmt.Errorf("la question %d n'admet pas de réponse libre", a.Question)
		}
		picked := map[int]bool{}
		for _, o := range a.Options {
			if o < 0 || o >= len(qu.Options) || picked[o] {
				return fmt.Errorf("choix %d invalide pour la question %d", o, a.Question)
			}
			picked[o] = true
		}
		n := len(picked)
		if text {
			n++
		}
		if n == 0 {
			return fmt.Errorf("question %d sans réponse", a.Question)
		}
		if n > 1 && !qu.Multiple {
			return fmt.Errorf("la question %d n'admet qu'une réponse", a.Question)
		}
	}
	for i, ok := range seen {
		if !ok {
			return fmt.Errorf("question %d sans réponse", i)
		}
	}
	return nil
}
