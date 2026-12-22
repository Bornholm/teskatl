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

Give machines the HTTPS address of the relay's site:

```sh
teskatl relay add https://relay.example.org
systemctl --user restart teskatl
teskatl doctor
```

The machine reads the relay's addresses from that site and uses it as relay and rendezvous server. If the relay changes address or identity, the machine follows without any change on your side. The phone app takes the same address in its settings. This needs the page behind a TLS proxy, see [site address](#site-address).

Without HTTPS, use a multiaddr. Open `http://<server>:4003/` and copy the `teskatl relay add` command. The relay also logs its full addresses at startup, ending in `/p2p/<identity>`.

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
| `/.well-known/teskatl.json` | the relay's addresses, read by machines and phones |
| `/healthz` | `ok` while the process answers |

`--http` sets the listen address, `:4003` by default on every interface, and `--http none` turns the page off. If the port is taken, the relay logs an error and runs without the page.

The page and the document leave out loopback addresses and virtual bridges such as Docker, and show private addresses only if the relay has no public one. They refresh every 30 seconds.

## Site address

The site is a directory you trust. Its certificate proves that the document comes from that site. It does not prove who runs the relay. Whoever controls the site chooses the relay, and can change it later without asking you. Such a relay cannot read sessions, which are encrypted between the phone and the machine, but it sees who connects and can refuse to relay. Use a site you control, or one whose owner you trust, and check the spelling of the name.

When a site starts to name another relay, the daemon logs a warning with both peer IDs, and `teskatl doctor` reports the change for 7 days.

Machines and phones read the document over HTTPS only, so the relay needs a TLS proxy in front of its page. Listen on loopback and tell the relay its public address, so the page shows it:

```sh
teskatl-relay --announce /dns4/relay.example.org --http 127.0.0.1:4003 --public-url https://relay.example.org
```

With Caddy:

```text
relay.example.org {
	reverse_proxy 127.0.0.1:4003
}
```

Proxy only this page. The relay's own port 4002 is not HTTP and must stay directly reachable.

### On another site

Any site can designate the relay. `teskatl relay add example.org` then works even if the relay runs elsewhere. Either proxy the one path:

```text
example.org {
	handle /.well-known/teskatl.json {
		reverse_proxy 127.0.0.1:4003
	}
	# the rest of the site
}
```

or publish the document as a static file. Copy it from the relay, and again whenever its addresses change:

```sh
curl -fsS http://127.0.0.1:4003/.well-known/teskatl.json > /srv/www/.well-known/teskatl.json
```

### The document

```json
{
  "version": 1,
  "relays": ["/dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooW..."],
  "rendezvous": ["/dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooW..."]
}
```

- `version` is 1. Readers ignore fields they do not know, and refuse another version.
- `relays` and `rendezvous` hold multiaddrs ending in `/p2p/<id>`, 16 at most each. One of the two can be empty. A machine reserves a circuit on 4 relays at most, among all the ones in its configuration. If some do not answer, it uses the others. Phones receive 4 relays at most, those with a reservation first. Several addresses of one relay count once.
- The document is at most 64 KiB. The content type does not matter.
- Readers follow up to 3 redirects, to HTTPS only, and check the certificate of every host on the way. A redirect to another host hands it the choice of the relay, just as publishing its addresses would. `teskatl relay list` then shows the URL that answered.
- Readers skip loopback, link-local and virtual bridge addresses.

`https://example.org/some/path` looks for `/some/path/.well-known/teskatl.json`. A URL ending in `.json` names the document itself.

`http://` works for loopback only, and there is no option to allow it elsewhere. On a private network without TLS, give the relay's multiaddr. It contains the relay's identity, so nobody on the way can swap it.

### What the site learns

The request goes to the site you typed and nowhere else. It carries `User-Agent: teskatl` and nothing about the machine or the phone. The site sees the IP address, like any web server. Teskatl has no default site.

## Replacing a relay

### With a site address

Change what the site publishes, and nothing on the machines. Each machine reads the site every 6 hours, and within minutes when it loses its connection to the relay.

The machine uses the new relay as soon as it reads the document. It keeps the old one for 7 days, as long as it answers, without giving it to phones any more. A phone that only knows the old relay still finds the machine there, and gets the new one on that connection. Leave the old relay running for those days, at the address it had.

This does not help if the new relay takes over the DNS name found in the old relay's own addresses, because the old one can no longer be reached. In that case keep the same identity: copy `identity.key` to the new server, and neither machines nor phones notice the change.

If the site is down, or its document becomes empty or invalid, the machine keeps the last valid answer. It is stored in `relays.json` next to the state file, so the daemon also starts without network.

### With a multiaddr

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

### From a package

Each release has a `teskatl-relay` package for Arch and for Debian. It installs `/usr/bin/teskatl-relay` and a system unit, and starts nothing:

```sh
sudo pacman -U teskatl-relay_<version>_linux_amd64.pkg.tar.zst     # Arch
sudo apt install ./teskatl-relay_<version>_linux_amd64.deb         # Debian, Ubuntu
sudo systemctl enable --now teskatl-relay
```

An upgrade does not restart the relay, because a restart cuts the connections it carries. Run `sudo systemctl restart teskatl-relay` when it suits you. Removing the package stops the service and keeps `/var/lib/private/teskatl-relay`, where `identity.key` is.

If you used `make install-relay` before, run `sudo systemctl disable teskatl-relay` and `sudo make uninstall-relay`, then `sudo systemctl daemon-reload`, `enable` and `restart`. Until then the unit in `/etc/systemd/system` wins over the package's. The identity stays the same. If you replaced `ExecStart` with `systemctl edit`, change its path to `/usr/bin/teskatl-relay` too.

### From source

```sh
sudo make install-relay            # /usr/local/bin/teskatl-relay and /etc/systemd/system/teskatl-relay.service
sudo systemctl daemon-reload
sudo systemctl enable --now teskatl-relay
journalctl -u teskatl-relay        # the relay's addresses
```

`RELAY_BINDIR` changes the binary location and the unit's `ExecStart` follows. `make uninstall-relay` removes both files. The unit runs the relay as a dynamic user with its identity in `/var/lib/teskatl-relay`, and most of the filesystem read-only. To add an option such as `--announce`, run `sudo systemctl edit teskatl-relay` and replace the command, with `/usr/bin/teskatl-relay` if you installed a package:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/teskatl-relay --data ${STATE_DIRECTORY} --port 4002 --announce /dns4/relay.example.org --http 127.0.0.1:4003 --public-url https://relay.example.org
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
