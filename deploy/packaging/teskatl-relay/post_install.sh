if [ -d /run/systemd/system ]; then
	systemctl daemon-reload || true
fi
cat <<'MSG'
teskatl-relay is installed and nothing was started. To start it:
  systemctl enable --now teskatl-relay
It listens on 4002/udp and 4002/tcp, and serves an information page on 4003/tcp.
MSG
