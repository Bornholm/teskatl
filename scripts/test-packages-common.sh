# Vérifications communes aux conteneurs de scripts/test-packages.sh, à inclure.
# shellcheck shell=bash

fail() {
	echo "ÉCHEC : $*" >&2
	exit 1
}

# État d'un utilisateur et d'un relais, qu'aucun paquet ne doit toucher.
make_state() {
	mkdir -p /root/.local/state/teskatl /var/lib/private/teskatl-relay
	echo identité >/root/.local/state/teskatl/identity.key
	echo identité >/var/lib/private/teskatl-relay/identity.key
}

check_state() {
	[[ -f /root/.local/state/teskatl/identity.key ]] || fail "état du démon supprimé"
	[[ -f /var/lib/private/teskatl-relay/identity.key ]] || fail "identité du relais supprimée"
}

# check_installed <tag> : binaires, unités et extension en place, rien d'activé.
check_installed() {
	[[ $(teskatl version) == "$1" ]] || fail "teskatl version : $(teskatl version), attendu $1"
	[[ $(teskatl-relay --version) == "$1" ]] || fail "teskatl-relay --version"
	grep -q '^ExecStart=/usr/bin/teskatl daemon ' /usr/lib/systemd/user/teskatl.service || fail "ExecStart du démon"
	grep -q '^ExecStart=/usr/bin/teskatl-relay ' /usr/lib/systemd/system/teskatl-relay.service || fail "ExecStart du relais"
	systemd-analyze verify --man=no /usr/lib/systemd/system/teskatl-relay.service
	XDG_RUNTIME_DIR=/tmp systemd-analyze --user verify --man=no /usr/lib/systemd/user/teskatl.service
	[[ -f /usr/share/teskatl/pi/index.ts && -f /usr/share/teskatl/pi/package.json ]] || fail "extension Pi absente"
	[[ -f /usr/share/doc/teskatl/docs/install.md ]] || fail "documentation absente"
	if find /etc/systemd -name 'teskatl*' | grep .; then
		fail "un service a été activé"
	fi
}

check_removed() {
	local f
	for f in /usr/bin/teskatl /usr/bin/teskatl-relay /usr/share/teskatl /usr/lib/systemd/user/teskatl.service \
		/usr/lib/systemd/system/teskatl-relay.service; do
		[[ ! -e $f ]] || fail "$f reste après la désinstallation"
	done
}
