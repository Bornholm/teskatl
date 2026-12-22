# Façade mobile : API et schéma JSON

Version du schéma : 1 (`Mobile.SchemaVersion`). Les fichiers de `testdata/` donnent un exemple de chaque objet ; `TestSchema` vérifie que le code les produit et les relit à l'identique.

## Changements depuis `phase-7-mobile`

Tout est ajouté, rien n'est renommé ni retiré : la version du schéma reste 1 et un client écrit contre `phase-7-mobile` compile et fonctionne toujours. `Listener` est inchangé.

Méthodes de `Core` :

| Changement | Signature (Go) |
|---|---|
| Implémentée (rendait `not_supported`) : rend un `transfer` | `SendFile(machineID, sessionID, path, name, mimeType string) (string, error)` |
| Implémentée : rend un `transfer` | `DownloadFile(machineID, transferID, destDir string) (string, error)`. `destDir` accepte aussi un chemin de fichier nouveau. |
| Implémentée | `CancelTransfer(transferID string) error` |
| Implémentée : rend un tableau de `transfer` (vides acceptés) | `Transfers(machineID, sessionID string) (string, error)` |
| Nouvelle | `Transfer(transferID string) (string, error)` |
| Nouvelle | `ResumeTransfer(transferID string) (string, error)` |
| Nouvelle | `RemoveTransfer(transferID string, deleteLocalFile bool) error` |
| Nouvelle | `SendInstructionWithFiles(machineID, sessionID, commandID, text, delivery, targetTurn, transferIDsJSON string) (string, error)` |
| Nouvelle | `SetTransferListener(l TransferListener)` |
| Nouvelle : change le nom du téléphone à chaud ; annoncé à chaque machine à sa connexion suivante (`client_hello.device_name`), visible dans `teskatl devices list`, sauf si le propriétaire de la machine a renommé l'appareil de son côté. Non gardé par le cœur : le repasser à `open`. | `SetDeviceName(name string) error` |
| Comportement : aucun rappel après le retour, rappel en cours attendu (5 s au plus) | `Close() error` |
| Comportement : la nouvelle commande est créée avant le retrait de l'ancienne ; un échec garde l'ancienne | `RetryCommand(commandID, newCommandID string) (string, error)` |

Nouvelle interface : `TransferListener { OnTransfer(transferJSON string) }`.

JSON :

- `transfer.state` : nouvelle valeur `deleted_locally` (fichier reçu puis effacé du téléphone, récupérable de nouveau par `downloadFile`). `removeTransfer(t, true)` sur un fichier reçu vérifié ne retire plus le transfert : `onTransfer` le donne en `deleted_locally`, sans `deleted`. Un lecteur qui ne connaît pas la valeur la traite comme un état inconnu.
- `options` : nouveau champ facultatif `relays` (relais connus d'avance, pour l'appairage par code hors du réseau local).
- Nouvel objet `transfer` (voir plus bas), dans `onTransfer`, `transfers`, `transfer`, `sendFile`, `downloadFile`, `resumeTransfer`.
- `command` : nouveau champ facultatif `attachments` (tableau d'identifiants de `transfer`).
- `pending_approval` : nouveau champ facultatif `created_at`, date de la demande sur la machine. La demande du contrat (`approval`, aussi dans `session.approvals` et les événements `approval_requested`) gagne `requested_at`, la même date, fixée par le démon quand il journalise la demande. Absents d'une machine plus ancienne.
- `storage.files_bytes` : n'est plus toujours 0.
- `command.state` : `unknown` est désormais atteint aussi par une commande partie sans accusé final (3 envois, ou machine injoignable plus de deux délais d'accusé après l'envoi), avec `failure.code` = `result_unknown`. Une commande jamais partie retourne à `queued`.

Codes d'erreur nouveaux : `unknown_transfer`, `source_unavailable`, `destination_refused`, `transfer_in_use`, `attachment_failed`, `attachment_pending`. Les fonctions de fichiers et `requestRevocation` ne rendent plus `not_supported`. Une erreur `storage` peut désormais signaler un historique inutilisable après une compaction ratée : le cœur est alors à fermer et à rouvrir.

Constantes de `Mobile` nouvelles : `TransferOffered`, `TransferQueued`, `TransferInProgress`, `TransferSuspended`, `TransferVerified`, `TransferFailed`, `TransferCancelled`, `TransferDeletedLocally`, `DirectionToAgent`, `DirectionToClient`, et les `Code*` ci-dessus.

Révocation demandée par le téléphone : `RequestRevocation(machineID string) error` fonctionne (même signature). La machine révoque ce téléphone seulement, confirme, coupe ses flux ; le téléphone oublie alors la machine comme `forgetMachine` et émet `onMachines`. Erreurs : `unknown_machine`, `machine_unreachable` (hors ligne, rien ne change), `result_unknown` (réponse perdue : rappeler à la reconnexion). Les autres requêtes d'administration restent refusées aux appareils (`bad_request`).

Moyens de joindre une machine : à chaque connexion, la machine donne ses adresses, relais et rendez-vous actuels (`status.reach` du contrat). Le téléphone remplace ses relais et rendez-vous connus par ceux-ci et ajoute les adresses aux siennes : `machine.addrs`, `machine.relays` et `machine.rendezvous` changent donc après un relais ou un rendez-vous ajouté sur la machine, sans nouvel appairage. Pas de champ ni de méthode nouvelle. La machine ne donne jamais (ni dans le QR code ni dans `status.reach`) une adresse qu'un téléphone ne peut pas joindre : boucle locale (sauf si elle n'écoute que là, cas des essais), lien local, pont virtuel (Docker, libvirt). Un relais ou un rendez-vous configuré à une telle adresse est donc absent de `machine.relays` et `machine.rendezvous`.

Essais d'appairage : une machine introuvable (`machine_not_found`) ne coûte aucun essai, la machine ne voit rien. `machine_not_found` couvre désormais aussi le QR code d'une machine qui ne répond pas (auparavant `pairing_failed`). Un échange coupé après l'envoi du code rend `pairing_failed` et n'est plus présenté comme « introuvable » : la machine a pu compter l'essai. L'essai qui réussit compte lui aussi : du côté de la machine, `remaining` vaut le nombre d'essais moins un après un appairage réussi du premier coup.

Espace occupé : pas de rappel ajouté, `storageUsage()` reste à interroger ; voir la section `storage`.

Autres comportements : `cancelPairing` fait rendre la main à `pair` aussitôt (issue `cancelled`), même pendant l'échange chiffré avec la machine (auparavant jusqu'à 20 s) ; les étapes (`onPairingStep`) d'un appairage annulé encore en attente de livraison sont abandonnées, et celles d'un appairage précédent ne sont plus livrées une fois le suivant ouvert ; `unfollow` désabonne vraiment la session sur la machine ; une interruption en attente est close (`onInterrupting(m, s, "")`) quand sa session quitte la liste ; un marqueur de trou (`history_gap`) n'est plus perdu si le suivi s'arrête juste après. `cancelTransfer` sur un transfert qui vient d'aboutir ne le marque plus `cancelled` : il garde son issue (`verified`). Une instruction dont une pièce jointe disparaît ou échoue juste avant l'envoi passe en `failed` (`attachment_failed`) au lieu de rester en `sending`. Après `close`, une compaction encore en cours ne rouvre plus l'historique, et deux compactions (`purgeMachineHistory`, `forgetMachine`) passent l'une après l'autre. `removeTransfer` ne touche que le téléphone : un envoi vérifié reste sur la machine jusqu'à son expiration (voir « Fichiers », point 4).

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
| `not_supported` | Fonction prévue mais pas encore prise en charge (aucune à ce jour). |
| `closed` | Le cœur est fermé. |
| `unknown_command` | Aucune commande de ce téléphone ne porte cet identifiant. |
| `command_in_flight` | Commande en cours de transmission : ni suppression ni nouvel essai. |
| `storage` | Historique local illisible ou impossible à écrire. |
| `bad_code` | Code ou QR code mal formé. |
| `machine_not_found` | Aucune machine ne s'annonce sous ce code. |
| `pairing_busy` | La machine a déjà une procédure d'appairage en cours. |
| `pairing_refused` | La machine a refusé l'appairage. |
| `pairing_failed` | Échange d'appairage interrompu ou invalide. |
| `unknown_transfer` | Aucun transfert de ce téléphone ne porte cet identifiant. |
| `source_unavailable` | Fichier local à envoyer illisible, absent ou modifié. |
| `destination_refused` | Destination d'une récupération impossible : fichier existant (rien n'est écrasé), répertoire absent. |
| `transfer_in_use` | Transfert joint à une instruction pas encore partie : ni retrait, ni second rattachement. |
| `attachment_failed` | Une pièce jointe de l'instruction a échoué, a été annulée ou retirée : l'instruction ne part pas. |
| `attachment_pending` | Réorientation (`steer`) avec une pièce jointe pas encore vérifiée. |

Les refus de la machine sur un fichier passent tels quels : `file_too_large`, `quota_exceeded`, `no_space`, `checksum_mismatch`, `size_mismatch`, `unknown_file`, `file_unavailable`, `capability_missing`…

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
| `(*Core) SetDeviceName(name string) error` | `setDeviceName(String)` | `bad_request` si vide |
| `(*Core) SetNetworkAvailable(bool)` | `setNetworkAvailable(boolean)` | |
| `(*Core) SetForeground(bool)` | `setForeground(boolean)` | |
| `(*Core) Reconnect(machineID string) error` | `reconnect(String)` | |
| `(*Core) Machines() (string, error)` | `machines()` | tableau de `machine` |
| `(*Core) RenameMachine(machineID, name string) (string, error)` | `renameMachine(String, String)` | `machine` |
| `(*Core) ForgetMachine(machineID string) error` | `forgetMachine(String)` | |
| `(*Core) RequestRevocation(machineID string) error` | `requestRevocation(String)` | la machine révoque le téléphone, puis le téléphone l'oublie ; machine connectée requise |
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
| `(*Core) SendFile(machineID, sessionID, path, name, mimeType string) (string, error)` | `sendFile(String ×5)` | `transfer` (envoi, `queued`) |
| `(*Core) SendInstructionWithFiles(machineID, sessionID, commandID, text, delivery, targetTurn, transferIDsJSON string) (string, error)` | `sendInstructionWithFiles(String ×7)` | `command` |
| `(*Core) DownloadFile(machineID, transferID, destDir string) (string, error)` | `downloadFile(String ×3)` | `transfer` (récupération, `queued`) |
| `(*Core) CancelTransfer(transferID string) error` | `cancelTransfer(String)` | |
| `(*Core) ResumeTransfer(transferID string) (string, error)` | `resumeTransfer(String)` | `transfer` |
| `(*Core) RemoveTransfer(transferID string, deleteLocalFile bool) error` | `removeTransfer(String, boolean)` | |
| `(*Core) Transfers(machineID, sessionID string) (string, error)` | `transfers(String, String)` | tableau de `transfer` |
| `(*Core) Transfer(transferID string) (string, error)` | `transfer(String)` | `transfer` |
| `(*Core) SetTransferListener(l TransferListener)` | `setTransferListener(TransferListener)` | |

Les arguments vides valent : `commandID` (tiré au hasard), `delivery` (`standard`), `sessionID` de `replyApproval` (cherché parmi les demandes en attente), `turnID` d'`interrupt` (tour en cours connu), `name` de `sendFile` (nom de base du chemin), `mimeType` (déduit du nom), `transferIDsJSON` (aucune pièce jointe), `machineID` de `downloadFile` (celle du transfert), `machineID` et `sessionID` de `transfers` (tous). `limit` vaut 100 s'il est nul, 1000 au plus.

### Rappels (`Listener`)

Les rappels arrivent sur un seul fil Go du cœur, dans l'ordre des changements. Ils ne doivent pas bloquer, ni appeler `close()`. Aucun rappel ne s'exécute après le retour de `close()` : le rappel en cours est attendu (5 s au plus), ceux en attente sont abandonnés. Le listener peut donc être libéré dès le retour de `close()`. Les objets JSON sont décrits plus bas.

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

Les transferts ont leur propre interface de rappel, `TransferListener`, réglée par `setTransferListener` : ainsi `Listener` ne change pas, et une implémentation Kotlin existante compile toujours. Ses rappels passent par le même fil, dans l'ordre, avec ceux de `Listener`.

| Méthode | Quand |
|---|---|
| `onTransfer(transferJSON)` | Un transfert a été créé (envoi, fichier offert par l'agent), a changé d'état ou de progression (au plus quatre fois par seconde), ou a été retiré (`deleted`). |

### Fichiers

1. Envoi vers l'agent : `sendFile(m, s, path, name, mime)` calcule taille et empreinte, crée un transfert `to_agent` et l'envoie dès que la machine est connectée. Le fichier ne parvient à l'agent que joint à une instruction : `sendInstructionWithFiles(m, s, commandID, text, delivery, targetTurn, "[\"t-…\"]")`, texte vide pour un fichier seul. L'instruction attend dans la file que ses pièces jointes soient vérifiées par la machine (F14-11), puis part avec elles ; si l'une échoue ou est annulée, elle est rendue `failed` (`attachment_failed`) et `retryCommand` la relance avec ses pièces jointes. `path` doit rester lisible et inchangé jusqu'à la vérification : une copie privée de l'application convient.
2. Réception : un fichier offert dans une session suivie (`follow`) devient un transfert `to_client` en état `offered` (`onTransfer`). `downloadFile(m, t, dest)` le récupère vers `dest`, un répertoire existant (nom du fichier assaini, suffixé ` (1)` s'il est pris) ou un chemin de fichier nouveau dans un répertoire existant. Rien n'est écrasé. Le contenu est écrit à part dans le répertoire d'état, vérifié (taille et empreinte), puis mis en place : `local_path` n'est rempli qu'après vérification.
3. Coupure : un transfert en cours passe à `suspended` et reprend seul à la reconnexion, là où il en était (octet reçu par la machine pour un envoi, octets déjà écrits pour une récupération). Fermer le cœur arrête les transferts sans changer leur état : ils reprennent à l'ouverture suivante.
4. `cancelTransfer` arrête un transfert en cours (`cancelled`, partiel effacé). `resumeTransfer` relance un transfert `failed` ou `cancelled`. `removeTransfer(t, deleteLocalFile)` le retire de la liste, et efface le fichier récupéré si demandé. Exception : sur un fichier reçu (`to_client`, `verified`), `deleteLocalFile` à vrai efface le fichier mais garde le transfert, en `deleted_locally`, pour qu'il se récupère de nouveau ; un second `removeTransfer` le retire. Si l'effacement échoue (`destination_refused`), le transfert redevient `verified`, avec son chemin. Il n'agit que sur le téléphone : un envoi déjà vérifié reste sur la machine. Ce fichier appartient à la session, d'autres clients le voient et peuvent le récupérer, et une instruction peut encore le citer ; la machine l'efface à son expiration (7 jours par défaut) et le compte dans son quota d'ici là. Le contrat n'a pas de demande d'effacement.

Les octets passent par le flux de fichiers de la machine (`/teskatl/file/1`), à part du flux de session : un gros transfert ne retarde ni les événements ni les commandes. Les limites (taille, quota, capacité `file_upload` de la session) sont celles de la machine.

### Suivre une session sans perte ni doublon

1. Lire l'historique local par pages avec `history(m, s, afterSeq, limit)`, jusqu'à `more = false`. Cette lecture marche hors ligne.
2. Appeler `follow(m, s)`. Le cœur s'abonne auprès de la machine après le dernier numéro gardé (`lastSeq`), garde chaque événement reçu, puis le livre par `onEvent`. Après une coupure, il reprend seul au dernier numéro.
3. Côté Kotlin, ne garder d'`onEvent` que les numéros strictement supérieurs au dernier émis. Relire une page d'historique après `follow` couvre ce qui a pu être gardé entre les deux étapes.

Après une purge, une session suivie repart du début du journal de la machine. Les numéros déjà vus sont alors filtrés par la même règle.

## Objets

### `options` (entrée d'`open`)

```json
{"listen_addrs": [], "rendezvous": ["/dns4/…/p2p/…"], "relays": ["/dns4/…/p2p/…"], "mdns": true, "force_relay": false,
 "session_poll_ms": 5000, "command_timeout_ms": 60000, "app_version": "0.1.0", "log_level": "warn"}
```

Tous les champs sont facultatifs, et la chaîne vide vaut `{}`. `mdns` vaut vrai par défaut. `rendezvous` sert à trouver une machine par le seul code ; `relays` donne les relais par lesquels la joindre ensuite, en plus de ceux qu'elle annonce. Pour un appairage par code hors du réseau local, donner les deux (un relais Tianguis fait souvent les deux, à la même adresse). Une adresse de relais invalide fait échouer `open` (`bad_request`). Le journal part sur la sortie d'erreur, donc dans logcat.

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
| `attachments` | chaînes ? | Transferts joints (identifiants de `transfer`). L'instruction ne part qu'une fois tous vérifiés. |
| `deleted` | booléen | Seulement dans `onCommand` : la commande vient d'être retirée. |

| État | Terminal | Sens |
|---|:---:|---|
| `queued` | non | Gardée sur le téléphone, en attente de la machine. |
| `sending` | non | Écrite vers la machine, sans accusé. |
| `received` | non | Enregistrée par le démon de la machine. |
| `accepted` | oui | Prise par l'agent. |
| `rejected` | oui | Rejetée par la machine ou l'agent, avec un code. |
| `failed` | oui | Jamais transmise : session terminée ou inconnue, tour visé fini, réorientation hors ligne. |
| `unknown` | oui | La machine n'a pas pu confirmer la prise par l'agent (`not_confirmed`, `command_timeout`, `session_unavailable`), ou l'accusé final n'est jamais revenu (`result_unknown`, voir plus bas). L'instruction a pu être traitée. |

Règles de la file d'envoi :

- Une instruction est gardée avec son identifiant avant toute transmission. La file survit à la fermeture du cœur.
- Les commandes d'une machine partent une à une, dans l'ordre de soumission, après une relève de la liste des sessions (F13-10). Une session terminée ou inconnue rend la commande `failed` et `undeliverable`.
- Si la connexion tombe avant l'accusé final, la commande garde son état (`sending` ou `received`). Au retour, elle est renvoyée avec le même identifiant : le démon ne l'applique qu'une fois et rend son issue. Elle n'est jamais dupliquée.
- Une commande qui n'a jamais quitté le téléphone (lien pas établi au moment de l'écriture) retourne à `queued`, sans compter d'envoi.
- Les renvois sont bornés : après 3 envois (`attempts`) sans accusé final, ou si la machine reste injoignable plus de deux délais d'accusé (`command_timeout_ms`, 60 s par défaut) après l'envoi, la commande passe à `unknown` avec `failure.code` = `result_unknown`. Elle redevient supprimable et relançable : la main revient à l'utilisateur.
- Les transferts suivent la même règle : jamais commencé, un transfert attend la connexion en `queued` ; commencé puis coupé, il reprend seul, mais après plus de 3 coupures de suite sans progrès, ou plus de deux délais d'accusé de suite sans connexion, il passe à `failed` (`machine_unreachable`, ou `result_unknown` pour un envoi complet dont la vérification n'est pas revenue). `resumeTransfer` le relance là où il en était.
- Une réorientation (`steer`) n'est pas mise en file : hors connexion, elle est rendue `failed` (`machine_unreachable`), et si `target_turn` n'est plus le tour en cours, elle est rendue `failed` (`turn_ended`).
- `retryCommand` remplace une commande `rejected`, `failed` ou `unknown` par une nouvelle, avec un nouvel identifiant, en fin de file. Ce n'est jamais automatique.
- `deleteCommand` retire une commande `queued` ou terminale. Une commande `sending` ou `received` ne peut pas l'être.

Exemples : `testdata/command_queued.json`, `testdata/command_rejected.json`, `testdata/command_deleted.json`, `testdata/command_with_files.json`.

### `transfer`

| Champ | Type | Sens |
|---|---|---|
| `id` | chaîne | Identifiant du transfert sur le téléphone. |
| `machine_id`, `session_id` | chaîne | |
| `direction` | chaîne | `to_agent` (envoi du téléphone) ou `to_client` (fichier offert par l'agent). |
| `file_id` | chaîne ? | Identifiant du fichier sur la machine : dès l'annonce d'un envoi, dès l'offre d'une récupération. |
| `name`, `size`, `mime_type`, `sha256` | | Nom, taille en octets, type, empreinte SHA-256 en hexadécimal. Le nom vient de la machine pour un fichier offert : il n'est pas sûr. |
| `caption` | chaîne ? | Légende donnée par l'agent. |
| `state` | chaîne | Voir ci-dessous. |
| `transferred` | entier | Octets reçus par la machine (envoi) ou par le téléphone (récupération). Progression : `transferred / size`. |
| `failure` | `failure` ? | Motif d'un échec, ou cause d'une suspension (diagnostic). |
| `source_path` | chaîne ? | Fichier local envoyé. |
| `dest_path` | chaîne ? | Destination demandée d'une récupération. |
| `local_path` | chaîne ? | Fichier écrit par une récupération vérifiée. |
| `command_id` | chaîne ? | Instruction à laquelle l'envoi est joint. |
| `created_at`, `updated_at` | date | |
| `deleted` | booléen | Seulement dans `onTransfer` : le transfert vient d'être retiré. |

| État | Terminal | Sens |
|---|:---:|---|
| `offered` | non | Fichier offert par l'agent, pas encore demandé. |
| `queued` | non | Demandé, en attente de la machine. |
| `in_progress` | non | Octets en route. |
| `suspended` | non | Lien coupé : reprise automatique à la reconnexion. |
| `verified` | oui | Complet, taille et empreinte vérifiées. |
| `failed` | oui | Refusé ou échoué (`failure`). `resumeTransfer` le relance. |
| `cancelled` | oui | Annulé par `cancelTransfer`. `resumeTransfer` le relance. |
| `deleted_locally` | oui | Fichier reçu, puis effacé du téléphone par `removeTransfer(t, true)`. Gardé dans la liste et dans l'historique local ; `downloadFile` le récupère de nouveau tant que la machine l'a (sinon `failed`, `unknown_file`). Un nouveau `removeTransfer` le retire. |

Correspondance avec `TransferState` de l'application : `offered` → `PROPOSED`, `queued` et `in_progress` → `IN_PROGRESS`, `suspended` → `SUSPENDED`, `verified` → `VERIFIED`, `failed` → `FAILED` (ou `EXPIRED` si `failure.code` vaut `unknown_file`), `cancelled` → `FAILED` pour un envoi et `PROPOSED` pour une récupération, `deleted_locally` → `PROPOSED` avec `removed` (fichier effacé du téléphone, à récupérer de nouveau, jamais automatiquement). Exemples : `testdata/transfer_*.json`.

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

`machine_id`, `session_id`, `cwd`, `created_at` (date de la demande sur la machine, facultatif), `approval` (demande du contrat : `id`, `turn_id`, `tool_call`, `source`, `deadline`, `requested_at`). Exemple : `testdata/pending_approvals.json`.

### `storage`

`history_bytes` (taille des événements gardés), `events` (leur nombre), `database_bytes` (taille du fichier, pages libres comprises) et `files_bytes` (fichiers récupérés encore présents à leur `local_path`, et récupérations partielles). Exemple : `testdata/storage.json`.

Pas de rappel de changement : l'application interroge `storageUsage()`. Raisons :

- La place change à chaque événement reçu d'une session suivie, donc presque en continu pendant un tour : un rappel serait du bruit, ou devrait être limité en fréquence, ce qui revient à interroger.
- Le calcul parcourt tout l'historique local (taille de chaque événement) et les fichiers reçus : son coût croît avec l'historique. Le faire à chaque changement coûterait plus que de le faire à la demande.
- La place n'est montrée que sur l'écran des données locales. Il suffit d'appeler `storageUsage()` à son ouverture, après chaque action qui la change (`purgeHistory`, `purgeMachineHistory`, `forgetMachine`, `removeTransfer` : elles sont terminées à leur retour), et au plus toutes les quelques secondes tant qu'il est visible.
- Ajouter une méthode à `Listener` casserait les implémentations existantes côté Kotlin (une interface gomobile impose toutes ses méthodes) ; le schéma n'ajoute que des méthodes de `Core`.

## Correspondance avec `TeskatlRepository`

| Membre | Façade |
|---|---|
| `machines`, `machine(id)` | `machines()` puis `onMachines` |
| `network` | état tenu par l'application, transmis par `setNetworkAvailable` |
| `reconnect` | `reconnect` |
| `renameMachine`, `finishPairing` | `renameMachine` |
| `forgetMachine(id, requestRevocation)` | `requestRevocation` si la révocation est demandée (`RevocationResult.Confirmed` au succès, `NotConfirmed` sur `machine_unreachable` ou `result_unknown`), sinon `forgetMachine`. |
| `requestRevocation` | `requestRevocation` : `revoke_self` sur le flux de session ; la machine confirme, coupe les flux du téléphone, puis le téléphone oublie la machine (comme `forgetMachine`). Hors ligne : `machine_unreachable`, rien ne change. Réponse perdue : `result_unknown` ; un nouvel appel à la reconnexion conclut. |
| `setMachineNotifications` | réglage de l'application |
| `pair`, `cancelPairing` | `pair` (bloquant), `onPairingStep`, `cancelPairing` |
| `sessions`, `session` | `sessions()`, `onSessions`, `refreshSessions` |
| `events(ref, afterSeq)` | `history` puis `follow`, `onEvent`, `onFollowEnded` |
| `pendingApprovals` | `pendingApprovals()`, à relire sur `onSessions` |
| `sendInstruction` | `sendInstruction`, ou `sendInstructionWithFiles` avec `attachments` |
| `commands`, `outbox`, `deleteCommand`, `retryCommand` | méthodes du même nom, `onCommand` |
| `interrupt`, `interrupting` | `interrupt`, `interrupting`, `onInterrupting` |
| `replyApproval` | `replyApproval` |
| `draft`, `saveDraft`, `settings`, `updateSettings` | données de l'application |
| `attach` | `sendFile` |
| `removeAttachment` | `removeTransfer(t, false)` (`transfer_in_use` si l'instruction n'est pas partie) |
| `transfers` | `transfers(m, s)` puis `onTransfer` |
| `download` | `downloadFile(m, t, dest)` |
| `cancelTransfer` | `cancelTransfer` |
| `deleteReceivedFile` | `removeTransfer(t, true)` : le transfert reste, en `deleted_locally` |
| `localFile` | `local_path` d'un transfert `verified` (nom à revérifier par `receivedFile`) |
| `storage`, `purgeLocalData` | `storageUsage`, `purgeHistory` (la file d'envoi est conservée) |
| `identity` | `deviceID`, `status` |
| `setVisibleSession` | phase 9 |
