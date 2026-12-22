package org.teskatl.app.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.ReadOnlyComposable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import java.text.NumberFormat
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import org.teskatl.app.R

// Instant présent, mis à jour chaque seconde par l'application et figé dans
// les tests de capture.
val LocalNow = compositionLocalOf { Instant.now() }

// Fuseau d'affichage.
val LocalZone = compositionLocalOf<ZoneId> { ZoneId.systemDefault() }

// Tranches de temps relatif, calculées sans texte pour être testées.
sealed interface Ago {
    data object Now : Ago
    data class Minutes(val n: Int) : Ago
    data class Hours(val n: Int) : Ago
    data class Yesterday(val at: Instant) : Ago
    data class Date(val at: Instant) : Ago
}

fun ago(at: Instant, now: Instant, zone: ZoneId): Ago {
    val d = Duration.between(at, now)
    val today = now.atZone(zone).toLocalDate()
    val day = at.atZone(zone).toLocalDate()
    return when {
        d.seconds < 60 -> Ago.Now
        d.toMinutes() < 60 -> Ago.Minutes(d.toMinutes().toInt())
        day == today -> Ago.Hours(d.toHours().toInt())
        day == today.minusDays(1) -> Ago.Yesterday(at)
        else -> Ago.Date(at)
    }
}

@Composable
@ReadOnlyComposable
private fun locale(): Locale = LocalConfiguration.current.locales[0] ?: Locale.getDefault()

@Composable
fun hhmm(at: Instant): String = DateTimeFormatter.ofPattern("HH:mm", locale()).format(at.atZone(LocalZone.current))

@Composable
fun shortDate(at: Instant): String = DateTimeFormatter.ofPattern(stringResource(R.string.pattern_short_date), locale()).format(at.atZone(LocalZone.current))

@Composable
fun longDate(at: Instant): String = DateTimeFormatter.ofPattern(stringResource(R.string.pattern_long_date), locale()).format(at.atZone(LocalZone.current))

// « il y a 3 min », « hier, 18:04 », « 19 déc. ».
@Composable
fun relativeTime(at: Instant): String = when (val a = ago(at, LocalNow.current, LocalZone.current)) {
    Ago.Now -> stringResource(R.string.time_now)
    is Ago.Minutes -> stringResource(R.string.time_minutes_ago, a.n)
    is Ago.Hours -> stringResource(R.string.time_hours_ago, a.n)
    is Ago.Yesterday -> stringResource(R.string.time_yesterday_at, hhmm(a.at))
    is Ago.Date -> shortDate(a.at)
}

// Heure d'un événement : « 14:02 », « hier, 21:52 », « 19 déc., 09:15 ».
@Composable
fun eventTime(at: Instant): String {
    val zone = LocalZone.current
    val today = LocalNow.current.atZone(zone).toLocalDate()
    val day = at.atZone(zone).toLocalDate()
    return when {
        day == today -> hhmm(at)
        day == today.minusDays(1) -> stringResource(R.string.time_yesterday_at, hhmm(at))
        else -> stringResource(R.string.time_date_at, shortDate(at), hhmm(at))
    }
}

// Heure précédée de sa préposition : « à 14:31 », « hier à 18:04 ».
@Composable
fun atTime(at: Instant): String {
    val zone = LocalZone.current
    val today = LocalNow.current.atZone(zone).toLocalDate()
    val day = at.atZone(zone).toLocalDate()
    return when {
        day == today -> stringResource(R.string.time_at, hhmm(at))
        day == today.minusDays(1) -> stringResource(R.string.time_yesterday_at_prep, hhmm(at))
        else -> stringResource(R.string.time_date_at_prep, shortDate(at), hhmm(at))
    }
}

// Jour et heure : « aujourd'hui à 14:02 », « hier à 18:42 », « 19 déc. à 09:15 ».
@Composable
fun dayTime(at: Instant): String {
    val zone = LocalZone.current
    val today = LocalNow.current.atZone(zone).toLocalDate()
    val day = at.atZone(zone).toLocalDate()
    return when {
        day == today -> stringResource(R.string.time_today_at, hhmm(at))
        day == today.minusDays(1) -> stringResource(R.string.time_yesterday_at_prep, hhmm(at))
        else -> stringResource(R.string.time_date_at_prep, shortDate(at), hhmm(at))
    }
}

// Jour et heure sans préposition, pour une borne : « hier 22:10 »,
// « aujourd'hui 08:30 », « 19 déc. 09:15 ».
@Composable
fun gapTime(at: Instant): String {
    val zone = LocalZone.current
    val today = LocalNow.current.atZone(zone).toLocalDate()
    val day = at.atZone(zone).toLocalDate()
    return when {
        day == today -> stringResource(R.string.time_today_bare, hhmm(at))
        day == today.minusDays(1) -> stringResource(R.string.time_yesterday_bare, hhmm(at))
        else -> stringResource(R.string.time_date_bare, shortDate(at), hhmm(at))
    }
}

// Moment d'un fichier : « à 14:31 », « hier à 18:04 », « le 18 déc. ».
@Composable
fun eventTimeAt(at: Instant): String {
    val zone = LocalZone.current
    val today = LocalNow.current.atZone(zone).toLocalDate()
    val day = at.atZone(zone).toLocalDate()
    return when {
        day == today -> stringResource(R.string.time_at, hhmm(at))
        day == today.minusDays(1) -> stringResource(R.string.time_yesterday_at_prep, hhmm(at))
        else -> stringResource(R.string.time_on_date, shortDate(at))
    }
}

// Nombre de tokens abrégé, à la même forme dans toutes les langues : « 128k »,
// « 1M », « 1.5M », « 1B ». En milliers entiers, puis avec une décimale si
// elle n'est pas nulle.
fun shortTokens(n: Long): String {
    fun scaled(unit: Long, suffix: String): String {
        val tenths = Math.round(n * 10.0 / unit)
        return (if (tenths % 10 == 0L) "${tenths / 10}" else "${tenths / 10}.${tenths % 10}") + suffix
    }
    return when {
        n < 1_000 -> "$n"
        // L'arrondi ne laisse ni « 1000k » ni « 1000M ».
        n < 999_500 -> "${Math.round(n / 1000.0)}k"
        n < 999_950_000 -> scaled(1_000_000, "M")
        else -> scaled(1_000_000_000, "B")
    }
}

// Durée : « 4,2 s », « 12 s », « 2 min 48 s », « 1 h 05 min ».
@Composable
fun duration(d: Duration): String {
    val ms = d.toMillis().coerceAtLeast(0)
    return when {
        ms < 10_000 -> stringResource(R.string.duration_seconds_decimal, decimal(ms / 1000.0, 1))
        ms < 60_000 -> stringResource(R.string.duration_seconds, ms / 1000)
        ms < 3_600_000 -> stringResource(R.string.duration_minutes_seconds, ms / 60_000, (ms / 1000) % 60)
        else -> stringResource(R.string.duration_hours_minutes, ms / 3_600_000, (ms / 60_000) % 60)
    }
}

// Durée en minutes et secondes entières, pour un compte à rebours.
@Composable
fun countdown(d: Duration): String {
    val s = d.seconds.coerceAtLeast(0)
    return if (s < 60) stringResource(R.string.duration_seconds, s) else stringResource(R.string.duration_minutes_seconds_plain, s / 60, s % 60)
}

@Composable
fun decimal(v: Double, digits: Int): String = NumberFormat.getNumberInstance(locale()).apply {
    minimumFractionDigits = digits
    maximumFractionDigits = digits
}.format(v)

// Taille en unités décimales : « 14 Ko », « 3,4 Mo ».
@Composable
fun fileSize(bytes: Long): String = when {
    bytes < 1000 -> stringResource(R.string.size_bytes, bytes)
    bytes < 1_000_000 -> stringResource(R.string.size_kb, (bytes / 1000.0).toLong())
    bytes < 1_000_000_000 -> {
        val mb = bytes / 1_000_000.0
        val tenths = Math.round(mb * 10)
        if (mb >= 100 || tenths % 10 == 0L) stringResource(R.string.size_mb, Math.round(mb).toString()) else stringResource(R.string.size_mb, decimal(tenths / 10.0, 1))
    }
    else -> stringResource(R.string.size_gb, decimal(bytes / 1_000_000_000.0, 1))
}

// Taille du stockage local, dans les unités des fichiers : un historique
// de quelques centaines de Ko ne s'affiche pas « 0 Mo ».
@Composable
fun storageSize(bytes: Long): String = fileSize(bytes)

@Composable
fun plural(id: Int, n: Int): String = pluralStringResource(id, n, n)
