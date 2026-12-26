# Command line

`teskatl --help` lists the commands and `teskatl <command> --help` gives each one's options. Help and output are in French.

| Command | What it does |
|---|---|
| `teskatl daemon` | runs the daemon in the foreground |
| `teskatl init` | writes the configuration: name, relays, rendezvous (see [configuration.md](configuration.md)) |
| `teskatl relay list` | configured relays and rendezvous servers, with their state in the daemon (`--json` available) |
| `teskatl relay add <address>...` | adds relays, as rendezvous servers too |
| `teskatl relay remove <address or peer ID>...` | removes relays, from both lists |
| `teskatl doctor` | checks the configuration, the daemon, listening, each relay and rendezvous server, and the devices, and says what to fix |
| `teskatl status` | daemon state, remote access, relays, connected devices (`--json` available) |
| `teskatl sessions` | running and recent sessions, with their agent and state (`--all` adds ended ones) |
| `teskatl attach <session>` | follows a session and sends each typed line as an instruction |
| `teskatl send <session> <file>` | offers a file to the session's clients, or with `--to-agent` gives it to the agent |
| `teskatl pair` | opens a pairing: short code and QR code |
| `teskatl devices list` | paired devices (`--all` includes revoked ones) |
| `teskatl devices revoke <device>` | revokes a device and closes its connections |
| `teskatl devices rename <device> <name>` | renames a device |
| `teskatl remote ...` | terminal client that plays the phone, see below |
| `teskatl version` | prints the version |

A device is named by its identity, a prefix or suffix of it, or its name.

Exit codes: 0 success, 1 failure, 2 usage error, 3 daemon unreachable, 4 another daemon already holds the socket or the state file.

## Managing relays

`teskatl relay` edits the relays in `config.json` one at a time, where `teskatl init --relay` replaces the whole list.

```sh
teskatl relay add https://relay.example.org
teskatl relay list
teskatl relay remove https://relay.example.org
```

An address is a [relay site](relay.md#site-address) (`https://relay.example.org`, or just `relay.example.org`) or a multiaddr ending in `/p2p/<id>`. `add` reads a new site, prints the addresses it gives, and refuses it if its certificate or its document is invalid. If the site does not answer, `add` warns and writes it anyway, since the machine may be offline.

`add` and `remove` change the relays and the rendezvous servers, because `teskatl-relay` is both at one address. `--relay-only` and `--rendezvous-only` limit the change to one list. A site given to one list only feeds that list: with `--relay-only`, its rendezvous servers are not used. Adding an address already present changes nothing and succeeds.

`remove` takes a full address, or a peer ID to remove every multiaddr of that peer. Remove a relay given by a site with the address of the site. A prefix or suffix of the ID works, from 4 characters, if it matches one peer. Every ID starts with `12D3KooW`, so the last characters are easier to use. If one argument is invalid, unknown or ambiguous, the command writes nothing.

The daemon reads the file at startup only. After `add` or `remove`, run `systemctl --user restart teskatl`. For each site, `list` shows the addresses it gave, when the daemon read it, and the last error if there is one. Until the restart, `list` marks each address the daemon does not use yet, or still uses after its removal. It also warns when the daemon was started with `--relay` or `--rendezvous`, which override the file. It reads the daemon's options from `/proc`, so this works on Linux only. On other systems `list` says it cannot tell.

Read [replacing a relay](relay.md#replacing-a-relay) before removing one that phones depend on.

## Pairing

```sh
teskatl pair
```

The command prints a short code and a QR code. They are valid for 5 minutes (`--ttl`) and allow 3 attempts (`--attempts`). A wrong code does not use up the offer, and the same code works again until the attempts run out. The command returns once a phone is paired.

`teskatl pair --web` also opens the QR code as an image in your browser, on a temporary page that shows the state of the pairing and goes away with the command. Whoever sees the QR code can pair a phone, so the page is served on `127.0.0.1` only, at a random address, and to the first browser that opens it. On Linux it also refuses connections from other accounts on the machine. Without a graphical session, the command prints the address instead of opening it.

## Following a session

`teskatl attach <session>` prints the session's events and sends each line you type as an instruction. `--from <seq>` replays the log after a sequence number, and `--resume` picks up after the last event a previous `attach` printed. `--json` prints raw events and acknowledgements as JSONL.

Inside `attach`, `/help` lists the commands: `/steer`, `/followup`, `/accept`, `/deny`, `/answer`, `/decline`, `/abort`, `/models`, `/model`, `/reasoning`, `/title`, `/file`, `/save`. `/file <path> [text]` sends a file to the agent with an optional instruction.

`/answer` replies to the agent's questions, with one part per question separated by `;`. A part is an option number, several numbers separated by commas, or your own text. `2 ; 1,3 + and docs` picks option 2, then options 1 and 3 with some text. Start a part with `=` to send a number as text. `/decline` refuses to answer.

`/models` lists the models the session can use, and `/models <search>` filters them. `/model` changes the model: give its ID, or a search that matches only one. `/reasoning` shows the reasoning level and the ones the model accepts, and `/reasoning <level>` changes it. Both changes apply to that session only. `/title <name>` renames the session in the agent.

When a dialog waits for an answer in the agent's own terminal, `attach` and `sessions` say so. You can only answer it there.

`/accept` and `/deny` only apply to agents that have their own approval requests. Pi has none.

## The terminal client

`teskatl remote` plays the role of the phone from another terminal, over libp2p, with its own state directory. It is how the network path is tested without Android.

```sh
teskatl remote pair --client-state /tmp/phone <QR code content or code>
teskatl remote machines --client-state /tmp/phone
teskatl sessions --remote workstation --client-state /tmp/phone
teskatl attach --remote workstation --client-state /tmp/phone <session>
```

`teskatl remote` subcommands:

| Subcommand | What it does |
|---|---|
| `pair <content-or-code>` | pairs with a machine, from the QR code content printed by `teskatl pair` or from the code |
| `machines` | lists paired machines |
| `rename <machine> <name>` | renames a machine on this client |
| `forget <machine>` | forgets a machine on this client, without telling it (not a revocation) |
| `unpair <machine>` | asks the machine to revoke this device, then forgets it |

`sessions --remote` and `attach --remote` accept `--relay`, `--rendezvous`, `--no-mdns` and `--force-relay` (relays only, to test the relayed path). `--device-name` sets the name proposed at pairing.
