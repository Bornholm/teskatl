package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/bornholm/teskatl/proto"
)

func TestPickModel(t *testing.T) {
	two := &proto.Models{Total: 2, Models: []proto.ModelInfo{{ID: "a/big"}, {ID: "a/big-2"}}}
	one := &proto.Models{Total: 1, Models: two.Models[1:]}
	for _, c := range []struct {
		m    *proto.Models
		ref  string
		want string
	}{{two, "a/big", "a/big"}, {two, "big", ""}, {one, "big-2", "a/big-2"}, {&proto.Models{}, "a/none", "a/none"}} {
		got, err := pickModel(c.m, c.ref)
		if got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%s : %q %v", c.ref, got, err)
		}
	}
	var out bytes.Buffer
	newRenderer(&out, false).models(&proto.Models{Total: 9, Models: []proto.ModelInfo{{ID: "a/big", Name: "Big", Context: 200000, Current: true}}})
	if s := out.String(); !strings.Contains(s, "▸ a/big") || !strings.Contains(s, "200k") || !strings.Contains(s, "8 autres") {
		t.Errorf("affichage : %s", s)
	}
}
