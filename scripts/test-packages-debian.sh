#!/usr/bin/env bash
# Dans un conteneur Debian jetable : voir scripts/test-packages.sh.
set -euo pipefail
. /scripts/test-packages-common.sh
export DEBIAN_FRONTEND=noninteractive

for pair in '0.1.0~rc.1 0.1.0~rc.2' '0.1.0~rc.2 0.1.0~rc.10' '0.1.0~rc.98 0.1.0' '0.1.0 0.1.1~rc.1' '0.9.0 0.10.0'; do
	read -r a b <<<"$pair"
	dpkg --compare-versions "$a" lt "$b" || fail "$a devrait précéder $b"
done

# Les images Debian laissent de côté la documentation des paquets.
rm -f /etc/dpkg/dpkg.cfg.d/docker
apt-get update -qq
apt-get install -qq -y systemd >/dev/null 2>&1

arch=$(dpkg --print-architecture)
apt-get install -y /dist/v0.1.0-rc.2/teskatl{,-relay}_0.1.0-rc.2_linux_"$arch".deb
check_installed v0.1.0-rc.2
make_state

apt-get install -y /dist/v0.1.0/teskatl{,-relay}_0.1.0_linux_"$arch".deb
[[ $(dpkg-query -W -f '${Version}' teskatl) == 0.1.0 ]] || fail "la finale ne remplace pas la préversion"
check_installed v0.1.0

apt-get purge -y teskatl teskatl-relay
check_removed
check_state
