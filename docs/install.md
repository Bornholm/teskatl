# Installation

## Arch Linux

[`teskatl-bin`](https://aur.archlinux.org/packages/teskatl-bin) on the AUR follows the final releases. With an AUR helper:

```sh
yay -S teskatl-bin
```

Or install the `teskatl` package from a [release](https://github.com/Bornholm/teskatl/releases). Both contain the same files, and one replaces the other.

```sh
sudo pacman -U teskatl_<version>_linux_amd64.pkg.tar.zst     # x86_64
sudo pacman -U teskatl_<version>_linux_arm64.pkg.tar.zst     # aarch64
```

Then [start the daemon](#after-installing-a-package).

## Debian and Ubuntu

```sh
sudo apt install ./teskatl_<version>_linux_amd64.deb     # amd64
sudo apt install ./teskatl_<version>_linux_arm64.deb     # arm64
```

There is no apt repository, so install each new version by hand.

## After installing a package

The package starts nothing. If you already run Teskatl from `~/.local/bin`, read [Switching to a package](#switching-to-a-package) first. Otherwise, as your own user:

```sh
systemctl --user daemon-reload
systemctl --user enable --now teskatl
pi install /usr/share/teskatl/pi                                   # Pi
claude plugin marketplace add /usr/share/teskatl/claude-code      # Claude Code
claude plugin install teskatl@teskatl
```

Both adapters come with the package. They recognize the packaged service like the one from `make install-service`.

After an upgrade, the daemon that is running keeps the old version until you restart it. Open sessions keep the old adapter too: run `/reload` in each Pi session and `/reload-plugins` in each Claude Code session, at the terminal or from the phone. The phone shows a banner on the sessions that still need it. The first start of a new version may convert the state file; see [upgrading an older file](configuration.md#upgrading-an-older-file).

```sh
systemctl --user daemon-reload
systemctl --user restart teskatl
teskatl status          # shows the new version
```

Before you remove the package, stop the daemon with `systemctl --user disable --now teskatl` and run `pi remove /usr/share/teskatl/pi` or `claude plugin uninstall teskatl@teskatl`. Removing or purging the package never deletes `~/.local/state/teskatl`, which holds your sessions, the machine's identity and the paired devices.

### Switching to a package

After `make install`, or an installation from an archive, your own files win over the package. systemd reads `~/.config/systemd/user/teskatl.service` before `/usr/lib/systemd/user/teskatl.service`, and that unit runs `~/.local/bin/teskatl`. Installing the package changes nothing until you remove both files:

```sh
systemctl --user disable teskatl
rm ~/.config/systemd/user/teskatl.service ~/.local/bin/teskatl
systemctl --user daemon-reload
systemctl --user enable teskatl
systemctl --user restart teskatl
hash -r                 # make the shell forget the old path
teskatl status
```

The daemon runs until the `restart`, so an open Pi session does not start another one in between. The state is in the same place for both, so paired phones stay paired. If you changed the unit, move your changes to `systemctl --user edit teskatl`.

Then replace the extension, or Pi loads it twice. `pi list` shows the path to remove.

```sh
pi remove /path/to/teskatl/adapters/pi
pi install /usr/share/teskatl/pi
```

If you installed with another `PREFIX`, run `make uninstall PREFIX=<that prefix>` from the checkout instead of the `rm` line. It removes the unit and the binary in that prefix. If you put a release archive's binary somewhere else, remove it there. `command -v teskatl` should then print `/usr/bin/teskatl`.

To go back, stop the daemon, remove the package, then run `make install install-service`.

## From a release archive

Each [GitHub release](https://github.com/Bornholm/teskatl/releases) publishes:

| File | Contents |
|---|---|
| `teskatl_<version>_linux_{amd64,arm64}.tar.gz` | daemon and CLI, systemd user unit |
| `teskatl_<version>_darwin_{amd64,arm64}.tar.gz` | daemon and CLI for macOS, built but untested |
| `teskatl-relay_<version>_linux_{amd64,arm64}.tar.gz` | relay, systemd system unit |
| `teskatl_<version>_linux_{amd64,arm64}.{deb,pkg.tar.zst}` | Debian and pacman packages of the daemon and both adapters |
| `teskatl-relay_<version>_linux_{amd64,arm64}.{deb,pkg.tar.zst}` | Debian and pacman packages of the relay |
| `teskatl-pi_<version>.tar.gz` | Pi extension, as source |
| `teskatl-claude-code_<version>.tar.gz` | Claude Code plugin, as source |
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

For the Pi extension, see [pi-adapter.md](pi-adapter.md). For the Claude Code plugin, see [claude-code-adapter.md](claude-code-adapter.md). For the app, see [android.md](android.md).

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

This is for an installation from an archive or from source. For a package, see [above](#after-installing-a-package).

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

4. Run `/reload` in each open Pi session, or restart Pi. In Claude Code, run `/reload-plugins`. An open session keeps the extension it loaded, and reconnects to the new daemon by itself.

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
