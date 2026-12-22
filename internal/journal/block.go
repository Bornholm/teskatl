package journal

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// blockFormat est la version de l'encodage d'un bloc, son premier octet.
const blockFormat = 1

// BlockSize est la taille visée d'un bloc avant compression. Deflate ne
// regarde pas à plus de 32 Kio en arrière : un bloc plus gros gagnerait 3 % et
// coûterait autant de plus à chaque lecture isolée.
const BlockSize = 64 << 10

// maxBlock borne ce qu'un bloc peut annoncer à la lecture. Un événement seul
// peut dépasser BlockSize de beaucoup : il porte des images.
const maxBlock = 256 << 20

var errBlock = errors.New("bloc d'historique illisible")

// header décrit un bloc sans le décompresser.
type header struct {
	// last est le dernier numéro couvert ; le premier est la clé du bloc.
	last uint64
	// count et raw comptent les événements et la taille de leurs valeurs.
	count, raw uint64
	// plain est la taille du contenu décompressé.
	plain uint64
}

func readHeader(v []byte) (h header, body []byte, err error) {
	if len(v) == 0 || v[0] != blockFormat {
		return h, nil, fmt.Errorf("%w : format inconnu", errBlock)
	}
	v = v[1:]
	for _, p := range []*uint64{&h.last, &h.count, &h.raw, &h.plain} {
		n, size := binary.Uvarint(v)
		if size <= 0 {
			return h, nil, fmt.Errorf("%w : en-tête", errBlock)
		}
		*p, v = n, v[size:]
	}
	if h.plain > maxBlock || h.count > h.plain {
		return h, nil, fmt.Errorf("%w : tailles", errBlock)
	}
	return h, v, nil
}

// encoder réutilise un compresseur, dont l'état pèse plusieurs centaines de
// Kio.
type encoder struct{ w *flate.Writer }

// encode réunit des événements en un bloc qui couvre jusqu'à last.
func (e *encoder) encode(list []Entry, last uint64) ([]byte, error) {
	var plain []byte
	var raw, prev uint64
	for _, en := range list {
		plain = binary.AppendUvarint(plain, en.Seq-prev)
		plain = binary.AppendUvarint(plain, uint64(len(en.Value)))
		plain = append(plain, en.Value...)
		raw += uint64(len(en.Value))
		prev = en.Seq
	}
	head := []byte{blockFormat}
	for _, n := range []uint64{last, uint64(len(list)), raw, uint64(len(plain))} {
		head = binary.AppendUvarint(head, n)
	}
	out := bytes.NewBuffer(head)
	if e.w == nil {
		w, err := flate.NewWriter(out, flate.DefaultCompression)
		if err != nil {
			return nil, err
		}
		e.w = w
	} else {
		e.w.Reset(out)
	}
	if _, err := e.w.Write(plain); err != nil {
		return nil, err
	}
	if err := e.w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// decode rend les événements d'un bloc, dans l'ordre.
func decode(v []byte) (header, []Entry, error) {
	h, body, err := readHeader(v)
	if err != nil {
		return h, nil, err
	}
	plain := make([]byte, h.plain)
	if _, err := io.ReadFull(flate.NewReader(bytes.NewReader(body)), plain); err != nil {
		return h, nil, fmt.Errorf("%w : %v", errBlock, err)
	}
	list := make([]Entry, 0, h.count)
	var seq uint64
	for len(plain) > 0 {
		step, a := binary.Uvarint(plain)
		if a <= 0 {
			return h, nil, fmt.Errorf("%w : contenu", errBlock)
		}
		size, b := binary.Uvarint(plain[a:])
		if b <= 0 || size > uint64(len(plain)-a-b) {
			return h, nil, fmt.Errorf("%w : contenu", errBlock)
		}
		plain = plain[a+b:]
		seq += step
		list = append(list, Entry{Seq: seq, Value: plain[:size:size]})
		plain = plain[size:]
	}
	if uint64(len(list)) != h.count || len(list) == 0 {
		return h, nil, fmt.Errorf("%w : compte", errBlock)
	}
	return h, list, nil
}
