package proto

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"testing"
)

// Chaque message du contrat local passe tel quel par le contrat distant.
func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	w := NewFrameWriter(&buf)
	for _, s := range samples {
		if err := w.Write(s.msg); err != nil {
			t.Fatalf("%s : %v", s.name, err)
		}
	}
	r := NewFrameReader(&buf)
	for _, s := range samples {
		got, err := r.Read()
		if err != nil {
			t.Fatalf("%s : %v", s.name, err)
		}
		if !reflect.DeepEqual(got, s.msg) {
			t.Errorf("%s :\n obtenu  %#v\n attendu %#v", s.name, got, s.msg)
		}
	}
	if _, err := r.Read(); !errors.Is(err, io.EOF) {
		t.Fatalf("fin : %v", err)
	}
}

func TestFrameUnknownTypeAndField(t *testing.T) {
	b, err := cborEnc.Marshal(map[int]any{1: "future", 2: map[string]any{"x": 1}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := UnmarshalCBOR(b)
	if err != nil {
		t.Fatal(err)
	}
	if u, ok := m.(*Unknown); !ok || u.Type != "future" {
		t.Fatalf("%#v", m)
	}
	body, _ := cborEnc.Marshal(map[string]any{"id": "r1", "nouveau": true})
	b, _ = cborEnc.Marshal(map[int]any{1: TypeListSessions, 2: cborRaw(body)})
	m, err = UnmarshalCBOR(b)
	if err != nil {
		t.Fatal(err)
	}
	if ls, ok := m.(*ListSessions); !ok || ls.ID != "r1" {
		t.Fatalf("%#v", m)
	}
}

func TestFrameMalformedThenContinue(t *testing.T) {
	var buf bytes.Buffer
	buf.Write([]byte{3, 0xff, 0xff, 0xff})
	NewFrameWriter(&buf).Write(&ListSessions{ID: "r2"})
	r := NewFrameReader(&buf)
	if _, err := r.Read(); !errors.Is(err, ErrMalformed) {
		t.Fatalf("trame illisible : %v", err)
	}
	if m, err := r.Read(); err != nil || m.(*ListSessions).ID != "r2" {
		t.Fatalf("après une trame illisible : %v %v", m, err)
	}
}

func TestFrameTooLarge(t *testing.T) {
	var buf bytes.Buffer
	buf.Write([]byte{0xff, 0xff, 0xff, 0xff, 0x0f})
	if _, err := NewFrameReader(&buf).Read(); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatal(err)
	}
}

type cborRaw []byte

func (c cborRaw) MarshalCBOR() ([]byte, error) { return c, nil }

// Les morceaux de fichier voyagent en chaînes d'octets CBOR, sans base64 :
// la trame d'un morceau de n octets en fait à peine plus de n.
func TestFrameFileChunkIsRawBytes(t *testing.T) {
	data := bytes.Repeat([]byte{0xff, 0x00, 0x7f}, 1<<16)
	for _, m := range []Message{
		&FileWrite{ID: "r1", FileID: "f-1", Offset: 0, Data: data},
		&FileData{ID: "r2", FileID: "f-1", Offset: 0, Data: data, EOF: true},
	} {
		b, err := MarshalCBOR(m)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) > len(data)+128 {
			t.Errorf("%s : trame de %d octets pour %d octets de données", m.MessageType(), len(b), len(data))
		}
		var f frame
		if err := cborDec.Unmarshal(b, &f); err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		if err := cborDec.Unmarshal(f.Body, &body); err != nil {
			t.Fatal(err)
		}
		if got, ok := body["data"].([]byte); !ok || !bytes.Equal(got, data) {
			t.Errorf("%s : data n'est pas une chaîne d'octets (%T)", m.MessageType(), body["data"])
		}
		back, err := UnmarshalCBOR(b)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(back, m) {
			t.Errorf("%s : aller-retour différent", m.MessageType())
		}
	}
}

// Le décodeur du contrat distant est aussi strict que celui de
// l'appairage : ni longueur indéfinie, ni étiquette, ni NaN ou infini, ni
// clé à la casse différente. Un champ inconnu reste ignoré (compatibilité
// ascendante, TestFrameUnknownTypeAndField).
func TestFrameStrictDecoding(t *testing.T) {
	frameOf := func(body []byte) []byte {
		b, _ := cborEnc.Marshal(map[int]any{1: TypeListSessions, 2: cborRaw(body)})
		return b
	}
	// {"id": "r1"} en map de longueur indéfinie : bf 62 69 64 62 72 31 ff.
	indef := []byte{0xbf, 0x62, 'i', 'd', 0x62, 'r', '1', 0xff}
	// {"id": tag 0("r1")}.
	tagged := []byte{0xa1, 0x62, 'i', 'd', 0xc0, 0x62, 'r', '1'}
	upper, _ := cborEnc.Marshal(map[string]any{"ID": "r1"})
	for name, body := range map[string][]byte{"longueur indéfinie": indef, "étiquette": tagged} {
		if _, err := UnmarshalCBOR(frameOf(body)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s acceptée : %v", name, err)
		}
	}
	m, err := UnmarshalCBOR(frameOf(upper))
	if err != nil {
		t.Fatal(err)
	}
	if ls := m.(*ListSessions); ls.ID != "" {
		t.Errorf("clé à la casse différente lue comme id : %q", ls.ID)
	}
	// NaN dans un champ flottant quelconque.
	nan := []byte{0xa1, 0x62, 'i', 'd', 0xf9, 0x7e, 0x00}
	var x struct {
		ID any `cbor:"id"`
	}
	if err := cborDec.Unmarshal(nan, &x); err == nil {
		t.Error("NaN accepté")
	}
}
