# Development

## Requirements

- Go 1.27 or newer, for the daemon, the relay and the mobile core.
- Node.js, for the type checks and tests of the adapters. CI uses Node 26.
- For the app: JDK 21, the Android SDK and NDK 27.2.12479018 (see [android.md](android.md)).

## Make targets

```sh
make build        # build/bin/teskatl and build/bin/teskatl-relay
make relay        # build/bin/teskatl-relay only
make test         # go test ./...
make test-race    # go test -race ./...
make lint         # make neutral, gofmt check, go vet
make neutral      # no agent-specific names outside adapters/
make adapter-pi   # Pi extension: npm ci, tsc --noEmit, node --test
make adapter-claude-code   # same for the Claude Code plugin
make aar          # Android archive of the mobile core, then mobile/check-aar.sh
make dist VERSION=v0.2.0   # release archives in dist/, GNU tar required (see releasing.md)
make test-release           # tests of the versions derived from release tags
make test-release-apk       # release APK signing with a throwaway keystore (Android SDK, JDK, AAR)
```

`make` alone runs `lint` and `test`.

## Agent neutrality

The daemon, the local contract, the CLI and the mobile core must not know any agent (rule PF-09 of the specification). `make neutral` greps `cmd`, `internal`, `proto` and `mobile` for the names of the supported agents and for Pi-specific event and API names, and fails on a match. Anything specific to an agent belongs in its adapter under `adapters/`.

## Tests

- `go test ./...` covers the daemon, the protocols, the terminal client, the mobile core and the relay. Relayed paths run through a local `teskatl-relay`.
- `proto/testdata/` holds one golden file per message of the local contract. The Pi extension's fixtures in `adapters/pi/test/testdata/` are decoded strictly into the Go contract types by `adapters/pi/contract_test.go`, so a fixture that no longer matches the contract fails the Go tests.
- `mobile/testdata/` holds one JSON example per object of the mobile schema. `TestSchema` checks the code produces and reads them back unchanged. The Android tests use a copy (see [android.md](android.md#tests)).
- `internal/conformance` is a suite any adapter must pass. `internal/testadapter` is a scripted fake adapter that passes it without any agent.
- `adapters/pi/conformance_test.go` runs that suite against a real interactive Pi session in a pseudo-terminal. It uses your model provider account, so it only runs with `TESKATL_PI_CONFORMANCE=1` and needs `pi` and `script` in the `PATH`:

  ```sh
  TESKATL_PI_CONFORMANCE=1 go test ./adapters/pi -run TestPiConformance
  ```

- `adapters/claude-code` has the same kind of tests against a real interactive Claude Code, plus scenarios typed at its terminal. They use a temporary configuration and a fake Messages API server on `127.0.0.1`, so they need no account and spend no quota. They need `claude` and `script` in the `PATH`. With `TESKATL_CLAUDE_LOGS=<directory>`, a failed test leaves Claude Code's debug log and the bridge's log there:

  ```sh
  TESKATL_CLAUDE_CONFORMANCE=1 go test ./adapters/claude-code
  ```

  `claude plugin validate adapters/claude-code` also checks the plugin the way Claude Code loads it, with Claude Code's own types. `make adapter-claude-code` tests `hooks/register.ts` with a fake engine, and types it loosely, because those types are not in the repository.

When you run a daemon by hand during development, point it at throwaway paths so it does not touch your real one:

```sh
export TESKATL_SOCKET=/tmp/teskatl-dev/daemon.sock TESKATL_STATE=/tmp/teskatl-dev/state.db
teskatl daemon
```

## Continuous integration

`.github/workflows/ci.yml` runs on pushes to `main` and on pull requests, with no secrets. Pushing a tag only runs the release workflow ([releasing.md](releasing.md)).

- `make neutral`, `make lint`, `go test -race ./...`, `make test-release` and `make dist VERSION=v0.0.0-rc.1` (every published platform must build);
- `make adapter-pi` and `make adapter-claude-code`;
- `make aar`, then `./gradlew assembleDebug testDebugUnitTest`, then `make test-release-apk`.

The tests against a real Pi or Claude Code do not run in CI.

## Repository layout

| Path | Contents |
|---|---|
| `cmd/teskatl` | daemon and CLI |
| `cmd/teskatl-relay` | relay and rendezvous server |
| `proto` | local contract (JSONL), golden files |
| `internal/local` | Unix socket server |
| `internal/session` | session registry, logs, cursors |
| `internal/journal` | compressed log storage shared by the daemon and the mobile core |
| `internal/remote` | libp2p protocols for sessions and files |
| `internal/pairing` | short-code pairing |
| `internal/p2p` | libp2p host, mDNS, relay client and server, rendezvous |
| `internal/files` | storage of exchanged files |
| `internal/store` | bbolt state file |
| `internal/conformance`, `internal/testadapter` | adapter conformance suite, fake adapter |
| `internal/bridge` | connection to the daemon for adapters that cannot hold one (`teskatl bridge`) |
| `mobile` | gomobile core for the app |
| `adapters/pi` | Pi extension (TypeScript) |
| `adapters/claude-code` | Claude Code plugin (TypeScript) |
| `android` | Android app |
| `deploy/systemd` | systemd units for the daemon and the relay |
| `scripts` | release scripts |

Comments and messages in the code are in French.
