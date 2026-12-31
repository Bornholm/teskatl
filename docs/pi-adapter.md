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

If the systemd user service `teskatl.service` is enabled, the extension starts nothing. systemd starts that service at login and restarts it after a crash, so a stopped service is one you stopped, often to update it. The extension waits, reconnects on its own once the daemon is back, and shows `systemctl --user start teskatl` in Pi's status bar meanwhile. It also starts nothing while the service is starting or stopping. Without `systemctl`, or if the service is not enabled, it starts the detached daemon as described above.

Two settings change this:

- `TESKATL_SPAWN=systemd` makes the extension run `systemctl --user start teskatl.service` whenever the daemon does not answer, even if you have just stopped the service. The service listens on the default socket. If `TESKATL_SOCKET` points elsewhere, the extension logs a warning and starts a detached daemon anyway.
- `TESKATL_NO_SPAWN=1` makes the extension start nothing and wait for the daemon.

## Checking what the agent runs

Teskatl does not check, block or delay tool calls. It carries messages and files, and shows what happens. Pi asks for no approval either, so without another extension the agent runs every command it wants.

If you want a check, install a Pi extension made for it. [pi-automode](https://www.npmjs.com/package/@czottmann/pi-automode) is one example: it blocks calls by rules and with a classifier model, and asks you about the ones its `permissions.ask` rules match.

On the phone and in `teskatl attach`:

- A call that such an extension blocks shows as failed, with the reason the extension gave.
- While a dialog is open in Pi's terminal, the session says that it waits for an answer there, with the dialog's title. You have to answer at the terminal. Pi 1.10 announces these dialogs to extensions but has no API to answer one that belongs to another extension.
- Interrupting the turn from the phone may leave the dialog open. If the other extension did not tie its dialog to Pi's abort signal, the turn only ends once someone closes the dialog.
- Pi merges overlapping dialogs into one, so you see the title of the first. It also reports custom screens, such as a progress display, which may not need an answer.

Earlier versions asked for approvals themselves. `TESKATL_APPROVALS`, `TESKATL_APPROVAL_TIMEOUT`, `TESKATL_SAFE_TOOLS` and `TESKATL_DESTRUCTIVE_TOOLS` no longer do anything, and neither does `TESKATL_SEND_ANYWHERE`. If one is still set, Pi shows a warning at startup.

## Slash commands

An instruction that starts with `/` and names a command runs it, as in Pi's terminal:

- Extension commands, skills (`/skill:name`) and prompt templates run with their arguments. The conversation shows the command you sent, not the text that Pi puts in its place. What an extension command prints, or asks in a dialog, stays in the terminal.
- `/reload` reloads Pi. Pi cannot do it during a turn or a compaction, so the phone then asks you to try again later. The extension registers `/teskatl-reload` for this, because Pi only lets a command handler reload it.
- Pi's other built-in commands (`/new`, `/compact`, `/settings` and so on) only work in the terminal. They are refused and never reach the model.

Text that starts with `/` without naming a command, such as a path, is sent as is.

## Shell commands

An instruction that starts with `!` is a shell command, as in Pi's terminal. The extension runs it in the session's folder with Pi's shell. The phone shows its output and can interrupt it. Pi reads the output with your next instruction, or at the next step if a turn is running, and does not answer it. With `!!`, Pi never sees the command.

**The command runs as you typed it.** Nothing checks it first, and that includes extensions such as `pi-automode`, which only see the agent's tool calls. Anyone who holds a paired phone can run commands on the machine this way.

A command has no keyboard input, stops after 10 minutes, and keeps the last 16 KB of its output.

## Session name

The phone shows the name you gave with `/name`, and the folder's name otherwise. You can also rename the session from the phone, in the conversation's menu, or with `/title` in `teskatl attach`.

## Model and reasoning level

You can change the session's model and reasoning level from a paired phone, or with `/model` and `/reasoning` in `teskatl attach`. The list holds the models Pi can use now. The current one comes first, then the ones you picked with `/scoped-models` or `enabledModels`, marked as favorites.

The change applies to this session only. Pi records it in the conversation and restores it when you resume, but your default model stays the same. Pi's terminal shows a message with the device's name, and the session log records where each change came from.

Pi reads the model before each request. If you change it during a turn, the answer being written finishes with the old model. The next request of that turn, usually after a tool call, uses the new one. Changing the model also sets the reasoning level to your Pi default for that model.

Teskatl sends each model's ID, name, provider name, context size, and whether it reads images and has reasoning levels. Keys, headers and provider addresses stay on the machine. If Pi has no credentials for a model, the change is refused.

## Other Pi extensions

Teskatl shows any extension's tools as ordinary tool calls. It does more for these.

### Questions from the agent

With [rpiv-ask-user-question](https://github.com/juicesharp/rpiv-mono), the agent can put a short questionnaire to you. It appears on the phone and in the terminal at the same time. The first answer wins, and the other side closes. You can pick options, type your own answer, add a note or decline. Every question needs an answer, as the extension accepts all or nothing.

Teskatl uses the events that this extension publishes for outside programs, so it depends on that contract and not on the package. Tested with version 2.16.0. Interrupting the turn from the phone closes the questionnaire.

An option can have a preview that the terminal shows. The extension does not send its content, so the phone only knows that there is one.

### Task list

With [rpiv-todo](https://github.com/juicesharp/rpiv-mono), clients get the agent's current list after each change, with each task's state and dependencies. The app hides the list once every task is completed. Teskatl reads it from the tool's result and from the conversation when a session is resumed. That is the format the extension documents for its own storage, not a promise to other programs. If it changes, the list stops appearing and nothing else breaks.

### Subagents and extension messages

A message that an extension shows in Pi's conversation also reaches clients, marked with the extension's name. Pi does not tell extensions about a message added while the agent is idle, so clients get that one at the start of the next turn.

[pi-subagents](https://github.com/nicobailon/pi-subagents) runs its children in `print` mode, so they do not show up as sessions. When a background child succeeds, that extension hides its notice in Pi as well. On the phone you see a new turn start, then the agent's reply. Failures are shown.

### Web search review

pi-web-access can open a page in the machine's browser to review search results (`workflow: "summary-review"`, off by default). That page is not a terminal dialog, so clients only see the `web_search` call running, with the page's address in its output if the browser did not open. The page has its own timeout and then continues without you.

## Files

A file sent by a client to the agent first lands in the daemon, which stores and checks it. The extension then copies it into `.teskatl/inbox/` in the working directory and checks the copy. The instruction cites the file by its relative path. Images are also passed inline when the model reads images. The extension writes a `.gitignore` in `.teskatl` so the inbox stays out of the repository.

In the other direction, the extension registers a `send_to_phone` tool. It takes a path, absolute or relative to the working directory, and a caption. The extension checks that the path is a regular file within the size limit and computes its checksum. The daemon then copies the file, compares size and checksum, and announces it to the session's clients. A file replaced between the two steps is refused.

By default the agent can send any file you can read, and Teskatl does not ask you first. The file goes to the devices you paired and to local Teskatl clients, nowhere else. To judge each send, use an extension that checks tool calls: the path and the caption are in the call's arguments. If the path goes through a link that leaves the working directory, the tool refuses it and names the real file, so the agent has to call again with the real path.

`TESKATL_SEND_CWD_ONLY=1` limits the tool to files inside the working directory. It does not stop an agent that can run commands, since it can copy a file there first.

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
| `TESKATL_SEND_MAX_SIZE` | largest file `send_to_phone` accepts, in bytes (default 64 MiB) |
| `TESKATL_SEND_CWD_ONLY=1` | limit `send_to_phone` to files inside the working directory |

The header of `adapters/pi/index.ts` is the reference for this list.
