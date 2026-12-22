package org.teskatl.app.data

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import org.teskatl.app.model.Question
import org.teskatl.app.model.QuestionAnswer
import org.teskatl.app.model.Questionnaire

// Réponse en cours de saisie à un questionnaire, gardée sur le téléphone
// comme le brouillon d'une instruction.
@Serializable
data class QuestionDraft(
    // Par rang de question.
    @SerialName("answers") val answers: Map<Int, AnswerDraft> = emptyMap(),
    @SerialName("note") val note: String = "",
) {
    val isEmpty get() = note.isBlank() && answers.values.all { it == AnswerDraft() }

    fun answer(i: Int) = answers[i] ?: AnswerDraft()

    fun with(i: Int, change: (AnswerDraft) -> AnswerDraft) = copy(answers = answers + (i to change(answer(i))))
}

// [other] : la réponse libre est retenue. Son texte reste, même si un choix
// l'a remplacée.
@Serializable
data class AnswerDraft(
    @SerialName("options") val options: Set<Int> = emptySet(),
    @SerialName("other") val other: Boolean = false,
    @SerialName("text") val text: String = "",
    @SerialName("note") val note: String = "",
) {
    fun pick(q: Question, option: Int) = when {
        !q.multiple -> copy(options = setOf(option), other = false)
        option in options -> copy(options = options - option)
        else -> copy(options = options + option)
    }

    fun pickOther(q: Question) = when {
        !q.multiple -> copy(options = emptySet(), other = true)
        else -> copy(other = !other)
    }

    // Écrire une réponse libre la retient.
    fun write(q: Question, value: String) = copy(text = value, other = true, options = if (q.multiple) options else emptySet())

    // Même règle que la machine : une réponse au moins, une seule si la
    // question n'en admet qu'une, et une réponse libre retenue est écrite.
    fun complete(q: Question): Boolean {
        val free = other && q.freeText
        if (free && text.isBlank()) return false
        val n = options.count { it in q.options.indices } + (if (free) 1 else 0)
        return if (q.multiple) n > 0 else n == 1
    }
}

// Une question sans choix ni réponse libre ne peut pas recevoir de réponse
// d'ici.
fun Questionnaire.answerable() = questions.isNotEmpty() && questions.all { it.freeText || it.options.isNotEmpty() }

// Rangs des questions qui n'ont pas encore de réponse.
fun QuestionDraft.missing(q: Questionnaire): List<Int> = q.questions.indices.filterNot { answer(it).complete(q.questions[it]) }

fun QuestionDraft.toAnswers(q: Questionnaire): List<QuestionAnswer> = q.questions.mapIndexed { i, question ->
    val a = answer(i)
    QuestionAnswer(
        i, a.options.filter { it in question.options.indices }.sorted(),
        a.text.trim().takeIf { a.other && question.freeText && it.isNotEmpty() }, a.note.trim().ifEmpty { null },
    )
}
