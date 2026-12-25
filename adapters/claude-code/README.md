# Teskatl for Claude Code

This plugin lets you follow and drive a Claude Code session from an Android phone. The phone shows messages and tool calls as they happen, answers approval requests, sends instructions and interrupts a turn. The session stays in your terminal and you can keep typing there.

It needs the `teskatl` command and daemon on the same machine, and the Teskatl app on the phone. The plugin starts `teskatl bridge`, which talks to the daemon over a local Unix socket. The daemon sends the session to the devices you paired, and to nothing else.

```sh
claude plugin marketplace add /path/to/this/folder
claude plugin install teskatl@teskatl
```

The [documentation](https://github.com/Bornholm/teskatl/blob/main/docs/claude-code-adapter.md) covers approvals, limits and environment variables.
