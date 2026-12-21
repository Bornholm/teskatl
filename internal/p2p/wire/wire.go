// Copié de github.com/bornholm/tianguis/internal/protocol/wire/wire.go et
// internal/codec/codec.go (v0.6.2, 96cb22f), réunis. Adapté : codes
// d'erreur locaux (mêmes valeurs que sdk/errs, pour rester compatible avec
// le rendez-vous d'un relais Tianguis), sans empreintes ni décodage
// canonique.

// Package wire fixe le format des trames des protocoles pair à pair : une
// longueur en uvarint suivie d'autant d'octets, et un encodage CBOR
// déterministe au décodage strict.
//
// L'appairage (/teskatl/pair/1) n'utilise que les trames et le codec. Le
// rendez-vous (/tianguis/rendezvous/1, servi par le relais de Tianguis)
// enveloppe en plus chaque message dans une Envelope.
package wire

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/fxamacker/cbor/v2"
)

// Code est un code d'erreur stable, transmis au pair.
type Code uint16

// Codes, aux valeurs de sdk/errs de Tianguis.
const (
	Unknown          Code = 0
	Unauthorized     Code = 1
	NotFound         Code = 2
	Offline          Code = 3
	DeadlineExceeded Code = 4
	NoSpace          Code = 5
	IntegrityFailure Code = 6
	InvalidArgument  Code = 9
	Canceled         Code = 10
)

// Version est la version courante de l'enveloppe.
const Version = 1

var (
	ErrFrameTooLarge      = errors.New("trame trop longue")
	ErrMalformed          = errors.New("message mal formé")
	ErrUnsupportedVersion = errors.New("version de message non prise en charge")
)

// Limites de décodage : elles bornent la mémoire allouée par un message
// hostile avant toute vérification applicative.
const (
	MaxNestedLevels  = 16
	MaxArrayElements = 1 << 17
	MaxMapPairs      = 256
)

var (
	encMode cbor.EncMode
	decMode cbor.DecMode
)

func init() {
	eo := cbor.CoreDetEncOptions()
	eo.Time = cbor.TimeUnix
	var err error
	if encMode, err = eo.EncMode(); err != nil {
		panic(err)
	}
	do := cbor.DecOptions{
		DupMapKey:         cbor.DupMapKeyEnforcedAPF,
		ExtraReturnErrors: cbor.ExtraDecErrorUnknownField,
		IndefLength:       cbor.IndefLengthForbidden,
		TagsMd:            cbor.TagsForbidden,
		MaxNestedLevels:   MaxNestedLevels,
		MaxArrayElements:  MaxArrayElements,
		MaxMapPairs:       MaxMapPairs,
		FieldNameMatching: cbor.FieldNameMatchingCaseSensitive,
		NaN:               cbor.NaNDecodeForbidden,
		Inf:               cbor.InfDecodeForbidden,
		BinaryUnmarshaler: cbor.BinaryUnmarshalerNone,
	}
	if decMode, err = do.DecMode(); err != nil {
		panic(err)
	}
}

// Marshal encode v en CBOR déterministe.
func Marshal(v any) ([]byte, error) { return encMode.Marshal(v) }

// Unmarshal décode data dans v en mode strict : champs inconnus, clés en
// double et octets en trop sont refusés.
func Unmarshal(data []byte, v any) error { return decMode.Unmarshal(data, v) }

// Envelope est l'enveloppe des requêtes et réponses du rendez-vous.
type Envelope struct {
	Version uint8  `cbor:"1,keyasint"`
	ID      uint64 `cbor:"2,keyasint"`
	Flags   uint8  `cbor:"3,keyasint,omitempty"`
	// Status est un code stable ; 0 signifie succès dans une réponse sans
	// Message.
	Status  Code   `cbor:"4,keyasint,omitempty"`
	Message string `cbor:"5,keyasint,omitempty"`
	Body    []byte `cbor:"6,keyasint,omitempty"`
}

// WriteFrame écrit data préfixé par sa longueur, en un seul appel.
func WriteFrame(w io.Writer, data []byte) error {
	buf := binary.AppendUvarint(make([]byte, 0, binary.MaxVarintLen64+len(data)), uint64(len(data)))
	_, err := w.Write(append(buf, data...))
	return err
}

// ReadFrame lit une trame d'au plus max octets. La longueur est comparée à
// la limite avant toute allocation. Seules une trame tronquée et une
// longueur invalide sont « mal formées » ; les erreurs d'entrée-sortie
// passent telles quelles.
func ReadFrame(r *bufio.Reader, max int) ([]byte, error) {
	n, err := binary.ReadUvarint(r)
	switch {
	case err == nil:
	case errors.Is(err, io.ErrUnexpectedEOF):
		return nil, fmt.Errorf("%w: longueur tronquée", ErrMalformed)
	case errors.Is(err, io.EOF), isIOError(err):
		return nil, err
	default:
		return nil, fmt.Errorf("%w: longueur: %v", ErrMalformed, err)
	}
	if n > uint64(max) {
		return nil, fmt.Errorf("%w: %d octets, limite %d", ErrFrameTooLarge, n, max)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: trame tronquée", ErrMalformed)
		}
		return nil, err
	}
	return data, nil
}

// isIOError reconnaît une erreur venue du flux et non du contenu.
func isIOError(err error) bool {
	var ne interface{ Timeout() bool }
	return errors.As(err, &ne)
}

// Write encode body dans une enveloppe et l'écrit.
func Write(w io.Writer, id uint64, body any) error {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = Marshal(body); err != nil {
			return err
		}
	}
	return writeEnvelope(w, Envelope{Version: Version, ID: id, Body: raw})
}

// WriteError écrit une réponse d'erreur. Le message part chez le pair : il
// ne doit rien contenir de secret.
func WriteError(w io.Writer, id uint64, code Code, message string) error {
	if code == Unknown && message == "" {
		message = "erreur"
	}
	return writeEnvelope(w, Envelope{Version: Version, ID: id, Status: code, Message: message})
}

func writeEnvelope(w io.Writer, env Envelope) error {
	data, err := Marshal(env)
	if err != nil {
		return err
	}
	return WriteFrame(w, data)
}

// Read lit une enveloppe d'au plus max octets. Une réponse d'erreur est
// rendue comme une *RemoteError.
func Read(r *bufio.Reader, max int) (Envelope, error) {
	data, err := ReadFrame(r, max)
	if err != nil {
		return Envelope{}, err
	}
	var env Envelope
	if err := Unmarshal(data, &env); err != nil {
		return Envelope{}, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if env.Version != Version {
		return Envelope{}, fmt.Errorf("%w: %d", ErrUnsupportedVersion, env.Version)
	}
	if env.Flags != 0 {
		return Envelope{}, fmt.Errorf("%w: indicateurs %#x", ErrUnsupportedVersion, env.Flags)
	}
	if env.Status != 0 || env.Message != "" {
		return env, &RemoteError{Status: env.Status, Message: env.Message}
	}
	return env, nil
}

// Decode décode le corps d'une enveloppe.
func (e Envelope) Decode(v any) error {
	if err := Unmarshal(e.Body, v); err != nil {
		return fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	return nil
}

// RemoteError est une erreur renvoyée par le pair.
type RemoteError struct {
	Status  Code
	Message string
}

func (e *RemoteError) Error() string { return "pair: " + e.Message }
