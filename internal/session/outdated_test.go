package session

import (
	"testing"

	"github.com/bornholm/teskatl/proto"
)

func TestOutdated(t *testing.T) {
	for _, c := range []struct {
		daemon, adapter string
		want            bool
	}{
		{"v0.5.0", "0.4.0", true},
		{"v0.10.0", "0.9.0", true},
		{"v0.5.0", "0.5.0-rc.1", true},
		{"v0.5.0", "0.5.0", false},
		{"v0.5.0", "v0.5.0", false},
		{"v0.5.0", "0.6.0", false},
		{"v0.5.0", "0.0.0-dev", false},
		{"v0.5.0", "illisible", false},
		{"v0.5.0", "", true},
		{"dev", "", false},
		{"dev", "0.4.0", false},
	} {
		h := proto.Hello{AdapterVersion: c.adapter}
		if got := outdated(c.daemon, h); got != c.want {
			t.Errorf("démon %q, adaptateur %q : %v", c.daemon, c.adapter, got)
		}
	}
}
