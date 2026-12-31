# Android app

The app is written in Kotlin with Jetpack Compose. It drives the agent sessions of one or more Teskatl machines. Networking, pairing, local history and the send queue live in the Go core, bound with gomobile (package `org.teskatl.core.mobile`, API in [mobile-schema.md](mobile-schema.md)). The app needs Android 8.0 (API 26) or newer. The UI is in French and English.

Signed APKs are attached to each [GitHub release](https://github.com/Bornholm/teskatl/releases). The sections below cover building it yourself.

## Mobile core (AAR)

The core archive is not committed. Build it at the repository root, then copy it into `android/app/libs/`, which git ignores:

```sh
make aar                                   # builds build/android/teskatl.aar
cp build/android/teskatl.aar android/app/libs/teskatl.aar
```

`make aar` needs Go, the Android SDK and the NDK. It reads `ANDROID_HOME` (default `~/Android/Sdk`) and `ANDROID_NDK_HOME` (default NDK 27.2.12479018 under the SDK). The archive holds arm64-v8a (phones) and x86_64 (emulator) libraries. `make aar` then runs `mobile/check-aar.sh`, which checks both ABIs, 16 KiB page alignment and the expected Java API.

Without `android/app/libs/teskatl.aar`, Gradle stops at configuration with a message that repeats these two commands. After a change in `mobile/`, rebuild the archive and copy it again.

## Variants

| Variant | Repository | Use |
|---|---|---|
| `debug`, `release` | `GoTeskatlRepository`, on the Go core | real use |
| `demo` | `FakeTeskatlRepository`, fake data, no network | demos; installs next to the others (`org.teskatl.app.demo`) |

```sh
cd android
./gradlew assembleDebug        # app/build/outputs/apk/debug/app-debug.apk
./gradlew assembleDemo
```

## Signing the release variant

The release variant is signed with a release key kept outside the repository. Gradle reads the keystore and its passwords from the environment or from Gradle properties (`-P`, or `~/.gradle/gradle.properties`):

| Environment variable | Gradle property | Value |
|---|---|---|
| `TESKATL_ANDROID_KEYSTORE` | `teskatl.keystore` | keystore path |
| `TESKATL_ANDROID_KEYSTORE_PASSWORD` | `teskatl.keystorePassword` | keystore password |
| `TESKATL_ANDROID_KEY_ALIAS` | `teskatl.keyAlias` | key alias |
| `TESKATL_ANDROID_KEY_PASSWORD` | `teskatl.keyPassword` | key password, the keystore password by default |

Gradle only checks this configuration when a task produces a release APK or bundle (`assembleRelease`, `build`, `bundleRelease`); debug builds ignore it. A keystore that cannot be found, or given without a password or an alias, then stops the build with a message. Without a keystore, the same tasks warn that the release output will be unsigned: `./gradlew assembleRelease` builds `app/build/outputs/apk/release/app-release-unsigned.apk`. The release variant is never signed with the debug key.

`make test-release-apk` checks this end to end with a throwaway keystore (see [releasing.md](releasing.md#testing-the-release-scripts)).

### Creating the release key

Do this once and keep the key safe. Android refuses an update signed with another key, and a lost key forces users to uninstall the app.

```sh
keytool -genkeypair -keystore teskatl-release.p12 -storetype PKCS12 \
  -alias teskatl -keyalg RSA -keysize 4096 -validity 10000 \
  -dname "CN=Teskatl"
```

The file never goes into the repository; `*.jks`, `*.p12` and `*.keystore` are ignored. For GitHub releases, set the secrets and the variable listed in [releasing.md](releasing.md):

```sh
base64 -w0 teskatl-release.p12            # secret ANDROID_KEYSTORE_BASE64
keytool -list -v -keystore teskatl-release.p12 -alias teskatl \
  | sed -n 's/.*SHA256: //p'              # variable ANDROID_SIGNING_CERT_SHA256
```

## Tests

```sh
./gradlew testDebugUnitTest           # JVM and Robolectric tests
./gradlew recordRoborazziDebug        # regenerates the screenshots in src/test/screenshots
```

JVM tests do not load the native library. The test application (`src/test/resources/robolectric.properties`) uses the fake repository, and `GoTeskatlRepository` is tested against a simulated core. The schema's JSON examples (`mobile/testdata/`) are copied into `src/test/resources/facade/` and decoded by `WireTest`. Copy them again when the schema changes; `TestAndroidCopies` fails if a copy differs. `go test ./mobile -update` writes both copies of `history_cuts.json` and `history_packed.json`.

## Session list

The magnifier in the top bar opens a search. Every word must appear in the session's name, directory, agent, model or ID, ignoring case and accents. From five sessions on, chips filter by agent, when there is more than one, and by what the session is doing. The header then says how many active sessions are shown out of the total. The filter lasts until you leave the machine's screen.

## Conversations

A conversation opens on its latest events. `TimelineSource` reads the end of the local history, enough to fill about 30 lines, then follows new events from the last number read. Scrolling up loads older pages. If a read fails, the conversation says so and offers to retry.

Consecutive successful tool calls fold into one line. A running, refused or failed call keeps its own line, with the reason of the failure.

Start an instruction with `!` to run a shell command on the machine, for example `!git status`. A line above the field reminds you that it runs without the agent's permission checks. See the pages on [Pi](pi-adapter.md#shell-commands) and [Claude Code](claude-code-adapter.md#shell-commands).

A banner under the header says when the agent still runs an older Teskatl adapter than its machine, and gives the command to send: `/reload-plugins` for Claude Code, `/reload` for Pi.

### Questions, tasks and terminal dialogs

These screens depend on fields of the session (see [mobile-schema.md](mobile-schema.md)). A session without them looks the same as before.

- **Questions.** A banner in the conversation opens the answer screen (`ui/questions/`). The app sends all the answers together, once. It never queues an answer, and offline the screen is read only. After an unknown result it asks the machine whether the questions are still open before it lets the user send again. The draft is stored in `app-data.json`, so it survives a rotation, a trip back to the conversation or the end of the process.
- **Tasks.** A line under the header shows the count and the current task. Tap it for the whole list.
- **Terminal dialogs.** A banner says that the agent waits for an answer in its terminal. The phone cannot answer it.
- **Extension messages.** They carry the name of the extension.

A session that waits for an answer comes first in the list.

### Model and reasoning level

The current model and its reasoning level sit next to the destination, above the input field. If the session allows changing them, a tap opens the model screen (`ui/models/`). Offline, or without the capability, the name stays there as plain text.

The screen shows the reasoning levels, the current model, the last five models picked on this phone for this agent, the ones picked in the agent's own settings, then the rest by provider. The machine runs the search and sends 100 models at a time. A daemon that does not know the request never answers, so the screen says after 5 seconds that the machine is slow, and after 30 that the list did not arrive.

If the agent keeps the choice for its next sessions (`model_default`), the screen says so. The app sends a change once. After an unknown result it reads the current model again from the machine and sends nothing. If an image is attached and the new model does not read images, a line above the attachments says so.

## Updates

The app asks GitHub for the latest release when it opens, at most once a day. When there is a newer one, the machine list and the settings offer to install it. "Later" hides the offer from the machine list until the next release. The settings (About) can also check at once, or turn the daily check off.

The app downloads the APK only when you ask, into `cache/updates/`. It compares the size and the SHA-256 digest with the ones GitHub publishes, and checks that the file is Teskatl in a newer version. Android then checks the signature and asks you to confirm. The first time, it also asks you to allow Teskatl to install apps. Machines, history and settings are kept, and the background service starts again after the update.

These requests are the only ones the app makes besides your machines and relays. They send nothing about you, but GitHub sees the phone's IP address, as with any download.

Local builds have no updates: without `-PversionCode`, the code is 1, and Android would refuse a release signed with another key. Pre-releases are never offered. This only covers the app: the daemon and the agent extensions are updated on the machine.

## Background and notifications

The Go core belongs to the app process (`TeskatlApplication`). The UI and the service share the single instance. The foreground service `LinkService` only keeps the process and its network alive with the screen off, with an ongoing notification that shows the link state and a "Stop" action.

- It runs when a machine is paired and the "Stay connected in the background" setting is on. Android forbids starting it from the background, so it starts when the app opens or when the phone boots.
- Its type is `remoteMessaging` (Android 14 and later), because the phone relays a conversation with an agent running on another machine. This type has no duration cap, whereas `dataSync` is limited to 6 hours per 24 since Android 15 (`Service.onTimeout`). It will need a justification in the Play console.
- If Android ends the service (`onTimeout`) or the user taps "Stop", the service stops at once. After a timeout, a notification explains why. Following resumes the next time the app opens.
- With the "Start with the phone" setting, `BOOT_COMPLETED` arrives after the first unlock, and only if the app has been opened once. Android 15 forbids this start for the `dataSync`, `camera`, `mediaPlayback`, `phoneCall`, `mediaProjection` and `microphone` types, not for `remoteMessaging`. A refusal is recorded and shown in the settings.
- On Android 13 and later, the app asks for the notification permission once, after the first pairing. If refused, the settings offer to grant it. Without it the service runs but its notification does not show.
- A foreground service keeps network access during Doze. Some manufacturers still kill background apps, so the settings open Android's battery optimization page. The app does not request the exemption directly (`REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`), which Google Play reserves for specific cases.

Notifications (`notifications/`) cover approval requests, agent questions, terminal dialogs, turn ends, turn failures and received files, grouped by session. Questions and terminal dialogs share a channel and a setting. The other types each have their own.

- They follow the per-type, per-machine and per-session settings.
- The session on screen is not notified, and its notifications are cleared when it shows.
- An approval request or a question settled elsewhere removes its notification.
- The Accept and Deny actions only exist when lock screen content is set to "Full". They require unlocking (Android 12 and later) and go through the same path as the UI. The notification then shows the actual result.
- Tapping a notification opens its conversation, the approval request detail or the answer screen. A question cannot be answered from the notification.
- Approval requests, questions and terminal dialogs come from the session list, polled every 5 seconds. Other notifications come from following live sessions, from the last known sequence number, so an event replayed from history is never notified.

### Limitation: no push wake-up

Push wake-up (FCM or UnifiedPush, F16-13 to F16-15 in the specification) is not implemented and not decided. Nothing happens while the process is not running:

- the app was force-stopped, or killed by a manufacturer's battery manager;
- the service was stopped with "Stop", by an Android timeout, or its setting is off;
- the boot start was refused, or the phone has not been unlocked since boot.

In these cases, pending approval requests and events show up the next time the app opens. Turn ends that happened in the meantime are not notified after the fact.

## Reaching a machine outside the local network

Pairing by QR code is enough. The QR code carries enough addresses to reach the machine once. The machine then sends its addresses, relays and rendezvous servers, which the core keeps to find it later. Pairing by code alone looks for the machine over mDNS and through the relays set in the app (Settings, Network, "Relays"). On every connection the machine sends its current relays and rendezvous servers, which replace the ones the phone knew for it.

The "Relays" screen takes the address of a [relay site](relay.md#site-address), such as `https://relay.example.org`. The core reads the site before the app stores the address, and the screen shows the relay addresses it gave or why it failed. An address that fails can still be added, for example offline, unless it is malformed. A multiaddr also works. An address added there serves as relay and rendezvous server. Older settings that used one server for one role keep it. A change applies at once, without closing open connections.

## Forgetting a machine, revoking this phone

When a machine is reachable, its settings offer "Request revocation". The machine removes this phone's access only, confirms, and the phone forgets it (history, drafts, received files). "Forget" offers the same request. Offline, the machine is only forgotten on the phone, and access has to be removed on the machine (`teskatl devices revoke`).

## App data

- `files/core/`: core state (phone identity, machines, history, send queue, transfers).
- `files/app-data.json`: settings, drafts of instructions and answers, the models picked last, the latest known release, per-machine muted notifications (DataStore), and the IDs of the last 200 approval decisions taken on this phone, so they read "this phone" in the log. An older decision reads like one from another device with the same name.
- `files/outgoing/`: private copies of attachments and shared content. A copy is deleted once the machine has verified the upload, when the attachment is removed or dropped, on purge, and when the machine is forgotten. A failed upload keeps its copy so it can be retried.
- `files/received/<machine>/`: files received from agents. A file deleted from the phone stays in the conversation and can be downloaded again while the machine keeps it.
- `files/core-options.json` (optional, for testing): core options (the `options` object of [mobile-schema.md](mobile-schema.md#options-input-of-open)), on top of the settings.

The device name proposed to machines is the phone model unless changed in the settings. A change applies at once. Each machine gets it at its next connection, unless its owner renamed the device on their side.
