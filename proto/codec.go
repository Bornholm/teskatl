package proto

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
)

// MaxLine borne la taille d'une ligne : une instruction peut porter des
// images en base64.
const MaxLine = 16 << 20

// ErrMalformed signale une ligne illisible. La lecture peut continuer après
// elle.
var ErrMalformed = errors.New("proto: ligne illisible")

// ErrLineTooLong signale une ligne qui dépasse MaxLine. La lecture peut
// continuer après elle.
var ErrLineTooLong = fmt.Errorf("%w : ligne trop longue", ErrMalformed)

// Marshal encode un message sur une ligne, sans le saut de ligne final. Le
// champ "type" vient en premier.
func Marshal(m Message) ([]byte, error) {
	body, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if len(body) < 2 || body[0] != '{' {
		return nil, fmt.Errorf("proto: %s ne s'encode pas en objet", m.MessageType())
	}
	var buf bytes.Buffer
	buf.Grow(len(body) + 32)
	buf.WriteString(`{"type":`)
	buf.WriteString(strconv.Quote(m.MessageType()))
	if rest := body[1:]; len(rest) > 1 {
		buf.WriteByte(',')
		buf.Write(rest)
	} else {
		buf.WriteByte('}')
	}
	return buf.Bytes(), nil
}

// Unmarshal décode une ligne. Un type inconnu donne un *Unknown, sans erreur ;
// un champ inconnu est ignoré.
func Unmarshal(line []byte) (Message, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return nil, fmt.Errorf("%w : %v", ErrMalformed, err)
	}
	if head.Type == "" {
		return nil, fmt.Errorf("%w : champ type absent", ErrMalformed)
	}
	mk, ok := decoders[head.Type]
	if !ok {
		return &Unknown{Type: head.Type, Raw: append([]byte(nil), line...)}, nil
	}
	m := mk()
	if err := json.Unmarshal(line, m); err != nil {
		return nil, fmt.Errorf("%w : %s : %v", ErrMalformed, head.Type, err)
	}
	return m, nil
}

// Reader lit des messages, un par ligne.
type Reader struct {
	r *bufio.Reader
}

// NewReader crée un lecteur.
func NewReader(r io.Reader) *Reader {
	return &Reader{r: bufio.NewReaderSize(r, 64<<10)}
}

// Read lit le message suivant. Les lignes vides sont sautées. Une ligne
// illisible renvoie une erreur, mais la lecture peut continuer après elle.
func (r *Reader) Read() (Message, error) {
	for {
		line, err := r.readLine()
		if err != nil {
			return nil, err
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		return Unmarshal(line)
	}
}

func (r *Reader) readLine() ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.r.ReadSlice('\n')
		if len(buf)+len(chunk) > MaxLine {
			// On consomme le reste de la ligne pour pouvoir continuer.
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = r.r.ReadSlice('\n')
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			return nil, ErrLineTooLong
		}
		buf = append(buf, chunk...)
		switch {
		case err == nil:
			return buf, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(buf) > 0:
			return buf, nil
		default:
			return nil, err
		}
	}
}

// Writer écrit des messages, un par ligne. Il est sûr en accès concurrent.
type Writer struct {
	mu sync.Mutex
	w  io.Writer
}

// NewWriter crée un écrivain.
func NewWriter(w io.Writer) *Writer {
	return &Writer{w: w}
}

// Write écrit un message et son saut de ligne en un seul appel.
func (w *Writer) Write(m Message) error {
	line, err := Marshal(m)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err = w.w.Write(line)
	return err
}
