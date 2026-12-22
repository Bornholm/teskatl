# Façade mobile : API et schéma JSON

Version du schéma : 1 (`Mobile.SchemaVersion`). Les fichiers de `testdata/` donnent un exemple de chaque objet ; `TestSchema` vérifie que le code les produit et les relit à l'identique.

## Conventions

- Les noms de champ sont en snake_case. Un champ facultatif peut manquer : il vaut alors sa valeur par défaut (chaîne vide, 0, faux, liste vide, null).
- Un lecteur ignore les champs qu'il ne connaît pas. Côté Kotlin : `Json { ignoreUnknownKeys = true; explicitNulls = false; coerceInputValues = true }`, et `@SerialName` pour chaque champ.
- Les dates sont en RFC 3339, en UTC, avec ou sans fraction de seconde (`2026-12-21T09:30:00Z`). Les numéros de séquence sont des entiers positifs (`Long` en Kotlin).
- Les valeurs d'énumération sont des chaînes. Une valeur inconnue doit être tolérée : le contrat du démon peut en ajouter.
- Les champs `arguments`, `extra` et `tool_call.arguments` sont du JSON libre (`JsonElement`).

## Erreurs et motifs d'échec

Une méthode qui échoue lève une exception Java dont le message vaut `[code] message`. `Mobile.codeOf(message)` en extrait le code. Le message ne sert qu'au diagnostic, l'interface ne l'affiche pas.

Un refus fonctionnel n'est pas une exception : le résultat JSON le décrit avec un `failure`.

```json
{"code": "machine_unreachable", "message": "lien non établi"}
```

Les codes du contrat du démon (`proto`, constantes `Code*`) passent tels quels : `bad_request`, `unknown_session`, `session_ended`, `session_unavailable`, `capability_missing`, `agent_rejected`, `not_confirmed`, `command_timeout`, `approval_resolved`, `unknown_approval`, `turn_ended`, `unauthorized`, `internal`… Le téléphone ajoute les siens (constantes de `Mobile`) :

| Code | Sens |
|---|---|
| `machine_unreachable` | Machine injoignable ou téléphone hors ligne. La commande n'est pas partie. |
| `result_unknown` | La connexion est tombée après l'envoi et avant l'accusé final. Rien n'est renvoyé seul. |
| `unknown_machine` | Aucune machine appairée ne porte cet identifiant. |
| `not_supported` | Fonction prévue mais pas encore prise en charge (fichiers, révocation demandée par le téléphone). |
| `closed` | Le cœur est fermé. |
| `unknown_command` | Aucune commande de ce téléphone ne porte cet identifiant. |
| `command_in_flight` | Commande en cours de transmission : ni suppression ni nouvel essai. |
| `storage` | Historique local illisible ou impossible à écrire. |
| `bad_code` | Code ou QR code mal formé. |
| `machine_not_found` | Aucune machine ne s'annonce sous ce code. |
| `pairing_busy` | La machine a déjà une procédure d'appairage en cours. |
| `pairing_refused` | La machine a refusé l'appairage. |
| `pairing_failed` | Échange d'appairage interrompu ou invalide. |

## API

Le paquet Java est `org.teskatl.core.mobile`. Les fonctions de paquet sont des méthodes statiques de `Mobile`. Les méthodes de `Core` qui parlent à une machine bloquent, au plus une trentaine de secondes : il faut les appeler hors du fil principal (`Dispatchers.IO`).

| Go | Java | Rend |
|---|---|---|
| `Open(stateDir, deviceName, optionsJSON string, l Listener) (*Core, error)` | `Mobile.open(String, String, String, Listener)` | le cœur |
| `NewCommandID() string` | `Mobile.newCommandID()` | identifiant de commande neuf |
| `CodeOf(message string) string` | `Mobile.codeOf(String)` | code d'une erreur |
| `(*Core) Close() error` | `close()` | |
| `(*Core) SetListener(l Listener)` | `setListener(Listener)` | |
| `(*Core) Status() string` | `status()` | `status` |
| `(*Core) DeviceID() string` | `deviceID()` | identité réseau du téléphone |
| `(*Core) SetNetworkAvailable(bool)` | `setNetworkAvailable(boolean)` | |
| `(*Core) SetForeground(bool)` | `setForeground(boolean)` | |
| `(*Core) Reconnect(machineID string) error` | `reconnect(String)` | |
| `(*Core) Machines() (string, error)` | `machines()` | tableau de `machine` |
| `(*Core) RenameMachine(machineID, name string) (string, error)` | `renameMachine(String, String)` | `machine` |
| `(*Core) ForgetMachine(machineID string) error` | `forgetMachine(String)` | |
| `(*Core) RequestRevocation(machineID string) error` | `requestRevocation(String)` | toujours `not_supported` |
| `(*Core) Pair(input string) (string, error)` | `pair(String)` | `pair_result` |
| `(*Core) CancelPairing()` | `cancelPairing()` | |
| `(*Core) Sessions(machineID string) (string, error)` | `sessions(String)` | tableau de `session` |
| `(*Core) RefreshSessions(machineID string) error` | `refreshSessions(String)` | |
| `(*Core) PendingApprovals() (string, error)` | `pendingApprovals()` | tableau de `pending_approval` |
| `(*Core) Follow(machineID, sessionID string) error` | `follow(String, String)` | |
| `(*Core) Unfollow(machineID, sessionID string) error` | `unfollow(String, String)` | |
| `(*Core) History(machineID, sessionID string, afterSeq, limit int64) (string, error)` | `history(String, String, long, long)` | `history_page` |
| `(*Core) HistoryBefore(machineID, sessionID string, beforeSeq, limit int64) (string, error)` | `historyBefore(String, String, long, long)` | `history_page` |
| `(*Core) LastSeq(machineID, sessionID string) (int64, error)` | `lastSeq(String, String)` | dernier numéro gardé |
| `(*Core) SendInstruction(machineID, sessionID, commandID, text, delivery, targetTurn string) (string, error)` | `sendInstruction(String ×6)` | `command` |
| `(*Core) Commands(machineID, sessionID string) (string, error)` | `commands(String, String)` | tableau de `command` |
| `(*Core) Outbox() (string, error)` | `outbox()` | tableau de `command` |
| `(*Core) DeleteCommand(commandID string) error` | `deleteCommand(String)` | |
| `(*Core) RetryCommand(commandID, newCommandID string) (string, error)` | `retryCommand(String, String)` | `command` |
| `(*Core) ReplyApproval(machineID, sessionID, approvalID, decision, commandID string) (string, error)` | `replyApproval(String ×5)` | `approval_result` |
| `(*Core) Interrupt(machineID, sessionID, turnID, commandID string) (string, error)` | `interrupt(String ×4)` | `interrupt_result` |
| `(*Core) Interrupting(machineID, sessionID string) (string, error)` | `interrupting(String, String)` | tour en cours d'interruption, ou `""` |
| `(*Core) StorageUsage() (string, error)` | `storageUsage()` | `storage` |
| `(*Core) PurgeMachineHistory(machineID string) error` | `purgeMachineHistory(String)` | |
| `(*Core) PurgeHistory() error` | `purgeHistory()` | |
| `(*Core) SendFile(machineID, sessionID, path, name, mimeType string) (string, error)` | `sendFile(String ×5)` | toujours `not_supported` |
| `(*Core) DownloadFile(machineID, transferID, destDir string) (string, error)` | `downloadFile(String ×3)` | toujours `not_supported` |
| `(*Core) CancelTransfer(transferID string) error` | `cancelTransfer(String)` | toujours `not_supported` |
| `(*Core) Transfers(machineID, sessionID string) (string, error)` | `transfers(String, String)` | toujours `not_supported` |

Les arguments vides valent : `commandID` (tiré au hasard), `delivery` (`standard`), `sessionID` de `replyApproval` (cherché parmi les demandes en attente), `turnID` d'`interrupt` (tour en cours connu). `limit` vaut 100 s'il est nul, 1000 au plus.

### Rappels (`Listener`)

Les rappels arrivent sur un seul fil Go du cœur, dans l'ordre des changements. Ils ne doivent pas bloquer, ni appeler `close()`. Les objets JSON sont décrits plus bas.

| Méthode | Quand |
|---|---|
| `onMachines(machinesJSON)` | Après chaque changement de la liste des machines ou de l'une d'elles : appairage, renommage, oubli, état du lien, compteurs. Liste complète. |
| `onLinkState(machineID, state, detail)` | Changement d'état du lien avec une machine. |
| `onSessions(machineID, sessionsJSON)` | La liste des sessions d'une machine a changé. Liste complète. |
| `onEvent(machineID, sessionID, eventJSON)` | Un événement d'une session suivie vient d'être gardé. |
| `onFollowEnded(machineID, sessionID, failureJSON)` | Le suivi s'arrête pour de bon (session inconnue de la machine…). |
| `onCommand(commandJSON)` | Une commande sortante a changé d'état, ou a été retirée (`deleted`). |
| `onInterrupting(machineID, sessionID, turnID)` | Interruption demandée (`turnID`) ou constatée (`""`). |
| `onPairingStep(step)` | Étape de l'appairage en cours : `code_read`, `machine_found`, `secure_exchange`, `registration`. |

### Suivre une session sans perte ni doublon

1. Lire l'historique local par pages avec `history(m, s, afterSeq, limit)`, jusqu'à `more = false`. Cette lecture marche hors ligne.
2. Appeler `follow(m, s)`. Le cœur s'abonne auprès de la machine après le dernier numéro gardé (`lastSeq`), garde chaque événement reçu, puis le livre par `onEvent`. Après une coupure, il reprend seul au dernier numéro.
3. Côté Kotlin, ne garder d'`onEvent` que les numéros strictement supérieurs au dernier émis. Relire une page d'historique après `follow` couvre ce qui a pu être gardé entre les deux étapes.

Après une purge, une session suivie repart du début du journal de la machine. Les numéros déjà vus sont alors filtrés par la même règle.

## Objets

### `options` (entrée d'`open`)

```json
{"listen_addrs": [], "rendezvous": ["/dns4/…/p2p/…"], "mdns": true, "force_relay": false,
 "session_poll_ms": 5000, "command_timeout_ms": 60000, "app_version": "0.1.0", "log_level": "warn"}
```

Tous les champs sont facultatifs, et la chaîne vide vaut `{}`. `mdns` vaut vrai par défaut. Le journal part sur la sortie d'erreur, donc dans logcat.

### `status`

`schema_version`, `version`, `device_id`, `device_name`, `network_available`, `foreground`, `machines` (nombre). Exemple : `testdata/status.json`.

### `machine`

| Champ | Type | Sens |
|---|---|---|
| `id` | chaîne | Identité réseau, stable. Seule clé de la machine. |
| `name` | chaîne | Nom local, choisi sur le téléphone. |
| `proposed_name` | chaîne | Nom fourni par la machine à l'appairage. |
| `addrs`, `relays`, `rendezvous` | chaînes | Adresses connues, relais, rendez-vous. |
| `paired_at` | date | |
| `last_seen` | date ? | Dernière connexion réussie. |
| `last_sync` | date ? | Dernière liste de sessions obtenue depuis l'ouverture du cœur. |
| `link` | objet | `state` : `connecting`, `direct`, `relayed`, `offline`, `refused` ; `detail` : cause (diagnostic) ; `since` : date. |
| `known_sessions`, `active_sessions`, `pending_approvals` | entiers | D'après la dernière liste de sessions. |

`refused` : la machine refuse ce téléphone (révoqué). Le lien ne réessaie plus qu'à la demande (`reconnect`), et un nouvel appairage est nécessaire. Exemple : `testdata/machines.json`.

### `session`

Description d'une session selon le contrat du démon (`proto.SessionInfo`, voir `proto/doc.go`), à plat, avec deux champs de plus : `machine_id` et `gone` (la machine ne liste plus la session ; seul l'historique local en reste). Les champs principaux sont `id`, `agent` (`name`, `version`), `capabilities`, `cwd`, `model`, `title`, `state` (`idle`, `running`, `awaiting_approval`, `unavailable`, `ended`), `turn_id` (tour en cours, cible d'une interruption), `link`, `end_reason`, `started_at`, `last_activity`, `first_seq`, `last_seq`, `approvals` (demandes en attente) et `extra`. Exemple : `testdata/sessions.json`.

### `event`

| Champ | Type | Sens |
|---|---|---|
| `machine_id`, `session_id` | chaîne | |
| `seq` | entier | Numéro attribué par la machine. |
| `time` | date | Date de journalisation par la machine. |
| `event` | objet | Événement du modèle commun (`proto.Event`) : `kind` et les champs utiles à ce type. |
| `gap` | objet ? | Lacune constatée par le téléphone : `from_seq`, `to_seq`. |

Les types d'événement (`event.kind`) sont ceux du contrat : `state_changed`, `session_ended`, `session_linked`, `session_updated`, `turn_started`, `turn_ended`, `message_started`, `message_delta`, `message_ended`, `tool_call_started`, `tool_call_updated`, `tool_call_ended`, `approval_requested`, `approval_resolved` et `history_gap`. Un type inconnu se garde et s'ignore à l'affichage.

Une lacune vient de deux sources. La machine peut la journaliser elle-même : `kind = history_gap`, sans `gap`. Le téléphone peut la constater, quand le journal de la machine a été purgé au-delà du dernier numéro gardé : `kind = history_gap`, `event.missing` vaut le nombre d'événements perdus, `gap` les bornes, et `seq` vaut `gap.to_seq`, juste avant le premier événement conservé. Exemples : `testdata/event_message.json`, `testdata/event_gap.json`.

`event.origin.command_id` relie un message utilisateur à la commande qui l'a produit. Pour savoir si un message vient de ce téléphone, il faut comparer ce champ aux identifiants de `commands`, plutôt que `origin.client`, qui n'est qu'un nom.

### `history_page`

`events` (tableau d'`event`, numéros croissants) et `more` (d'autres événements suivent dans le sens de lecture : après la page pour `history`, avant elle pour `historyBefore`). Exemple : `testdata/history_page.json`.

### `command`

| Champ | Type | Sens |
|---|---|---|
| `id` | chaîne | Clé d'idempotence, créée par le téléphone. |
| `machine_id`, `session_id` | chaîne | Destination, fixée à la création. |
| `text` | chaîne | |
| `delivery` | chaîne | `standard`, `steer` ou `follow_up`. |
| `target_turn` | chaîne ? | Tour visé par une réorientation. |
| `state` | chaîne | Voir ci-dessous. |
| `failure` | `failure` ? | Motif d'un échec ou d'un résultat inconnu. |
| `undeliverable` | booléen | La session visée est terminée ou inconnue : la commande ne partira jamais. |
| `attempts` | entier | Écritures vers la machine, renvois après coupure compris. |
| `created_at`, `updated_at` | date | |
| `order` | entier | Rang dans la file du téléphone. |
| `deleted` | booléen | Seulement dans `onCommand` : la commande vient d'être retirée. |

| État | Terminal | Sens |
|---|:---:|---|
| `queued` | non | Gardée sur le téléphone, en attente de la machine. |
| `sending` | non | Écrite vers la machine, sans accusé. |
| `received` | non | Enregistrée par le démon de la machine. |
| `accepted` | oui | Prise par l'agent. |
| `rejected` | oui | Rejetée par la machine ou l'agent, avec un code. |
| `failed` | oui | Jamais transmise : session terminée ou inconnue, tour visé fini, réorientation hors ligne. |
| `unknown` | oui | La machine n'a pas pu confirmer la prise par l'agent (`not_confirmed`, `command_timeout`, `session_unavailable`). L'instruction a pu être traitée. |

Règles de la file d'envoi :

- Une instruction est gardée avec son identifiant avant toute transmission. La file survit à la fermeture du cœur.
- Les commandes d'une machine partent une à une, dans l'ordre de soumission, après une relève de la liste des sessions (F13-10). Une session terminée ou inconnue rend la commande `failed` et `undeliverable`.
- Si la connexion tombe avant l'accusé final, la commande garde son état (`sending` ou `received`). Au retour, elle est renvoyée avec le même identifiant : le démon ne l'applique qu'une fois et rend son issue. Elle n'est jamais dupliquée.
- Une réorientation (`steer`) n'est pas mise en file : hors connexion, elle est rendue `failed` (`machine_unreachable`), et si `target_turn` n'est plus le tour en cours, elle est rendue `failed` (`turn_ended`).
- `retryCommand` remplace une commande `rejected`, `failed` ou `unknown` par une nouvelle, avec un nouvel identifiant, en fin de file. Ce n'est jamais automatique.
- `deleteCommand` retire une commande `queued` ou terminale. Une commande `sending` ou `received` ne peut pas l'être.

Exemples : `testdata/command_queued.json`, `testdata/command_rejected.json`, `testdata/command_deleted.json`.

### `pair_result`

`outcome` vaut :

| Valeur | Champs | Sens |
|---|---|---|
| `succeeded` | `machine` | Machine enregistrée. Reste à confirmer son nom (`renameMachine`). |
| `already_paired` | `machine` | Machine déjà appairée. Son entrée est mise à jour, sans doublon. |
| `attempt_failed` | `code`, `remaining` | Code refusé. Le même code reste utilisable. |
| `exhausted` | `code` | Essais épuisés : il faut un nouveau code. |
| `expired` | `code` | Aucune procédure ouverte pour ce code (expirée ou close). |
| `cancelled` | | Abandon par `cancelPairing`. |
| `failed` | `failure` | `bad_code`, `machine_not_found`, `pairing_busy`, `pairing_refused`, `pairing_failed`. |

Exemples : `testdata/pair_*.json`.

### `approval_result`

`outcome` vaut `applied` (décision appliquée, `resolution` la décrit), `rejected` (demande déjà tranchée : `resolution` porte l'issue effective et son décideur, F11-13) ou `failed` (`failure` : `machine_unreachable`, `result_unknown`, `unknown_approval`…). `resolution` suit le contrat : `outcome` (`accepted`, `denied`, `expired`, `cancelled`), `decided_by` (`kind` : `local_ui`, `client`, `expiry`, `cancellation` ; `client` ; `command_id`). Exemples : `testdata/approval_*.json`.

### `interrupt_result`

`outcome` vaut `requested` ou `refused` (`failure` : `machine_unreachable`, `result_unknown`, `turn_ended`, `capability_missing`…). Exemples : `testdata/interrupt_*.json`.

### `pending_approval`

`machine_id`, `session_id`, `cwd`, `approval` (demande du contrat : `id`, `turn_id`, `tool_call`, `source`, `deadline`). Exemple : `testdata/pending_approvals.json`.

### `storage`

`history_bytes` (taille des événements gardés), `events` (leur nombre), `database_bytes` (taille du fichier, pages libres comprises) et `files_bytes` (0 tant que les fichiers ne sont pas pris en charge). Exemple : `testdata/storage.json`.

## Correspondance avec `TeskatlRepository`

| Membre | Façade |
|---|---|
| `machines`, `machine(id)` | `machines()` puis `onMachines` |
| `network` | état tenu par l'application, transmis par `setNetworkAvailable` |
| `reconnect` | `reconnect` |
| `renameMachine`, `finishPairing` | `renameMachine` |
| `forgetMachine(id, requestRevocation)` | `forgetMachine`. La révocation demandée rend `not_supported` (`RevocationResult.NotConfirmed`). |
| `requestRevocation` | `not_supported` : le contrat distant ne le permet pas. |
| `setMachineNotifications` | réglage de l'application |
| `pair`, `cancelPairing` | `pair` (bloquant), `onPairingStep`, `cancelPairing` |
| `sessions`, `session` | `sessions()`, `onSessions`, `refreshSessions` |
| `events(ref, afterSeq)` | `history` puis `follow`, `onEvent`, `onFollowEnded` |
| `pendingApprovals` | `pendingApprovals()`, à relire sur `onSessions` |
| `sendInstruction`, `commands`, `outbox`, `deleteCommand`, `retryCommand` | méthodes du même nom, `onCommand` |
| `interrupt`, `interrupting` | `interrupt`, `interrupting`, `onInterrupting` |
| `replyApproval` | `replyApproval` |
| `draft`, `saveDraft`, `settings`, `updateSettings` | données de l'application |
| `attach`, `removeAttachment`, `transfers`, `download`, `cancelTransfer`, `deleteReceivedFile`, `localFile` | `not_supported` pour l'instant |
| `storage`, `purgeLocalData` | `storageUsage`, `purgeHistory` (la file d'envoi est conservée) |
| `identity` | `deviceID`, `status` |
| `setVisibleSession` | phase 9 |
