#!/usr/bin/env bash
# Pousse le paquet généré par scripts/aur.sh vers l'AUR. Relançable : ne fait
# rien si l'AUR a déjà ce contenu, et refuse de revenir à une version plus
# ancienne ou de publier une préversion.
#
# Usage : AUR_KEY=<clé privée SSH, sans phrase de passe> scripts/aur-push.sh <répertoire>
#
# La clé n'est écrite que dans un fichier temporaire : ni argument de
# commande, ni journal. La clé d'hôte est épinglée ; son empreinte est celle
# que publie https://aur.archlinux.org
# (SHA256:RFzBCUItH9LZS0cKB5UE6ceAYhBD5C8GeOBip8Z11+4).
#
# $AUR_URL remplace le dépôt, pour les essais.
set +x -euo pipefail

src=$(cd "${1:?usage : scripts/aur-push.sh <répertoire>}" && pwd)
url=${AUR_URL:-ssh://aur@aur.archlinux.org/teskatl-bin.git}
host_key='aur.archlinux.org ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEuBKrPzbawxA/k2g6NcyV5jmqwJ2s+zpgZGZ7tpLIcN'

fail() {
	echo "${GITHUB_ACTIONS:+::error::}$*" >&2
	exit 1
}

pkgver() {
	sed -n 's/^\tpkgver = //p' "$1/.SRCINFO"
}

[[ -n ${AUR_KEY:-} ]] ||
	fail "secret AUR_KEY absent : teskatl-bin n'est pas poussé vers l'AUR. La release n'est pas touchée ; poser le secret puis relancer ce job, ou pousser à la main l'artefact « aur »."
version=$(pkgver "$src")
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "version finale attendue pour l'AUR, pas « $version »"

umask 077
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '%s\n' "$AUR_KEY" >"$tmp/key"
unset AUR_KEY
printf '%s\n' "$host_key" >"$tmp/known_hosts"
export GIT_SSH_COMMAND="ssh -F /dev/null -i '$tmp/key' -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile='$tmp/known_hosts' -o GlobalKnownHostsFile=/dev/null -o ConnectTimeout=30"

# Un dépôt AUR qui n'existe pas encore se clone vide ; le premier push le crée.
git -c init.defaultBranch=master clone --quiet "$url" "$tmp/repo" || fail "clone de $url impossible"
cd "$tmp/repo"
if [[ -f .SRCINFO ]]; then
	current=$(pkgver .)
	[[ $current =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] ||
		fail "pkgver illisible dans le .SRCINFO de l'AUR (« $current ») : impossible de comparer les versions, vérifier le dépôt $url"
	if [[ $(printf '%s\n' "$current" "$version" | sort -V | tail -n 1) != "$version" ]]; then
		fail "l'AUR a déjà $current, plus récent que $version"
	fi
fi

install -m644 "$src/PKGBUILD" "$src/.SRCINFO" "$src/teskatl-bin.install" .
git add PKGBUILD .SRCINFO teskatl-bin.install
if git diff --cached --quiet; then
	echo "teskatl-bin $version est déjà à jour sur l'AUR"
	exit 0
fi
export GIT_AUTHOR_NAME="William Petit" GIT_AUTHOR_EMAIL=will.arcanadelirium@gmail.com
export GIT_COMMITTER_NAME=$GIT_AUTHOR_NAME GIT_COMMITTER_EMAIL=$GIT_AUTHOR_EMAIL
git -c commit.gpgsign=false commit --quiet -m "Update to v$version"
# L'AUR n'accepte que la branche master.
git push --quiet origin HEAD:refs/heads/master || fail "push vers $url refusé"
echo "teskatl-bin $version poussé vers l'AUR"
