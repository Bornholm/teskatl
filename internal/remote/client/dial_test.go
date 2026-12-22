package client

import (
	"slices"
	"testing"
)

// Les adresses de plusieurs sources et les adresses connues sont
// fusionnées, les trouvées d'abord, sans doublon et bornées.
func TestMergeAddrs(t *testing.T) {
	got := mergeAddrs(
		[]string{"/ip4/192.168.1.5/tcp/4001", "/ip4/203.0.113.7/tcp/4001", "/ip4/192.168.1.5/tcp/4001"},
		[]string{"/ip4/203.0.113.7/tcp/4001", "/ip4/10.0.0.2/tcp/4001"},
	)
	want := []string{"/ip4/192.168.1.5/tcp/4001", "/ip4/203.0.113.7/tcp/4001", "/ip4/10.0.0.2/tcp/4001"}
	if !slices.Equal(got, want) {
		t.Fatalf("fusion : %v", got)
	}
	var many []string
	for i := 0; i < 40; i++ {
		many = append(many, "/ip4/10.0.0."+string(rune('a'+i)))
	}
	if n := len(mergeAddrs(many, many)); n != maxAddrs {
		t.Fatalf("%d adresses gardées", n)
	}
}
