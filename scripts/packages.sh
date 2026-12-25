#!/bin/sh
# Paquets Debian et pacman de teskatl et de teskatl-relay, amd64 et arm64,
# à partir des archives de scripts/dist.sh, dans le même répertoire (dist/ ou
# $DIST_DIR) : les binaires sont ceux des archives.
#
# Usage : scripts/packages.sh <version>, la même que pour scripts/dist.sh.
#
# Les fichiers gardent le tag dans leur nom : GitHub remplace le « ~ » des
# versions Debian dans le nom des fichiers d'une release. Dates fixes, comme
# les archives : date du dernier commit, ou $SOURCE_DATE_EPOCH.
#
# deploy/packaging/<paquet>/ donne le corps des scripts d'installation, un
# fichier par étape, sans exit ni return : nfpm en fait des fonctions pour
# pacman, deb_scripts des branches pour Debian, et scripts/aur.sh le fichier
# .install de l'AUR.
set -eu

tag=${1:?usage : scripts/packages.sh <version>}
root=$(cd "$(dirname "$0")/.." && pwd)
versions=$(bash "$root/scripts/release-version.sh" "$tag")
version=${tag#v}
deb_version=$(echo "$versions" | sed -n 's/^deb=//p')
pacman_version=$(echo "$versions" | sed -n 's/^pacman=//p')
out=${DIST_DIR:-dist}
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git -C "$root" log -1 --format=%ct)}
export SOURCE_DATE_EPOCH
nfpm=$(sh "$root/scripts/nfpm.sh")

umask 022
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# unit <unité> <binaire> : l'unité, sans l'en-tête qui décrit make install,
# avec le binaire du paquet.
unit() {
	sed -n '/^\[Unit\]/,$p' "$1" | sed "s|^ExecStart=[^ ]*|ExecStart=/usr/bin/$2|"
}

# body <paquet> <étape> : corps d'une étape des scripts d'installation.
body() {
	cat "$root/deploy/packaging/$1/$2.sh"
}

# deb_scripts <paquet> <répertoire> : scripts Debian, qui choisissent l'étape
# d'après leurs arguments.
deb_scripts() {
	{
		cat <<'SH'
#!/bin/sh
set -e
[ "$1" = configure ] || exit 0
if [ -z "$2" ]; then
SH
		body "$1" post_install
		echo 'else'
		body "$1" post_upgrade
		echo 'fi'
	} >"$2/postinst"
	{
		cat <<'SH'
#!/bin/sh
set -e
[ "$1" = remove ] || exit 0
SH
		body "$1" pre_remove
	} >"$2/prerm"
}

# package <paquet> <arch Go> <format> <description>
package() {
	dir=$work/$1-$2-$3
	src=$dir/${1}_${version}_linux_$2
	tree=$dir/root
	mkdir -p "$dir"
	tar -xzf "$out/${1}_${version}_linux_$2.tar.gz" -C "$dir"

	install -Dm755 "$src/$1" "$tree/usr/bin/$1"
	install -Dm644 "$src/README.md" "$tree/usr/share/doc/$1/README.md"
	install -Dm644 -t "$tree/usr/share/doc/$1/docs" "$src"/docs/*.md
	unit "$src/$1.service" "$1" >"$dir/unit"
	if [ "$1" = teskatl ]; then
		install -Dm644 "$dir/unit" "$tree/usr/lib/systemd/user/$1.service"
		mkdir -p "$tree/usr/share/teskatl/pi"
		tar -xzf "$out/teskatl-pi_$version.tar.gz" -C "$tree/usr/share/teskatl/pi" \
			--strip-components=1 --no-same-permissions
		mkdir -p "$tree/usr/share/teskatl/claude-code"
		tar -xzf "$out/teskatl-claude-code_$version.tar.gz" -C "$tree/usr/share/teskatl/claude-code" \
			--strip-components=1 --no-same-permissions
		rm "$tree/usr/share/teskatl/pi/LICENSE" "$tree/usr/share/teskatl/claude-code/LICENSE"
	else
		install -Dm644 "$dir/unit" "$tree/usr/lib/systemd/system/$1.service"
	fi

	if [ "$3" = deb ]; then
		install -Dm644 "$src/LICENSE" "$tree/usr/share/doc/$1/copyright"
		deb_scripts "$1" "$dir"
		pkgver=$deb_version
		ext=deb
		scripts="scripts:
  postinstall: $dir/postinst
  preremove: $dir/prerm"
	else
		install -Dm644 "$src/LICENSE" "$tree/usr/share/licenses/$1/LICENSE"
		pkgver=$pacman_version
		ext=pkg.tar.zst
		scripts="scripts:
  postinstall: $root/deploy/packaging/$1/post_install.sh
  preremove: $root/deploy/packaging/$1/pre_remove.sh
archlinux:
  packager: $MAINTAINER
  scripts:
    postupgrade: $root/deploy/packaging/$1/post_upgrade.sh"
		release="release: 1"
	fi

	find "$tree" -exec touch -d "@$SOURCE_DATE_EPOCH" {} +
	cat >"$dir/nfpm.yaml" <<YAML
name: $1
arch: $2
platform: linux
version: "$pkgver"
version_schema: none
${release:-}
section: net
priority: optional
maintainer: $MAINTAINER
description: $4
homepage: https://github.com/Bornholm/teskatl
license: AGPL-3.0-or-later
contents:
  - src: $tree
    dst: /
    type: tree
$scripts
YAML
	release=
	target=$out/${1}_${version}_linux_$2.$ext
	"$nfpm" package --config "$dir/nfpm.yaml" --packager "$3" --target "$target" >/dev/null
	echo "$target"
}

# Identité publique, celle des paquets AUR de l'auteur (voir scripts/aur.sh).
MAINTAINER="William Petit <will.arcanadelirium@gmail.com>"

for arch in amd64 arm64; do
	for format in deb archlinux; do
		package teskatl "$arch" "$format" "Follow and drive a terminal coding agent from an Android phone"
		package teskatl-relay "$arch" "$format" "Relay and rendezvous server for Teskatl"
	done
done
