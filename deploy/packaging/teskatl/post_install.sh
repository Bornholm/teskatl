cat <<'MSG'
teskatl is installed and nothing was started. As your own user, not root:
  systemctl --user daemon-reload
  systemctl --user enable --now teskatl
Then add Teskatl to the agents you use:
  pi install /usr/share/teskatl/pi
  claude plugin marketplace add /usr/share/teskatl/claude-code
  claude plugin install teskatl@teskatl
An earlier "make install" or release archive takes precedence over this package.
To switch, see /usr/share/doc/teskatl/docs/install.md, "Switching to a package".
MSG
