#!/usr/bin/env bash
# Tests de scripts/aur-push.sh contre un dépôt git local à la place de l'AUR :
# premier push, relance, refus, et clé d'hôte épinglée conforme à l'empreinte
# citée. Rien ne sort de la machine.
set -euo pipefail

cd "$(dirname "$0")/.."
push=scripts/aur-push.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail() {
	echo "ÉCHEC : $*" >&2
	exit 1
}

# Clé d'hôte : l'empreinte de la clé épinglée est celle du commentaire.
sed -n "s/^host_key='\(.*\)'$/\1/p" "$push" >"$tmp/known_hosts"
pinned=$(ssh-keygen -lf "$tmp/known_hosts" | awk '{ print $2 }')
quoted=$(sed -n 's/^# (\(SHA256:[^)]*\)).*/\1/p' "$push")
[[ $pinned == SHA256:* && $pinned == "$quoted" ]] || fail "clé d'hôte $pinned, empreinte citée $quoted"

# package <version> : paquet généré pour cette version, avec de fausses sommes.
package() {
	local v=$1 f
	for f in "teskatl-pi_$v" "teskatl-claude-code_$v" "teskatl_${v}_linux_amd64" "teskatl_${v}_linux_arm64"; do
		printf '%064d  %s.tar.gz\n' 0 "$f"
	done >"$tmp/sums"
	sh scripts/aur.sh "v$v" "$tmp/sums" "$tmp/$v" >/dev/null
}
for v in 0.1.0 0.2.0 0.3.0-rc.1; do
	package "$v"
done

git init --quiet --bare --initial-branch=master "$tmp/aur.git"
export AUR_URL=$tmp/aur.git AUR_KEY=factice
count() {
	git --git-dir="$tmp/aur.git" rev-list --count master
}

# refuse <message attendu> <répertoire>
refuse() {
	local out before
	before=$(count)
	if out=$(bash "$push" "$2" 2>&1); then
		fail "push accepté à tort : $2"
	fi
	[[ $out == *"$1"* ]] || fail "message inattendu : $out"
	[[ $(count) == "$before" ]] || fail "commit poussé malgré le refus"
}

bash "$push" "$tmp/0.1.0" >/dev/null
bash "$push" "$tmp/0.2.0" >/dev/null
[[ $(count) == 2 ]] || fail "deux commits attendus"
bash "$push" "$tmp/0.2.0" | grep "déjà à jour" >/dev/null || fail "la relance n'est pas sans effet"
[[ $(count) == 2 ]] || fail "la relance a poussé un commit"

refuse "plus récent" "$tmp/0.1.0"
refuse "version finale attendue" "$tmp/0.3.0-rc.1"
AUR_KEY='' refuse "AUR_KEY absent" "$tmp/0.2.0"

# .SRCINFO distant modifié à la main : pkgver illisible.
git clone --quiet "$tmp/aur.git" "$tmp/edit"
sed -i 's/^\tpkgver/  pkgver/' "$tmp/edit/.SRCINFO"
git -C "$tmp/edit" -c user.name=essai -c user.email=essai@example.org -c commit.gpgsign=false commit --quiet -am essai
git -C "$tmp/edit" push --quiet origin HEAD:master
refuse "pkgver illisible" "$tmp/0.2.0"

echo "aur-push : tous les cas passent"
