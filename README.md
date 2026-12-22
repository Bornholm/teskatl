# Teskatl

Teskatl permet de suivre et de piloter depuis un téléphone un agent de code lancé dans un terminal. Le téléphone voit les messages de l'agent, ses appels d'outils et ses demandes d'approbation. Il envoie des instructions, accepte ou refuse un appel, interrompt un tour et échange des fichiers avec l'agent.

Trois pièces travaillent ensemble :

- le démon `teskatl`, sur la machine de développement. Il tient le journal de chaque session et parle au téléphone par libp2p, en direct ou par un relais ;
- un adaptateur par agent. Le premier est l'extension Pi, dans `adapters/pi` ;
- l'application Android, qui utilise la façade Go de `mobile/`.

La spécification est dans `SPEC.md`, le plan et l'état des phases dans `PLAN.md`.

## Construire

Il faut Go 1.27 ou plus récent. Node.js (essayé avec la version 26) sert aux tests de l'extension Pi.

```sh
make build        # build/bin/teskatl et build/bin/teskatl-relay
make relay        # build/bin/teskatl-relay seul
make test         # tests Go
make adapter-pi   # vérification des types et tests de l'extension Pi
make aar          # archive Android de la façade (SDK et NDK Android requis)
make dist         # archives de release dans dist/ (voir « Publier une version »)
```

## Installer

```sh
make install            # binaire dans ~/.local/bin
make install-service    # unité systemd utilisateur dans ~/.config/systemd/user
systemctl --user daemon-reload
systemctl --user enable --now teskatl
```

`PREFIX` change le préfixe du binaire (`make install PREFIX=/opt/teskatl`), et `install-service` écrit alors le bon chemin dans l'unité. `~/.local/bin` doit être dans le `PATH`.

Pour garder le démon actif sans session ouverte : `loginctl enable-linger "$USER"`.

Sans systemd, `teskatl daemon` lance le démon au premier plan. L'extension Pi le démarre aussi d'elle-même s'il ne répond pas.

Le démon utilise par défaut :

- le socket `$XDG_RUNTIME_DIR/teskatl/daemon.sock` ;
- l'état `~/.local/state/teskatl/` : sessions et journaux, identité de la machine, appareils appairés, configuration et fichiers échangés.

`TESKATL_SOCKET` et `TESKATL_STATE` remplacent ces chemins, pour toutes les commandes et pour l'extension.

## Configurer

```sh
teskatl init
```

Sur un terminal, `teskatl init` demande le nom de la machine, les relais et les rendez-vous. Les options font la même chose sans question :

```sh
teskatl init --yes --name poste \
  --relay /dns4/relais.example.org/udp/4002/quic-v1/p2p/12D3KooW... \
  --rendezvous /dns4/relais.example.org/udp/4002/quic-v1/p2p/12D3KooW...
```

Sur le même réseau local, rien n'est nécessaire : la machine s'annonce par mDNS. Hors du réseau local, il faut un relais Circuit v2 et un serveur de rendez-vous. `teskatl-relay` fait les deux (voir « Héberger un relais »). Un relais Tianguis 0.6.2 (`tianguis-relay`) convient aussi : les protocoles sont les mêmes. Le QR code d'appairage porte le relais et le rendez-vous. Le téléphone les garde, et la machine lui donne ses valeurs à jour à chaque connexion.

La configuration est lue au démarrage du démon : `systemctl --user restart teskatl` après un changement.

## Héberger un relais

`teskatl-relay` sert de relais Circuit v2 et de serveur de rendez-vous. Il tourne sur un serveur joignable depuis Internet, avec une adresse publique.

```sh
make relay
build/bin/teskatl-relay --data /var/lib/teskatl-relay --port 4002
```

Il écoute en QUIC et en TCP, IPv4 et IPv6, sur le port donné (`--listen` choisit d'autres adresses). Son identité est dans `identity.key`, sous le répertoire `--data` : elle est créée au premier lancement et garde la même adresse aux relances. Au démarrage, il affiche ses adresses complètes, terminées par `/p2p/<identité>`. On en donne une, la même, à `teskatl init --relay` et `--rendezvous`. On peut remplacer `/ip4/<IP>` par `/dns4/<nom>` :

```sh
teskatl init --yes \
  --relay /dns4/relais.example.org/udp/4002/quic-v1/p2p/12D3KooW... \
  --rendezvous /dns4/relais.example.org/udp/4002/quic-v1/p2p/12D3KooW...
```

Le pare-feu doit laisser passer le port en UDP (QUIC) et en TCP. Les réservations et les circuits sont bornés (`--max-reservations`, `--max-circuits`) ; par défaut, un circuit n'a pas de limite de durée ni de volume, sinon une session serait coupée en route. `--limit-duration` et `--limit-data` en posent une ; l'autre reste sans effet, mais les clients voient alors chaque circuit comme limité. `teskatl-relay -h` donne toutes les options. Pour un service système, `make install-relay` (en administrateur) pose le binaire dans `/usr/local/bin` et l'unité `teskatl-relay.service` dans `/etc/systemd/system` ; `make uninstall-relay` les retire.

Pour remplacer un `tianguis-relay` sans changer l'adresse donnée aux machines, copier son `identity.key` dans le répertoire `--data` et garder le même port.

## Lancer Pi avec l'extension

Deux façons de faire, au choix.

Pour un lancement, avec l'option `-e` :

```sh
pi -e /chemin/vers/teskatl/adapters/pi/index.ts
```

Pour tous les lancements, en installant l'extension dans les réglages de Pi :

```sh
pi install /chemin/vers/teskatl/adapters/pi
pi list                          # vérifier
pi remove /chemin/vers/teskatl/adapters/pi
```

Chaque Pi lancé devient une session visible du téléphone. L'extension se connecte au démon sur le socket par défaut. S'il ne répond pas, elle lance `teskatl daemon` en arrière-plan, au plus une fois toutes les 30 secondes. Un seul démon peut tenir un socket et un fichier d'état : un second s'arrête avec le code 4.

Avec le service systemd, deux réglages évitent un démon lancé hors de systemd :

- `TESKATL_SPAWN=systemd` : l'extension lance `systemctl --user start teskatl` au lieu d'un démon détaché (le service écoute sur le socket par défaut : avec un autre `TESKATL_SOCKET`, l'extension l'écrit dans son journal et lance un démon détaché) ;
- `TESKATL_NO_SPAWN=1` : l'extension ne lance rien et attend le démon.

Autres variables utiles de l'extension :

| Variable | Effet |
|---|---|
| `TESKATL_APPROVALS` | `never`, `destructive` (défaut) ou `always` : quels appels d'outils attendent une décision |
| `TESKATL_APPROVAL_TIMEOUT` | échéance d'une demande, en secondes |
| `TESKATL_BIN` | commande du démon, si `teskatl` n'est pas dans le `PATH` |
| `TESKATL_SEND_MAX_SIZE` | taille maximale d'un fichier envoyé par l'agent (64 Mio par défaut) |
| `TESKATL_PI_LOG` | fichier de journal de l'extension |
| `TESKATL_DISABLE=1` | désactive l'extension |

La liste complète est en tête de `adapters/pi/index.ts`.

## Appairer un téléphone

Sur la machine :

```sh
teskatl pair
```

La commande affiche un code court et un QR code, valables 5 minutes, avec 3 essais. Dans l'application, scanner le QR code ou saisir le code. La commande se termine quand le téléphone est appairé.

Depuis un autre terminal, `teskatl remote` joue le rôle du téléphone, avec son propre répertoire d'état :

```sh
teskatl remote pair --client-state /tmp/tel <contenu du QR code ou code>
teskatl sessions --remote poste --client-state /tmp/tel
teskatl attach --remote poste --client-state /tmp/tel <session>
```

## Commandes utiles

| Commande | Rôle |
|---|---|
| `teskatl status` | état du démon, de l'accès distant, des relais et des appareils connectés |
| `teskatl doctor` | vérifie l'installation et dit quoi corriger |
| `teskatl sessions` | sessions en cours et récentes |
| `teskatl attach <session>` | suit une session et envoie chaque ligne tapée comme instruction |
| `teskatl send <session> <fichier>` | offre un fichier aux clients d'une session |
| `teskatl devices list` | appareils appairés |
| `teskatl devices revoke <appareil>` | retire un appareil et coupe ses connexions |
| `teskatl devices rename <appareil> <nom>` | renomme un appareil |
| `teskatl remote unpair <machine>` | depuis le client de test : demande la révocation de cet appareil |

Dans `attach`, `/help` liste les commandes : `/steer`, `/followup`, `/accept`, `/deny`, `/abort`, `/file`, `/save`.

## Dépannage

Commencer par `teskatl doctor`. Il vérifie la configuration, le démon, l'écoute, chaque relais et chaque rendez-vous, puis les appareils, et propose une correction pour chaque problème.

- Démon injoignable : `systemctl --user status teskatl` et `journalctl --user -u teskatl`. Sans systemd, lancer `teskatl daemon` dans un terminal pour lire son journal.
- Service arrêté avec le code 4 : un autre démon tient déjà le socket ou l'état. `teskatl status` donne son pid. L'arrêter, puis `systemctl --user restart teskatl`.
- Téléphone qui ne trouve pas la machine hors du réseau local : vérifier dans `teskatl doctor` que le relais a un circuit réservé et que l'inscription au rendez-vous a réussi. Un relais ajouté après l'appairage est connu du téléphone à sa connexion suivante, faite sur le réseau local ou par une adresse encore valable.
- Relais ou rendez-vous en `127.0.0.1`, ou sur un pont Docker : le téléphone ne peut pas les joindre. Le démon s'en sert, mais ne les met ni dans le QR code ni dans ce qu'il donne aux appareils, et `teskatl doctor` le signale. Utiliser une adresse publique ou un nom DNS.
- Téléphone refusé (« non autorisé ») : l'appareil a été révoqué. Il faut un nouvel appairage.
- Pi ne voit pas le démon : vérifier que Pi et le démon utilisent le même `TESKATL_SOCKET`, et lire le journal de l'extension (`TESKATL_PI_LOG`).

## Publier une version

Un tag `v*` poussé sur GitHub lance `.github/workflows/release.yml`, qui construit tout et crée la version GitHub, avec des notes générées depuis les pull requests :

```sh
git tag v0.2.0          # ou v0.2.0-rc.1 pour une préversion
git push origin v0.2.0
```

Le tag s'écrit `vMAJEUR.MINEUR.CORRECTIF`, ou `vMAJEUR.MINEUR.CORRECTIF-rc.N` pour une préversion (N de 1 à 98). Un autre tag `v*` fait échouer le workflow. Lancé à la main (onglet Actions, « Run workflow »), le workflow fait un essai : il construit tout et garde les fichiers en artefacts, sans rien publier.

Fichiers publiés :

| Fichier | Contenu |
|---|---|
| `teskatl_<version>_linux_{amd64,arm64}.tar.gz` | démon et CLI, unité systemd utilisateur, ce README |
| `teskatl_<version>_darwin_{amd64,arm64}.tar.gz` | démon et CLI pour macOS : compilé, pas testé |
| `teskatl-relay_<version>_linux_{amd64,arm64}.tar.gz` | relais, unité systemd système, ce README |
| `teskatl-pi_<version>.tar.gz` | extension Pi en sources : `tar xzf` puis `pi install ./teskatl-pi_<version>` |
| `teskatl_<version>_android.apk` | application Android signée (arm64-v8a et x86_64) |
| `SHA256SUMS` | sommes SHA-256 de tous ces fichiers |

Les binaires sont statiques (`CGO_ENABLED=0`). Windows n'est pas publié : le démon n'y compile pas. `make dist VERSION=v0.2.0` produit les mêmes archives en local.

L'APK n'est publié que signé par la clé de release enregistrée. Il faut poser dans le dépôt GitHub (Settings, Secrets and variables, Actions) :

| Nom | Type | Valeur |
|---|---|---|
| `ANDROID_KEYSTORE_BASE64` | secret | keystore de release, encodé en base64 |
| `ANDROID_KEYSTORE_PASSWORD` | secret | mot de passe du keystore |
| `ANDROID_KEY_ALIAS` | secret | alias de la clé |
| `ANDROID_KEY_PASSWORD` | secret | mot de passe de la clé, facultatif pour un keystore PKCS12 |
| `ANDROID_SIGNING_CERT_SHA256` | variable | empreinte SHA-256 du certificat de release |

La création du keystore et le calcul de l'empreinte sont décrits dans `android/README.md`. Sans keystore, ou avec un APK signé par un autre certificat, le workflow s'arrête avant de publier. Un essai à la main avec le keystore vérifie aussi l'empreinte : la variable doit déjà être posée.
