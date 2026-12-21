// Copié de github.com/bornholm/tianguis/internal/pairing/code.go (v0.6.2,
// 96cb22f). Adapté : chemins d'import, espace de noms propre à Teskatl,
// erreurs sans sdk/errs.

package pairing

import (
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/bornholm/teskatl/internal/p2p/discovery"
)

// Un code d'appairage est un canal suivi de trois mots :
// « 482-cactus-violon-sable ». Le canal sert à se trouver et circule en
// clair (annonce mDNS, rendez-vous) ; les mots ne quittent jamais les deux
// appareils. Trois mots parmi 256 donnent 24 bits. Le PAKE empêche tout
// essai hors ligne et une procédure n'accepte que MaxAttempts essais en
// ligne : un attaquant a au plus 3 chances sur 16 millions.

// Words est le nombre de mots d'un code.
const Words = 3

// Canaux possibles : trois chiffres, sans zéro en tête.
const (
	minChannel = 100
	maxChannel = 999
)

//go:embed words.txt
var wordsFile string

var (
	wordList = strings.Fields(wordsFile)
	wordSet  = func() map[string]bool {
		m := make(map[string]bool, len(wordList))
		for _, w := range wordList {
			m[w] = true
		}
		return m
	}()
)

// Code est un code d'appairage.
type Code struct {
	Channel int
	Words   [Words]string
}

// ErrBadCode signale un code mal saisi (format, mot inconnu). Il est
// détecté avant tout échange : une faute de frappe ne consomme pas la
// tentative.
var ErrBadCode = errors.New("code d'appairage invalide")

func randInt(n int) (int, error) {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, err
	}
	return int(v.Int64()), nil
}

// newCode tire un code sur le canal donné.
func newCode(channel int) (Code, error) {
	c := Code{Channel: channel}
	for i := range c.Words {
		n, err := randInt(len(wordList))
		if err != nil {
			return Code{}, err
		}
		c.Words[i] = wordList[n]
	}
	return c, nil
}

// String renvoie la forme à saisir : « 482-cactus-violon-sable ».
func (c Code) String() string {
	return strconv.Itoa(c.Channel) + "-" + strings.Join(c.Words[:], "-")
}

// Namespace est l'espace de noms de découverte du canal. Il ne dépend que
// du canal : dériver quoi que ce soit des mots permettrait de les
// retrouver hors ligne à partir de l'annonce.
func (c Code) Namespace() discovery.Namespace {
	return discovery.Namespace(fmt.Sprintf("teskatl-pair-1-%d", c.Channel))
}

// fold passe en minuscules et retire les accents : « Comète » vaut
// « comete ».
var fold = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// ParseCode lit un code saisi. Les séparateurs peuvent être des tirets, des
// espaces ou des points ; la casse et les accents sont ignorés.
func ParseCode(s string) (Code, error) {
	folded, _, err := transform.String(fold, strings.ToLower(s))
	if err != nil {
		return Code{}, ErrBadCode
	}
	parts := strings.FieldsFunc(folded, func(r rune) bool { return r == '-' || r == '.' || unicode.IsSpace(r) })
	if len(parts) != 1+Words {
		return Code{}, fmt.Errorf("%w : attendu un nombre et %d mots, par exemple 482-cactus-violon-sable", ErrBadCode, Words)
	}
	channel, err := strconv.Atoi(parts[0])
	if err != nil || channel < minChannel || channel > maxChannel {
		return Code{}, fmt.Errorf("%w : %q n'est pas un numéro de canal", ErrBadCode, parts[0])
	}
	c := Code{Channel: channel}
	for i, w := range parts[1:] {
		if !wordSet[w] {
			return Code{}, fmt.Errorf("%w : mot inconnu %q", ErrBadCode, w)
		}
		c.Words[i] = w
	}
	return c, nil
}
