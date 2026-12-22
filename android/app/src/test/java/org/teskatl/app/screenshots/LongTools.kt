package org.teskatl.app.screenshots

import java.time.Instant
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.Origin
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.TurnEndReason

// Journal semblable à une vraie session de travail : un message d'agent
// vide avant chaque appel d'outil, des commandes qui commencent par « cd »,
// un échec, un appel approuvé, puis une réponse en Markdown.
object LongTools {
    const val CWD = "/home/dev/workspace/xolo"
    private val commands = listOf(
        "git status --short", "git log --oneline -5", "go build ./...", "go test ./internal/catalog/...", "gh pr checks 367",
        "go vet ./...", "sed -n 1,140p $CWD/internal/http/handler/model_import.go", "gh pr view 367 --json reviews",
    )

    fun events(t0: Instant): List<SessionEvent> {
        val out = mutableListOf<SessionEvent>()
        fun add(make: (Long, Instant) -> SessionEvent) { out += make(out.size + 1L, t0.plusSeconds(out.size * 3L)) }
        fun say(id: String, text: String?) {
            add { n, t -> SessionEvent.MessageStarted(n, t, id, "t", MessageRole.AGENT, Origin.Agent) }
            add { n, t -> SessionEvent.MessageEnded(n, t, id, MessageStatus.COMPLETE, text) }
        }
        add { n, t -> SessionEvent.TurnStarted(n, t, "t") }
        add { n, t -> SessionEvent.MessageStarted(n, t, "u", "t", MessageRole.USER, Origin.LocalUi, "Termine la PR #367 et vérifie la CI.") }
        say("m0", "Je regarde l'état de la branche.")
        commands.forEachIndexed { i, command ->
            say("e$i", null)
            val line = "cd $CWD && $command"
            add { n, t -> SessionEvent.ToolCallStarted(n, t, ToolCall("c$i", "t", if (i == 6) "read" else "bash", line, status = ToolStatus.IN_PROGRESS, startedAt = t)) }
            if (i == 4) {
                add { n, t -> SessionEvent.ApprovalRequested(n, t, ApprovalRequest("a", "m", "s", "c$i", "bash", line, requestedAt = t)) }
                add { n, t -> SessionEvent.ApprovalResolved(n, t, "a", ApprovalState.ACCEPTED, Decider.Device("Pixel", true)) }
            }
            add { n, t -> SessionEvent.ToolCallEnded(n, t, "c$i", if (i == 5) ToolStatus.FAILED else ToolStatus.SUCCEEDED, if (i == 5) "Bloqué : « go vet » n'est pas autorisé dans ce projet." else "sortie") }
        }
        check(out.size == BEFORE_ANSWER)
        say(
            "m1",
            """
            Rien à faire de plus côté code : la PR #367 est prête.

            ## État final de #287 / PR #367

            - Trois tours de revue : le dernier (sur `84be0c84`) est propre, seul reste un point *info* (le `Kind` du catalogue n'est pas repris à l'import, hors périmètre de #287).
            - Les 7 checks CI passent (`check`, `docs`, `e2e`, `generated`, `integration`, `packages`, `test`).

            ## Reste à faire de ton côté

            - Ouvrir le ticket de suite pour reprendre le `Kind` du catalogue lors de l'import des modèles d'un fournisseur.
            - Fusionner la PR #367 quand tu veux.
            """.trimIndent(),
        )
        add { n, t -> SessionEvent.TurnEnded(n, t, "t", TurnEndReason.COMPLETED) }
        return out
    }

    // Nombre d'événements avant la réponse finale.
    const val BEFORE_ANSWER = 38
}
