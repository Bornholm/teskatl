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

The firewall must let the port through in UDP (QUIC) and in TCP. The [information page](#information-page) uses TCP port 4003.

## Pointing machines at it

Open `http://<server>:4003/` and copy the `teskatl relay add` command to the machine. The relay also logs its full addresses at startup, ending in `/p2p/<identity>`. `relay add` uses the address as relay and rendezvous server:

```sh
teskatl relay add /dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooW...
systemctl --user restart teskatl
teskatl doctor
```

`teskatl doctor` should report a reserved circuit on the relay and a successful rendezvous registration.

## Public address

The relay lists the addresses of its network interfaces. Behind a NAT it does not know its public one, and it never knows its DNS name. Give it either with `--announce`, which can be repeated:

```sh
teskatl-relay --announce /dns4/relay.example.org
```

A name or IP alone takes each listen transport and port. If the public port differs, give the full address, for example `/dns4/relay.example.org/udp/443/quic-v1`. `/dns4` and `/ip4` cover the IPv4 listeners, `/dns6` and `/ip6` the IPv6 ones, `/dns` both. The relay refuses to start with a loopback, link-local or virtual bridge address here.

The relay shows these addresses first on its page, and also announces them to every peer over libp2p, in addition to its own. A machine builds its relayed address from what the relay announces. Behind a NAT, without `--announce`, that would be a private address.

## Information page

The relay serves a page over HTTP with the commands to run on a machine, its addresses, peer ID, version and protocols. It says nothing about the peers that use the relay.

| Path | Content |
|---|---|
| `/` | the page |
| `/info.json` | the same data for scripts |
| `/healthz` | `ok` while the process answers |

`--http` sets the listen address, `:4003` by default on every interface, and `--http none` turns the page off. If the port is taken, the relay logs an error and runs without the page.

The page leaves out loopback addresses and virtual bridges such as Docker, and shows private addresses only if the relay has no public one. It refreshes its data every 30 seconds. In a script:

```sh
teskatl relay add "$(curl -fsS http://relay.example.org:4003/info.json | jq -r '.addresses[0]')"
```

Plain HTTP lets someone on the path swap the address for their own relay. Such a relay cannot read sessions, but it sees who connects and can refuse to relay. To serve the page over TLS, listen on loopback with `--http 127.0.0.1:4003` and put a proxy in front, here with Caddy:

```text
relay.example.org {
	reverse_proxy 127.0.0.1:4003
}
```

Proxy only this page. The relay's own port 4002 is not HTTP and must stay directly reachable.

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

`RELAY_BINDIR` changes the binary location and the unit's `ExecStart` follows. `make uninstall-relay` removes both files. The unit runs the relay as a dynamic user with its identity in `/var/lib/teskatl-relay`, and most of the filesystem read-only. To add an option such as `--announce`, run `sudo systemctl edit teskatl-relay` and replace the command:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/teskatl-relay --data ${STATE_DIRECTORY} --port 4002 --announce /dns4/relay.example.org
```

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
