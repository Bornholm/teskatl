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

Without systemd, `teskatl daemon` runs the daemon in the foreground. The Pi extension also starts a detached daemon when none answers, so this step is optional.

Only one daemon can hold a given socket and state file. A second one exits with code 4, and systemd does not restart it. The Pi extension leaves the daemon to the service once the service is enabled, so enable it before you open Pi. If the extension started a daemon first, `teskatl status` gives its pid; stop it, then `systemctl --user restart teskatl`.

## Updating

1. Replace the binary. Use `install`, as above, or `make install`: it writes a new file, so the running daemon is not disturbed.

   ```sh
   sha256sum --check --ignore-missing SHA256SUMS
   tar xzf teskatl_<version>_linux_amd64.tar.gz
   install -Dm755 teskatl_<version>_linux_amd64/teskatl ~/.local/bin/teskatl
   ```

2. Restart the service. If the release changed the unit file, copy it and run `systemctl --user daemon-reload` first.

   ```sh
   systemctl --user restart teskatl
   teskatl status          # shows the new version
   ```

3. Update the Pi extension. Extract the new `teskatl-pi_<version>.tar.gz`, remove the old directory from Pi and add the new one. If you installed it from a checkout, update the checkout.

   ```sh
   pi remove ./teskatl-pi_<old version>
   pi install ./teskatl-pi_<version>
   ```

4. Run `/reload` in each open Pi session, or restart Pi. An open session keeps the extension it loaded, and reconnects to the new daemon by itself.

Prefer `restart` to `stop` then `start`. Sessions opened with an extension older than this change start their own daemon as soon as the service stops, and the service then fails with code 4. If that happens, stop the daemon that `teskatl status` shows and restart the service.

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
