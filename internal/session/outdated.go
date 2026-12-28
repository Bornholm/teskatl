package session

import (
	"strings"

	"golang.org/x/mod/semver"

	"github.com/bornholm/teskatl/proto"
)

// outdated dit si l'adaptateur annoncé est plus ancien que le démon.
func outdated(daemon string, h proto.Hello) bool {
	if !semver.IsValid(daemon) {
		return false
	}
	if h.AdapterVersion == "" {
		// Un adaptateur d'avant ce champ.
		return true
	}
	v := "v" + strings.TrimPrefix(h.AdapterVersion, "v")
	return semver.IsValid(v) && semver.Prerelease(v) != "-dev" && semver.Compare(v, daemon) < 0
}
