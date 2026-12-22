#!/usr/bin/env bash
# Tests de scripts/release-version.sh et de la validation de scripts/dist.sh :
# tags valides et invalides, bornes, ordre des versionCode.
set -euo pipefail

cd "$(dirname "$0")/.."
version=scripts/release-version.sh
failures=0

fail() {
	echo "ÉCHEC : $*" >&2
	failures=$((failures + 1))
}

# code <tag> : versionCode calculé, vide si le tag est refusé.
code() {
	local out
	out=$(bash "$version" "$1" 2>/dev/null) || return 0
	sed -n 's/^code=//p' <<<"$out"
}

# Tags valides : tag, name, code, prerelease.
while read -r tag name want pre; do
	if ! out=$(bash "$version" "$tag" 2>&1); then
		fail "$tag refusé : $out"
		continue
	fi
	expected=$(printf 'tag=%s\nname=%s\ncode=%s\nprerelease=%s' "$tag" "$name" "$want" "$pre")
	expected+=$(printf '\ndeb=%s\npacman=%s' "${name/-/\~}" "${name/-/}")
	[[ $out == "$expected" ]] || fail "$tag : obtenu $(tr '\n' ' ' <<<"$out")"
done <<'EOF'
v0.0.0-rc.1 0.0.0-rc.1 1 true
v0.0.0 0.0.0 99 false
v0.1.0 0.1.0 10099 false
v1.2.3-rc.4 1.2.3-rc.4 1020304 true
v1.2.3 1.2.3 1020399 false
v1.2.3-rc.98 1.2.3-rc.98 1020398 true
v10.99.99 10.99.99 10999999 false
v2099.99.99 2099.99.99 2099999999 false
EOF

# Tags refusés.
# shellcheck disable=SC2016 # $(id) doit rester littéral.
invalid=(
	"" v 1.2.3 v1 v1.2 v1.2.3.4 V1.2.3 v01.2.3 v1.02.3 v1.2.03
	v1.100.0 v1.2.100 v2100.0.0 v10000.0.0
	v1.2.3-rc v1.2.3-rc.0 v1.2.3-rc.99 v1.2.3-rc.01 v1.2.3-beta.1 v1.2.3-RC.1
	v1.2.3+build "v1.2.3 " " v1.2.3" "v1.2.3;id" '$(id)'
)
invalid+=("v1.2.3
v1.2.4")
for tag in "${invalid[@]}"; do
	if bash "$version" "$tag" >/dev/null 2>&1; then
		fail "tag accepté à tort : $(printf '%q' "$tag")"
	fi
done

# versionCode strictement croissant : préversions, finale, version suivante.
ordered=(
	v0.0.0-rc.1 v0.0.0 v0.0.1-rc.1 v0.0.1 v0.1.0-rc.1 v0.1.0-rc.2 v0.1.0-rc.98
	v0.1.0 v0.1.1-rc.1 v0.1.99 v0.2.0-rc.1 v0.99.99 v1.0.0-rc.1 v1.0.0 v2099.99.99
)
previous=0
previous_tag=
for tag in "${ordered[@]}"; do
	c=$(code "$tag")
	if [[ -z $c ]]; then
		fail "$tag refusé"
	elif ((c <= previous)); then
		fail "$tag ($c) ne dépasse pas $previous_tag ($previous)"
	fi
	previous=${c:-0}
	previous_tag=$tag
done

# dist.sh refuse une version invalide avant de construire quoi que ce soit.
out_dir=$(mktemp -d)
trap 'rm -rf "$out_dir"' EXIT
if DIST_DIR="$out_dir/dist" sh scripts/dist.sh v1.2 >/dev/null 2>&1; then
	fail "dist.sh accepte v1.2"
fi
[[ ! -e $out_dir/dist ]] || fail "dist.sh a construit avant de valider la version"

if ((failures > 0)); then
	echo "$failures échec(s)" >&2
	exit 1
fi
echo "release-version : tous les cas passent"
