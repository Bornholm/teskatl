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
- Notifications : phase 9.

## Joindre une machine hors du réseau local

L'appairage par QR code suffit : le QR code transporte les adresses, relais
et serveurs de rendez-vous de la machine, que le cœur garde et réutilise pour
la retrouver ensuite. L'appairage par code seul cherche la machine par mDNS
et par les serveurs de rendez-vous réglés dans l'application (Réglages,
Réseau, « Rendez-vous et relais ») ; un changement rouvre le cœur.

## Données de l'application

- `files/core/` : état du cœur (identité du téléphone, machines, historique,
  file d'envoi, transferts).
- `files/app-data.json` : réglages, brouillons, notifications coupées par
  machine (DataStore).
- `files/outgoing/` : copies privées des pièces jointes et des contenus
  partagés. Une copie est supprimée quand la machine a vérifié l'envoi, quand
  la pièce jointe est retirée ou abandonnée, à la purge et à l'oubli de la
  machine ; un envoi en échec la garde pour être relancé.
- `files/received/<machine>/` : fichiers reçus des agents.
- `files/core-options.json` (facultatif, pour les essais) : options du cœur
  (objet `options` de `mobile/SCHEMA.md`), qui complètent les réglages.

Le nom de l'appareil proposé aux machines est le modèle du téléphone, sauf
s'il est changé dans les réglages ; un changement vaut au prochain démarrage.
