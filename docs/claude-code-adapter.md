# Claude Code plugin

The plugin in `adapters/claude-code` connects a Claude Code session to the Teskatl daemon. It is a mod, a set of function hooks that Claude Code runs in its own process. It listens to what the session does, translates it into the common model, and submits the instructions that come from phones.

It was tested with Claude Code 2.1.358. Function hooks are recent, so an older version may not load the plugin. An organization can also forbid plugins.

## Installing

The folder holds the plugin and a marketplace that lists it. The `teskatl` command must be in your `PATH`.

```sh
claude plugin marketplace add /path/to/teskatl/adapters/claude-code   # or /usr/share/teskatl/claude-code
claude plugin install teskatl@teskatl
```

Then start `claude` as usual. Each session you open in a terminal shows up on the phone, with the conversation so far. To try the plugin in one session only, run `claude --plugin-dir /path/to/teskatl/adapters/claude-code`.

Claude Code reads the plugin from that folder, so a package upgrade or a `git pull` updates it. An open session keeps the version it loaded: run `/reload-plugins` in it, at the terminal or from the phone. The conversation continues.

To remove it, run `claude plugin uninstall teskatl@teskatl`, then `claude plugin marketplace remove teskatl`.

`claude -p` and programs built on the Agent SDK are ignored, unless `TESKATL_HEADLESS=1` is set.

## The connection to the daemon

A mod cannot hold a socket open, so the plugin starts `teskatl bridge` next to each session. That process keeps the connection, buffers what the daemon has not logged yet, and reconnects. It starts the daemon under the same rules as the [Pi extension](pi-adapter.md#loading-the-extension), and leaves it alone if the systemd service is enabled.

Without the daemon, or if the bridge stops, Claude Code works as if the plugin were not there. A line under the prompt says what is wrong.

## Approvals

Teskatl does not approve or refuse anything by itself, and does not change Claude Code's permission rules. When Claude Code asks you about a tool call, the dialog opens in the terminal as usual and the request also reaches the phone. The first answer wins, and the other side closes. The phone can accept once or refuse. The other choices, such as "don't ask again", stay in the terminal.

A request that waits has no time limit. If the connection drops, it stays open in the terminal.

Requests are rare in auto mode, because Claude Code decides most of them itself. Your own `PermissionRequest` hooks run first, and what they decide never reaches the phone.

A plan to approve is not a yes or no. The phone says that the session waits for an answer in the terminal, and you have to answer there.

## Questions

When Claude asks questions with its `AskUserQuestion` tool, the dialog opens in the terminal and the questions also reach the phone. The first answer wins, and the other side closes. From the phone you can pick one or several options, write your own answer, add a note, or decline. If you decline, Claude is told so and carries on. Pressing Escape in the terminal interrupts the turn instead.

There is no time limit. In `dontAsk` mode, Claude Code refuses the tool itself, so no question is asked anywhere.

## Instructions

- During a turn, an instruction can steer the agent, which reads it after the current tool call, or wait for the end of the turn.
- An instruction that starts with `/` and names a command runs it, as in the terminal: `/compact`, `/clear`, your own commands and skills. The phone gets the text a command prints. A command that opens a screen shows it in the terminal only.
- The terminal shows `Prompt from the teskatl plugin` above what comes from the phone.
- After you press Escape or Ctrl+C in the terminal, Claude Code accepts nothing from a plugin until you type something there. The phone then gets a refusal that says so. Interrupting from the phone does not have this effect.

`/clear`, `/resume` and `/branch` open another session on the phone, linked to the previous one.

## Shell commands

An instruction that starts with `!` is a shell command, as in the terminal. The plugin runs it with your `$SHELL` in the session's folder. The phone shows its output and can interrupt it. Claude reads the output with your next instruction, or during the current turn, and does not answer it. With `!!`, Claude never sees the command.

**The command runs as you typed it.** Claude Code's permission rules, its sandbox and auto mode only apply to what the agent does. Anyone who holds a paired phone can run commands on the machine this way.

A command has no keyboard input, stops after 10 minutes, and keeps the last 16 KB of its output. These commands are missing from the history sent when a conversation is resumed on a daemon that had not followed it.

## Model and reasoning level

You can change the model and the reasoning level from the phone. The models are the ones the `/config` menu offers, by alias: `sonnet`, `opus`, `haiku`, `default` and so on. The phone then shows the model that the alias stands for. If your organization sets the model, the list has only the current one.

**Claude Code also keeps your choice as the default for new sessions**, as it does for `/model` and `/effort`. A plugin has no way to change it for one session only, so the app says so on the model screen.

The reasoning level shows after the first request of a session, because Claude Code does not give it before. During a turn, a new model serves from the next request, and a new level waits for the end of the turn. If `CLAUDE_CODE_EFFORT_LEVEL` is set where Claude Code runs, it wins: the level stays as it is, and the phone gets a refusal.

## Files and images

You can attach files to an instruction, or share a screenshot from another Android app and pick the session. The daemon checks the file, then the bridge copies it into `.teskatl/inbox/` in the session's working directory. A `.gitignore` in `.teskatl` keeps it out of the repository. If Claude Code refuses the instruction, the copy is removed.

A plugin cannot attach an image to a prompt, so the instruction gives the file's path and Claude opens it with its `Read` tool. A slash command does not take attachments.

In the other direction, the plugin gives Claude a `send_to_phone` tool. Ask for a file, such as a screenshot or a report, and it appears in the conversation on the phone, where you can open or save it. Files that Claude sends with its own `SendUserFile` tool, which reach the Claude app only, are copied to Teskatl too. The daemon keeps a copy of the file until it expires or the session ends.

`send_to_phone` goes through your permission rules like any other tool, so Claude Code may ask before the first use. To stop the question, allow `mcp__teskatl__send_to_phone`. A path inside the working directory that leads elsewhere through a symbolic link is refused, and Claude has to name the real file.

## Session name

The phone shows the name you gave with `/rename`, and the folder's name otherwise. You can also rename the session from the phone, in the conversation's menu. Claude Code runs a plugin's `/rename` between turns, so a name given during a turn appears when the turn ends. A session already open when the plugin loads shows its name at the next prompt.

## Not supported yet

- Images pasted in the terminal. They show as `[image]`.
- Approving a plan from the phone.
- The task list. Claude Code turns its task tools off by default.
- What happens inside a subagent. You see the call that starts it and its result. Its approval requests do reach the phone.
- Dates in the history sent when a conversation is resumed. Claude Code does not give them to plugins. That history starts at the last compaction, and leaves out the instructions given during a turn.

## Environment variables

| Variable | Effect |
|---|---|
| `TESKATL_SOCKET` | daemon socket path |
| `TESKATL_BIN` | `teskatl` command to use (default `teskatl`) |
| `TESKATL_NO_SPAWN=1` | never start the daemon |
| `TESKATL_SPAWN=systemd` | start the systemd user service instead of a detached daemon |
| `TESKATL_DISABLE=1` | disable the plugin |
| `TESKATL_HEADLESS=1` | also follow sessions that have no terminal |
| `TESKATL_BRIDGE_LOG` | log file of the bridge |
