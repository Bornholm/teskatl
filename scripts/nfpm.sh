#!/bin/sh
# Affiche le chemin de nfpm, à la version et aux sommes fixées ici. Le
# télécharge au besoin dans build/bin (ignoré par git) : rien n'est installé
# ailleurs. $NFPM désigne un autre exécutable.
#
# Changer de version : reporter les sommes de checksums.txt, sur
# https://github.com/goreleaser/nfpm/releases.
set -eu

if [ -n "${NFPM:-}" ]; then
	echo "$NFPM"
	exit 0
fi

version=2.49.2
case $(uname -s)/$(uname -m) in
Linux/x86_64)
	asset=Linux_x86_64
	sum=494554fc9105c0bcea5c5e8e6cb9b4ac155ff5b22f27501c9e9e8d8803ca1c15
	;;
Linux/aarch64)
	asset=Linux_arm64
	sum=c8fbda66464c76d0dff238ac6edbca5d818c14b333a10611f7dd9a492b7cefde
	;;
*)
	echo "scripts/nfpm.sh : pas de nfpm épinglé pour $(uname -sm) ; donner le sien par NFPM=" >&2
	exit 1
	;;
esac

bin=$(cd "$(dirname "$0")/.." && pwd)/build/bin
nfpm=$bin/nfpm-$version
if [ ! -x "$nfpm" ]; then
	mkdir -p "$bin"
	tmp=$(mktemp -d "$bin/nfpm.XXXXXX")
	trap 'rm -rf "$tmp"' EXIT
	curl -fsSL --retry 3 -o "$tmp/nfpm.tar.gz" \
		"https://github.com/goreleaser/nfpm/releases/download/v$version/nfpm_${version}_$asset.tar.gz"
	echo "$sum  $tmp/nfpm.tar.gz" | sha256sum --check --quiet >&2
	tar -xzf "$tmp/nfpm.tar.gz" -C "$tmp" nfpm
	mv "$tmp/nfpm" "$nfpm"
fi
echo "$nfpm"
