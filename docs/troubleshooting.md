# Troubleshooting

Start with `teskatl doctor`. It checks the configuration, the daemon, listening, each relay and each rendezvous server, then the devices, and prints a fix for each problem it finds.

## The daemon does not answer

`teskatl` commands exit with code 3 and print `Le démon est-il démarré ? (teskatl daemon)`.

- With systemd, look at `systemctl --user status teskatl` and `journalctl --user -u teskatl`.
- Without systemd, run `teskatl daemon` in a terminal to read its log.

## The service stopped with code 4

Another daemon already holds the socket or the state file. The Pi extension started it, either before you enabled the service or because the Pi session still runs an older version of the extension. `teskatl status` prints its pid. Stop it, run `systemctl --user restart teskatl`, then `/reload` in the open Pi sessions.

## Pi does not see the daemon

Check that Pi and the daemon use the same `TESKATL_SOCKET`, and read the extension log (set `TESKATL_PI_LOG` to a file). `TESKATL_DISABLE=1` in Pi's environment turns the extension off.

## Claude Code does not see the daemon

The plugin shows the reason under Claude Code's prompt. `commande teskatl introuvable` means that `teskatl` is not in the `PATH` Claude Code runs with; set `TESKATL_BIN` to its full path. If it says that the command is too old, install the release that the plugin comes from. For the details, set `TESKATL_BRIDGE_LOG` to a file, or start `claude --debug`.

## The phone does not find the machine outside the local network

- `teskatl doctor` must show a reserved circuit on the relay and a successful rendezvous registration. Without a relay, the machine is only reachable on its local network.
- For a relay given as a site, `teskatl relay list` shows when the daemon last read it and why the last attempt failed. A failing site is harmless while the relay itself works, since the daemon keeps the last answer. `teskatl doctor` only warns about a site that does not answer. It reports a failure when the site's certificate or document is refused.
- If the camera cannot read the QR code in the terminal, run `teskatl pair --web` to get it as an image in the browser.
- A relay added after pairing reaches the phone at its next connection, which has to happen on the local network or through an address the phone still knows.
- A relay or rendezvous server at `127.0.0.1`, or on a Docker bridge, is unreachable from the phone. The daemon uses it but leaves it out of the QR code and of what it sends to devices, and `teskatl doctor` flags it. Use a public address or a DNS name.
- The daemon reads its configuration at startup only. After `teskatl init`, restart it.

## The phone is refused

The app shows "Access denied" when the machine no longer authorizes the phone, usually after `teskatl devices revoke`. History already synced stays readable. Pair the phone again to send instructions.
