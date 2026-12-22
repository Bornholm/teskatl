package org.teskatl.app.ui.conversation

import java.time.Instant
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.conflate
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.transform
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import org.teskatl.app.conversation.Timeline
import org.teskatl.app.conversation.TimelineBuilder
import org.teskatl.app.conversation.timelineRows
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef

val EMPTY_TIMELINE = Timeline(emptyList(), 0, null, null, null)

// Ce qui précède le début du fil : rien, une page à demander, une page en
// cours de lecture, ou une lecture qui a échoué et que l'utilisateur peut
// redemander.
enum class Older { NONE, AVAILABLE, LOADING, FAILED }

// [ready] : la fin du journal est lue, ce que le fil ne dit pas n'y est pas.
// Une première lecture en échec n'est pas un journal vide : [ready] reste
// faux, et [opened] dit qu'il y a un état à montrer.
data class TimelineView(val timeline: Timeline, val older: Older, val ready: Boolean) {
    val opened get() = ready || older != Older.NONE
}

// Lignes qu'une page doit apporter : de quoi remplir l'écran. Une réponse en
// flux fait des centaines d'événements et une longue série d'outils une
// seule ligne, le nombre d'événements lus s'y adapte.
private const val PAGE_ROWS = 30
private const val FIRST_READ = 200
private const val MAX_READ = 1000

// Borne d'une page qui n'aboutit pas à assez de lignes ; la suite est lue si
// le haut du fil reste visible.
private const val PAGE_EVENTS = 4000

// Écart minimal entre deux reconstructions du fil : un rattrapage livre des
// milliers d'événements, et une réponse en flux des dizaines par seconde.
private const val REFRESH_MS = 50L

// Délais entre deux lectures de la première page après un échec.
private const val FIRST_RETRY_MS = 1_000L
private const val MAX_RETRY_MS = 30_000L

/**
 * TimelineSource replie les événements d'une session en fil, en y joignant
 * les commandes et les transferts. Il s'ouvre sur la fin de l'historique
 * local, suit le direct à partir du dernier numéro lu, et remonte par pages
 * à la demande ([loadOlder]).
 *
 * Une page peut commencer au milieu d'un tour : ce qui était ouvert avant
 * elle est replié d'abord ([TeskatlRepository.openBefore]), et l'état du tour
 * et des demandes est celui du journal entier. Une page plus ancienne fait
 * replier de nouveau tout ce qui est chargé.
 *
 * [until] remonte dès l'ouverture jusqu'à ce qu'il soit satisfait.
 */
class TimelineSource(
    private val repo: TeskatlRepository,
    private val ref: SessionRef,
    private val scope: CoroutineScope,
    private val until: (Timeline) -> Boolean = { true },
) {
    // Tout l'état vit sur le fil d'exécution de [scope].
    private var builder = TimelineBuilder()
    private var context = emptyList<SessionEvent>()
    private var events = ArrayList<SessionEvent>()

    // Premier numéro lu, y compris les événements qui ne s'affichent pas.
    private var firstSeq = 0L
    private var firstAt: Instant? = null

    private data class Progress(val version: Long = 0, val older: Older = Older.NONE, val ready: Boolean = false)

    private val progress = MutableStateFlow(Progress())
    private val retry = Channel<Unit>(Channel.CONFLATED)

    init {
        scope.launch {
            val page = firstPage()
            var more = page.more
            prepend(page)
            var older = if (more) Older.AVAILABLE else Older.NONE
            while (more && !until(builder.build(emptyList(), emptyList()))) {
                val p = readPage(firstSeq)
                if (p == null) {
                    older = Older.FAILED
                    break
                }
                more = p.more
                older = if (more) Older.AVAILABLE else Older.NONE
                prepend(p)
            }
            publish(older)
            repo.events(ref, page.last).collect {
                add(it)
                builder.apply(it)
                publish(progress.value.older)
            }
        }
    }

    // Fin du journal. Sans elle, suivre le direct rejouerait tout ou
    // laisserait un trou : elle est redemandée, à délai croissant ou tout de
    // suite sur [loadOlder], et l'échec se voit en attendant.
    private suspend fun firstPage(): Page {
        var wait = FIRST_RETRY_MS
        while (true) {
            readPage(0)?.let { return it }
            progress.value = Progress(older = Older.FAILED)
            withTimeoutOrNull(wait) { retry.receive() }
            wait = (wait * 2).coerceAtMost(MAX_RETRY_MS)
        }
    }

    private fun publish(older: Older) {
        progress.value = Progress(progress.value.version + 1, older, ready = true)
    }

    private fun add(e: SessionEvent) {
        // Rien à replier d'un événement inconnu (réflexion de l'agent).
        if (e !is SessionEvent.Unknown) events.add(e)
    }

    // Demande la page précédente. Sans effet si elle est déjà en lecture ou
    // si le fil commence au début du journal. Après un échec, seul
    // l'utilisateur la redemande.
    fun loadOlder() {
        val older = progress.value.older
        if (older != Older.AVAILABLE && older != Older.FAILED) return
        if (!progress.value.ready) {
            progress.value = Progress(older = Older.LOADING)
            retry.trySend(Unit)
            return
        }
        publish(Older.LOADING)
        scope.launch {
            val page = readPage(firstSeq)
            if (page != null) prepend(page)
            publish(if (page == null) Older.FAILED else if (page.more) Older.AVAILABLE else Older.NONE)
        }
    }

    private class Page(val events: List<SessionEvent>, val context: List<SessionEvent>, val more: Boolean) {
        val first = events.firstOrNull()?.seq ?: 0
        val last = events.lastOrNull()?.seq ?: 0
    }

    // Lit vers le passé jusqu'à [PAGE_ROWS] lignes ; null si la lecture échoue.
    private suspend fun readPage(before: Long): Page? {
        var list = emptyList<SessionEvent>()
        var from = before
        var limit = FIRST_READ
        while (true) {
            val p = repo.eventsBefore(ref, from, limit) ?: return null
            list = p.events + list
            from = list.firstOrNull()?.seq ?: from
            if (!p.more || p.events.isEmpty()) return Page(list, emptyList(), false)
            if (list.size >= PAGE_EVENTS || rowsOf(list) >= PAGE_ROWS) {
                return Page(list, repo.openBefore(ref, from) ?: return null, true)
            }
            limit = (limit * 2).coerceAtMost(MAX_READ)
        }
    }

    private fun rowsOf(list: List<SessionEvent>): Int {
        val b = TimelineBuilder()
        list.forEach(b::apply)
        return timelineRows(b.build(emptyList(), emptyList()).items).size
    }

    // Place une page avant ce qui est chargé et replie le tout. Le direct
    // reçu pendant la lecture est déjà dans [events].
    private fun prepend(page: Page) {
        if (page.events.isEmpty()) return
        val loaded = events
        events = ArrayList(page.events.size + loaded.size)
        page.events.forEach(::add)
        events.addAll(loaded)
        context = page.context
        firstSeq = page.first
        // Sert à placer les instructions de ce téléphone, qui suivent l'ordre
        // du journal : sans date d'origine, celle de l'import convient mieux
        // que la date d'origine d'une entrée voisine, bien antérieure.
        firstAt = page.events.first().at
        builder = TimelineBuilder()
        context.forEach(builder::apply)
        events.forEach(builder::apply)
    }

    val view: StateFlow<TimelineView> = combine(progress.spaced(), repo.commands(ref), repo.transfers(ref)) { p, commands, transfers ->
        TimelineView(if (p.ready) builder.build(commands, transfers, firstAt.takeIf { p.older != Older.NONE }) else EMPTY_TIMELINE, p.older, p.ready)
    }.stateIn(scope, SharingStarted.Eagerly, TimelineView(EMPTY_TIMELINE, Older.NONE, ready = false))
}

// La première valeur passe tout de suite, les suivantes au plus une toutes
// les [REFRESH_MS] ; la dernière passe toujours.
private fun <T> Flow<T>.spaced(): Flow<T> = conflate().transform {
    emit(it)
    delay(REFRESH_MS)
}
