package proto

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/fxamacker/cbor/v2"
)

// Contrat distant : les messages d'un client (liste des sessions,
// abonnements, commandes) sont ceux du contrat local, encodés en CBOR dans
// des trames préfixées par leur longueur, sur un flux libp2p.
//
// Une trame est une longueur en uvarint suivie d'autant d'octets, au plus
// MaxFrame. Son contenu est une table CBOR { 1: type, 2: corps } ; le corps
// est le message encodé en CBOR avec les noms de champs du contrat local
// (ceux des étiquettes json). Un champ inconnu est ignoré, un type inconnu
// est décodé en Unknown.

// Identifiants des protocoles distants (libp2p).
const (
	// ProtocolPair : appairage par code court.
	ProtocolPair = "/teskatl/pair/1"
	// ProtocolSession : sessions, abonnements et commandes d'un appareil
	// appairé.
	ProtocolSession = "/teskatl/session/1"
	// ProtocolFile : requêtes de fichiers d'un appareil appairé (annonce,
	// écriture et lecture par morceaux, liste), sur un flux à part du flux
	// de session.
	ProtocolFile = "/teskatl/file/1"
)

// MaxFrame borne une trame, comme MaxLine borne une ligne du contrat local.
const MaxFrame = MaxLine

// ErrFrameTooLarge signale une trame qui dépasse MaxFrame. Le flux est
// alors à fermer : sauter la trame coûterait autant que la lire.
var ErrFrameTooLarge = errors.New("proto: trame trop longue")

var (
	cborEnc cbor.EncMode
	cborDec cbor.DecMode
)

func init() {
	eo := cbor.CoreDetEncOptions()
	// Les dates gardent leurs nanosecondes, comme en JSON.
	eo.Time = cbor.TimeRFC3339Nano
	var err error
	if cborEnc, err = eo.EncMode(); err != nil {
		panic(err)
	}
	// Aussi strict que le décodeur de l'appairage (internal/p2p/wire), à
	// une exception près : un champ inconnu est ignoré, pas refusé
	// (ExtraReturnErrors absent), pour qu'un pair plus récent qui ajoute un
	// champ reste compris (CE-03).
	do := cbor.DecOptions{
		DupMapKey:         cbor.DupMapKeyEnforcedAPF,
		IndefLength:       cbor.IndefLengthForbidden,
		TagsMd:            cbor.TagsForbidden,
		MaxNestedLevels:   32,
		MaxArrayElements:  1 << 16,
		MaxMapPairs:       1 << 12,
		FieldNameMatching: cbor.FieldNameMatchingCaseSensitive,
		NaN:               cbor.NaNDecodeForbidden,
		Inf:               cbor.InfDecodeForbidden,
		BinaryUnmarshaler: cbor.BinaryUnmarshalerNone,
	}
	if cborDec, err = do.DecMode(); err != nil {
		panic(err)
	}
}

type frame struct {
	Type string          `cbor:"1,keyasint"`
	Body cbor.RawMessage `cbor:"2,keyasint,omitempty"`
}

// MarshalCBOR encode un message pour le contrat distant, sans le préfixe
// de longueur.
func MarshalCBOR(m Message) ([]byte, error) {
	body, err := cborEnc.Marshal(m)
	if err != nil {
		return nil, err
	}
	return cborEnc.Marshal(frame{Type: m.MessageType(), Body: body})
}

// UnmarshalCBOR décode le contenu d'une trame. Un type inconnu donne un
// *Unknown, sans erreur ; un champ inconnu est ignoré.
func UnmarshalCBOR(b []byte) (Message, error) {
	var f frame
	if err := cborDec.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%w : %v", ErrMalformed, err)
	}
	if f.Type == "" {
		return nil, fmt.Errorf("%w : type absent", ErrMalformed)
	}
	mk, ok := decoders[f.Type]
	if !ok {
		return &Unknown{Type: f.Type, Raw: append([]byte(nil), b...)}, nil
	}
	m := mk()
	if len(f.Body) > 0 {
		if err := cborDec.Unmarshal(f.Body, m); err != nil {
			return nil, fmt.Errorf("%w : %s : %v", ErrMalformed, f.Type, err)
		}
	}
	return m, nil
}

// FrameReader lit des messages du contrat distant.
type FrameReader struct {
	r *bufio.Reader
}

// NewFrameReader crée un lecteur.
func NewFrameReader(r io.Reader) *FrameReader {
	return &FrameReader{r: bufio.NewReaderSize(r, 64<<10)}
}

// Read lit le message suivant. Une trame au contenu illisible renvoie une
// erreur qui enveloppe ErrMalformed, et la lecture peut continuer après
// elle ; toute autre erreur est définitive.
func (r *FrameReader) Read() (Message, error) {
	n, err := binary.ReadUvarint(r.r)
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, io.ErrUnexpectedEOF
		}
		if errors.Is(err, io.EOF) {
			return nil, io.EOF
		}
		var ne interface{ Timeout() bool }
		if errors.As(err, &ne) {
			return nil, err
		}
		// Débordement de l'uvarint : le flux n'est plus synchronisé.
		return nil, fmt.Errorf("longueur de trame illisible : %w", err)
	}
	if n > MaxFrame {
		return nil, ErrFrameTooLarge
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r.r, buf); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return UnmarshalCBOR(buf)
}

// FrameWriter écrit des messages du contrat distant. Il est sûr en accès
// concurrent.
type FrameWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// NewFrameWriter crée un écrivain.
func NewFrameWriter(w io.Writer) *FrameWriter {
	return &FrameWriter{w: w}
}

// Write écrit un message dans une trame, en un seul appel.
func (w *FrameWriter) Write(m Message) error {
	b, err := MarshalCBOR(m)
	if err != nil {
		return err
	}
	if len(b) > MaxFrame {
		return fmt.Errorf("message %s de %d octets, limite %d", m.MessageType(), len(b), MaxFrame)
	}
	buf := binary.AppendUvarint(make([]byte, 0, binary.MaxVarintLen64+len(b)), uint64(len(b)))
	buf = append(buf, b...)
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err = w.w.Write(buf)
	return err
}
