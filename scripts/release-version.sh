#!/usr/bin/env bash
# Version d'une release, tirée de son tag : vMAJEUR.MINEUR.CORRECTIF, ou
# vMAJEUR.MINEUR.CORRECTIF-rc.N pour une préversion.
#
# Écrit, au format de $GITHUB_OUTPUT :
#   tag=v1.2.3-rc.4    le tag, inchangé
#   name=1.2.3-rc.4    versionName Android et nom des archives
#   code=1020304       versionCode Android
#   prerelease=true    préversion ou non
#   deb=1.2.3~rc.4     version Debian : « ~ » se classe avant la finale
#   pacman=1.2.3rc.4   pkgver Arch : sans tiret, et avant la finale (vercmp)
#
# versionCode = MAJEUR × 1 000 000 + MINEUR × 10 000 + CORRECTIF × 100 + R,
# avec R = N pour -rc.N (1 à 98) et R = 99 pour la version finale : chaque
# préversion passe avant sa version finale, qui passe avant la version
# suivante. MINEUR et CORRECTIF restent sous 100, MAJEUR sous 2100 (Android
# plafonne versionCode à 2 100 000 000).
set -euo pipefail

tag=${1:-}
re='^v(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]?)\.(0|[1-9][0-9]?)(-rc\.([1-9][0-9]?))?$'
if ! [[ $tag =~ $re ]]; then
	echo "tag invalide : attendu vMAJEUR.MINEUR.CORRECTIF ou vMAJEUR.MINEUR.CORRECTIF-rc.N" >&2
	exit 1
fi
major=${BASH_REMATCH[1]}
minor=${BASH_REMATCH[2]}
patch=${BASH_REMATCH[3]}
rc=${BASH_REMATCH[5]}

if ((major >= 2100)); then
	echo "tag invalide : MAJEUR doit rester sous 2100" >&2
	exit 1
fi
if [[ -n $rc ]] && ((rc > 98)); then
	echo "tag invalide : N de -rc.N va de 1 à 98" >&2
	exit 1
fi

echo "tag=$tag"
echo "name=${tag#v}"
echo "code=$((major * 1000000 + minor * 10000 + patch * 100 + ${rc:-99}))"
if [[ -n $rc ]]; then
	echo "prerelease=true"
else
	echo "prerelease=false"
fi
echo "deb=$major.$minor.$patch${rc:+~rc.$rc}"
echo "pacman=$major.$minor.$patch${rc:+rc.$rc}"
