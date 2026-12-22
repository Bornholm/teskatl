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
./gradlew assembleDebugAndroidTest    # tests instrumentés (émulateur)
```

Les tests JVM ne chargent pas la bibliothèque native : l'application de test
(`src/test/resources/robolectric.properties`) prend le dépôt factice, et
`GoTeskatlRepository` est testé sur un cœur simulé. Les exemples JSON du
schéma (`mobile/testdata/`) sont copiés dans `src/test/resources/facade/` et
décodés par `WireTest` ; à recopier quand le schéma change.

## Ce que le cœur ne prend pas encore en charge

- Fichiers (envoi, réception) : `not_supported`. Les entrées correspondantes
  (pièce jointe, liste des fichiers, téléchargement automatique, partage vers
  une session) sont masquées.
- Révocation demandée par le téléphone : `not_supported`. Elle se fait sur la
  machine (`teskatl devices revoke`).
- Notifications : phase 9.

## Données de l'application

- `files/core/` : état du cœur (identité du téléphone, machines, historique,
  file d'envoi).
- `files/app-data.json` : réglages, brouillons, notifications coupées par
  machine (DataStore).
- `files/outgoing/` : copies privées des contenus partagés.
- `files/core-options.json` (facultatif) : options du cœur (objet `options`
  de `mobile/SCHEMA.md`), par exemple des serveurs de rendez-vous ou des
  relais, en attendant un réglage dans l'interface. Sans lui, les machines
  sont trouvées sur le réseau local (mDNS).

Le nom de l'appareil proposé aux machines est le modèle du téléphone, sauf
s'il est changé dans les réglages ; un changement vaut au prochain démarrage.
