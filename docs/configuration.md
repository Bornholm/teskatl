# Configuration

## `teskatl init`

`teskatl init` writes the daemon configuration: the machine name shown on phones, the relays and the rendezvous servers. In a terminal it asks for each value. With options it asks nothing:

```sh
teskatl init --yes --name workstation \
  --relay https://relay.example.org \
  --rendezvous https://relay.example.org
```

`--yes` keeps the current value of anything not given. `--relay` and `--rendezvous` take a [relay site](relay.md#site-address) or a multiaddr ending in `/p2p/<id>`. They can be repeated or take a comma-separated list; `none` clears the list. `init` reads each new site and refuses one without a valid document. If a site does not answer, it warns and writes the address anyway. Without `--name`, the machine uses its hostname. `--no-mdns` stops the local network announcement and `--listen` sets the libp2p listen addresses (QUIC and TCP on free ports by default).

The command writes `config.json` next to the state file (see [install.md](install.md#default-paths)) and prints a summary, in French:

```text
Configuration écrite : /home/user/.local/state/teskatl/config.json
  nom         : workstation
  relais      : https://relay.example.org
  rendez-vous : https://relay.example.org
```

The daemon reads the file at startup only. After a change, run `systemctl --user restart teskatl` (or restart `teskatl daemon`), then `teskatl doctor`.

To change one relay without retyping the list, use [`teskatl relay add` and `teskatl relay remove`](cli.md#managing-relays). They keep the other fields. If the file has a field the daemon would refuse, they name it and write nothing.

## Reaching the machine

On the same local network as the phone, nothing is needed. The machine announces itself over mDNS.

From another network, the machine needs a Circuit v2 relay and a rendezvous server. Teskatl ships with neither configured. `teskatl-relay` provides both at one address; see [relay.md](relay.md) to host one. `teskatl relay add` gives its address to both lists.

- The relay lets the phone reach the machine when no direct path exists. The daemon reserves a circuit on it and advertises the relayed address.
- The rendezvous server lets a phone find the machine by its pairing code alone, and find it again after its address changes.

During pairing, the machine gives the phone its addresses, relays and rendezvous servers. The phone keeps them, and the machine sends its current ones on every connection, so a relay added later reaches the phone at its next connection.

The daemon never hands a phone an address the phone cannot reach: loopback (unless the daemon listens nowhere else), link-local addresses, and virtual bridges such as Docker or libvirt. A relay configured at such an address is still used by the daemon, but it is left out of the QR code and `teskatl doctor` flags it. `teskatl init` prints a warning too.

The configuration keeps the address of a relay site, not the addresses the site gave. The daemon reads the site at startup, every 6 hours, and sooner when it loses the relay. It starts with the last valid answer, kept in `relays.json` next to the state file. Phones receive the addresses, never the site. When a site changes relay, the daemon follows without a restart; see [replacing a relay](relay.md#replacing-a-relay).

## Configuration file

`config.json` holds what `teskatl init` writes. Every field is optional.

| Field | Meaning | Default |
|---|---|---|
| `name` | machine name proposed to phones | hostname |
| `listen` | libp2p listen addresses | QUIC and TCP on free ports |
| `relays` | Circuit v2 relays: sites (`https://...`) or multiaddrs ending in `/p2p/<id>` | none |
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
| `--retention-size` | `32MiB` | largest log of one session, see [size of the history](#size-of-the-history) |
| `--retention-total` | `512MiB` | largest total of all session logs (0 or less: no limit) |
| `--retention-age` | `720h` | age after which a log event is purged |
| `--retention-keys` | `50000` | history keys kept per session so history is not imported twice |
| `--ended-retention` | `336h` | delay before an ended session is deleted (negative: never) |
| `--unavailable-timeout` | `1h` | delay before a session whose adapter disappeared is ended |
| `--log-level` | `info` | `debug`, `info`, `warn` or `error` |

`teskatl daemon --help` lists them all.

## Size of the history

The daemon rewrites older events into compressed blocks at the end of each turn, and every 500 events during a long one. On the way it drops what a later event repeats: the fragments of a finished message, whose end carries the full text, and the output updates of a tool call that a later one replaces. If a message was interrupted and its end carries no text, its fragments stay.

`--retention-size` and `--retention-total` count encoded events without the dropped ones and before compression. This is close to what a phone downloads the first time it opens the session. The file takes less than half of that.

Every 10 minutes the daemon applies the limits:

- A log over `--retention-size` or with events older than `--retention-age` loses its beginning.
- An ended session goes after `--ended-retention`. If the logs together exceed `--retention-total`, the oldest ended sessions go before that delay.
- If the remaining sessions still exceed the total, each one is cut to an equal share of it. A session that has not ended is never deleted.

The phone has its own limits, which are not configurable: 32 MiB per session and 128 MiB in all, counted the same way. Over the total, it erases the history of the sessions that have been inactive the longest, except the ones on screen. It waits one minute after the app opens before erasing anything. Opening such a session downloads it again if the machine still has it. A session the machine no longer lists disappears from the phone 30 days after its last activity.

### Upgrading an older file

The daemon converts an existing `state.db` when it starts, then copies it into a smaller file if at least half of it is empty. This took 0.7 seconds for a 100 MB file. The copy needs free disk space for the new file, about a tenth of the old size. If the daemon is killed during the conversion, the next start continues it. If the disk is full, the daemon logs a warning, keeps using the original file and tries again at the next start. The phone converts its history the same way, in the background, when the app opens.

Going back to a development build from before v0.1.0 is not supported. Such a build opens the file and keeps the pairings and sessions, but shows only the events that were not in blocks yet.

## Environment variables

| Variable | Used by | Effect |
|---|---|---|
| `TESKATL_SOCKET` | CLI, daemon, adapters | daemon socket path |
| `TESKATL_STATE` | CLI, daemon | state file path; config, identity and files sit next to it |
| `TESKATL_CLIENT_STATE` | terminal client (`teskatl remote`, `--remote`) | state directory of the client |
| `XDG_RUNTIME_DIR`, `XDG_STATE_HOME` | CLI, daemon | base of the default socket and state paths |

The Pi extension reads more variables (spawning, limits on the files it sends). They are listed in [pi-adapter.md](pi-adapter.md#environment-variables). For the Claude Code plugin, see [claude-code-adapter.md](claude-code-adapter.md#environment-variables).
