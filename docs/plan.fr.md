# Teskatl, plan d'implémentation

Teskatl permet de suivre et de piloter depuis un téléphone Android un agent de code lancé en interactif sur une machine de développement. Le texte se tape en local sur le téléphone et part en un bloc. L'agent renvoie ses réponses, ses appels d'outils et ses demandes d'approbation sous forme d'événements. Les fichiers circulent dans les deux sens.

Le plan couvre trois composants : le démon Go, l'extension Pi et l'application Android. La [spécification fonctionnelle](spec.fr.md) détaille chaque fonction ; ce document dit comment le travail est découpé, ce qui est fait et ce qui reste.

Pi est la première cible, pas la seule. Le démon et l'application doivent pouvoir gérer d'autres agents, OpenCode en premier. Seule l'extension est propre à Pi. La section « Rester indépendant de l'agent » fixe les règles qui en découlent.

## État

| Phase | État |
|---|---|
| 0. Dépôt et outillage | Faite. |
| 1. Boucle locale de bout en bout | Faite. |
| 2. Journal, historique et reprise | Faite. |
| 3. Approbations à deux entrées | Faite pour le relais des demandes d'un agent. La politique ajoutée par l'extension Pi a été retirée. |
| 4. Fichiers | Faite, et étendue à l'accès distant (`/teskatl/file/1`). |
| 5. Réseau et appairage | Faite. Les chemins relayés sont testés en local, à travers `teskatl-relay`. Pas encore de test à travers deux NAT réels. |
| 6. Maquettes | Faites, voir [design/README.md](design/README.md). |
| 7. Façade gomobile | Faite. API et schéma dans [mobile-schema.md](mobile-schema.md). |
| 8. Application Android | Faite. Testée sur émulateur. |
| 9. Arrière-plan et notifications | Faite, sauf le réveil par push (non décidé). |
| 10. Durcissement et diffusion | En partie. Fait : négociation de version, unité systemd utilisateur, `make install`, `teskatl init`, `teskatl doctor`, installation de l'extension par `pi install`, relais `teskatl-relay`, APK signé et versions GitHub. Reste : le modèle de menace écrit, le fuzzing des décodeurs, le paquet npm de l'extension. |
| 11. Ensuite | Pas commencée. |

### Écarts avec l'intention de départ

- Le code réseau est copié, pas importé. Le transport, la découverte, le rendez-vous, le relais et l'appairage viennent d'un projet antérieur du même auteur. Ils sont copiés dans `internal/p2p` et `internal/pairing`, avec leur origine en tête des fichiers. L'appairage a changé en route : un code faux ne consomme pas l'offre, l'appareil remet son nom, la machine compte les essais. Les deux copies évoluent donc séparément.
- Le fichier est déposé par l'adaptateur. Le plan prévoyait que le démon écrive dans `.teskatl/inbox/`. C'est l'adaptateur qui le fait : il connaît le répertoire de travail réel de l'agent et tourne avec les droits de l'utilisateur dans ce répertoire. Le démon garde le fichier vérifié dans son propre stockage et donne à l'adaptateur son chemin local ; l'adaptateur le copie et vérifie la copie. Un autre adaptateur choisit sa façon de présenter le fichier à son agent.
- Protocole de fichiers séparé. Les fichiers passent sur un flux libp2p à part, `/teskatl/file/1`, et non sur le flux de session. Un gros transfert ne retarde ni les événements ni les accusés des instructions. Les messages sont ceux du contrat local, avec des morceaux d'octets bruts dans le CBOR. Le flux de session refuse une requête de fichier en citant ce protocole.
- Noms du contrat. Les messages locaux portent les noms du modèle commun (`approval_request`, `approval_reply`, `cancel`, `file_offer`, `prompt` avec pièces jointes) plutôt que ceux du tableau plus bas, qui reste l'intention de départ. Le contrat exact est dans `proto/doc.go`.
- Révocation par le téléphone. Un appareil peut demander la révocation de son propre appairage (`revoke_self`). Les autres opérations d'administration restent réservées au socket local.
- Pas de contrôle des exécutions. La phase 3 ajoutait des demandes d'approbation dans l'extension Pi. Elles sont retirées : Teskatl transporte les entrées et les sorties, et le contrôle des commandes revient à des extensions spécialisées. Le modèle commun garde les approbations, pour relayer celles d'un agent qui a son propre mécanisme.
- Relais. Le dépôt contient son propre relais Circuit v2 et serveur de rendez-vous, `teskatl-relay`. Aucun relais n'est configuré par défaut.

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

Quatre règles :

1. Le démon et l'application ne connaissent que le modèle commun : session, message, appel d'outil, demande d'approbation, fichier, état. Aucun nom d'événement ou de commande de Pi ne sort de l'extension. `make neutral` le vérifie.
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
| Transport | libp2p, QUIC et TCP, relais Circuit v2 de secours. |
| Protocole téléphone | Messages CBOR sur flux libp2p, calqués sur ACP pour les noms et les états. |
| Protocole local | JSONL sur socket Unix, un enregistrement par ligne. |
| État | Le démon garde le journal de chaque session. Le téléphone reprend à partir d'un curseur. |
| Langages | Go pour le démon et le cœur mobile, TypeScript pour l'extension, Kotlin et Compose pour l'UI. |

## Arborescence

```text
cmd/teskatl/          démon et commandes
cmd/teskatl-relay/    relais Circuit v2 et rendez-vous
internal/local/       serveur du socket Unix, protocole JSONL
internal/session/     registre des sessions, journal, curseurs
internal/remote/      protocoles libp2p : session, fichiers
internal/pairing/     appairage par code court
internal/p2p/         hôte libp2p, découverte, relais, rendez-vous
internal/files/       stockage des fichiers échangés
internal/store/       bbolt : identité, appareils, journaux
proto/                contrat local, fichiers de référence
mobile/               façade gomobile
adapters/pi/          extension Pi, TypeScript
android/              application Kotlin
deploy/systemd/       unités systemd du démon et du relais
docs/                 documentation
```

## Les deux protocoles

### Local, entre un adaptateur et le démon

Socket `$XDG_RUNTIME_DIR/teskatl/daemon.sock`, mode `0600`. Chaque ligne est un objet JSON avec un champ `type`. Le tableau suivant est l'intention de départ ; les noms réels sont dans `proto/doc.go` (voir « Écarts »).

| Sens | Type | Contenu |
|---|---|---|
| adaptateur vers démon | `hello` | version, agent, capacités, répertoire de travail, identifiant de session, modèle |
| adaptateur vers démon | `event` | un événement de session : message, delta, outil, état |
| adaptateur vers démon | `history` | les entrées déjà présentes dans la session, à l'ouverture |
| adaptateur vers démon | `permission_request` | identifiant, outil, arguments |
| adaptateur vers démon | `permission_closed` | identifiant, réponse donnée au clavier |
| adaptateur vers démon | `file_offer` | chemin d'un fichier que l'agent envoie au téléphone |
| adaptateur vers démon | `bye` | raison : `quit`, `new`, `resume`, `fork`, `reload` |
| démon vers adaptateur | `prompt` | texte, images, mode de livraison |
| démon vers adaptateur | `permission_reply` | identifiant, décision |
| démon vers adaptateur | `abort` | interrompre le tour en cours |
| démon vers adaptateur | `file_received` | chemin local d'un fichier venu du téléphone |

### Distant, entre le démon et le téléphone

Trois protocoles libp2p, en CBOR.

| Protocole | Rôle |
|---|---|
| `/teskatl/pair/1` | appairage par code court |
| `/teskatl/session/1` | liste des sessions, abonnement, événements, prompts, approbations |
| `/teskatl/file/1` | transfert d'un fichier, par blocs, avec empreinte |

Chaque événement d'une session porte un numéro de séquence croissant. Le téléphone s'abonne avec le dernier numéro reçu et le démon rejoue la suite. Le démon refuse tout flux dont le pair n'est pas dans la liste des téléphones autorisés.

## Phases

Chaque phase se termine par un critère vérifiable. Les phases 1 à 4 n'ont besoin ni du réseau ni d'Android. Les phases faites sont résumées par leur critère de fin.

### Phase 0. Dépôt et outillage

Module Go, `Makefile` (`test`, `lint`, `adapter-pi`, `aar`), paquets d'appairage et de codage repris du projet antérieur.

### Phase 1. Boucle locale de bout en bout

Types du protocole local dans `proto/`, serveur du socket, registre des sessions, extension Pi, `teskatl sessions` et `teskatl attach`, faux adaptateur de test.

Fini quand un message tapé dans `teskatl attach` apparaît dans la TUI de Pi, que la réponse de l'agent s'affiche dans les deux terminaux, et que le faux adaptateur passe les mêmes tests sans que le démon contienne le mot Pi.

### Phase 2. Journal, historique et reprise

Journal persistant dans bbolt, import de l'historique de la session à l'ouverture, enchaînement des sessions (`new`, `resume`, `fork`), reprise de `attach` à partir d'un curseur, journal borné en taille et en âge.

Fini quand on coupe `teskatl attach` pendant un tour, qu'on le relance, et qu'il affiche la suite sans trou ni doublon.

### Phase 3. Approbations à deux entrées

Politique d'approbation configurable dans l'extension (jamais, outils destructeurs, toujours), dialogue local et demande au démon en parallèle, première réponse retenue, interruption d'un tour depuis le client.

Fini quand la même demande s'approuve soit au clavier, soit depuis `teskatl attach`, et que l'autre côté se met à jour dans les deux cas.

### Phase 4. Fichiers

Fichiers vers l'agent par la boîte de réception `.teskatl/inbox/`, outil `send_to_phone` vers les clients, taille bornée, chemins confinés au répertoire de travail, `teskatl send`.

Fini quand un fichier envoyé par la commande arrive dans la boîte de réception et que l'agent le lit, et qu'un fichier envoyé par l'outil arrive chez le client avec la bonne empreinte.

### Phase 5. Réseau et appairage

Hôte libp2p avec identité persistante, relais et rendez-vous en configuration, protocoles `/teskatl/session/1` et `/teskatl/file/1`, appairage par code court et QR code (échange CPace et ML-KEM, essais comptés par la machine), `teskatl devices`, client distant `teskatl remote`.

Fini quand une deuxième machine s'appaire par code, suit une session à travers un relais, et perd l'accès dès la révocation. Reste à faire : le même essai à travers deux NAT réels.

### Phase 6. Maquettes

Maquettes des écrans en thèmes clair et sombre, parcours d'appairage, jetons de couleur, de typographie et d'espacement. Les jetons et les choix sont dans [design/README.md](design/README.md).

### Phase 7. Façade gomobile

Paquet `mobile` : fonctions simples, résultats en JSON, erreurs codées, rappels implémentés en Kotlin, historique local, file d'envoi, une connexion par machine avec reconnexion.

Fini quand `make aar` produit l'archive et qu'un test s'appaire avec un démon et reçoit les événements d'une session.

### Phase 8. Application Android

Écrans Machines, appairage, Sessions, Conversation, saisie avec file d'attente hors ligne, approbations, pièces jointes, fichiers reçus, réglages et révocation.

Fini quand, avec deux machines appairées, on envoie une instruction à une session de chacune, on approuve un outil et on échange un fichier dans chaque sens.

### Phase 9. Arrière-plan et notifications

Fait : service au premier plan, notifications locales (fin de tour, demande d'approbation, fichier reçu, échec), actions Accepter et Refuser dans la notification.

Reste :

1. Réveil quand l'application est arrêtée. Le démon demanderait au relais d'envoyer un push sans contenu, et l'application se reconnecterait pour lire l'événement. FCM ou UnifiedPush, à décider (DO-04 de la spécification).
2. Mesurer la consommation sur une journée avec une session ouverte.

Critère de fin : une demande d'approbation arrive sur un téléphone verrouillé depuis une heure, en moins de trente secondes.

### Phase 10. Durcissement et diffusion

Reste :

1. Écrire le modèle de menace : relais curieux, téléphone volé, machine partagée, fichier piégé.
2. Tests de fuzzing sur les décodeurs des deux protocoles.
3. Paquet npm de l'extension, installable par la commande de Pi.

### Phase 11. Ensuite

- Adaptateur ACP générique dans le démon, avec `coder/acp-go-sdk`. OpenCode est le premier agent branché, par `opencode acp`. L'ajout ne doit toucher ni le protocole distant ni l'application. Si l'un des deux doit changer, c'est le modèle commun qui est à corriger.
- Sessions démarrées depuis le téléphone, par `pi --mode rpc` lancé par le démon.
- Client iOS sur la même façade gomobile.

## Points vérifiés

| Point | Réponse | Conséquence |
|---|---|---|
| Lecture de l'historique par `ctx.sessionManager` | `getEntries()` rend toutes les entrées, `getBranch()` la branche courante, `buildContextEntries()` la branche active après compaction. `getSessionId()` et `getSessionFile()` identifient la session. | L'extension lit l'historique par `getBranch()`. |
| Plafond du service `dataSync` sur Android 15 | Une application qui cible Android 15 a droit à 6 h par 24 h pour ses services `dataSync`. Le système appelle ensuite `Service.onTimeout`. | Le service au premier plan est de type `remoteMessaging`, sans plafond de durée. `onTimeout` est tout de même géré. |
| Push de réveil | Non tranché. | Voir DO-04 dans la spécification. |

## Risques

| Risque | Effet | Parade |
|---|---|---|
| L'API d'extension de Pi change | L'extension casse à une mise à jour | Garder l'extension mince, fixer la version testée, tests sur les fichiers de référence |
| Reconnexion lente, plusieurs secondes après un changement de réseau | Attente à l'ouverture de l'application | Historique local, file d'envoi, état de connexion visible |
| NAT symétriques des deux côtés | Tout passe par le relais, au débit du relais | Suffisant pour le texte, prévenir avant un gros fichier |
| Android arrête l'application | Approbation manquée, agent bloqué | Service au premier plan, et délai d'expiration configurable côté extension |
| Deux réponses à la même approbation | Décision incohérente | Le démon retient la première et notifie l'autre côté |
