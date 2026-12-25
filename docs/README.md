# Teskatl documentation

## Using Teskatl

- [Installation](install.md): Arch and Debian packages, release archives, building from source, the systemd user service, default paths.
- [Configuration](configuration.md): `teskatl init`, relays and rendezvous servers, daemon options, environment variables.
- [Command line](cli.md): every `teskatl` command, and the terminal client that stands in for a phone.
- [Pi extension](pi-adapter.md): loading the extension, what it shows of other extensions, files sent to and from the agent.
- [Claude Code plugin](claude-code-adapter.md): installing the plugin, approvals, what is not supported yet.
- [Android app](android.md): building, signing, background service, notifications, data stored on the phone.
- [Hosting a relay](relay.md): running `teskatl-relay` on a public server.
- [Troubleshooting](troubleshooting.md)

## Contributing

- [Architecture](architecture.md): components, the two protocols, how agents stay interchangeable.
- [Mobile core API](mobile-schema.md): the gomobile API and JSON schema the Android app uses.
- [Development](development.md): building, tests, lint, adapter conformance.
- [Releasing](releasing.md): tags, the release workflow, signing secrets.
- [Design notes](design/README.md): Android theme, design tokens, screens.

## In French

These two documents were written in French during development and are not translated.

- [spec.fr.md](spec.fr.md): the functional specification. Feature IDs such as F-11 or DO-04, cited in the code and in these docs, come from it.
- [plan.fr.md](plan.fr.md): the implementation plan, with what is done and what remains.

The program's own messages (CLI help, output, logs) are in French as well. These docs quote them as they are.
