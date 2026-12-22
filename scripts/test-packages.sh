#!/usr/bin/env bash
# Tests des paquets dans des conteneurs jetables Debian et Arch : ordre des
# versions, installation, unités, mise à jour d'une préversion vers la
# finale, désinstallation qui garde l'état ; puis le PKGBUILD de l'AUR,
# construit par makepkg à partir des archives locales et comparé au paquet
# pacman. Rien n'est installé sur la machine, rien n'est poussé.
#
# Demande docker et le réseau (paquets des distributions). $TEST_DIR garde
# les fichiers construits, sinon ils vont dans un répertoire temporaire.
set -euo pipefail

cd "$(dirname "$0")/.."
root=$PWD
if [[ -n ${TEST_DIR:-} ]]; then
	mkdir -p "$TEST_DIR"
	dir=$(cd "$TEST_DIR" && pwd)
else
	dir=$(mktemp -d)
	trap 'rm -rf "$dir"' EXIT
fi

echo "== Construction de v0.1.0-rc.2 et v0.1.0"
for tag in v0.1.0-rc.2 v0.1.0; do
	rm -rf "${dir:?}/$tag"
	DIST_DIR=$dir/$tag sh scripts/dist.sh "$tag" >/dev/null
	DIST_DIR=$dir/$tag sh scripts/packages.sh "$tag" >/dev/null
	(cd "$dir/$tag" && sha256sum -- * >SHA256SUMS)
	sh scripts/aur.sh "$tag" "$dir/$tag/SHA256SUMS" "$dir/$tag/aur" >/dev/null
done

echo "== Paquets reproductibles"
(cd "$dir/v0.1.0" && sha256sum -- *.deb *.pkg.tar.zst) >"$dir/first.sums"
DIST_DIR=$dir/v0.1.0 sh scripts/packages.sh v0.1.0 >/dev/null
(cd "$dir/v0.1.0" && sha256sum --check --quiet "$dir/first.sums")

# container <image> <script> [options de docker run]
container() {
	local image=$1 script=$2
	shift 2
	echo "== $image"
	docker run --rm "$@" -v "$dir:/dist:ro" -v "$root/scripts:/scripts:ro" "$image" bash "/scripts/$script"
}

container debian:trixie-slim test-packages-debian.sh

# Arch n'a d'image officielle que pour amd64 ; son script y compare aussi le
# contenu des paquets arm64. Les paquets Debian arm64 s'installent sous
# émulation si la machine le permet (binfmt), et la CI a un job sur arm64.
if [[ $(uname -m) == x86_64 ]]; then
	container archlinux:base-devel test-packages-archlinux.sh
	if docker run --rm --platform linux/arm64 arm64v8/debian:trixie-slim true 2>/dev/null; then
		container arm64v8/debian:trixie-slim test-packages-debian.sh --platform linux/arm64
	else
		echo "== arm64 : pas d'émulation sur cette machine, installation non essayée"
	fi
fi
echo "paquets : tous les cas passent"
