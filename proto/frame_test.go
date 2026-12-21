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
