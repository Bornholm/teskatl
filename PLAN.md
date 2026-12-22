# Teskatl, plan d'implémentation

Teskatl permet de suivre et de piloter depuis un téléphone Android un agent Pi lancé en interactif sur une machine de développement. Le texte se tape en local sur le téléphone et part en un bloc. L'agent renvoie ses réponses, ses appels d'outils et ses demandes d'approbation sous forme d'événements. Les fichiers circulent dans les deux sens.

Ce plan couvre trois composants : le démon Go, l'extension Pi et l'application Android. Il s'appuie sur le code de `../tianguis` pour le transport, l'appairage et le build mobile.

Pi est la première cible, pas la seule. Le démon et l'application doivent pouvoir gérer d'autres agents à terme, OpenCode en premier. Seule l'extension est propre à Pi. La section « Rester indépendant de l'agent » fixe les règles qui en découlent.

## État au 2026-12-22

| Phase | État |
|---|---|
| 0. Dépôt et vérifications préalables | Faite. |
| 1. Boucle locale de bout en bout | Faite. |
| 2. Journal, historique et reprise | Faite. |
| 3. Approbations à deux entrées | Faite. |
| 4. Fichiers | Faite, et étendue à l'accès distant (`/teskatl/file/1`). |
| 5. Réseau et appairage | Faite. Le laboratoire réseau de Tianguis n'a pas été rejoué ; les chemins relayés sont testés sur la boucle locale. |
| 6. Maquettes | Faites, voir `docs/design/README.md`. |
| 7. Façade gomobile | Faite. Fichiers, révocation demandée par le téléphone et nom modifiable compris. API et schéma dans `mobile/SCHEMA.md`. |
| 8. Application Android | En cours, sur sa propre branche. |
| 9. Arrière-plan et notifications | Pas commencée. |
| 10. Durcissement et diffusion | En partie : négociation de version, unité systemd utilisateur (`deploy/systemd`), `make install`, `teskatl init` et `teskatl doctor`, installation de l'extension par `pi install`. Restent le modèle de menace écrit, le fuzzing des décodeurs, le paquet npm et l'APK signé. |
| 11. Ensuite | Pas commencée. |

L'intégration des phases 4, 5 et 7 se fait sur la branche `integration`.

### Écarts assumés

- **Tianguis copié, pas importé.** Les paquets de transport, de découverte, de rendez-vous et d'appairage de Tianguis sont copiés dans `internal/p2p` et `internal/pairing`, avec leur origine en tête des fichiers copiés. Les importer aurait lié Teskatl aux paquets internes de Tianguis, et l'appairage devait changer : un code faux ne consomme pas l'offre, l'appareil remet son nom, la machine compte les essais. Une mise à jour de Tianguis ne passe donc pas seule.
- **Le fichier est déposé par l'adaptateur.** Le plan prévoyait que le démon écrive dans `.teskatl/inbox/`. C'est l'adaptateur qui le fait : il connaît le répertoire de travail réel de l'agent et tourne avec les droits de l'utilisateur dans ce répertoire. Le démon garde le fichier vérifié dans son propre stockage et donne à l'adaptateur son chemin local ; l'adaptateur le copie et vérifie la copie. Un autre adaptateur choisit sa façon de présenter le fichier à son agent.
- **Protocole de fichiers séparé.** Les fichiers passent sur un flux libp2p à part, `/teskatl/file/1`, et non sur le flux de session. Un gros transfert ne retarde ni les événements ni les accusés des instructions. Les messages sont ceux du contrat local, avec des morceaux d'octets bruts dans le CBOR. Le flux de session refuse une requête de fichier en citant ce protocole.
- **Noms du contrat.** Les messages locaux portent les noms du modèle commun (`approval_request`, `approval_reply`, `cancel`, `file_offer`, `prompt` avec pièces jointes) plutôt que ceux du tableau ci-dessous, qui reste l'intention de départ. Le contrat exact est dans `proto/doc.go`.
- **Révocation par le téléphone.** Un appareil peut demander la révocation de son propre appairage (`revoke_self`). Les autres opérations d'administration restent réservées au socket local.

## Architecture

```text
 Téléphone Android                          Machine de développement
 ┌──────────────────────┐                   ┌───────────────────────────┐
 │ UI Kotlin / Compose  │                   │ pi, en interactif         │
 │ Façade gomobile      │                   │ └─ extension TypeScript   │
 └──────────┬───────────┘                   └────────────┬──────────────┘
            │                                            │ socket Unix, JSONL
            │        libp2p, direct ou relais            │
            └───────────────────────────────►┌───────────▼──────────────┐
                                             │ démon teskatl, en Go     │
                                             │ identité, appairage,     │
                                             │ journal, fichiers        │
                                             └──────────────────────────┘
```

Un téléphone s'appaire avec plusieurs machines. Une machine accepte plusieurs téléphones. Chaque `pi` lancé sur une machine devient une session que le téléphone voit dans la liste de cette machine.

## Rester indépendant de l'agent

Un adaptateur relie un agent au démon. L'extension Pi est le premier. Les suivants peuvent être une extension d'un autre outil, ou un module du démon qui pilote l'agent par ACP ou par son API.

Quatre règles s'appliquent dès la phase 1 :

1. Le démon et l'application ne connaissent que le modèle commun : session, message, appel d'outil, demande d'approbation, fichier, état. Aucun nom d'événement ou de commande de Pi ne sort de l'extension.
2. Le protocole local est le contrat de tout adaptateur. L'extension traduit les événements de Pi vers ce contrat. Le démon ne traduit rien.
3. Chaque session annonce son agent et ses capacités dans `hello` : images, message pendant un tour, approbations, envoi de fichiers, interruption. L'application masque ce qu'une session ne sait pas faire.
4. Ce qui n'entre pas dans le modèle commun passe dans un champ `extra` que l'application peut ignorer.

Le modèle commun reprend les noms et les états d'ACP. Un agent qui parle ACP se branche alors avec un adaptateur court.

## Décisions prises

| Sujet | Décision |
|---|---|
| Agents | Pi d'abord. Le démon, les deux protocoles et l'application ne dépendent d'aucun agent. |
| Mode Pi | Interactif. L'extension tourne dans le processus de la TUI. Le mode RPC attend la phase 11. |
| Réseau dans l'extension | Aucun. L'extension parle au démon par socket Unix. Go en `js/wasm` n'a pas de sockets. |
| Transport | libp2p, QUIC et TCP, relais de secours, comme Tianguis. |
| Protocole téléphone | Messages CBOR sur flux libp2p, calqués sur ACP pour les noms et les états. |
| Protocole local | JSONL sur socket Unix, un enregistrement par ligne. |
| État | Le démon garde le journal de chaque session. Le téléphone reprend à partir d'un curseur. |
| Langages | Go pour le démon et le cœur mobile, TypeScript pour l'extension, Kotlin et Compose pour l'UI. |

## Ce qui vient de Tianguis

| Besoin | Source dans `../tianguis` | Réutilisation |
|---|---|---|
| Hôte libp2p, relais, hole punching | `adapters/libp2p`, `transport` | Import direct, ces paquets sont publics |
| Découverte mDNS et rendez-vous | `discovery`, `adapters/discovery` | Import direct |
| Appairage par code court | `internal/pairing` | Paquet interne, voir la décision ouverte ci-dessous |
| Relais | `cmd/tianguis-relay` | Copie réduite dans `cmd/teskatl-relay` : relais Circuit v2 et rendez-vous seuls, mêmes protocoles ; un `tianguis-relay` 0.6.2 reste utilisable |
| Build `.aar` | cible `aar` du `Makefile` | Copie de la cible, avec `-javapkg org.teskatl.core` |
| Service Android | `EngineService.kt` | Copie adaptée |
| Laboratoire réseau | `integration/networklab` | Réutilisé pour les tests de la phase 5 |

Décision ouverte. `internal/pairing` dépend de `internal/codec` et de `internal/protocol/wire`, qu'un autre module ne peut pas importer. Je recommande de copier ces trois paquets dans Teskatl pour démarrer, puis de les sortir dans un module partagé si les deux copies divergent.

## Arborescence visée

```text
cmd/teskatl/          démon et commandes : daemon, pair, devices, sessions, attach
internal/local/       serveur du socket Unix, protocole JSONL
internal/session/     registre des sessions, journal, curseurs
internal/remote/      protocoles libp2p : session, fichiers
internal/pairing/     appairage, liste des téléphones autorisés
internal/files/       boîte de réception et d'envoi
internal/store/       bbolt : identité, appareils, journaux
proto/                types partagés des deux protocoles, golden files
mobile/               façade gomobile
adapters/pi/          extension Pi, TypeScript
adapters/             un dossier par agent ajouté ensuite
android/              application Kotlin
docs/design/          maquettes
```

## Les deux protocoles

### Local, entre un adaptateur et le démon

Socket `$XDG_RUNTIME_DIR/teskatl/daemon.sock`, mode `0600`. Chaque ligne est un objet JSON avec un champ `type`. Le tableau écrit « extension » parce que l'extension Pi est le premier adaptateur. Tout autre adaptateur parle le même protocole.

| Sens | Type | Contenu |
|---|---|---|
| extension vers démon | `hello` | version, agent, capacités, répertoire de travail, identifiant de session, modèle |
| extension vers démon | `event` | un événement de session : message, delta, outil, état |
| extension vers démon | `history` | les entrées déjà présentes dans la session, à l'ouverture |
| extension vers démon | `permission_request` | identifiant, outil, arguments |
| extension vers démon | `permission_closed` | identifiant, réponse donnée au clavier |
| extension vers démon | `file_offer` | chemin d'un fichier que l'agent envoie au téléphone |
| extension vers démon | `bye` | raison : `quit`, `new`, `resume`, `fork`, `reload` |
| démon vers extension | `prompt` | texte, images, mode de livraison |
| démon vers extension | `permission_reply` | identifiant, décision |
| démon vers extension | `abort` | interrompre le tour en cours |
| démon vers extension | `file_received` | chemin local d'un fichier venu du téléphone |

### Distant, entre le démon et le téléphone

Trois protocoles libp2p, en CBOR.

| Protocole | Rôle |
|---|---|
| `/teskatl/pair/1` | appairage par code court |
| `/teskatl/session/1` | liste des sessions, abonnement, événements, prompts, approbations |
| `/teskatl/file/1` | transfert d'un fichier, par blocs, avec empreinte |

Chaque événement d'une session porte un numéro de séquence croissant. Le téléphone s'abonne avec le dernier numéro reçu et le démon rejoue la suite. Le démon refuse tout flux dont le pair n'est pas dans la liste des téléphones autorisés.

## Étapes

Chaque phase se termine par un critère vérifiable. Les phases 1 à 4 n'ont besoin ni du réseau ni d'Android.

### Phase 0. Dépôt et vérifications préalables

1. Initialiser le dépôt git et le module Go. Chemin supposé `github.com/bornholm/teskatl`, à confirmer.
2. Poser le `Makefile` avec `test`, `lint`, `adapter-pi`, `aar`, `apk`.
3. Copier `internal/pairing`, `internal/codec` et `internal/protocol/wire` depuis Tianguis.
4. Lever les trois points de la section « Vérifications préalables ».

Fini quand `make test` passe sur un dépôt vide de logique et que les trois vérifications ont une réponse écrite dans ce fichier.

### Phase 1. Boucle locale de bout en bout

But : valider le relais d'événements et l'injection de messages, avec un client en ligne de commande à la place du téléphone.

1. Définir dans `proto/` les types du protocole local et leurs fichiers de référence. Ces types décrivent le modèle commun, sans vocabulaire propre à Pi.
2. Écrire `internal/local`, le serveur du socket, et `internal/session`, un registre en mémoire.
3. Écrire l'extension :
   - connexion au socket à `session_start`, envoi de `hello` ;
   - relais de `message_start`, `message_update`, `message_end`, des événements d'outils et de `agent_settled` ;
   - réception de `prompt`, appel de `pi.sendUserMessage`, avec `deliverAs` si un tour est en cours ;
   - `bye` à `session_shutdown`, reconnexion si le démon redémarre.
4. Démarrer le démon depuis l'extension s'il ne répond pas.
5. Écrire `teskatl sessions` et `teskatl attach <session>`, qui affiche les événements et envoie les lignes tapées.

6. Écrire un faux adaptateur de test, qui joue une session scénarisée sans Pi. Il sert aux tests du démon et prouve que le protocole local se suffit.

Fini quand un message tapé dans `teskatl attach` apparaît dans la TUI de Pi, que la réponse de l'agent s'affiche dans les deux terminaux, et que le faux adaptateur passe les mêmes tests sans que le démon contienne le mot Pi.

### Phase 2. Journal, historique et reprise

1. Persister le journal de chaque session dans bbolt, avec les numéros de séquence.
2. À l'ouverture, envoyer `history` depuis `ctx.sessionManager` pour que le journal contienne les messages antérieurs.
3. Gérer `new`, `resume` et `fork` : fermer la session courante, en ouvrir une autre, garder le lien entre les deux.
4. Faire reprendre `teskatl attach` à partir d'un curseur.
5. Borner le journal par session, en taille et en âge.

Fini quand on coupe `teskatl attach` pendant un tour, qu'on le relance, et qu'il affiche la suite sans trou ni doublon.

### Phase 3. Approbations à deux entrées

1. Dans l'extension, intercepter `tool_call` selon une politique configurable : jamais, outils destructeurs, toujours.
2. Ouvrir `ctx.ui.confirm` avec un `AbortSignal` et envoyer `permission_request` au démon.
3. Si la réponse vient du démon, fermer le dialogue par le signal et appliquer la décision.
4. Si la réponse vient du clavier, envoyer `permission_closed` pour retirer la demande côté client.
5. Ajouter `abort` pour interrompre un tour depuis le client.

Fini quand la même demande s'approuve soit au clavier, soit depuis `teskatl attach`, et que l'autre côté se met à jour dans les deux cas.

### Phase 4. Fichiers

1. Vers l'agent. Le démon écrit le fichier dans `.teskatl/inbox/` du répertoire de travail et l'extension injecte un message qui cite le chemin. Une image part en base64 dans le prompt.
2. Vers le téléphone. L'extension déclare l'outil `send_to_phone` avec `pi.registerTool`. Il prend un chemin et une légende, et envoie `file_offer`.
3. Borner la taille et refuser les chemins hors du répertoire de travail, sauf option explicite.
4. Ajouter `teskatl send <session> <fichier>` et la réception côté `attach` pour tester sans téléphone.

Fini quand un fichier envoyé par la commande arrive dans la boîte de réception et que l'agent le lit, et qu'un fichier envoyé par l'outil arrive chez le client avec la bonne empreinte.

### Phase 5. Réseau et appairage

1. Monter l'hôte libp2p du démon avec `adapters/libp2p`, une identité persistante et la liste des relais en configuration.
2. Exposer `/teskatl/session/1` et `/teskatl/file/1`, en traduisant depuis le registre de la phase 2.
3. Écrire l'appairage :
   - `teskatl pair` tire un code court, s'annonce, et affiche le code et un QR ;
   - le QR contient le code, l'identifiant du pair, le nom de la machine et les adresses de relais et de rendez-vous ;
   - l'échange CPace et ML-KEM de Tianguis remet au téléphone le descripteur de la machine ;
   - un code incorrect ne consomme pas l'offre : le même code sert à nouveau, dans la limite d'un petit nombre de tentatives. Tianguis consomme l'offre dès le premier échange, la copie de `internal/pairing` est donc à modifier sur ce point ;
   - le démon ajoute le pair authentifié par le transport à sa liste d'appareils autorisés.
4. Écrire `teskatl devices list` et `teskatl devices revoke`.
5. Donner à `teskatl attach` un mode distant, qui passe par libp2p depuis une autre machine. Il sert de client de test et de référence pour la façade mobile.
6. Faire tourner les scénarios du laboratoire réseau de Tianguis sur ce client.

Fini quand une deuxième machine s'appaire par code, suit une session à travers deux NAT, et perd l'accès dès la révocation.

### Phase 6. Maquettes avec un agent Design

À lancer dès la fin de la phase 3, en parallèle des phases 4 et 5. Les états et les messages sont alors stables.

Le brief donné à l'agent contient ce plan, la liste d'écrans ci-dessous et les contraintes : Android, Material 3, thèmes clair et sombre, usage à une main, lecture de code sur petit écran. Les maquettes ne supposent pas Pi. Une même liste mélange des sessions de plusieurs agents, et une session peut ne pas offrir toutes les capacités.

| Écran | Contenu |
|---|---|
| Machines | liste des machines appairées, état de connexion de chacune, nombre de sessions actives, ajout |
| Appairage | scan du QR, saisie manuelle du code, nommage de la machine, échec et nouvelle tentative |
| Sessions | sessions d'une machine, agent de chaque session, répertoire, état : en attente, en cours, approbation requise |
| Conversation | messages, texte en cours de génération, appels d'outils repliables, blocs de code, diff |
| Saisie | champ local, pièces jointes, envoi pendant un tour en mode `steer` ou `followUp`, interruption |
| Approbation | outil, arguments, accepter ou refuser, depuis la conversation et depuis une notification |
| Fichiers | fichiers reçus de l'agent, ouverture, partage vers une autre application |
| Réglages | révocation d'une machine, relais, notifications, thème |
| États dégradés | hors ligne, reconnexion en cours, machine injoignable, envoi en file d'attente |

Livrables dans `docs/design/` : les maquettes de chaque écran dans les deux thèmes, le parcours d'appairage complet, et les jetons de couleur, de typographie et d'espacement.

Fini quand chaque écran du tableau a sa maquette, et que le parcours avec deux machines appairées est couvert.

### Phase 7. Façade gomobile

1. Écrire le paquet `mobile` sur le modèle de celui de Tianguis : fonctions simples, résultats en JSON, erreurs codées.
2. Fonctions de base : `Start`, `Stop`, `Status`.
3. Machines : `Pair`, `Machines`, `RenameMachine`, `ForgetMachine`. Le téléphone a une seule identité. Il garde pour chaque machine son identifiant de pair, son nom et ses adresses.
4. Sessions : `Sessions`, `Subscribe` avec un curseur, `SendPrompt`, `ReplyPermission`, `Abort`.
5. Fichiers : `SendFile`, `ReceiveFile`.
6. Remonter les événements par une interface de rappel que Kotlin implémente.
7. Garder en local l'historique et une file d'envoi, pour afficher et saisir hors ligne.
8. Tenir une connexion par machine, avec reconnexion et recul exponentiel.

Fini quand `make aar` produit l'archive et qu'un test instrumenté s'appaire avec un démon et reçoit les événements d'une session.

### Phase 8. Application Android

1. Créer le projet Compose et brancher l'archive, sur le modèle du dossier `android` de Tianguis.
2. Écran Machines et parcours d'appairage, avec scan du QR et saisie du code.
3. Écran Sessions, mis à jour en direct pour chaque machine connectée.
4. Écran Conversation : rendu Markdown, blocs de code, texte en flux, appels d'outils.
5. Saisie locale, avec envoi en file d'attente si la machine est hors ligne.
6. Approbations dans la conversation.
7. Pièces jointes : sélecteur de fichiers, appareil photo, cible de partage depuis une autre application.
8. Réception des fichiers de l'agent, ouverture et partage.
9. Réglages et révocation.

Fini quand, avec deux machines appairées, on envoie une instruction à une session de chacune, on approuve un outil et on échange un fichier dans chaque sens.

### Phase 9. Arrière-plan et notifications

1. Service au premier plan actif tant qu'une session est suivie, repris de `EngineService.kt`.
2. Notifications locales pour une fin de tour, une demande d'approbation et un fichier reçu. Boutons accepter et refuser dans la notification.
3. Réveil quand l'application est arrêtée. Le démon demande au relais d'envoyer un push sans contenu, et l'application se reconnecte pour lire l'événement. FCM ou UnifiedPush, à décider après vérification.
4. Mesurer la consommation sur une journée avec une session ouverte.

Fini quand une demande d'approbation arrive sur un téléphone verrouillé depuis une heure, en moins de trente secondes.

### Phase 10. Durcissement et diffusion

1. Écrire le modèle de menace : relais curieux, téléphone volé, machine partagée, fichier piégé.
2. Tests de fuzzing sur les décodeurs des deux protocoles.
3. Négociation de version dans `hello` et dans l'ouverture de `/teskatl/session/1`.
4. Unité systemd utilisateur pour le démon.
5. Paquet npm de l'extension, installable par la commande de Pi.
6. APK signé et notes de version.

### Phase 11. Ensuite

- Adaptateur ACP générique dans le démon, avec `coder/acp-go-sdk`. OpenCode est le premier agent branché, par `opencode acp`. L'ajout ne doit toucher ni le protocole distant ni l'application. Si l'un des deux doit changer, c'est le modèle commun qui est à corriger.
- Sessions démarrées depuis le téléphone, par `pi --mode rpc` lancé par le démon.
- Client iOS sur la même façade gomobile.

## Vérifications préalables

Les trois points de la phase 0, vérifiés le 2026-12-21 dans la documentation.

| Point | Réponse | Conséquence |
|---|---|---|
| Lecture de l'historique par `ctx.sessionManager` | Confirmé. `getEntries()` rend toutes les entrées, `getBranch()` la branche courante, `buildContextEntries()` la branche active après compaction. `getSessionId()` et `getSessionFile()` identifient la session. | La phase 2 lit l'historique par `getBranch()`. |
| Plafond du service `dataSync` sur Android 15 | Confirmé. Une application qui cible Android 15 a droit à 6 h par 24 h pour ses services `dataSync`. Le système appelle ensuite `Service.onTimeout`, et le compteur repart quand l'utilisateur ramène l'application au premier plan. | Le service au premier plan ne suffit pas pour une veille continue. La phase 9 doit gérer `onTimeout` et prévoir le réveil par push. |
| Push de réveil | Non tranché. | Décision en phase 9, voir DO-04 dans `SPEC.md`. |

## Risques

| Risque | Effet | Parade |
|---|---|---|
| L'API d'extension de Pi change | L'extension casse à une mise à jour | Garder l'extension mince, fixer la version testée, tests sur les fichiers de référence |
| Reconnexion lente, 4 à 17 s mesurés dans Tianguis | Attente à l'ouverture de l'application | Historique local, file d'envoi, état de connexion visible |
| NAT symétriques des deux côtés | Tout passe par le relais, 1,2 Mio/s mesuré | Suffisant pour le texte, prévenir avant un gros fichier |
| Android arrête l'application | Approbation manquée, agent bloqué | Phase 9, et délai d'expiration configurable côté extension |
| Deux réponses à la même approbation | Décision incohérente | Le démon retient la première et notifie l'autre côté |
