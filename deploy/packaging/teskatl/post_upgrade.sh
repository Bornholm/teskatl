cat <<'MSG'
teskatl: running daemons keep the old version until each user runs:
  systemctl --user daemon-reload
  systemctl --user restart teskatl
Then run /reload in the open Pi sessions, and /reload-plugins in the open Claude Code sessions.
MSG
