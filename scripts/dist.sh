#!/bin/sh
# Archives de release dans dist/ (ou $DIST_DIR) : teskatl et teskatl-relay
# pour chaque plateforme publiée, l'extension Pi et le mod Claude Code en
# sources.
#
# Usage : scripts/dist.sh <version>, par exemple v1.2.3 ou v1.2.3-rc.1
# (format vérifié par scripts/release-version.sh). La version est
# écrite dans les binaires telle quelle (teskatl version) et, sans le « v »,
# dans le nom des archives.
#
# Binaires statiques (CGO_ENABLED=0). Archives reproductibles : ordre des
# fichiers, propriétaire et date fixes (date du dernier commit, ou
# $SOURCE_DATE_EPOCH).
set -eu

tag=${1:?usage : scripts/dist.sh <version>}
# Même règle que le tag d'une release, vérifiée avant toute construction.
bash "$(dirname "$0")/release-version.sh" "$tag" >/dev/null
version=${tag#v}
out=${DIST_DIR:-dist}
epoch=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}

# teskatl : Linux, et macOS où il compile (fichiers _other) mais n'est pas
# testé. Windows ne compile pas (internal/privdir). Le relais est un service
# de serveur Linux.
TESKATL_PLATFORMS="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64"
RELAY_PLATFORMS="linux/amd64 linux/arm64"

export CGO_ENABLED=0
mkdir -p "$out"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Les options qui rendent l'archive reproductible (--sort, --mtime) sont
# propres à GNU tar.
if ! tar --version 2>/dev/null | grep -q 'GNU tar'; then
	echo "scripts/dist.sh : GNU tar requis (sous macOS : brew install gnu-tar, puis gtar dans le PATH sous le nom tar)" >&2
	exit 1
fi

# pack <répertoire> : $work/<répertoire> vers $out/<répertoire>.tar.gz. Pas
# de tube : sans pipefail, un échec de tar passerait inaperçu.
pack() {
	tar --sort=name --mtime="@$epoch" --owner=0 --group=0 --numeric-owner \
		-C "$work" -cf "$work/$1.tar" "$1"
	gzip -9n "$work/$1.tar"
	mv "$work/$1.tar.gz" "$out/$1.tar.gz"
	echo "$out/$1.tar.gz"
}

# Documentation d'usage jointe aux binaires, reprise par les paquets.
DOCS="claude-code-adapter cli configuration install pi-adapter relay troubleshooting"

# binary <commande> <unité systemd> <os/arch>
binary() {
	goos=${3%/*}
	goarch=${3#*/}
	name=$1_${version}_${goos}_${goarch}
	mkdir -p "$work/$name"
	GOOS=$goos GOARCH=$goarch go build -trimpath -ldflags "-s -w -X main.version=$tag" \
		-o "$work/$name/$1" "./cmd/$1"
	cp README.md LICENSE "$work/$name/"
	mkdir "$work/$name/docs"
	for d in $DOCS; do
		cp "docs/$d.md" "$work/$name/docs/"
	done
	if [ "$goos" = linux ]; then
		cp "deploy/systemd/$2" "$work/$name/"
	fi
	pack "$name"
}

for p in $TESKATL_PLATFORMS; do
	binary teskatl teskatl.service "$p"
done
for p in $RELAY_PLATFORMS; do
	binary teskatl-relay teskatl-relay.service "$p"
done

# Extension Pi : sources seules, sans node_modules ni tests. Pi fournit
# lui-même les modules qu'elle importe (typebox, pi-coding-agent) ; elle
# s'installe par `pi install <répertoire extrait>`. Sa version est celle de la
# release : le démon y reconnaît une session à recharger.
pi=teskatl-pi_$version
mkdir -p "$work/$pi"
cp -R adapters/pi/index.ts adapters/pi/src adapters/pi/package.json \
	adapters/pi/package-lock.json adapters/pi/tsconfig.json LICENSE "$work/$pi/"
sed "s/\"version\": \"[^\"]*\"/\"version\": \"$version\"/" adapters/pi/package.json >"$work/$pi/package.json"
pack "$pi"

# Mod Claude Code : un plugin et son propre marketplace, dans le même
# répertoire. Sa version est celle de la release : Claude Code s'y fie pour
# les mises à jour.
cc=teskatl-claude-code_$version
mkdir -p "$work/$cc"
cp -R adapters/claude-code/.claude-plugin adapters/claude-code/hooks adapters/claude-code/README.md LICENSE "$work/$cc/"
rm -rf "$work/$cc/.claude-plugin/types"
sed "s/\"version\": \"[^\"]*\"/\"version\": \"$version\"/" adapters/claude-code/.claude-plugin/plugin.json >"$work/$cc/.claude-plugin/plugin.json"
pack "$cc"
