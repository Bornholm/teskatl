#!/usr/bin/env bash
# Dans un conteneur Arch jetable : voir scripts/test-packages.sh.
set -euo pipefail
. /scripts/test-packages-common.sh

for pair in '0.1.0rc.1-1 0.1.0rc.2-1' '0.1.0rc.2-1 0.1.0rc.10-1' '0.1.0rc.98-1 0.1.0-1' '0.1.0-1 0.1.1rc.1-1' '0.9.0-1 0.10.0-1'; do
	read -r a b <<<"$pair"
	[[ $(vercmp "$a" "$b") == -1 ]] || fail "$a devrait précéder $b"
done

# L'image laisse de côté la documentation des paquets.
sed -i '/^NoExtract/d' /etc/pacman.conf
pacman -Syu --noconfirm --needed namcap >/dev/null 2>&1

# pacman_u <options> <paquets> : installe ou met à jour, sans confirmation.
pacman_u() {
	pacman -U --noconfirm "$@"
}

pacman_u /dist/v0.1.0-rc.2/teskatl{,-relay}_0.1.0-rc.2_linux_amd64.pkg.tar.zst
check_installed v0.1.0-rc.2
make_state
pacman_u /dist/v0.1.0/teskatl{,-relay}_0.1.0_linux_amd64.pkg.tar.zst
[[ $(pacman -Q teskatl) == "teskatl 0.1.0-1" ]] || fail "la finale ne remplace pas la préversion"
check_installed v0.1.0
pacman -Qkk teskatl teskatl-relay

echo "== AUR"
useradd -m build
for tag in v0.1.0-rc.2 v0.1.0; do
	for carch in x86_64 aarch64; do
		work=/home/build/$tag-$carch
		cp -R "/dist/$tag/aur" "$work"
		# makepkg prend une archive déjà là au lieu de la télécharger.
		cp /dist/"$tag"/*.tar.gz "$work/"
		sed "s/^CARCH=.*/CARCH=\"$carch\"/" /etc/makepkg.conf >"$work/makepkg.conf"
		chown -R build: "$work"
		(cd "$work" && su build -c 'makepkg --config makepkg.conf --printsrcinfo' | diff -u .SRCINFO -) || fail ".SRCINFO différent de makepkg"
		(cd "$work" && su build -c 'makepkg --config makepkg.conf --nodeps') || fail "makepkg $tag $carch"
	done
done

work=/home/build/v0.1.0-x86_64
namcap "$work/PKGBUILD" "$work"/teskatl-bin-0.1.0-1-x86_64.pkg.tar.zst /dist/v0.1.0/teskatl{,-relay}_0.1.0_linux_amd64.pkg.tar.zst | tee /tmp/namcap
# « owned by 0:0 » : nfpm écrit l'uid 0 sans le nom root ; pacman pose bien des
# fichiers de root.
if grep ' E: ' /tmp/namcap | grep -v 'is owned by 0:0$'; then
	fail "namcap signale une erreur"
fi

# Mêmes fichiers et mêmes droits que le paquet pacman, licence mise à part.
for carch in x86_64:amd64 aarch64:arm64; do
	mkdir -p /tmp/aur /tmp/release
	bsdtar -xf /home/build/v0.1.0-"${carch%:*}"/teskatl-bin-0.1.0-1-"${carch%:*}".pkg.tar.zst -C /tmp/aur
	bsdtar -xf /dist/v0.1.0/teskatl_0.1.0_linux_"${carch#*:}".pkg.tar.zst -C /tmp/release
	mv /tmp/aur/usr/share/licenses/teskatl-bin /tmp/aur/usr/share/licenses/teskatl
	diff -r /tmp/aur/usr /tmp/release/usr || fail "teskatl-bin et teskatl diffèrent ($carch)"
	diff <(cd /tmp/aur && find usr -printf '%m %p\n' | sort) <(cd /tmp/release && find usr -printf '%m %p\n' | sort) ||
		fail "droits différents ($carch)"
	rm -rf /tmp/aur /tmp/release
done

# Paquets arm64 : mêmes fichiers, mêmes droits et même contenu que ceux
# d'amd64, binaire à part, qui est bien pour aarch64.
for name in teskatl teskatl-relay; do
	for goarch in amd64 arm64; do
		mkdir -p "/tmp/$goarch"
		bsdtar -xf "/dist/v0.1.0/${name}_0.1.0_linux_$goarch.pkg.tar.zst" -C "/tmp/$goarch"
		(cd "/tmp/$goarch" && find usr -printf '%m %p\n' | sort) >"/tmp/$goarch.list"
	done
	diff /tmp/amd64.list /tmp/arm64.list || fail "$name : fichiers différents sur arm64"
	grep -qx 'arch = aarch64' /tmp/arm64/.PKGINFO || fail "$name : architecture du paquet arm64"
	LC_ALL=C readelf -h "/tmp/arm64/usr/bin/$name" | grep 'Machine:.*AArch64' >/dev/null || fail "$name : binaire arm64"
	rm "/tmp/amd64/usr/bin/$name" "/tmp/arm64/usr/bin/$name"
	diff -r /tmp/amd64/usr /tmp/arm64/usr || fail "$name : contenu différent sur arm64"
	rm -rf /tmp/amd64 /tmp/arm64
done

# teskatl-bin prend la place du paquet de la release (--ask 4 : accepter le
# conflit), puis s'enlève.
pacman -U --noconfirm --ask 4 "$work"/teskatl-bin-0.1.0-1-x86_64.pkg.tar.zst
[[ $(pacman -Qq | grep '^teskatl') == $'teskatl-bin\nteskatl-relay' ]] || fail "teskatl-bin ne remplace pas teskatl"
check_installed v0.1.0

pacman -Rns --noconfirm teskatl-bin teskatl-relay
check_removed
check_state
