if [ -d /run/systemd/system ]; then
	systemctl disable --now teskatl-relay.service || true
fi
cat <<'MSG'
teskatl-relay: the relay's identity stays in /var/lib/private/teskatl-relay.
MSG
