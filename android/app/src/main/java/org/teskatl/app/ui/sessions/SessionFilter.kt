package org.teskatl.app.ui.sessions

import androidx.compose.runtime.saveable.Saver
import androidx.compose.runtime.saveable.listSaver
import java.text.Normalizer
import java.util.Locale
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionState
import org.teskatl.app.ui.agentDisplay

// Ce que fait une session, vu de la liste. Une session indisponible ou
// terminée n'entre dans aucun de ces cas.
enum class Activity { WAITS_FOR_YOU, RUNNING, IDLE }

val Session.awaitsYou get() = state == SessionState.AWAITING_APPROVAL || awaitsAnswer || awaitsTerminal

private val Session.activity get() = when {
    awaitsYou -> Activity.WAITS_FOR_YOU
    state == SessionState.RUNNING -> Activity.RUNNING
    state == SessionState.IDLE -> Activity.IDLE
    else -> null
}

// Filtre de la liste des sessions d'une machine. [text] est null tant que le
// champ de recherche est fermé.
data class SessionFilter(val text: String? = null, val agent: String? = null, val activity: Activity? = null) {
    private val words = fold(text.orEmpty()).split(' ').filter { it.isNotEmpty() }

    val isActive get() = words.isNotEmpty() || agent != null || activity != null

    // Chaque mot doit se trouver dans le nom, le répertoire, l'agent, le
    // modèle ou l'identifiant.
    fun accepts(s: Session): Boolean {
        if (agent != null && agentDisplay(s.agent) != agent) return false
        if (activity != null && s.activity != activity) return false
        if (words.isEmpty()) return true
        val about = fold(listOfNotNull(s.displayName, s.workingDirectory, agentDisplay(s.agent), s.model, s.id).joinToString("\n"))
        return words.all { it in about }
    }

    companion object {
        val Saver: Saver<SessionFilter, Any> = listSaver(
            save = { listOf(it.text, it.agent, it.activity?.name) },
            restore = { l -> SessionFilter(l[0], l[1], Activity.entries.find { it.name == l[2] }) },
        )
    }
}

private val marks = Regex("\\p{Mn}+")

// Sans casse ni accents.
private fun fold(s: String) = Normalizer.normalize(s, Normalizer.Form.NFD).replace(marks, "").lowercase(Locale.ROOT)

// En dessous, la liste se lit d'un coup d'œil et les puces prendraient une
// ligne pour rien.
private const val CHIPS_FROM = 5

fun SessionsUiState.showsChips(f: SessionFilter) = f.agent != null || f.activity != null || active.size + ended.size >= CHIPS_FROM

// Agents proposés : aucun s'il n'y en a qu'un. Celui du filtre reste, même
// sans session, pour pouvoir être retiré.
fun SessionsUiState.agents(f: SessionFilter): List<String> {
    val all = ((active + ended).map { agentDisplay(it.agent) } + listOfNotNull(f.agent)).distinct().sorted()
    return if (all.size > 1 || f.agent != null) all else emptyList()
}

fun SessionsUiState.matching(f: SessionFilter) = if (f.isActive) copy(active = active.filter(f::accepts), ended = ended.filter(f::accepts)) else this
