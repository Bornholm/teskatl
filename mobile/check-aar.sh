#!/bin/sh
# Vérifie l'archive Android de la façade : bibliothèques des deux ABI,
# segments alignés sur 16 Kio, classes et méthodes Java attendues.
# Usage : sh mobile/check-aar.sh build/android/teskatl.aar
set -eu

aar=${1:?archive manquante}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT INT TERM
unzip -q "$aar" -d "$work"

fail() {
	echo "check-aar : $*" >&2
	exit 1
}

for abi in arm64-v8a x86_64; do
	so="$work/jni/$abi/libgojni.so"
	[ -f "$so" ] || fail "bibliothèque absente pour $abi"
	# Chaque segment LOAD doit être aligné sur 16 Kio (0x4000) au moins.
	# L'alignement est lu en hexadécimal par l'arithmétique du shell
	# (POSIX) : awk n'a pas de conversion portable (strtonum est propre à
	# gawk, absent de mawk et de busybox).
	aligns=$(readelf -lW "$so" | awk '$1 == "LOAD" { print $NF }')
	[ -n "$aligns" ] || fail "aucun segment LOAD pour $abi"
	for a in $aligns; do
		case $a in
		0x[0-9a-fA-F]*) ;;
		*) fail "alignement illisible pour $abi : $a" ;;
		esac
		[ $((a)) -ge 16384 ] || fail "segments de $abi non alignés sur 16 Kio ($a)"
	done
done

grep -q 'android:minSdkVersion="26"' "$work/AndroidManifest.xml" || fail "minSdkVersion différent de 26"

unzip -q "$work/classes.jar" -d "$work/classes"
cls="$work/classes/org/teskatl/core/mobile"
for c in Mobile Core Listener TransferListener; do
	[ -f "$cls/$c.class" ] || fail "classe org.teskatl.core.mobile.$c absente"
done

javap -classpath "$work/classes" org.teskatl.core.mobile.Mobile org.teskatl.core.mobile.Core org.teskatl.core.mobile.Listener org.teskatl.core.mobile.TransferListener |
	sed -e 's/ native / /' -e 's/ abstract / /' >"$work/api.txt"

# Méthodes attendues : la façade entière doit passer dans gomobile.
for m in \
	'static org.teskatl.core.mobile.Core open(java.lang.String, java.lang.String, java.lang.String, org.teskatl.core.mobile.Listener) throws java.lang.Exception' \
	'static java.lang.String newCommandID()' \
	'static java.lang.String codeOf(java.lang.String)' \
	'void close() throws java.lang.Exception' \
	'java.lang.String status()' \
	'java.lang.String deviceID()' \
	'void setDeviceName(java.lang.String) throws java.lang.Exception' \
	'void setListener(org.teskatl.core.mobile.Listener)' \
	'void setNetworkAvailable(boolean)' \
	'void setForeground(boolean)' \
	'void reconnect(java.lang.String) throws java.lang.Exception' \
	'java.lang.String machines() throws java.lang.Exception' \
	'java.lang.String renameMachine(java.lang.String, java.lang.String) throws java.lang.Exception' \
	'void forgetMachine(java.lang.String) throws java.lang.Exception' \
	'void requestRevocation(java.lang.String) throws java.lang.Exception' \
	'java.lang.String pair(java.lang.String) throws java.lang.Exception' \
	'void cancelPairing()' \
	'java.lang.String resolveRelay(java.lang.String) throws java.lang.Exception' \
	'void setRelays(java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String relays() throws java.lang.Exception' \
	'java.lang.String sessions(java.lang.String) throws java.lang.Exception' \
	'void refreshSessions(java.lang.String) throws java.lang.Exception' \
	'java.lang.String pendingApprovals() throws java.lang.Exception' \
	'void follow(java.lang.String, java.lang.String) throws java.lang.Exception' \
	'void unfollow(java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String history(java.lang.String, java.lang.String, long, long) throws java.lang.Exception' \
	'java.lang.String historyBefore(java.lang.String, java.lang.String, long, long) throws java.lang.Exception' \
	'long lastSeq(java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String sendInstruction(java.lang.String, java.lang.String, java.lang.String, java.lang.String, java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String commands(java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String outbox() throws java.lang.Exception' \
	'void deleteCommand(java.lang.String) throws java.lang.Exception' \
	'java.lang.String retryCommand(java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String replyApproval(java.lang.String, java.lang.String, java.lang.String, java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String interrupt(java.lang.String, java.lang.String, java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String answerQuestions(java.lang.String, java.lang.String, java.lang.String, java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String models(java.lang.String, java.lang.String, java.lang.String, long, long) throws java.lang.Exception' \
	'java.lang.String setModel(java.lang.String, java.lang.String, java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String setReasoning(java.lang.String, java.lang.String, java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String setTitle(java.lang.String, java.lang.String, java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String interrupting(java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String storageUsage() throws java.lang.Exception' \
	'void purgeMachineHistory(java.lang.String) throws java.lang.Exception' \
	'void purgeHistory() throws java.lang.Exception' \
	'java.lang.String sendFile(java.lang.String, java.lang.String, java.lang.String, java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String downloadFile(java.lang.String, java.lang.String, java.lang.String) throws java.lang.Exception' \
	'void cancelTransfer(java.lang.String) throws java.lang.Exception' \
	'java.lang.String transfers(java.lang.String, java.lang.String) throws java.lang.Exception' \
	'java.lang.String transfer(java.lang.String) throws java.lang.Exception' \
	'java.lang.String resumeTransfer(java.lang.String) throws java.lang.Exception' \
	'void removeTransfer(java.lang.String, boolean) throws java.lang.Exception' \
	'java.lang.String sendInstructionWithFiles(java.lang.String, java.lang.String, java.lang.String, java.lang.String, java.lang.String, java.lang.String, java.lang.String) throws java.lang.Exception' \
	'void setTransferListener(org.teskatl.core.mobile.TransferListener)' \
	'void onTransfer(java.lang.String)' \
	'void onMachines(java.lang.String)' \
	'void onLinkState(java.lang.String, java.lang.String, java.lang.String)' \
	'void onSessions(java.lang.String, java.lang.String)' \
	'void onEvent(java.lang.String, java.lang.String, java.lang.String)' \
	'void onFollowEnded(java.lang.String, java.lang.String, java.lang.String)' \
	'void onCommand(java.lang.String)' \
	'void onInterrupting(java.lang.String, java.lang.String, java.lang.String)' \
	'void onPairingStep(java.lang.String)'; do
	grep -qF "$m;" "$work/api.txt" || fail "méthode absente : $m"
done
for k in SchemaVersion CodeMachineUnreachable CodeNotSupported CodeResultUnknown CommandQueued LinkRelayed TransferOffered TransferVerified DirectionToAgent CodeUnknownTransfer CodeAttachmentFailed CodeRelayCertificate RelayURL; do
	grep -q " $k[ ;]" "$work/api.txt" || fail "constante absente : $k"
done
echo "check-aar : $aar conforme (arm64-v8a, x86_64, API 26, pages de 16 Kio, $(grep -c '(' "$work/api.txt") méthodes)"
