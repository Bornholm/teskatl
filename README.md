# Teskatl

Teskatl lets you follow and drive a coding agent running in a terminal from an Android phone. The name means "mirror" in Nahuatl.

The phone shows the agent's messages and tool calls as they happen. From the phone you can send an instruction, interrupt a turn, and exchange files with the agent. Teskatl does not control what the agent runs. If an agent has its own approval requests, the phone can answer them. Claude Code has some. Pi has none, so use a Pi extension for that ([details](docs/pi-adapter.md#checking-what-the-agent-runs)). The agent keeps running in its terminal, and you can still type there.

Teskatl supports Pi and Claude Code. The daemon and the app know nothing about either. An agent plugs in through an adapter that speaks a small local protocol, so other agents can follow.

## How it works

```text
 Android phone                         Development machine
 ┌────────────────────┐               ┌──────────────────────────┐
 │ Teskatl app        │               │ pi or claude, + adapter  │
 │ Go core (gomobile) │               └────────────┬─────────────┘
 └─────────┬──────────┘                            │ Unix socket, JSONL
           │   libp2p: direct, or through a relay  │
           └──────────────────────────►┌───────────▼─────────────┐
                                       │ teskatl daemon          │
                                       │ session logs, pairing,  │
                                       │ paired devices, files   │
                                       └─────────────────────────┘
```

- `teskatl` is a daemon and a CLI. It keeps a log of every agent session and serves it to paired phones over libp2p.
- `adapters/pi` is the Pi extension. Each `pi` you start becomes a session the phone can see.
- `adapters/claude-code` is the same for Claude Code, as a plugin.
- `android/` is the app. Its core (network, pairing, local history, send queue) is Go code built with gomobile, in `mobile/`.
- `teskatl-relay` is an optional Circuit v2 relay and rendezvous server, for reaching a machine outside the local network.

## Project status

Teskatl is young. It is tested on Linux, and the app on the Android emulator. The macOS build compiles but nobody has tested it. Windows is not supported because the daemon does not build there. There is no push wake-up yet, so the phone only gets notifications while the app process is alive.

## Quick start

1. Install `teskatl` and start the daemon. There are packages for [Arch](docs/install.md#arch-linux) and [Debian](docs/install.md#debian-and-ubuntu). With a [release archive](https://github.com/Bornholm/teskatl/releases), put the binary in your `PATH`; from source, run `make install`. Details in [docs/install.md](docs/install.md).

   ```sh
   make install install-service
   systemctl --user daemon-reload
   systemctl --user enable --now teskatl
   ```

2. Configure the machine. On the same local network as the phone, the defaults are enough. To reach the machine from elsewhere, give it a relay and a rendezvous server (see [docs/relay.md](docs/relay.md)).

   ```sh
   teskatl init
   systemctl --user restart teskatl
   teskatl doctor
   ```

3. Add the adapter of your agent, then start the agent as usual. For Pi:

   ```sh
   pi install /path/to/teskatl/adapters/pi
   ```

   For Claude Code ([details](docs/claude-code-adapter.md)):

   ```sh
   claude plugin marketplace add /path/to/teskatl/adapters/claude-code
   claude plugin install teskatl@teskatl
   ```

4. Pair the phone. Install the APK from the releases, then run the command below and scan the QR code in the app, or type the short code.

   ```sh
   teskatl pair
   ```

## Documentation

See [docs/README.md](docs/README.md) for the full index.

- [Installation](docs/install.md)
- [Configuration](docs/configuration.md)
- [Command line](docs/cli.md)
- [Pi extension](docs/pi-adapter.md)
- [Claude Code plugin](docs/claude-code-adapter.md)
- [Android app](docs/android.md)
- [Hosting a relay](docs/relay.md)
- [Troubleshooting](docs/troubleshooting.md)
- [Architecture](docs/architecture.md)
- [Development](docs/development.md)
- [Releasing](docs/releasing.md)

## License

Teskatl is free software under the [GNU Affero General Public License](LICENSE), version 3 or any later version (`AGPL-3.0-or-later`).
