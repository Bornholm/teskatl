if [ -d /run/systemd/system ]; then
	systemctl daemon-reload || true
fi
cat <<'MSG'
teskatl-relay: a running relay keeps the old version until you restart it.
Restarting cuts the connections it relays:
  systemctl restart teskatl-relay
MSG
