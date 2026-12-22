# Configuration

## `teskatl init`

`teskatl init` writes the daemon configuration: the machine name shown on phones, the relays and the rendezvous servers. In a terminal it asks for each value. With options it asks nothing:

```sh
teskatl init --yes --name workstation \
  --relay /dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooW... \
  --rendezvous /dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooW...
```

`--yes` keeps the current value of anything not given. `--relay` and `--rendezvous` can be repeated or take a comma-separated list; `none` clears the list. Without `--name`, the machine uses its hostname. `--no-mdns` stops the local network announcement and `--listen` sets the libp2p listen addresses (QUIC and TCP on free ports by default).

The command writes `config.json` next to the state file (see [install.md](install.md#default-paths)) and prints a summary, in French:

```text
Configuration écrite : /home/user/.local/state/teskatl/config.json
  nom         : workstation
  relais      : /dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooW...
  rendez-vous : /dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooW...
```

The daemon reads the file at startup only. After a change, run `systemctl --user restart teskatl` (or restart `teskatl daemon`), then `teskatl doctor`.

To change one relay without retyping the list, use [`teskatl relay add` and `teskatl relay remove`](cli.md#managing-relays). They keep the other fields. If the file has a field the daemon would refuse, they name it and write nothing.

## Reaching the machine

On the same local network as the phone, nothing is needed. The machine announces itself over mDNS.

From another network, the machine needs a Circuit v2 relay and a rendezvous server. Teskatl ships with neither configured. `teskatl-relay` provides both at one address; see [relay.md](relay.md) to host one. `teskatl relay add` gives its address to both lists.

- The relay lets the phone reach the machine when no direct path exists. The daemon reserves a circuit on it and advertises the relayed address.
- The rendezvous server lets a phone find the machine by its pairing code alone, and find it again after its address changes.

The pairing QR code carries the machine's addresses, relays and rendezvous servers. The phone keeps them, and the machine sends its current ones on every connection, so a relay added later reaches the phone at its next connection.

The daemon never hands a phone an address the phone cannot reach: loopback (unless the daemon listens nowhere else), link-local addresses, and virtual bridges such as Docker or libvirt. A relay configured at such an address is still used by the daemon, but it is left out of the QR code and `teskatl doctor` flags it. `teskatl init` prints a warning too.

## Configuration file

`config.json` holds what `teskatl init` writes. Every field is optional.

| Field | Meaning | Default |
|---|---|---|
| `name` | machine name proposed to phones | hostname |
| `listen` | libp2p listen addresses | QUIC and TCP on free ports |
| `relays` | Circuit v2 relays, multiaddrs ending in `/p2p/<id>` | none |
| `rendezvous` | rendezvous servers, same form | none |
| `mdns` | announce on the local network | `true` |
| `remote` | remote access over libp2p | `true` |

`teskatl daemon` options override the file field by field: `--name`, `--listen`, `--relay`, `--rendezvous`, `--no-mdns`, `--no-remote`, and `--config` for another file.

## Daemon limits

These are `teskatl daemon` options. Add them to `ExecStart` in the systemd unit to change them.

| Option | Default | Meaning |
|---|---|---|
| `--file-max-size` | `64MiB` | largest exchanged file (0 or less: no limit) |
| `--file-quota` | `1GiB` | total space for exchanged files |
| `--file-retention` | `168h` | how long an exchanged file is kept |
| `--files-dir` | `files/` next to the state file | where exchanged files are stored |
| `--retention-size` | `32MiB` | largest log of one session |
| `--retention-age` | `720h` | age after which a log event is purged |
| `--retention-keys` | `50000` | history keys kept per session so history is not imported twice |
| `--ended-retention` | `336h` | delay before an ended session is deleted (negative: never) |
| `--unavailable-timeout` | `1h` | delay before a session whose adapter disappeared is ended |
| `--log-level` | `info` | `debug`, `info`, `warn` or `error` |

`teskatl daemon --help` lists them all.

## Environment variables

| Variable | Used by | Effect |
|---|---|---|
| `TESKATL_SOCKET` | CLI, daemon, Pi extension | daemon socket path |
| `TESKATL_STATE` | CLI, daemon | state file path; config, identity and files sit next to it |
| `TESKATL_CLIENT_STATE` | terminal client (`teskatl remote`, `--remote`) | state directory of the client |
| `XDG_RUNTIME_DIR`, `XDG_STATE_HOME` | CLI, daemon | base of the default socket and state paths |

The Pi extension reads more variables (spawning, limits on the files it sends). They are listed in [pi-adapter.md](pi-adapter.md#environment-variables).
