# Pi extension

The extension in `adapters/pi` connects a Pi session to the Teskatl daemon. It is the only part of Teskatl that knows about Pi. It translates Pi's events into the common model of the local protocol and injects the instructions that come from phones and other clients.

It runs inside Pi's process and opens no network connection. It talks to the daemon over the Unix socket. A daemon failure never blocks Pi. No handler waits on the daemon, except the goodbye message at shutdown, which is capped at half a second.

## Loading the extension

For one run:

```sh
pi -e /path/to/teskatl/adapters/pi/index.ts
```

For every run, register it in Pi's settings:

```sh
pi install /path/to/teskatl/adapters/pi
pi list                                   # check
pi remove /path/to/teskatl/adapters/pi
```

From a release, the extension comes as source in `teskatl-pi_<version>.tar.gz`:

```sh
tar xzf teskatl-pi_<version>.tar.gz
pi install ./teskatl-pi_<version>
```

Pi provides the modules the extension imports, so there is no `npm install` step.

Every `pi` you open in a terminal becomes a session visible from the phone. A `pi` started by another program in `rpc`, `json` or `print` mode is ignored, unless `TESKATL_HEADLESS=1` is set. The extension connects to the daemon on the default socket. If the daemon does not answer, the extension starts `teskatl daemon` in the background, at most once every 30 seconds.

With the systemd service, two settings keep the extension from starting a daemon outside systemd:

- `TESKATL_SPAWN=systemd` makes the extension run `systemctl --user start teskatl.service` instead of a detached daemon. The service listens on the default socket. If `TESKATL_SOCKET` points elsewhere, the extension logs a warning and starts a detached daemon anyway.
- `TESKATL_NO_SPAWN=1` makes the extension start nothing and wait for the daemon.

## Approvals

Pi has no approval mechanism of its own, so the extension adds one. `TESKATL_APPROVALS` picks the policy:

| Policy | Tool calls that wait for a decision |
|---|---|
| `never` | none |
| `destructive` (default) | destructive calls, by the rule below |
| `always` | all |

A tool is destructive unless one of these says otherwise, checked in order:

1. It is listed in `TESKATL_SAFE_TOOLS`: not destructive.
2. It is listed in `TESKATL_DESTRUCTIVE_TOOLS`: destructive.
3. It carries MCP-style annotations: not destructive if it declares `readOnlyHint` or `destructiveHint: false`, destructive otherwise.
4. It is one of `read`, `grep`, `find`, `ls` or `send_to_phone`: not destructive.
5. Anything else is destructive. That includes `bash`, `edit`, `write` and tools from other extensions.

When a call needs a decision, the extension opens Pi's confirmation dialog in the terminal and sends the request to the daemon at the same time. The first answer wins, from the keyboard or from a client, and the other side is updated. A denial, an expiry or a cancellation blocks the call and stops the agent after the current batch of tools, so you get control back.

`TESKATL_APPROVAL_TIMEOUT` sets a deadline in seconds. There is none by default.

Without a terminal UI (Pi's `rpc`, `json` or `print` modes) no dialog opens, and only a client, the deadline or an interrupt can settle the request. If the daemon is unreachable when the request comes, nobody can decide, and the call is denied at once.

## Files

A file sent by a client to the agent first lands in the daemon, which stores and checks it. The extension then copies it into `.teskatl/inbox/` in the working directory and checks the copy. The instruction cites the file by its relative path. Images are also passed inline when the model reads images. The extension writes a `.gitignore` in `.teskatl` so the inbox stays out of the repository.

In the other direction, the extension registers a `send_to_phone` tool. It takes a path and a caption. The extension checks the path (resolved, regular file, size), and the daemon copies, checks and announces it to the session's clients. Paths outside the working directory are refused unless `TESKATL_SEND_ANYWHERE=1`; such a send then always asks for a decision, except under `TESKATL_APPROVALS=never`. `send_to_phone` counts as safe by default because its recipients are the devices you paired yourself and the path stays in a directory the agent already reads.

`teskatl send <session> <file>` offers a file from the command line, and `--to-agent` gives one to the agent.

## Environment variables

| Variable | Effect |
|---|---|
| `TESKATL_SOCKET` | daemon socket path |
| `TESKATL_BIN` | command that starts the daemon (default `teskatl`) |
| `TESKATL_NO_SPAWN=1` | never start the daemon |
| `TESKATL_SPAWN=systemd` | start the systemd user service instead of a detached daemon |
| `TESKATL_DISABLE=1` | disable the extension |
| `TESKATL_HEADLESS=1` | also follow a Pi that has no terminal (`rpc`, `json` and `print` modes) |
| `TESKATL_PI_LOG` | extension log file |
| `TESKATL_APPROVALS` | `never`, `destructive` (default) or `always` |
| `TESKATL_APPROVAL_TIMEOUT` | approval deadline, in seconds (default: none) |
| `TESKATL_DESTRUCTIVE_TOOLS` | comma-separated tools that always need a decision |
| `TESKATL_SAFE_TOOLS` | comma-separated tools that never need one under `destructive` |
| `TESKATL_SEND_MAX_SIZE` | largest file `send_to_phone` accepts, in bytes (default 64 MiB) |
| `TESKATL_SEND_ANYWHERE=1` | let `send_to_phone` read outside the working directory |

The header of `adapters/pi/index.ts` is the reference for this list.
