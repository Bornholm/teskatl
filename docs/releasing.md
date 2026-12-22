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
| `teskatl_<version>_linux_{amd64,arm64}.tar.gz` | daemon and CLI, systemd user unit, `README.md`, `LICENSE` |
| `teskatl_<version>_darwin_{amd64,arm64}.tar.gz` | daemon and CLI for macOS, built but untested |
| `teskatl-relay_<version>_linux_{amd64,arm64}.tar.gz` | relay, systemd system unit, `README.md`, `LICENSE` |
| `teskatl-pi_<version>.tar.gz` | Pi extension as source, with `LICENSE`: `tar xzf`, then `pi install ./teskatl-pi_<version>` |
| `teskatl_<version>_android.apk` | signed Android app (arm64-v8a and x86_64) |
| `SHA256SUMS` | SHA-256 sums of all these files |

Binaries are static (`CGO_ENABLED=0`). Windows is not published because the daemon does not build there. Archives are reproducible: fixed file order, owner and date (the last commit's date, or `SOURCE_DATE_EPOCH`).

`make dist VERSION=v0.2.0` builds the same archives locally in `dist/`. `VERSION` is required and must have the form of a release tag (`vX.Y.Z` or `vX.Y.Z-rc.N`); anything else fails before building. `make dist` needs GNU tar for the reproducibility options. On macOS, `brew install gnu-tar` and put its `gtar` in the `PATH` under the name `tar`.

## Android version numbers

`versionName` and `versionCode` come from the tag (`scripts/release-version.sh`):

```text
versionCode = MAJOR × 1000000 + MINOR × 10000 + PATCH × 100 + R
```

R is N for `-rc.N` and 99 for the final release, so each pre-release sorts before its final release, which sorts before the next version. `v1.2.3-rc.1` gives 1020301, `v1.2.3` gives 1020399 and `v1.2.4` gives 1020499.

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
```

`make test-release-apk` needs none of the release secrets. It checks that an APK built without a keystore is unsigned and refused by `scripts/check-apk-signature.sh`, that an APK signed with a throwaway keystore passes with its own fingerprint and fails with another, and that a debug APK is refused. It needs the Android SDK (`ANDROID_HOME`), a JDK for `keytool`, and `android/app/libs/teskatl.aar`. CI runs both.
