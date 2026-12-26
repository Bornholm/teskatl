# Architecture

```text
 Android phone                              Development machine
 ┌──────────────────────┐                   ┌───────────────────────────┐
 │ UI, Kotlin / Compose │                   │ pi, interactive           │
 │ Go core (gomobile)   │                   │ └─ TypeScript extension   │
 └──────────┬───────────┘                   └────────────┬──────────────┘
            │                                            │ Unix socket, JSONL
            │        libp2p, direct or relayed           │
            └───────────────────────────────►┌───────────▼──────────────┐
                                             │ teskatl daemon, Go       │
                                             │ identity, pairing,       │
                                             │ session logs, files      │
                                             └──────────────────────────┘
```

A phone can pair with several machines, and a machine accepts several phones. Each `pi` started on a machine becomes a session in that machine's list.

## Components

The daemon (`cmd/teskatl`) owns everything that has to outlive a phone connection. It keeps a log of each session in a bbolt file, numbers every event, holds the list of paired devices and stores exchanged files. Adapters and local clients reach it over a Unix socket in mode `0600`. Phones reach it over libp2p.

An adapter connects one agent to the daemon. The Pi extension (`adapters/pi`) runs inside Pi's process and opens no network connection.

Some agents run their extensions in a sandbox that cannot hold a socket open. `teskatl bridge` does that part for them. The adapter starts it as a child process and exchanges the messages of the local protocol over its standard input and output. The bridge numbers them, keeps what the daemon has not logged yet, reconnects, and starts the daemon if needed. It knows no agent. The Claude Code plugin (`adapters/claude-code`) works this way. The bridge's own rules are in the package comment of `internal/bridge` (in French).

The mobile core (`mobile/`) is a Go package bound to Kotlin with gomobile. It holds the phone's identity, the paired machines, a local copy of the history, the send queue and the file transfers, so the app can show history and accept input offline. Its API takes and returns JSON strings ([mobile-schema.md](mobile-schema.md)).

The relay (`cmd/teskatl-relay`) is optional. It is a Circuit v2 relay plus a rendezvous server, for phones outside the machine's local network ([relay.md](relay.md)).

## Staying agent-neutral

The daemon and the app only know a common model: session, turn, message, tool call, approval request, file, state. Its names and states follow ACP, so an agent that speaks ACP should need only a short adapter.

1. No event or command name of an agent leaves its adapter. `make neutral` enforces it on `cmd`, `internal`, `proto` and `mobile`.
2. The local protocol is the contract for every adapter. The adapter translates, the daemon translates nothing.
3. Each session declares its agent and its capabilities in `hello`, among them `streaming`, `steer`, `follow_up`, `cancel`, `approvals`, `questions`, `models`, `reasoning`, `title`, `images`, `file_upload` and `file_offer` (the full list is in `proto/model.go`). The app hides what a session cannot do.
4. Whatever does not fit the common model goes into an `extra` field, under a key named after the agent, which readers may ignore.

## Local protocol

JSON lines over the Unix socket, one object per line with a `type` field. The first message sets the connection's role: `hello` for an adapter announcing a session, `client_hello` for a local client such as the CLI. The daemon answers `welcome` or `refused`.

An adapter then sends `event`, `history` (events from before it connected), `command_ack` and `approval_result`, and ends with `bye`. The daemon sends it `prompt`, `approval_reply`, `question_reply`, `set_model`, `set_reasoning`, `set_title` and `cancel`, each with an idempotency ID. Adapters can number their messages in a named stream, so after a daemon restart they resend what the daemon did not log and nothing is lost silently.

The full contract, with every message and error code, is the package comment of `proto/doc.go` (in French). `proto/testdata/` has a golden file for each message.

## Remote protocols

Three libp2p protocols, CBOR-encoded:

| Protocol | Role |
|---|---|
| `/teskatl/pair/1` | short-code pairing |
| `/teskatl/session/1` | session list, subscription, events, instructions, approvals, answers to questions, interrupts |
| `/teskatl/file/1` | file transfer in chunks, with a SHA-256 checksum |

The daemon refuses any stream from a peer that is not a paired device. Files have their own protocol so a large transfer does not delay events or instruction acknowledgements.

Each session event carries an increasing sequence number. A phone subscribes with the last number it has, and the daemon replays what follows. Numbers can skip: the daemon drops events that a later one replaces, such as the fragments of a finished message. A phone that already has some of them ends in the same state, because the event that replaces them carries the full value. Only the `gap` flag of `subscribed` says that history is missing. An instruction carries an ID chosen by the phone. If the connection drops before the final acknowledgement, the phone resends it with the same ID and the daemon applies it once.

## Stored history

The daemon and the mobile core store logs the same way, with `internal/journal`. Each session has recent events, one bbolt key per event, and blocks of about 64 KiB of older events compressed with deflate. A block's key is the first sequence number it covers and its header holds the last one, so a number missing inside a block is a dropped event and never a purged one.

One transaction writes the blocks and deletes the events they replace. Subscribers can replay a log while this happens. `journal.Superseded` decides what to drop, and the tests compare the folded state before and after, from every possible cursor.

[configuration.md](configuration.md#size-of-the-history) describes the limits and what happens to files from older versions.

## Approvals

Teskatl relays the approval requests of agents that have their own mechanism. It creates none, and an adapter must not block or delay a tool call by itself. A session without the `approvals` capability has no requests. That is the case with Pi.

An approval request can be answered from the agent's own terminal or from any client. The adapter arbitrates. It applies the first decision among the local UI, the clients, the deadline and an interrupt, and reports which one won. Only then is the decision final. The daemon accepts the command of the client whose decision was applied and rejects the others with the actual outcome. A disconnect, a deadline or a restart never produces an acceptance.

## Questions and tasks

An agent can put one or more questions to the user. The adapter publishes `question_asked`, the daemon keeps the questionnaire in the session until `question_closed`, and any client can answer with `question_reply`. The daemon checks that the answer fits the questions. The adapter then decides between it and the terminal, and the first answer wins. An open questionnaire survives a daemon restart. A client never resends an answer after a disconnect.

An agent that keeps a task list publishes the whole list with `tasks_updated` at each change.

## Model

The list of models can hold hundreds of entries, so it is never in `hello` or in the log. A client asks with `list_models`, the daemon asks the adapter, then filters and cuts the list into pages. 100 models take about 11 KB on the network, and 550 about 54 KB. `set_model` and `set_reasoning` go to the adapter, which publishes `session_updated` with the origin of the change. The agent names its reasoning levels; the daemon only checks that the level is one the session announced. A capability that depends on the model, such as `images`, changes in the same event.

## Dialogs in the terminal

The agent, or one of its extensions, can open a dialog in its terminal that Teskatl cannot answer. The adapter reports it with `local_prompt_opened` and `local_prompt_closed`. The session state stays `running`, so older clients keep working.

## Pairing

`teskatl pair` draws a short code and shows it with a QR code. The QR code also carries the machine's peer ID and a few addresses, direct and through its relays, chosen to keep it under 80 columns. The machine sends its full description, encrypted, once the exchange succeeds. The phone finds the machine through the QR code, mDNS or the rendezvous server, then runs a password-authenticated key exchange (CPace) combined with ML-KEM. The machine counts attempts, and a wrong code does not consume the offer. The phone sends its device name, and the machine adds the phone's peer ID to its authorized devices.

## Origin of the network code

The libp2p host, discovery, rendezvous, relay and pairing code comes from an earlier project by the same author. It is copied into `internal/p2p` and `internal/pairing`, with its origin noted at the top of each file, and has diverged since: pairing changed so a wrong code no longer consumes the offer and the machine counts attempts.

## More

- The [functional specification](spec.fr.md) and the [implementation plan](plan.fr.md), in French.
- [mobile-schema.md](mobile-schema.md) for the mobile core API.
