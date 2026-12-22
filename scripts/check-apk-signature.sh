#!/bin/sh
# Vérifie qu'un APK porte la signature de release attendue, avant sa
# publication : signature valide, un seul signataire, pas une clé de debug,
# et certificat dont l'empreinte SHA-256 est celle donnée. Une clé jetable,
# même valide, change à chaque construction et empêche les mises à jour :
# seule l'empreinte enregistrée fait foi.
#
# Usage : scripts/check-apk-signature.sh <apk> <empreinte SHA-256>
# L'empreinte s'écrit en hexadécimal, avec ou sans « : ». apksigner est pris
# dans $APKSIGNER, sinon dans les build-tools les plus récents de
# $ANDROID_HOME.
set -eu

apk=${1:?usage : scripts/check-apk-signature.sh <apk> <empreinte SHA-256>}
expected=$(printf '%s' "${2:-}" | tr -d ': ' | tr 'A-F' 'a-f')
if [ -z "$expected" ]; then
	echo "empreinte du certificat de release absente (variable ANDROID_SIGNING_CERT_SHA256) : publication refusée" >&2
	exit 1
fi

if [ -z "${APKSIGNER:-}" ]; then
	tools=$(printf '%s\n' "${ANDROID_HOME:?ANDROID_HOME non défini}"/build-tools/*/ | sort -V | tail -n 1)
	APKSIGNER=${tools}apksigner
fi

if ! certs=$("$APKSIGNER" verify --verbose --print-certs "$apk"); then
	echo "$apk : signature absente ou invalide" >&2
	exit 1
fi
# Le préfixe des lignes change selon la version d'apksigner et les schémas
# de signature (« Signer #1 certificate », « V2 Signer: certificate ») : on
# retient toutes les empreintes de certificat, qui doivent être une seule.
# Affichage seulement : une sortie sans ces lignes ne doit pas arrêter le script.
printf '%s\n' "$certs" | grep -E '^(Verified using|Number of signers)|certificate (DN|SHA-256 digest):' || true

signers=$(printf '%s\n' "$certs" | sed -n 's/^Number of signers: //p')
digests=$(printf '%s\n' "$certs" | sed -n 's/.*certificate SHA-256 digest: *\([0-9a-f]*\)$/\1/p' | sort -u)

if [ "$signers" != 1 ] || [ -z "$digests" ] || [ "$(printf '%s\n' "$digests" | wc -l)" -ne 1 ]; then
	echo "$apk : un seul signataire et un seul certificat attendus" >&2
	exit 1
fi
if printf '%s\n' "$certs" | grep -q 'certificate DN:.*CN=Android Debug'; then
	echo "$apk : signé avec une clé de debug : publication refusée" >&2
	exit 1
fi
if [ "$digests" != "$expected" ]; then
	echo "$apk : certificat $digests, attendu $expected : publication refusée" >&2
	exit 1
fi
echo "$apk : signature de release attendue"
