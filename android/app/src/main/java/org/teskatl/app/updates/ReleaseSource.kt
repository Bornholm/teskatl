package org.teskatl.app.updates

import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import kotlinx.serialization.SerializationException

// D'où viennent les versions. Appels bloquants, hors du fil principal ; un
// échec lève IOException.
interface ReleaseSource {
    fun latest(): Release?

    fun <T> download(release: Release, read: (InputStream) -> T): T
}

// Les seules connexions de l'application hors de ses machines et relais.
// Rien n'est envoyé sur ce téléphone, au-delà de ce que montre toute requête.
object GitHub : ReleaseSource {
    override fun latest(): Release? = get(LATEST_URL) { input ->
        try {
            parseRelease(input.readBytes().decodeToString())
        } catch (e: SerializationException) {
            throw IOException("réponse illisible", e)
        }
    }

    override fun <T> download(release: Release, read: (InputStream) -> T): T = get(release.download, read)

    private fun <T> get(url: String, read: (InputStream) -> T): T {
        val link = URL(url).openConnection() as HttpURLConnection
        try {
            link.connectTimeout = TIMEOUT
            link.readTimeout = TIMEOUT
            link.setRequestProperty("User-Agent", "Teskatl")
            if (link.responseCode != 200) throw IOException("réponse ${link.responseCode}")
            return link.inputStream.use(read)
        } finally {
            link.disconnect()
        }
    }

    private const val TIMEOUT = 20_000
}
