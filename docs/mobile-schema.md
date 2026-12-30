# Mobile core: API and JSON schema

The mobile core is the Go package `mobile/`, bound to Kotlin with gomobile. This document describes its API and the JSON it exchanges with the Android app.

Schema version: 1 (`Mobile.SchemaVersion`). The files in [`mobile/testdata/`](../mobile/testdata/) give one example of each object. `TestSchema` checks that the code produces them and reads them back unchanged.

## Conventions

- Field names are snake_case. An optional field may be missing, in which case it takes its default value (empty string, 0, false, empty list, null).
- Readers ignore unknown fields. On the Kotlin side: `Json { ignoreUnknownKeys = true; explicitNulls = false; coerceInputValues = true }`, with `@SerialName` on every field.
- Dates are RFC 3339 in UTC, with or without fractional seconds (`2026-12-21T09:30:00Z`). Sequence numbers are positive integers (`Long` in Kotlin).
- Enum values are strings. Readers must tolerate an unknown value, since the daemon contract can add some.
- `arguments`, `extra` and `tool_call.arguments` are free JSON (`JsonElement`).

Changes to the schema are additive. A field, a method or an enum value can be added; nothing is renamed or removed without bumping the schema version. New callbacks go into a new listener interface, because adding a method to an existing gomobile interface breaks every Kotlin implementation.

## Errors and failure reasons

A failing method throws a Java exception whose message is `[code] message`. `Mobile.codeOf(message)` extracts the code. The message is for diagnostics only; the UI does not show it.

A functional refusal is not an exception. The JSON result describes it with a `failure`:

```json
{"code": "machine_unreachable", "message": "lien non établi"}
```

Codes from the daemon contract (`proto`, `Code*` constants) pass through unchanged: `bad_request`, `unknown_session`, `session_ended`, `session_unavailable`, `capability_missing`, `agent_rejected`, `terminal_input_required`, `not_confirmed`, `command_timeout`, `approval_resolved`, `unknown_approval`, `turn_ended`, `unauthorized`, `internal`, and others. The phone adds its own (constants of `Mobile`):

| Code | Meaning |
|---|---|
| `machine_unreachable` | Machine unreachable or phone offline. The command did not leave. |
| `result_unknown` | The connection dropped after sending and before the final acknowledgement. Nothing is resent automatically. |
| `unknown_machine` | No paired machine has this ID. |
| `not_supported` | Planned but not supported yet (none at the moment). |
| `closed` | The core is closed. |
| `unknown_command` | No command of this phone has this ID. |
| `command_in_flight` | Command being transmitted. It can be neither deleted nor retried. |
| `storage` | Local history unreadable or unwritable. After a failed compaction it can mean the history is unusable; close and reopen the core. |
| `bad_code` | Malformed code or QR code. |
| `machine_not_found` | No machine announces itself under this code, or the QR code's machine does not answer. |
| `pairing_busy` | The machine already has a pairing in progress. |
| `pairing_refused` | The machine refused the pairing. |
| `pairing_failed` | Pairing exchange interrupted or invalid. |
| `relay_bad_address` | Relay address malformed, or `http://` (HTTPS is required). |
| `relay_name_not_found` | The relay site's name does not exist. |
| `relay_no_answer` | No network, or the relay site is unreachable, too slow or failing. |
| `relay_certificate` | The relay site's certificate was refused. |
| `relay_no_document` | The site answers but has no relay document. |
| `relay_invalid_document` | The site's relay document is unusable: malformed, too large, without a usable address. |
| `unknown_transfer` | No transfer of this phone has this ID. |
| `source_unavailable` | Local file to send is unreadable, missing or modified. |
| `destination_refused` | Download destination impossible: existing file (nothing is overwritten), missing directory. |
| `transfer_in_use` | Transfer attached to an instruction that has not left. It can be neither removed nor attached again. |
| `attachment_failed` | An attachment of the instruction failed, was cancelled or removed. The instruction does not leave. |
| `attachment_pending` | Steering (`steer`) with an attachment not verified yet. |

The machine's refusals on a file pass through unchanged: `file_too_large`, `quota_exceeded`, `no_space`, `checksum_mismatch`, `size_mismatch`, `unknown_file`, `file_unavailable`, `capability_missing`, and others.

## API

The Java package is `org.teskatl.core.mobile`. Package functions are static methods of `Mobile`. `Core` methods that talk to a machine block for up to about thirty seconds, so call them off the main thread (`Dispatchers.IO`).

| Go | Java | Returns |
|---|---|---|
| `Open(stateDir, deviceName, optionsJSON string, l Listener) (*Core, error)` | `Mobile.open(String, String, String, Listener)` | the core |
| `NewCommandID() string` | `Mobile.newCommandID()` | a fresh command ID |
| `CodeOf(message string) string` | `Mobile.codeOf(String)` | an error's code |
| `(*Core) Close() error` | `close()` | |
| `(*Core) SetListener(l Listener)` | `setListener(Listener)` | |
| `(*Core) Status() string` | `status()` | `status` |
| `(*Core) DeviceID() string` | `deviceID()` | the phone's network identity |
| `(*Core) SetDeviceName(name string) error` | `setDeviceName(String)` | `bad_request` if empty |
| `(*Core) SetNetworkAvailable(bool)` | `setNetworkAvailable(boolean)` | |
| `(*Core) SetForeground(bool)` | `setForeground(boolean)` | |
| `(*Core) Reconnect(machineID string) error` | `reconnect(String)` | |
| `(*Core) Machines() (string, error)` | `machines()` | array of `machine` |
| `(*Core) RenameMachine(machineID, name string) (string, error)` | `renameMachine(String, String)` | `machine` |
| `(*Core) ForgetMachine(machineID string) error` | `forgetMachine(String)` | |
| `(*Core) RequestRevocation(machineID string) error` | `requestRevocation(String)` | the machine revokes the phone, then the phone forgets it; needs a connected machine |
| `(*Core) Pair(input string) (string, error)` | `pair(String)` | `pair_result` |
| `(*Core) CancelPairing()` | `cancelPairing()` | |
| `(*Core) ResolveRelay(address string) (string, error)` | `resolveRelay(String)` | `relay`; reads the site now, up to 10 seconds |
| `(*Core) SetRelays(relaysJSON, rendezvousJSON string) error` | `setRelays(String, String)` | `bad_request` if an address is malformed |
| `(*Core) Relays() (string, error)` | `relays()` | array of `relay`, without network |
| `(*Core) Sessions(machineID string) (string, error)` | `sessions(String)` | array of `session` |
| `(*Core) RefreshSessions(machineID string) error` | `refreshSessions(String)` | |
| `(*Core) PendingApprovals() (string, error)` | `pendingApprovals()` | array of `pending_approval` |
| `(*Core) Follow(machineID, sessionID string) error` | `follow(String, String)` | |
| `(*Core) Unfollow(machineID, sessionID string) error` | `unfollow(String, String)` | |
| `(*Core) History(machineID, sessionID string, afterSeq, limit int64) (string, error)` | `history(String, String, long, long)` | `history_page` |
| `(*Core) HistoryBefore(machineID, sessionID string, beforeSeq, limit int64) (string, error)` | `historyBefore(String, String, long, long)` | `history_page` |
| `(*Core) HistoryContext(machineID, sessionID string, beforeSeq int64) (string, error)` | `historyContext(String, String, long)` | `history_page` |
| `(*Core) LastSeq(machineID, sessionID string) (int64, error)` | `lastSeq(String, String)` | last sequence number kept |
| `(*Core) SendInstruction(machineID, sessionID, commandID, text, delivery, targetTurn string) (string, error)` | `sendInstruction(String ×6)` | `command` |
| `(*Core) Commands(machineID, sessionID string) (string, error)` | `commands(String, String)` | array of `command` |
| `(*Core) Outbox() (string, error)` | `outbox()` | array of `command` |
| `(*Core) DeleteCommand(commandID string) error` | `deleteCommand(String)` | |
| `(*Core) RetryCommand(commandID, newCommandID string) (string, error)` | `retryCommand(String, String)` | `command` |
| `(*Core) ReplyApproval(machineID, sessionID, approvalID, decision, commandID string) (string, error)` | `replyApproval(String ×5)` | `approval_result` |
| `(*Core) Interrupt(machineID, sessionID, turnID, commandID string) (string, error)` | `interrupt(String ×4)` | `interrupt_result` |
| `(*Core) AnswerQuestions(machineID, sessionID, questionnaireID, answerJSON, commandID string) (string, error)` | `answerQuestions(String ×5)` | `question_result` |
| `(*Core) Models(machineID, sessionID, query string, offset, limit int64) (string, error)` | `models(String, String, String, long, long)` | `models_page` |
| `(*Core) SetModel(machineID, sessionID, modelID, commandID string) (string, error)` | `setModel(String ×4)` | `change_result` |
| `(*Core) SetReasoning(machineID, sessionID, level, commandID string) (string, error)` | `setReasoning(String ×4)` | `change_result` |
| `(*Core) SetTitle(machineID, sessionID, title, commandID string) (string, error)` | `setTitle(String ×4)` | `change_result` |
| `(*Core) Interrupting(machineID, sessionID string) (string, error)` | `interrupting(String, String)` | turn being interrupted, or `""` |
| `(*Core) StorageUsage() (string, error)` | `storageUsage()` | `storage` |
| `(*Core) PurgeMachineHistory(machineID string) error` | `purgeMachineHistory(String)` | |
| `(*Core) PurgeHistory() error` | `purgeHistory()` | |
| `(*Core) SendFile(machineID, sessionID, path, name, mimeType string) (string, error)` | `sendFile(String ×5)` | `transfer` (upload, `queued`) |
| `(*Core) SendInstructionWithFiles(machineID, sessionID, commandID, text, delivery, targetTurn, transferIDsJSON string) (string, error)` | `sendInstructionWithFiles(String ×7)` | `command` |
| `(*Core) DownloadFile(machineID, transferID, destDir string) (string, error)` | `downloadFile(String ×3)` | `transfer` (download, `queued`) |
| `(*Core) CancelTransfer(transferID string) error` | `cancelTransfer(String)` | |
| `(*Core) ResumeTransfer(transferID string) (string, error)` | `resumeTransfer(String)` | `transfer` |
| `(*Core) RemoveTransfer(transferID string, deleteLocalFile bool) error` | `removeTransfer(String, boolean)` | |
| `(*Core) Transfers(machineID, sessionID string) (string, error)` | `transfers(String, String)` | array of `transfer` |
| `(*Core) Transfer(transferID string) (string, error)` | `transfer(String)` | `transfer` |
| `(*Core) SetTransferListener(l TransferListener)` | `setTransferListener(TransferListener)` | |

Empty arguments default to: `commandID` (random), `delivery` (`standard`), `sessionID` of `replyApproval` (looked up among pending requests), `turnID` of `interrupt` (the known current turn), `name` of `sendFile` (base name of the path), `mimeType` (guessed from the name), `transferIDsJSON` (no attachment), `machineID` of `downloadFile` (the transfer's machine), `machineID` and `sessionID` of `transfers` (all). `limit` is 100 when zero, 1000 at most.

Notes on some methods:

- `setDeviceName` changes the phone's name at once. Each machine gets it at its next connection (`client_hello.device_name`) and shows it in `teskatl devices list`, unless the machine's owner renamed the device. The core does not store it, so pass it again to `open`.
- `resolveRelay` checks what the user typed: a site (`https://relay.example.org`, `relay.example.org`) or a multiaddr. It changes no setting. It only throws `closed`; every other problem is in `failure`, including a malformed address.
- `setRelays` replaces the phone's own relays and rendezvous servers without reopening the core. Each argument is a JSON array of strings in the same forms as `relays` and `rendezvous` in `options`, or `""` for none. Give a site to both. The next search or connection uses the new lists, open connections stay as they are, and the core reads the sites in the background. The core does not store the lists, so pass them to `open` again next time.
- `requestRevocation` sends `revoke_self` on the session stream. The machine revokes this phone only, confirms and closes its streams. The phone then forgets the machine as `forgetMachine` does and emits `onMachines`. Errors are `unknown_machine`, `machine_unreachable` (offline, nothing changes) and `result_unknown` (the answer was lost; call again after reconnecting). Other administration requests are refused to devices (`bad_request`).
- `cancelPairing` makes `pair` return at once with outcome `cancelled`, even during the encrypted exchange. Pending `onPairingStep` calls of a cancelled pairing are dropped, and those of a previous pairing are not delivered once the next one has started.
- `unfollow` unsubscribes the session on the machine.
- `retryCommand` creates the new command before removing the old one. If it fails, the old one stays.

### Callbacks (`Listener`)

Callbacks arrive on a single Go thread of the core, in the order of the changes. They must not block or call `close()`. No callback runs after `close()` returns. The running one is awaited (5 seconds at most) and pending ones are dropped, so the listener can be released as soon as `close()` returns. The JSON objects are described further down.

| Method | When |
|---|---|
| `onMachines(machinesJSON)` | After every change to the machine list or to a machine: pairing, rename, forget, link state, counters. Full list. |
| `onLinkState(machineID, state, detail)` | The link state with a machine changed. |
| `onSessions(machineID, sessionsJSON)` | A machine's session list changed. Full list. |
| `onEvent(machineID, sessionID, eventJSON)` | An event of a followed session has just been stored. |
| `onFollowEnded(machineID, sessionID, failureJSON)` | Following stops for good (session unknown to the machine, and so on). |
| `onCommand(commandJSON)` | An outgoing command changed state, or was removed (`deleted`). |
| `onInterrupting(machineID, sessionID, turnID)` | Interrupt requested (`turnID`) or observed (`""`). A pending interrupt is also closed with `""` when its session leaves the list. |
| `onPairingStep(step)` | Step of the current pairing: `code_read`, `machine_found`, `secure_exchange`, `registration`. |

Transfers have their own callback interface, `TransferListener`, set with `setTransferListener`. That way `Listener` stays unchanged and existing Kotlin implementations still compile. Its callbacks go through the same thread, in order, with those of `Listener`.

| Method | When |
|---|---|
| `onTransfer(transferJSON)` | A transfer was created (upload, file offered by the agent), changed state or progress (at most four times per second), or was removed (`deleted`). |

### Files

1. Upload to the agent. `sendFile(m, s, path, name, mime)` computes size and checksum, creates a `to_agent` transfer and sends it as soon as the machine is connected. The file only reaches the agent attached to an instruction: `sendInstructionWithFiles(m, s, commandID, text, delivery, targetTurn, "[\"t-…\"]")`, with empty text for a file alone. The instruction waits in the queue until the machine has verified its attachments (F14-11), then leaves with them. If one fails or is cancelled, the instruction becomes `failed` (`attachment_failed`) and `retryCommand` resends it with its attachments. `path` must stay readable and unchanged until verification; a private copy in the app's storage works.
2. Download. A file offered in a followed session (`follow`) becomes a `to_client` transfer in state `offered` (`onTransfer`). `downloadFile(m, t, dest)` fetches it into `dest`, which is either an existing directory (sanitized file name, suffixed ` (1)` if taken) or a new file path in an existing directory. Nothing is overwritten. The content is written separately in the state directory, checked (size and checksum), then moved into place. `local_path` is only set after verification.
3. Disconnects. A transfer in progress moves to `suspended` and resumes on its own at reconnection, where it stopped (byte received by the machine for an upload, bytes already written for a download). Closing the core stops transfers without changing their state; they resume at the next `open`.
4. `cancelTransfer` stops a transfer in progress (`cancelled`, partial data deleted). A transfer that has just completed keeps its outcome (`verified`). `resumeTransfer` restarts a `failed` or `cancelled` transfer. `removeTransfer(t, deleteLocalFile)` removes it from the list and deletes the downloaded file if asked. One exception: on a received file (`to_client`, `verified`), `deleteLocalFile` set to true deletes the file but keeps the transfer, as `deleted_locally`, so it can be downloaded again; a second `removeTransfer` removes it. If deletion fails (`destination_refused`), the transfer goes back to `verified`, with its path. `removeTransfer` only acts on the phone. An upload already verified stays on the machine. It belongs to the session, other clients see it and can fetch it, and an instruction may still cite it. The machine deletes it when it expires (7 days by default) and counts it in its quota until then. The contract has no delete request.

The bytes go through the machine's file stream (`/teskatl/file/1`), separate from the session stream, so a large transfer delays neither events nor commands. Limits (size, quota, the session's `file_upload` capability) are the machine's.

### Following a session without loss or duplicates

1. Read the last page with `historyBefore(m, s, 0, limit)`. Fold the events of `historyContext(m, s, firstSeq)` before it, where `firstSeq` is the first number of the page. This works offline. Read older pages the same way, on demand.
2. Call `follow(m, s)`. The core subscribes on the machine after the last number kept (`lastSeq`), stores each event received, then delivers it through `onEvent`. After a disconnect it resumes on its own from the last number.
3. On the Kotlin side, only keep `onEvent` numbers strictly greater than the last one emitted. Reading one more history page after `follow` covers what may have been stored between the two steps.

Sequence numbers increase but can skip. The machine and the core drop events that a later one replaces: the `message_delta` of a message whose `message_ended` carries the content, and a `tool_call_updated` followed by a newer one. Do not treat a skipped number as missing history. Only a `history_gap` event means that. An event already received can also be absent from a later read of the same page; the folded state is the same.

After a purge, a followed session starts again from the beginning of the machine's log. Numbers already seen are filtered by the same rule.

## Objects

### `options` (input of `open`)

```json
{"listen_addrs": [], "rendezvous": ["/dns4/…/p2p/…"], "relays": ["/dns4/…/p2p/…"], "mdns": true, "force_relay": false,
 "session_poll_ms": 5000, "command_timeout_ms": 60000, "app_version": "0.1.0", "log_level": "warn"}
```

Every field is optional, and an empty string means `{}`. `mdns` defaults to true. `rendezvous` and `relays` take multiaddrs or relay sites (`https://relay.example.org`). `rendezvous` is used to find a machine by its code alone; `relays` gives relays to reach it afterwards, on top of the ones it announces. To pair by code outside the local network, give both (a `teskatl-relay` serves both at the same address). An invalid relay address makes `open` fail (`bad_request`). The log goes to standard error, so to logcat.

### `relay`

What a relay address gives. Examples: [`relay_resolved.json`](../mobile/testdata/relay_resolved.json) and [`relay_failed.json`](../mobile/testdata/relay_failed.json).

| Field | Type | Meaning |
|---|---|---|
| `address` | string | Canonical form of the input (`relay.example.org` becomes `https://relay.example.org`), to store in the settings. The input itself if it is malformed. |
| `kind` | string | `url` for a site, `multiaddr` for a libp2p address. Missing if the address is malformed. |
| `relays` | strings | Multiaddrs of the relays. |
| `rendezvous` | strings | Multiaddrs of the rendezvous servers. |
| `fetched_at` | date | When the site last gave a valid document. Missing for a multiaddr, or if it never did. |
| `checked_at` | date | When the core last asked the site. |
| `served_by` | string | URL that gave the last valid answer, if the site redirected to another host. That host then chooses the relay, so show it. Example: [`relay_delegated.json`](../mobile/testdata/relay_delegated.json). |
| `failure` | object | Why the last attempt failed. Missing if it succeeded. |

`relays` and `rendezvous` always hold the last valid answer. With a `failure` and a `fetched_at`, the core keeps using that older answer; without `fetched_at` it has nothing to use. The app has no address to cache. The core stores the last valid answer of each site set through `open` or `setRelays`, and uses it offline. Other sites passed to `resolveRelay` are not written to disk.

The core reads a site again when pairing by code (if its answer is older than 5 minutes). It looks for the machine meanwhile, and the search gives up after 10 seconds in all. It also reads a site again when it searches for a machine that no longer answers (older than an hour). A paired machine sends resolved multiaddrs, so these addresses matter mostly for pairing by code outside the local network.

### `status`

`schema_version`, `version`, `device_id`, `device_name`, `network_available`, `foreground`, `machines` (count). Example: [`status.json`](../mobile/testdata/status.json).

### `machine`

| Field | Type | Meaning |
|---|---|---|
| `id` | string | Network identity, stable. The machine's only key. |
| `name` | string | Local name, chosen on the phone. |
| `proposed_name` | string | Name given by the machine at pairing. |
| `addrs`, `relays`, `rendezvous` | strings | Known addresses, relays, rendezvous servers. |
| `paired_at` | date | |
| `last_seen` | date? | Last successful connection. |
| `last_sync` | date? | Last session list received since the core was opened. |
| `link` | object | `state` is `connecting`, `direct`, `relayed`, `offline` or `refused`; `detail` the cause (diagnostics); `since` a date. |
| `known_sessions`, `active_sessions`, `pending_approvals` | integers | From the last session list. |

`refused` means the machine refuses this phone (revoked). The link only retries on request (`reconnect`), and a new pairing is needed. Example: [`machines.json`](../mobile/testdata/machines.json).

On every connection the machine sends its current addresses, relays and rendezvous servers (`status.reach` in the contract). The phone replaces the relays and rendezvous servers it knew for that machine and adds the addresses to its own, so `addrs`, `relays` and `rendezvous` follow changes on the machine without a new pairing. The machine never hands out, in the QR code or in `status.reach`, an address a phone cannot reach: loopback (unless it listens nowhere else, which happens in tests), link-local, virtual bridges (Docker, libvirt). A relay or rendezvous server configured at such an address is missing from `relays` and `rendezvous`.

### `session`

A session as described by the daemon contract (`proto.SessionInfo`, see `proto/doc.go`), flattened, with two more fields, `machine_id` and `gone` (the machine no longer lists the session; only the local history remains). The main fields are `id`, `agent` (`name`, `version`), `capabilities`, `cwd`, `model`, `reasoning`, `title`, `state` (`idle`, `running`, `awaiting_approval`, `unavailable`, `ended`), `turn_id` (current turn, target of an interrupt), `link`, `end_reason`, `started_at`, `last_activity`, `first_seq`, `last_seq`, `approvals` (pending requests), `local_prompt`, `questions` (open questionnaires), `tasks`, `outdated` and `extra`. Examples: [`sessions.json`](../mobile/testdata/sessions.json), [`session_questions.json`](../mobile/testdata/session_questions.json).

`model` is the ID of the current model. If `capabilities` contains `models`, `models()` lists the ones the session can use and `setModel` changes it.

`outdated` is true while the agent still runs an adapter older than the daemon, usually after an upgrade. The session works, without the newer functions, until the agent reloads its adapter.

`reasoning` is how much the current model thinks before it answers: `level`, and `levels`, the values it accepts from lowest to highest. The agent names the levels, so show them as they are. The field is missing if the model has no such setting. If it is present and `capabilities` contains `reasoning`, `setReasoning` changes the level. Changing the model can change both `level` and `levels`.

`capabilities` can change during a session. `images` follows the current model, so read it from the session each time and not once at the start.

`title` is the session's name, chosen by the person or by the agent. If `capabilities` contains `title`, `setTitle` changes it, up to 200 characters. An agent that is running a turn may apply it only when the turn ends: the result is `applied` and `title` changes later. A title can change but not be cleared: the last known one stays.

`local_prompt` is present while a dialog waits for an answer in the agent's terminal: `kind` (`confirm`, `select`, `input`, or `other` for a screen that may not need an answer), `title` (optional) and `opened_at`. The phone cannot answer it. It stays set while the session is `unavailable`, because the dialog may still be open; do not ask for an answer then. The same goes for `questions`. `state` stays `running` during a turn, so check this field before showing the agent as working. An `awaiting_approval` state takes precedence, since the phone can act on it.

`questions` lists the questionnaires that wait for an answer, oldest first. The phone can answer them with `answerQuestions` if `capabilities` contains `questions`. `state` stays `running`. An open questionnaire never changes: the agent closes it and asks again under another ID. A questionnaire has:

| Field | Meaning |
|---|---|
| `id` | Target of `answerQuestions`. |
| `turn_id`, `tool_call_id` | Turn and tool call that ask, optional. |
| `asked_at` | When the machine received it. |
| `questions` | Each with `header` (short label), `text`, `multiple` (several options allowed), `free_text` (own answer allowed) and `options` (`label`, `description`, `preview` if the terminal shows a preview the phone does not get). |
| `resolution` | Only in `question_closed`: `outcome` (`answered`, `declined`, or `closed` when nobody answered or the answer is unknown), `answers`, `note`, `decided_by` (`local_ui`, `client` or `cancellation`). |

`tasks.items` is the agent's task list, in order: `id`, `title`, `status` (`pending`, `in_progress`, `completed`), `activity` (what the agent is doing, for a task in progress) and `depends_on` (task IDs). The field is missing if the agent keeps no list. An empty list means that it was cleared.

### `event`

| Field | Type | Meaning |
|---|---|---|
| `machine_id`, `session_id` | string | |
| `seq` | integer | Number assigned by the machine. |
| `time` | date | When the machine logged it. |
| `event` | object | Common model event (`proto.Event`): `kind` and the fields that kind uses. `event.at` is the original date of an imported history entry. An entry with a `key`, no `turn_id` and no `at` has no known date, because `time` is the date of the import. |
| `gap` | object? | Gap noticed by the phone: `from_seq`, `to_seq`. |

Event kinds (`event.kind`) are those of the contract: `state_changed`, `session_ended`, `session_linked`, `session_updated`, `turn_started`, `turn_ended`, `message_started`, `message_delta`, `message_ended`, `tool_call_started`, `tool_call_updated`, `tool_call_ended`, `approval_requested`, `approval_resolved`, `local_prompt_opened` (`local_prompt`), `local_prompt_closed`, `question_asked` and `question_closed` (`questionnaire`), `tasks_updated` (`tasks`, the whole list) and `history_gap`. An unknown kind is stored and ignored for display.

`local_prompt`, `questions` and `tasks` follow one rule: the session always holds what its log says. Every change has an event, and `opened_at` and `asked_at` are the same in both.

- A new `local_prompt_opened` replaces the previous dialog, even without a `local_prompt_closed` between them.
- When the agent's adapter connects with something already open or a task list already filled, the machine logs the matching events itself, with `origin.kind` = `daemon`.
- When a session ends, the machine first logs `question_closed` (outcome `closed`) and `local_prompt_closed` for whatever was still open, then `session_ended`. The last task list stays.
- After a disconnect the adapter resends what the machine missed, so the session may lag behind the agent for a moment.

These values come from the agent's extensions. The machine removes control characters and cuts long texts: 1,000 characters for titles and labels, 8,000 for questions, descriptions and answers. It refuses a questionnaire with more than 32 questions or 64 options for one question, and keeps at most 500 tasks. An unknown dialog kind becomes `other` and an unknown task status becomes `pending`.

A gap has two sources. The machine can log one itself, with `kind = history_gap` and no `gap`. The phone can notice one when the machine's log was purged past the last number it kept. Then `kind = history_gap`, `event.missing` is the number of lost events, `gap` holds the bounds, and `seq` is `gap.to_seq`, just before the first event kept. The phone also writes one when it cuts the beginning of a session that exceeds its [size limit](configuration.md#size-of-the-history). `event.missing` counts numbers, so it includes events that were dropped earlier. Examples: [`event_message.json`](../mobile/testdata/event_message.json), [`event_gap.json`](../mobile/testdata/event_gap.json).

`session_updated` carries only what changed: `model`, `reasoning`, `capabilities` (the whole new list) or `title`. An empty `reasoning.levels` means that the new model has no reasoning setting. `origin` says who changed the model or the level: `client` with the device's name, or `local_ui` for the agent's terminal and its extensions. Example: [`event_model_changed.json`](../mobile/testdata/event_model_changed.json).

A message with `origin.kind` = `extension` was put in the conversation by an extension of the agent, named in `origin.name`. Its `role` is `agent`, but the model did not write it. Show the name.

`event.origin.command_id` links a user message to the command that produced it. To tell whether a message comes from this phone, compare that field with the IDs from `commands`, not `origin.client`, which is only a name.

### `history_page`

`events` (array of `event`, increasing numbers) and `more` (more events follow in the reading direction, after the page for `history` and before it for `historyBefore`). Example: [`history_page.json`](../mobile/testdata/history_page.json).

`historyContext` returns what was still open just before `beforeSeq`: the start of the current turn, pending approval requests, open questions, unfinished tool calls and messages. The text fragments of an unfinished message come merged into one. A page folded after its context gives the same state as the whole history. `more` is always false. If the call fails, do not show the page: an empty context means that nothing was open. [`history_cuts.json`](../mobile/testdata/history_cuts.json) holds the context of every possible cut of one log.

### `command`

| Field | Type | Meaning |
|---|---|---|
| `id` | string | Idempotency key, created by the phone. |
| `machine_id`, `session_id` | string | Destination, fixed at creation. |
| `text` | string | |
| `delivery` | string | `standard`, `steer` or `follow_up`. |
| `target_turn` | string? | Turn targeted by a steer. |
| `state` | string | See below. |
| `failure` | `failure`? | Reason for a failure or an unknown result. |
| `undeliverable` | boolean | The target session has ended or is unknown. The command will never leave. |
| `attempts` | integer | Writes to the machine, resends after a disconnect included. |
| `created_at`, `updated_at` | date | |
| `order` | integer | Rank in the phone's queue. |
| `attachments` | strings? | Attached transfers (`transfer` IDs). The instruction only leaves once all are verified. |
| `deleted` | boolean | Only in `onCommand`. The command was just removed. |

| State | Final | Meaning |
|---|:---:|---|
| `queued` | no | Kept on the phone, waiting for the machine. |
| `sending` | no | Written to the machine, not acknowledged. |
| `received` | no | Recorded by the machine's daemon. |
| `accepted` | yes | Taken by the agent. |
| `rejected` | yes | Rejected by the machine or the agent, with a code. |
| `failed` | yes | Never sent: session ended or unknown, target turn over, steer while offline. |
| `unknown` | yes | The machine could not confirm the agent took it (`not_confirmed`, `command_timeout`, `session_unavailable`), or the final acknowledgement never came back (`result_unknown`, see below). The instruction may have been processed. |

Send queue rules:

- An instruction is stored with its ID before any transmission. The queue survives closing the core.
- A machine's commands leave one by one, in submission order, after a refresh of the session list (F13-10). An ended or unknown session makes the command `failed` and `undeliverable`.
- If the connection drops before the final acknowledgement, the command keeps its state (`sending` or `received`). On reconnection it is resent with the same ID; the daemon applies it once and returns its outcome. It is never duplicated.
- A command that never left the phone (link not established when writing) goes back to `queued`, without counting an attempt.
- Resends are bounded. After 3 attempts without a final acknowledgement, or if the machine stays unreachable for more than two acknowledgement timeouts (`command_timeout_ms`, 60 s by default) after sending, the command becomes `unknown` with `failure.code` = `result_unknown`. It can then be deleted and retried, and control goes back to the user.
- Transfers follow the same rule. Never started, a transfer waits for the connection in `queued`. Started then cut, it resumes on its own, but after more than 3 cuts in a row without progress, or more than two acknowledgement timeouts in a row without a connection, it becomes `failed` (`machine_unreachable`, or `result_unknown` for a complete upload whose verification did not come back). `resumeTransfer` restarts it where it stopped.
- A steer is not queued. Offline it becomes `failed` (`machine_unreachable`), and if `target_turn` is no longer the current turn it becomes `failed` (`turn_ended`).
- An instruction whose attachment disappears or fails just before sending becomes `failed` (`attachment_failed`).
- `retryCommand` replaces a `rejected`, `failed` or `unknown` command with a new one, with a new ID, at the end of the queue. It is never automatic.
- `deleteCommand` removes a `queued` or final command. A `sending` or `received` command cannot be deleted.

Examples: [`command_queued.json`](../mobile/testdata/command_queued.json), [`command_rejected.json`](../mobile/testdata/command_rejected.json), [`command_deleted.json`](../mobile/testdata/command_deleted.json), [`command_with_files.json`](../mobile/testdata/command_with_files.json).

### `transfer`

| Field | Type | Meaning |
|---|---|---|
| `id` | string | Transfer ID on the phone. |
| `machine_id`, `session_id` | string | |
| `direction` | string | `to_agent` (upload from the phone) or `to_client` (file offered by the agent). |
| `file_id` | string? | File ID on the machine, set when an upload is announced or when a download is offered. |
| `name`, `size`, `mime_type`, `sha256` | | Name, size in bytes, type, hex SHA-256. For an offered file the name comes from the machine and is not trusted. |
| `caption` | string? | Caption given by the agent. |
| `state` | string | See below. |
| `transferred` | integer | Bytes received by the machine (upload) or by the phone (download). Progress is `transferred / size`. |
| `failure` | `failure`? | Reason for a failure, or cause of a suspension (diagnostics). |
| `source_path` | string? | Local file uploaded. |
| `dest_path` | string? | Requested destination of a download. |
| `local_path` | string? | File written by a verified download. |
| `command_id` | string? | Instruction the upload is attached to. |
| `created_at`, `updated_at` | date | |
| `deleted` | boolean | Only in `onTransfer`. The transfer was just removed. |

| State | Final | Meaning |
|---|:---:|---|
| `offered` | no | Offered by the agent, not requested yet. |
| `queued` | no | Requested, waiting for the machine. |
| `in_progress` | no | Bytes moving. |
| `suspended` | no | Link cut. Resumes on its own at reconnection. |
| `verified` | yes | Complete, size and checksum verified. |
| `failed` | yes | Refused or failed (`failure`). `resumeTransfer` restarts it. |
| `cancelled` | yes | Cancelled by `cancelTransfer`. `resumeTransfer` restarts it. |
| `deleted_locally` | yes | Received, then deleted from the phone by `removeTransfer(t, true)`. Kept in the list and in the local history. `downloadFile` fetches it again while the machine has it (otherwise `failed`, `unknown_file`). Another `removeTransfer` removes it. |

Mapping to the app's `TransferState`: `offered` → `PROPOSED`, `queued` and `in_progress` → `IN_PROGRESS`, `suspended` → `SUSPENDED`, `verified` → `VERIFIED`, `failed` → `FAILED` (or `EXPIRED` if `failure.code` is `unknown_file`), `cancelled` → `FAILED` for an upload and `PROPOSED` for a download, `deleted_locally` → `PROPOSED` with `removed` (file deleted from the phone, to download again, never automatically). Examples: `mobile/testdata/transfer_*.json`.

### `pair_result`

`outcome` is one of:

| Value | Fields | Meaning |
|---|---|---|
| `succeeded` | `machine` | Machine recorded. Its name still has to be confirmed (`renameMachine`). |
| `already_paired` | `machine` | Machine already paired. Its entry is updated, without a duplicate. |
| `attempt_failed` | `code`, `remaining` | Code refused. The same code can be used again. |
| `exhausted` | `code` | No attempts left. A new code is needed. |
| `expired` | `code` | No pairing open for this code (expired or closed). |
| `cancelled` | | Abandoned with `cancelPairing`. |
| `failed` | `failure` | `bad_code`, `machine_not_found`, `pairing_busy`, `pairing_refused`, `pairing_failed`. |

A machine that cannot be found (`machine_not_found`) costs no attempt, and the machine sees nothing. An exchange cut after the code was sent returns `pairing_failed`, because the machine may have counted the attempt. A successful attempt counts too. After pairing on the first try, the machine's `remaining` is the number of attempts minus one.

Examples: `mobile/testdata/pair_*.json`.

### `approval_result`

`outcome` is `applied` (decision applied, `resolution` describes it), `rejected` (request already settled; `resolution` carries the actual outcome and who decided, F11-13) or `failed` (`failure` is `machine_unreachable`, `result_unknown`, `unknown_approval`, and so on). `resolution` follows the contract: `outcome` (`accepted`, `denied`, `expired`, `cancelled`), `decided_by` (`kind`, one of `local_ui`, `client`, `expiry`, `cancellation`; `client`; `command_id`). Examples: `mobile/testdata/approval_*.json`.

### `interrupt_result`

`outcome` is `requested` or `refused` (`failure` is `machine_unreachable`, `result_unknown`, `turn_ended`, `capability_missing`, and so on). Examples: `mobile/testdata/interrupt_*.json`.

### `question_answer` (input of `answerQuestions`)

`answers` has one entry per question: `question` (index from 0), `options` (indexes from 0), `text` (own answer) and `note`. A question without `multiple` takes one option or `text`. With `multiple` it takes options, `text`, or both. `note` applies to the whole questionnaire. `decline` set to true, without `answers`, refuses to answer. Example: [`question_answer.json`](../mobile/testdata/question_answer.json).

### `question_result`

`outcome` is `applied` (the agent took the answer), `rejected` (already closed; `question_closed` in the log says who answered) or `failed` (`failure` is `machine_unreachable`, `result_unknown`, `bad_request`, `unknown_question`, `not_confirmed`, and so on). The core neither queues nor resends an answer. After `result_unknown` or `not_confirmed`, check whether the questionnaire is still in `questions`. Examples: `mobile/testdata/question_*.json`.

### `models_page`

`models` (one page), `total` (how many match the query, all pages included) and `offset`. The current model comes first, then the user's favorites, then the others. Each model has:

| Field | Meaning |
|---|---|
| `id` | Opaque. Pass it to `setModel`. It can be an alias: the session then reports the model it stands for. |
| `name`, `provider` | To display and group. `name` can be missing; show `id` then. |
| `images` | The model reads images. |
| `reasoning` | The reasoning level can be changed: the model has at least two. |
| `context` | Context size in tokens, missing if unknown. |
| `current` | The session uses it. |
| `favorite` | The user picked it in the agent's own settings. |

`query` keeps the models whose ID, name or provider contains every word of it, ignoring case. The search runs on the machine. `limit` is 100 when zero, 500 at most. Only models the agent can use now are listed. The core asks the agent on every call and keeps nothing offline. `models()` throws on failure: `machine_unreachable`, `capability_missing`, `session_unavailable`, `session_ended`, `command_timeout`, `result_unknown`, `busy` (more than 4 lists requested at once). Example: [`models_page.json`](../mobile/testdata/models_page.json).

### `change_result`

Returned by `setModel`, `setReasoning` and `setTitle`. `outcome` is `applied` or `refused`. `failure` is `unknown_model`, `model_unavailable` (the agent knows the model but has no credentials for it), `unknown_level`, `machine_unreachable`, `result_unknown`, and so on. The core neither queues nor resends a change. After `result_unknown`, read `model` and `reasoning` from the session.

A change applies to this session only and leaves the user's default model alone, unless `capabilities` contains `model_default`: the agent then also keeps it for its next sessions, and the UI must say so. During a turn, the answer being written finishes with the old model, and the next request to a model in the same turn uses the new one. Changing the model can also reset the reasoning level to the user's default for that model. Examples: `mobile/testdata/change_*.json`.

### `pending_approval`

`machine_id`, `session_id`, `cwd`, `created_at` (when the machine received the request, optional), `approval` (the contract's request with `id`, `turn_id`, `tool_call`, `source`, `deadline`, `requested_at`). The daemon sets `requested_at` when it logs the request. Machines running an older version leave both dates out. Example: [`pending_approvals.json`](../mobile/testdata/pending_approvals.json).

### `storage`

`history_bytes` (space the stored events take, compressed), `events` (their count, without the dropped ones), `database_bytes` (file size, free pages included) and `files_bytes` (downloaded files still present at their `local_path`, and partial downloads). Example: [`storage.json`](../mobile/testdata/storage.json).

There is no change callback. The app calls `storageUsage()`, for these reasons:

- Usage changes with every event received from a followed session, so almost continuously during a turn. A callback would be noise, or would need rate limiting, which amounts to polling.
- The computation walks the whole local history (size of each event) and the received files, so its cost grows with the history. Running it on every change would cost more than running it on demand.
- Usage is only shown on the local data screen. Calling `storageUsage()` when it opens, after each action that changes it (`purgeHistory`, `purgeMachineHistory`, `forgetMachine`, `removeTransfer`, all complete when they return), and at most every few seconds while it is visible, is enough.
- Adding a method to `Listener` would break existing Kotlin implementations, since a gomobile interface requires all its methods.

## Mapping to `TeskatlRepository`

| Member | Core |
|---|---|
| `machines`, `machine(id)` | `machines()` then `onMachines` |
| `network` | state held by the app, passed with `setNetworkAvailable` |
| `reconnect` | `reconnect` |
| `renameMachine`, `finishPairing` | `renameMachine` |
| `forgetMachine(id, requestRevocation)` | `requestRevocation` if revocation is requested (`RevocationResult.Confirmed` on success, `NotConfirmed` on `machine_unreachable` or `result_unknown`), otherwise `forgetMachine` |
| `requestRevocation` | `requestRevocation` (see the notes under API) |
| `setMachineNotifications` | app setting |
| `pair`, `cancelPairing` | `pair` (blocking), `onPairingStep`, `cancelPairing` |
| `sessions`, `session` | `sessions()`, `onSessions`, `refreshSessions` |
| `events(ref, afterSeq)` | `history` then `follow`, `onEvent`, `onFollowEnded` |
| `pendingApprovals` | `pendingApprovals()`, read again on `onSessions` |
| `sendInstruction` | `sendInstruction`, or `sendInstructionWithFiles` with `attachments` |
| `commands`, `outbox`, `deleteCommand`, `retryCommand` | methods of the same name, `onCommand` |
| `interrupt`, `interrupting` | `interrupt`, `interrupting`, `onInterrupting` |
| `replyApproval` | `replyApproval` |
| `draft`, `saveDraft`, `settings`, `updateSettings` | app data |
| `attach` | `sendFile` |
| `removeAttachment` | `removeTransfer(t, false)` (`transfer_in_use` if the instruction has not left) |
| `transfers` | `transfers(m, s)` then `onTransfer` |
| `download` | `downloadFile(m, t, dest)` |
| `cancelTransfer` | `cancelTransfer` |
| `deleteReceivedFile` | `removeTransfer(t, true)`; the transfer stays, as `deleted_locally` |
| `localFile` | `local_path` of a `verified` transfer (name checked again by `receivedFile`) |
| `storage`, `purgeLocalData` | `storageUsage`, `purgeHistory` (the send queue is kept) |
| `identity` | `deviceID`, `status` |
| `setVisibleSession` | app state, used to skip notifications for the session on screen |
