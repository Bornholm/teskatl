# Installation

## From a release

Each [GitHub release](https://github.com/Bornholm/teskatl/releases) publishes:

| File | Contents |
|---|---|
| `teskatl_<version>_linux_{amd64,arm64}.tar.gz` | daemon and CLI, systemd user unit |
| `teskatl_<version>_darwin_{amd64,arm64}.tar.gz` | daemon and CLI for macOS, built but untested |
| `teskatl-relay_<version>_linux_{amd64,arm64}.tar.gz` | relay, systemd system unit |
| `teskatl-pi_<version>.tar.gz` | Pi extension, as source |
| `teskatl_<version>_android.apk` | signed Android app (arm64-v8a and x86_64) |
| `SHA256SUMS` | SHA-256 sums of all the files above |

Binaries are static. On Linux:

```sh
sha256sum --check --ignore-missing SHA256SUMS
tar xzf teskatl_<version>_linux_amd64.tar.gz
install -Dm755 teskatl_<version>_linux_amd64/teskatl ~/.local/bin/teskatl
install -Dm644 teskatl_<version>_linux_amd64/teskatl.service ~/.config/systemd/user/teskatl.service
```

The unit runs `~/.local/bin/teskatl`. If you put the binary elsewhere, edit `ExecStart` in the unit.

For the Pi extension, see [pi-adapter.md](pi-adapter.md). For the app, see [android.md](android.md).

## From source

You need Go 1.27 or newer.

```sh
make install            # build/bin/teskatl, copied to ~/.local/bin
make install-service    # systemd user unit in ~/.config/systemd/user
```

`PREFIX` changes where the binary goes (`make install PREFIX=/opt/teskatl`). Pass the same `PREFIX` to `make install-service` and it writes that path into the unit. `make uninstall` removes both. `DESTDIR` prefixes every path, for packaging.

`~/.local/bin` must be in your `PATH`, because the Pi extension starts `teskatl` by name.

## Running the daemon

With systemd:

```sh
systemctl --user daemon-reload
systemctl --user enable --now teskatl
loginctl enable-linger "$USER"     # optional: keep it running with no open session
journalctl --user -u teskatl       # daemon log
```

Without systemd, `teskatl daemon` runs the daemon in the foreground. You can also skip this step entirely: the Pi extension starts a detached daemon when none answers.

Only one daemon can hold a given socket and state file. A second one exits with code 4. If the extension started a daemon before the service, the service stops with code 4 and systemd does not restart it. `teskatl status` gives the running daemon's pid; stop it, then `systemctl --user restart teskatl`. Setting `TESKATL_SPAWN=systemd` for Pi avoids this (see [pi-adapter.md](pi-adapter.md)).

## Default paths

| What | Path | Override |
|---|---|---|
| Daemon socket | `$XDG_RUNTIME_DIR/teskatl/daemon.sock` | `--socket`, `TESKATL_SOCKET` |
| State file (sessions, logs, paired devices) | `$XDG_STATE_HOME/teskatl/state.db`, else `~/.local/state/teskatl/state.db` | `--state`, `TESKATL_STATE` |
| Configuration | `config.json` next to the state file | `--config` |
| Machine identity | `identity.key` next to the state file | |
| Exchanged files | `files/` next to the state file | `teskatl daemon --files-dir` |
| Terminal client state | `client/` next to the state file | `--client-state`, `TESKATL_CLIENT_STATE` |

`TESKATL_STATE` names the state file, not a directory. The other files live in the directory that contains it. `TESKATL_SOCKET` and `TESKATL_STATE` apply to every `teskatl` command and to the daemon the Pi extension starts, which inherits Pi's environment.

The systemd unit passes `--state %S/teskatl/state.db`, which for a user service is `~/.local/state/teskatl/state.db`, the same file as the default.
