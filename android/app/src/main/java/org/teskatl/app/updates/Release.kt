package org.teskatl.app.updates

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import org.teskatl.app.data.core.WireJson

const val SOURCE_URL = "https://github.com/Bornholm/teskatl"
const val LATEST_URL = "https://api.github.com/repos/Bornholm/teskatl/releases/latest"

// Version publiée. De la réponse de GitHub, on ne garde qu'un numéro bien
// formé, une taille et une empreinte : les adresses ouvertes sont construites
// ici, jamais reçues.
@Serializable
data class Release(
    @SerialName("version") val version: String,
    @SerialName("size") val size: Long,
    @SerialName("sha256") val sha256: String,
) {
    val file get() = apkName(version)
    val page get() = "$SOURCE_URL/releases/tag/v$version"
    val download get() = "$SOURCE_URL/releases/download/v$version/$file"
}

private fun apkName(version: String) = "teskatl_${version}_android.apk"

private val FORM = Regex("(0|[1-9]\\d{0,3})\\.(0|[1-9]\\d?)\\.(0|[1-9]\\d?)")
private val DIGEST = Regex("sha256:([0-9a-f]{64})")

// versionCode d'une version finale (scripts/release-version.sh), ou null.
// GitHub ne donne jamais une préversion comme dernière version.
fun versionCode(version: String): Int? = FORM.matchEntire(version)?.destructured?.let { (major, minor, patch) ->
    if (major.toInt() >= 2100) null else major.toInt() * 1_000_000 + minor.toInt() * 10_000 + patch.toInt() * 100 + 99
}

@Serializable
private data class Answer(@SerialName("tag_name") val tag: String, @SerialName("assets") val assets: List<Asset> = emptyList())

@Serializable
private data class Asset(@SerialName("name") val name: String, @SerialName("size") val size: Long = 0, @SerialName("digest") val digest: String? = null)

// Dernière version d'après la réponse de GitHub, ou null si elle n'a pas
// d'APK vérifiable. Une réponse illisible lève une exception.
fun parseRelease(answer: String): Release? {
    val a = WireJson.decodeFromString(Answer.serializer(), answer)
    val version = a.tag.removePrefix("v")
    versionCode(version) ?: return null
    val apk = a.assets.firstOrNull { it.name == apkName(version) } ?: return null
    val sha256 = apk.digest?.let(DIGEST::matchEntire)?.groupValues?.get(1) ?: return null
    return if (apk.size > 0) Release(version, apk.size, sha256) else null
}
