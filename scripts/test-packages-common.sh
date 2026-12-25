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
	[[ -f /usr/share/teskatl/claude-code/.claude-plugin/marketplace.json && -f /usr/share/teskatl/claude-code/hooks/register.ts ]] || fail "mod Claude Code absent"
	[[ -f /usr/share/doc/teskatl/docs/install.md ]] || fail "documentation absente"
	# Activation pour le système, pour tous les utilisateurs ou pour un seul :
	# un lien dans un répertoire .wants, ou une unité hors de celles du paquet.
	if find /etc /root /home \( -path '/etc/systemd/*' -o -path '*/.config/systemd/*' \) -name 'teskatl*' | grep . ||
		find /usr/lib/systemd -path '*.wants/teskatl*' | grep .; then
		fail "un service a été activé"
	fi
	[[ $(systemctl --global is-enabled teskatl.service) == disabled ]] || fail "le démon est activé pour les utilisateurs"
	[[ $(systemctl is-enabled teskatl-relay.service) == disabled ]] || fail "le relais est activé"
}

check_removed() {
	local f
	for f in /usr/bin/teskatl /usr/bin/teskatl-relay /usr/share/teskatl /usr/lib/systemd/user/teskatl.service \
		/usr/lib/systemd/system/teskatl-relay.service; do
		[[ ! -e $f ]] || fail "$f reste après la désinstallation"
	done
}
