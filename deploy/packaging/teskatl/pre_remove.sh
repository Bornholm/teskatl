cat <<'MSG'
teskatl: a daemon that is running goes on until its user stops it:
  systemctl --user disable --now teskatl
Sessions, identity and paired devices stay in ~/.local/state/teskatl.
MSG
