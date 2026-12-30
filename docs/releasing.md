# Releasing

Pushing a `v*` tag to GitHub runs `.github/workflows/release.yml`. It builds everything and creates the GitHub release, with notes generated from pull requests.

```sh
git tag v0.2.0          # or v0.2.0-rc.1 for a pre-release
git push origin v0.2.0
```

Tags must be `vMAJOR.MINOR.PATCH`, or `vMAJOR.MINOR.PATCH-rc.N` for a pre-release, with N from 1 to 98. Any other `v*` tag fails the workflow. MINOR and PATCH stay under 100.

If the release already exists, for example after an interrupted run, rerunning the publish job uploads the files to it and replaces those with the same name.

Started by hand (Actions tab, "Run workflow"), the workflow is a dry run. It builds everything and keeps the files as run artifacts, and publishes nothing. Without a keystore, the dry-run APK is unsigned.

## Published files

| File | Contents |
|---|---|
| `teskatl_<version>_linux_{amd64,arm64}.tar.gz` | daemon and CLI, systemd user unit, `README.md`, user docs, `LICENSE` |
| `teskatl_<version>_darwin_{amd64,arm64}.tar.gz` | daemon and CLI for macOS, built but untested |
| `teskatl-relay_<version>_linux_{amd64,arm64}.tar.gz` | relay, systemd system unit, `README.md`, user docs, `LICENSE` |
| `teskatl_<version>_linux_{amd64,arm64}.{deb,pkg.tar.zst}` | Debian and pacman packages: daemon, CLI, systemd user unit, Pi extension, Claude Code plugin |
| `teskatl-relay_<version>_linux_{amd64,arm64}.{deb,pkg.tar.zst}` | Debian and pacman packages: relay, systemd system unit |
| `teskatl-pi_<version>.tar.gz` | Pi extension as source, with `LICENSE`: `tar xzf`, then `pi install ./teskatl-pi_<version>` |
| `teskatl-claude-code_<version>.tar.gz` | Claude Code plugin as source, with `LICENSE`. Its `plugin.json` carries the release's version |
| `teskatl_<version>_android.apk` | signed Android app (arm64-v8a and x86_64) |
| `SHA256SUMS` | SHA-256 sums of all these files |

Binaries are static (`CGO_ENABLED=0`). Windows is not published because the daemon does not build there. Archives are reproducible: fixed file order, owner and date (the last commit's date, or `SOURCE_DATE_EPOCH`).

`make dist VERSION=v0.2.0` builds the same archives locally in `dist/`. `VERSION` is required and must have the form of a release tag (`vX.Y.Z` or `vX.Y.Z-rc.N`); anything else fails before building. `make dist` needs GNU tar for the reproducibility options. On macOS, `brew install gnu-tar` and put its `gtar` in the `PATH` under the name `tar`.

## Packages

`make packages VERSION=v0.2.0` builds the archives, then the Debian and pacman packages from them. `scripts/nfpm.sh` downloads [nfpm](https://nfpm.goreleaser.com) into `build/bin`, at a version and SHA-256 sum fixed in the script. The packages are reproducible like the archives.

Package managers do not read `-rc.1` as earlier than the final version, so `scripts/release-version.sh` rewrites it:

| Tag | Debian version | pacman version |
|---|---|---|
| `v0.2.0-rc.1` | `0.2.0~rc.1` | `0.2.0rc.1-1` |
| `v0.2.0` | `0.2.0` | `0.2.0-1` |

File names keep the tag's form, because GitHub renames release files that contain `~`.

The packages start and enable nothing. Debian usually starts services on install, but this would expose a relay before its owner has configured it, and would run a daemon for every user of the machine. An upgrade leaves running services alone and prints the restart command. The text and the few commands run at install time are in `deploy/packaging/`, shared by every package format.

## AUR

After a final release, the `aur` job pushes [`teskatl-bin`](https://aur.archlinux.org/packages/teskatl-bin) to the AUR. It contains the same files as the `teskatl` pacman package, which it replaces, but downloads the release archives. A pre-release or a dry run never pushes.

| Name | Kind | Value |
|---|---|---|
| `AUR_KEY` | secret | private SSH key registered on the AUR account, without a passphrase |

The job runs after the release is public, so its failure does not affect the release. Without `AUR_KEY` it fails with a message. Set the secret and use "Re-run failed jobs". Running it twice is safe: it pushes nothing if the AUR is up to date, and refuses to go back to an older version.

Every run, dry runs included, keeps `PKGBUILD`, `.SRCINFO` and the install script in the `aur` artifact. To generate them locally:

```sh
sh scripts/aur.sh v0.2.0 dist/SHA256SUMS build/aur
```

`scripts/aur-push.sh` accepts only the AUR host key written in it. If the AUR changes its key, the push fails. Compare the new key with the fingerprints on [aur.archlinux.org](https://aur.archlinux.org) before you update the script.

## Android version numbers

`versionName` and `versionCode` come from the tag (`scripts/release-version.sh`):

```text
versionCode = MAJOR × 1000000 + MINOR × 10000 + PATCH × 100 + R
```

R is N for `-rc.N` and 99 for the final release, so each pre-release sorts before its final release, which sorts before the next version. `v1.2.3-rc.1` gives 1020301, `v1.2.3` gives 1020399 and `v1.2.4` gives 1020499.

The app finds its updates from these rules (`updates/Release.kt`): the tag, `versionCode` computed the same way, and an APK named `teskatl_<version>_android.apk`. Changing one of them stops installed apps from seeing new releases.

## Signing secrets

The APK is only published when signed by the registered release key. Set these in the GitHub repository (Settings, Secrets and variables, Actions):

| Name | Kind | Value |
|---|---|---|
| `ANDROID_KEYSTORE_BASE64` | secret | release keystore, base64-encoded |
| `ANDROID_KEYSTORE_PASSWORD` | secret | keystore password |
| `ANDROID_KEY_ALIAS` | secret | key alias |
| `ANDROID_KEY_PASSWORD` | secret | key password, optional for a PKCS12 keystore |
| `ANDROID_SIGNING_CERT_SHA256` | variable | SHA-256 fingerprint of the release certificate |

[android.md](android.md#creating-the-release-key) explains how to create the keystore and compute the fingerprint.

Before publishing, the workflow checks the APK with `scripts/check-apk-signature.sh`: a valid signature, a single signer, no debug key, and a certificate whose fingerprint equals `ANDROID_SIGNING_CERT_SHA256`. Without a keystore, or with an APK signed by another certificate, the workflow stops before publishing. A manual dry run with the keystore checks the fingerprint too, so the variable must already be set.

## Testing the release scripts

```sh
make test-release        # versions derived from tags: valid and invalid tags, bounds, versionCode order
make test-release-apk    # release APK signing end to end, with a throwaway keystore
make test-packages       # packages and PKGBUILD, in Debian and Arch containers
```

`make test-release-apk` needs none of the release secrets. It checks that an APK built without a keystore is unsigned and refused by `scripts/check-apk-signature.sh`, that an APK signed with a throwaway keystore passes with its own fingerprint and fails with another, and that a debug APK is refused. It needs the Android SDK (`ANDROID_HOME`), a JDK for `keytool`, and `android/app/libs/teskatl.aar`.

`make test-packages` needs Docker and network access. In throwaway containers it checks the version order, installs a pre-release, upgrades it to the final version and removes it, and verifies that state and identity files survive. It also builds the `PKGBUILD` with `makepkg` from the local archives and compares the result with the pacman package. The arm64 packages are installed too: on Debian under emulation if Docker can run arm64 images, and in CI on an arm64 runner. Arch has no official arm64 image, so there the test only checks that the arm64 packages hold the same files as the amd64 ones, with an arm64 binary.

CI runs all three.
