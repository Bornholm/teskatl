#!/usr/bin/env bash
# Tests de la signature release, sans les secrets de release :
#   1. sans keystore, assembleRelease produit un APK non signé, que
#      scripts/check-apk-signature.sh refuse ;
#   2. avec un keystore jetable, créé ici dans un dossier temporaire, l'APK
#      est signé ; le contrôle accepte son empreinte et refuse une autre ;
#   3. s'il a été construit, l'APK debug est refusé même avec sa propre
#      empreinte.
#
# Demande ANDROID_HOME, keytool (JDK) et android/app/libs/teskatl.aar.
set -euo pipefail

cd "$(dirname "$0")/.."
: "${ANDROID_HOME:?ANDROID_HOME non défini}"
outputs=android/app/build/outputs/apk/release
check=scripts/check-apk-signature.sh

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail() {
	echo "ÉCHEC : $*" >&2
	exit 1
}

# release <arguments Gradle> : assembleRelease, sans keystore hérité de
# l'environnement.
release() {
	rm -rf "$outputs"
	(
		cd android
		unset TESKATL_ANDROID_KEYSTORE TESKATL_ANDROID_KEYSTORE_PASSWORD TESKATL_ANDROID_KEY_ALIAS TESKATL_ANDROID_KEY_PASSWORD
		./gradlew --no-daemon --console=plain "$@" assembleRelease -PversionName=0.0.0-rc.1 -PversionCode=1
	)
}

echo "== APK release sans keystore"
release | tee "$tmp/unsigned.log"
[[ -f $outputs/app-release-unsigned.apk ]] || fail "app-release-unsigned.apk absent"
[[ ! -e $outputs/app-release.apk ]] || fail "un APK signé a été produit sans keystore"
grep -q "non signé" "$tmp/unsigned.log" || fail "pas d'avertissement « non signé »"
if sh "$check" "$outputs/app-release-unsigned.apk" 00 >/dev/null 2>&1; then
	fail "le contrôle accepte un APK non signé"
fi

echo "== APK release avec un keystore jetable"
keytool -genkeypair -keystore "$tmp/jetable.p12" -storetype PKCS12 -storepass jetable-test \
	-alias jetable -keyalg RSA -keysize 2048 -validity 1 -dname "CN=Teskatl test jetable" >/dev/null 2>&1
fingerprint=$(keytool -list -v -keystore "$tmp/jetable.p12" -storepass jetable-test -alias jetable |
	sed -n 's/.*SHA256: *//p')
[[ -n $fingerprint ]] || fail "empreinte du keystore jetable introuvable"
release -Pteskatl.keystore="$tmp/jetable.p12" -Pteskatl.keystorePassword=jetable-test -Pteskatl.keyAlias=jetable
apk=$outputs/app-release.apk
[[ -f $apk ]] || fail "app-release.apk absent"
sh "$check" "$apk" "$fingerprint" >/dev/null 2>&1 || fail "le contrôle refuse la bonne empreinte"
if sh "$check" "$apk" "$(printf '%064d' 0)" >/dev/null 2>&1; then
	fail "le contrôle accepte une autre empreinte"
fi
if sh "$check" "$apk" "" >/dev/null 2>&1; then
	fail "le contrôle accepte une empreinte vide"
fi

debug=android/app/build/outputs/apk/debug/app-debug.apk
if [[ -f $debug ]]; then
	echo "== APK debug"
	tools=$(printf '%s\n' "$ANDROID_HOME"/build-tools/*/ | sort -V | tail -n 1)
	own=$("${tools}apksigner" verify --print-certs "$debug" 2>/dev/null |
		sed -n 's/.*certificate SHA-256 digest: *//p' | head -n 1)
	if sh "$check" "$debug" "$own" >/dev/null 2>&1; then
		fail "le contrôle accepte un APK signé avec la clé de debug"
	fi
fi

rm -rf "$outputs"
echo "release-apk : tous les cas passent"
