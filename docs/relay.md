# Hosting a relay

A phone outside the machine's local network needs a relay and a rendezvous server to reach it. `teskatl-relay` is both: a libp2p Circuit v2 relay and a rendezvous server, at one address. Run it on a server with a public address. Teskatl configures no relay by default, so without one the phone only reaches machines on its own network.

The relay sees which peers talk to each other and how much they exchange. It cannot read the traffic, which libp2p encrypts end to end between the phone and the machine.

## Running it

From a release, extract `teskatl-relay_<version>_linux_<arch>.tar.gz`. From source:

```sh
make relay                         # build/bin/teskatl-relay
build/bin/teskatl-relay --data /var/lib/teskatl-relay --port 4002
```

The relay listens on QUIC and TCP, IPv4 and IPv6, on the given port (4002 by default). `--listen` replaces `--port` with explicit libp2p addresses and can be repeated.

Its identity lives in `identity.key` under the `--data` directory. The relay creates it on first start, and the address stays the same across restarts as long as the file is kept. Without `--data`, the relay uses `teskatl-relay` under the user's configuration directory.

The firewall must let the port through in UDP (QUIC) and in TCP.

## Pointing machines at it

At startup the relay logs its full addresses, ending in `/p2p/<identity>`. Pick one and give it to both `teskatl init` options. You can replace `/ip4/<address>` with `/dns4/<name>`:

```sh
teskatl init --yes \
  --relay /dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooW... \
  --rendezvous /dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooW...
systemctl --user restart teskatl
teskatl doctor
```

`teskatl doctor` should report a reserved circuit on the relay and a successful rendezvous registration.

## As a system service

```sh
sudo make install-relay            # /usr/local/bin/teskatl-relay and /etc/systemd/system/teskatl-relay.service
sudo systemctl daemon-reload
sudo systemctl enable --now teskatl-relay
journalctl -u teskatl-relay        # addresses to give to teskatl init
```

`RELAY_BINDIR` changes the binary location and the unit's `ExecStart` follows. `make uninstall-relay` removes both files. The unit runs the relay as a dynamic user with its identity in `/var/lib/teskatl-relay`, and most of the filesystem read-only.

## Limits

Reservations and circuits are bounded:

| Option | Default | Meaning |
|---|---|---|
| `--max-reservations` | 128 | simultaneous reservations |
| `--max-circuits` | 16 | simultaneous circuits per peer |
| `--max-reservations-per-ip` | go-libp2p default | reservations per IP address |
| `--max-reservations-per-asn` | go-libp2p default | reservations per autonomous system |
| `--buffer` | 65536 | copy buffer per circuit, in bytes |
| `--limit-duration` | 0 (none) | longest circuit |
| `--limit-data` | 0 (none) | bytes relayed per direction and per circuit |

By default a circuit has no duration or volume limit, otherwise a session would be cut mid-way. Setting either limit makes clients see every circuit as limited, even if the other limit stays at 0. `teskatl-relay -h` lists every option.

## Protocol compatibility

The rendezvous protocol ID is `/tianguis/rendezvous/1`, inherited from the earlier project this network code comes from. `teskatl-relay` speaks the same protocols as `tianguis-relay` 0.6.2, so Teskatl machines and phones work with either. To replace a `tianguis-relay` without changing the address given to machines, copy its `identity.key` into the `--data` directory and keep the same port.
