# Application Android

Application Kotlin et Jetpack Compose qui pilote les sessions d'agents d'une
ou plusieurs machines Teskatl. Le réseau, l'appairage, l'historique local et
la file d'envoi sont dans le cœur Go, lié par gomobile (paquet
`org.teskatl.core.mobile`, API décrite dans `mobile/SCHEMA.md`).

## Cœur mobile (archive AAR)

L'archive du cœur n'est pas versionnée. Elle se construit à la racine du
dépôt, puis se copie dans `android/app/libs/` (répertoire ignoré par git) :

```sh
make aar                                   # produit build/android/teskatl.aar
cp build/android/teskatl.aar android/app/libs/teskatl.aar
```

`make aar` demande Go, le SDK Android et le NDK (`ANDROID_HOME`,
`ANDROID_NDK_HOME`, voir le Makefile). L'archive contient les bibliothèques
arm64-v8a (téléphones) et x86_64 (émulateur).

Sans `android/app/libs/teskatl.aar`, la construction Gradle s'arrête dès la
configuration, avec un message qui rappelle ces deux commandes. Après une
modification de `mobile/`, il faut reconstruire l'archive et la recopier.

## Variantes

| Variante | Dépôt | Usage |
|---|---|---|
| `debug`, `release` | `GoTeskatlRepository`, sur le cœur Go | usage réel |
| `demo` | `FakeTeskatlRepository`, données fictives sans réseau | démonstration ; s'installe à côté (`org.teskatl.app.demo`) |

```sh
./gradlew assembleDebug        # app/build/outputs/apk/debug/app-debug.apk
./gradlew assembleDemo
```

## Signature de la variante release

La variante release est signée par une clé de release, hors du dépôt. Gradle
lit le keystore et ses mots de passe dans l'environnement, ou dans les
propriétés Gradle (`-P`, ou `~/.gradle/gradle.properties`) :

| Variable d'environnement | Propriété Gradle | Valeur |
|---|---|---|
| `TESKATL_ANDROID_KEYSTORE` | `teskatl.keystore` | chemin du keystore |
| `TESKATL_ANDROID_KEYSTORE_PASSWORD` | `teskatl.keystorePassword` | mot de passe du keystore |
| `TESKATL_ANDROID_KEY_ALIAS` | `teskatl.keyAlias` | alias de la clé |
| `TESKATL_ANDROID_KEY_PASSWORD` | `teskatl.keyPassword` | mot de passe de la clé, celui du keystore par défaut |

Sans keystore, `./gradlew assembleRelease` produit un APK non signé
(`app/build/outputs/apk/release/app-release-unsigned.apk`) et l'annonce dans
la sortie. Il n'est jamais signé avec la clé de debug. Un keystore donné sans
mot de passe ou sans alias arrête la construction avec un message.

### Créer la clé de release

Une seule fois, puis la garder en lieu sûr : Android refuse une mise à jour
signée par une autre clé, et une clé perdue oblige à désinstaller
l'application.

```sh
keytool -genkeypair -keystore teskatl-release.p12 -storetype PKCS12 \
  -alias teskatl -keyalg RSA -keysize 4096 -validity 10000 \
  -dname "CN=Teskatl"
```

Le fichier ne va jamais dans le dépôt (`*.jks`, `*.p12` et `*.keystore` y sont ignorés).
Pour la release GitHub, poser les secrets et la variable listés dans le
README racine (« Publier une version ») :

```sh
base64 -w0 teskatl-release.p12            # secret ANDROID_KEYSTORE_BASE64
keytool -list -v -keystore teskatl-release.p12 -alias teskatl \
  | sed -n 's/.*SHA256: //p'              # variable ANDROID_SIGNING_CERT_SHA256
```

Avant de publier, le workflow vérifie l'APK avec
`scripts/check-apk-signature.sh` : signature valide, un seul certificat, pas
de clé de debug, et empreinte égale à `ANDROID_SIGNING_CERT_SHA256`.

`versionName` et `versionCode` viennent du tag (`scripts/release-version.sh`) :
`versionCode = MAJEUR × 1 000 000 + MINEUR × 10 000 + CORRECTIF × 100 + R`,
avec R = N pour `-rc.N` et R = 99 pour la version finale. Ainsi `v1.2.3-rc.1`
donne 1020301, `v1.2.3` donne 1020399 et `v1.2.4` donne 1020499.

## Tests

```sh
./gradlew testDebugUnitTest           # tests JVM et Robolectric
./gradlew recordRoborazziDebug        # régénère les captures de src/test/screenshots
```

Les tests JVM ne chargent pas la bibliothèque native : l'application de test
(`src/test/resources/robolectric.properties`) prend le dépôt factice, et
`GoTeskatlRepository` est testé sur un cœur simulé. Les exemples JSON du
schéma (`mobile/testdata/`) sont copiés dans `src/test/resources/facade/` et
décodés par `WireTest` ; à recopier quand le schéma change.

## Ce que le cœur ne prend pas encore en charge

- Révocation demandée par le téléphone : `not_supported`. Elle se fait sur la
  machine (`teskatl devices revoke`).

## Arrière-plan et notifications

Le cœur Go appartient au processus de l'application (`TeskatlApplication`) :
l'interface et le service l'utilisent tous deux, il n'y en a qu'un. Le
service au premier plan `LinkService` ne fait que garder le processus et son
réseau en vie écran éteint, avec une notification permanente qui donne l'état
du lien et une action « Arrêter ».

- Il tourne quand une machine est appairée et que le réglage « Rester
  connecté en arrière-plan » est actif. Android interdit de le démarrer depuis
  l'arrière-plan : il démarre à l'ouverture de l'application, ou au démarrage
  du téléphone.
- Type `remoteMessaging` (Android 14 et plus) : le téléphone relaie une
  conversation avec un agent qui tourne sur une autre machine. Ce type n'a pas
  de plafond de durée, alors que `dataSync` est limité à 6 h par 24 h depuis
  Android 15 (`Service.onTimeout`). Il faudra le justifier dans la console
  Play.
- Si Android met fin au service (`onTimeout`) ou si l'utilisateur choisit
  « Arrêter », le service s'arrête net. Après une échéance, une notification
  l'explique. Le suivi reprend à la prochaine ouverture de l'application.
- Démarrage avec le téléphone (réglage « Démarrer avec le téléphone ») :
  `BOOT_COMPLETED` arrive après le premier déverrouillage, et seulement si
  l'application a déjà été ouverte une fois. Android 15 interdit ce démarrage
  aux types `dataSync`, `camera`, `mediaPlayback`, `phoneCall`,
  `mediaProjection` et `microphone`, pas à `remoteMessaging`. Un refus est
  gardé et dit dans les réglages.
- Android 13 et plus : l'autorisation de notifier est demandée une fois,
  après le premier appairage ; refusée, les réglages proposent de la donner.
  Sans elle, le service tourne mais sa notification n'apparaît pas.
- Batterie : un service au premier plan garde l'accès au réseau pendant la
  mise en veille (Doze). Certains constructeurs arrêtent tout de même les
  applications en arrière-plan : les réglages ouvrent la page d'optimisation
  de la batterie d'Android. L'application ne demande pas l'exemption
  directement (`REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`), réservée par Google
  Play à des cas précis.

Notifications (`notifications/`) : demandes d'approbation, fins de tour,
échecs de tour et fichiers reçus, sur des canaux distincts, regroupées par
session.

- Elles respectent les réglages par type, par machine et par session.
- La session affichée à l'écran n'est pas notifiée, et ses notifications sont
  retirées quand elle s'affiche.
- Une demande d'approbation tranchée ailleurs retire sa notification.
- Les actions Accepter et Refuser n'existent que si le contenu de l'écran
  verrouillé est « Complet ». Elles exigent le déverrouillage (Android 12 et
  plus) et passent par le même chemin que l'interface ; la notification
  montre ensuite le résultat effectif.
- Toucher une notification ouvre sa conversation, ou le détail de la demande
  d'approbation.
- Les demandes d'approbation viennent de la liste des sessions, relevée
  toutes les 5 s. Les autres notifications viennent du suivi des sessions
  vivantes, à partir du dernier numéro connu : un événement rejoué depuis
  l'historique n'est jamais notifié.

### Limite : pas de réveil par push

Le réveil par push (FCM ou UnifiedPush, F16-13 à F16-15) n'est pas fait et
n'est pas décidé. Rien n'arrive donc quand le processus ne tourne pas :

- application fermée de force, ou retirée par certains gestionnaires de
  batterie de constructeur ;
- service arrêté par « Arrêter », par une échéance d'Android, ou réglage
  coupé ;
- démarrage du téléphone refusé, ou avant le premier déverrouillage.

Dans ces cas, les demandes d'approbation en attente et les événements
apparaissent à la prochaine ouverture de l'application. Les fins de tour
survenues pendant l'arrêt ne sont pas notifiées après coup.

## Joindre une machine hors du réseau local

L'appairage par QR code suffit : le QR code transporte les adresses, relais
et serveurs de rendez-vous de la machine, que le cœur garde et réutilise pour
la retrouver ensuite. L'appairage par code seul cherche la machine par mDNS
et par les serveurs de rendez-vous et relais réglés dans l'application
(Réglages, Réseau, « Rendez-vous et relais ») ; un changement rouvre le cœur.
À chaque connexion, la machine donne ses relais et serveurs de rendez-vous
actuels, qui remplacent ceux que le téléphone connaissait d'elle.

## Oublier une machine, révoquer ce téléphone

Les réglages d'une machine proposent « Demander la révocation » quand elle
est joignable : la machine retire l'accès de ce téléphone seulement, confirme,
et le téléphone l'oublie (historique, brouillons, fichiers reçus). « Oublier »
propose la même demande ; hors ligne, la machine est seulement oubliée du
téléphone et l'accès se retire sur la machine (`teskatl devices revoke`).

## Données de l'application

- `files/core/` : état du cœur (identité du téléphone, machines, historique,
  file d'envoi, transferts).
- `files/app-data.json` : réglages, brouillons, notifications coupées par
  machine (DataStore), et identifiants des 200 dernières décisions
  d'approbation prises sur ce téléphone, pour qu'elles se lisent « ce
  téléphone » dans le journal. Une décision plus ancienne s'y lit comme celle
  d'un autre appareil du même nom.
- `files/outgoing/` : copies privées des pièces jointes et des contenus
  partagés. Une copie est supprimée quand la machine a vérifié l'envoi, quand
  la pièce jointe est retirée ou abandonnée, à la purge et à l'oubli de la
  machine ; un envoi en échec la garde pour être relancé.
- `files/received/<machine>/` : fichiers reçus des agents. Un fichier
  supprimé du téléphone reste dans la conversation et se récupère de nouveau
  tant que la machine le garde.
- `files/core-options.json` (facultatif, pour les essais) : options du cœur
  (objet `options` de `mobile/SCHEMA.md`), qui complètent les réglages.

Le nom de l'appareil proposé aux machines est le modèle du téléphone, sauf
s'il est changé dans les réglages. Un changement vaut aussitôt : chaque
machine le reçoit à sa connexion suivante, sauf si son propriétaire a renommé
l'appareil de son côté.
