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

At startup the relay logs its full addresses, ending in `/p2p/<identity>`. Pick one and give it to `teskatl relay add`, which uses it as relay and rendezvous server. You can replace `/ip4/<address>` with `/dns4/<name>`:

```sh
teskatl relay add /dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooW...
systemctl --user restart teskatl
teskatl doctor
```

`teskatl doctor` should report a reserved circuit on the relay and a successful rendezvous registration.

## Replacing a relay

A phone learns the machine's relays at pairing and each time it connects. A phone that only knows the old relay cannot find the machine from outside the local network once the machine has left that relay. Keep both for a while:

1. Add the new relay and restart the daemon.

   ```sh
   teskatl relay add /dns4/new.example.org/udp/4002/quic-v1/p2p/12D3KooW...
   systemctl --user restart teskatl
   teskatl relay list
   ```

2. Open the app on each phone and let it connect to the machine. It can go through the old relay. `teskatl devices list` shows when each phone last connected.
3. Remove the old relay, by address or peer ID, and restart the daemon again.

   ```sh
   teskatl relay remove <old address or peer ID>
   systemctl --user restart teskatl
   ```

A phone that missed step 2 has to connect once on the same local network as the machine. It gets the new relay then, without pairing again.

If you are only moving the relay to another server, there is nothing to change on the machines. Copy `identity.key` to the new server, keep the port, and point the same DNS name at it. This needs addresses in `/dns4/<name>` form.

## As a system service

```sh
sudo make install-relay            # /usr/local/bin/teskatl-relay and /etc/systemd/system/teskatl-relay.service
sudo systemctl daemon-reload
sudo systemctl enable --now teskatl-relay
journalctl -u teskatl-relay        # addresses to give to teskatl relay add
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
