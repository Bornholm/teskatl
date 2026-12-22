package org.teskatl.app.data

import java.time.Duration
import java.time.Instant
import java.time.LocalTime
import org.teskatl.app.model.Agent
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.Capability
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.Machine
import org.teskatl.app.model.ModelInfo
import org.teskatl.app.model.Origin
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.TransferState

// Données de démonstration, proches de celles des maquettes. Les agents
// nommés ici sont des données, comme le serait la déclaration d'un
// adaptateur : l'interface n'en dépend pas.
//
// Les heures sont exprimées comme dans les maquettes, puis décalées pour que
// 14:46:24 tombe sur l'instant présent : l'enchaînement reste vraisemblable
// à toute heure, et une horloge fixée à 14:46:24 redonne les heures exactes
// des maquettes.
class DemoWorld(
    val machines: List<Machine>,
    val sessions: List<Session>,
    val journals: Map<SessionRef, List<SessionEvent>>,
    val commands: List<OutgoingCommand>,
    val transfers: List<Transfer>,
    val drafts: Map<SessionRef, String>,
)

object Demo {
    const val STATION = "mx-4c1d8e27b6f05a1c9a02"
    const val SERVER = "mx-81b3f0c24e9d7a6611e5"
    const val LAPTOP = "mx-2a9e77d01c5b38f4a0c3"
    const val BUILD = "mx-f05c9b2e6d1a4387bb10"
    const val OFFICE = "mx-6d0e3a9c51f7b2480d4e"

    val REFERENCE: LocalTime = LocalTime.of(14, 46, 24)

    val PI = Agent("Pi", "0.9.2")
    val OPENCODE = Agent("OpenCode", "1.4.0")

    // Toutes les capacités : une session qui sait tout faire.
    val FULL = Capability.entries.toSet()

    val LEVELS = listOf("off", "low", "medium", "high")

    // Modèles inventés, assez nombreux pour que la liste se pagine.
    val MODELS = listOf(
        ModelInfo("acme/large-3", "Large 3", "acme", images = true, reasoning = true, context = 200_000, favorite = true),
        ModelInfo("acme/small-3", "Small 3", "acme", context = 32_000, favorite = true),
    ) + listOf("borealis", "cumulus", "delta", "estuaire").flatMap { p ->
        (1..60).map { ModelInfo("$p/modele-$it", "Modèle $it", p, images = it % 3 == 0, reasoning = it % 2 == 0, context = it * 8_000L) }
    }

    // Une session qui ne déclare ni la réorientation ni l'historique.
    val NO_STEER = setOf(
        Capability.STREAMING, Capability.FOLLOW_UP, Capability.CANCEL, Capability.FILE_UPLOAD,
        Capability.TOOL_DETAILS, Capability.LOCAL_UI, Capability.APPROVALS,
    )

    fun world(now: Instant): DemoWorld {
        fun at(h: Int, m: Int, s: Int = 0, daysAgo: Long = 0): Instant =
            now.plus(Duration.between(REFERENCE, LocalTime.of(h, m, s))).minus(Duration.ofDays(daysAgo))

        val phone = Origin.Device("Ce téléphone", thisDevice = true)
        val journals = mutableMapOf<SessionRef, List<SessionEvent>>()
        val commands = mutableListOf<OutgoingCommand>()
        val transfers = mutableListOf<Transfer>()
        val sessions = mutableListOf<Session>()

        fun session(
            machine: String, id: String, agent: Agent, caps: Set<Capability>, dir: String, state: SessionState,
            last: Instant, journal: JournalWriter, endedAt: Instant? = null, model: String? = null,
        ) {
            sessions += Session(
                machineId = machine, id = id, agent = agent, capabilities = caps, workingDirectory = dir,
                model = model, state = state, endedAt = endedAt, endReason = endedAt?.let { "closed" },
                lastActivity = last, firstSeq = 1, lastSeq = journal.seq,
            )
            journals[SessionRef(machine, id)] = journal.events.toList()
        }

        fun accepted(machine: String, session: String, id: String, text: String, at: Instant) {
            commands += OutgoingCommand(id, machine, session, text, DeliveryMode.STANDARD, state = CommandState.ACCEPTED_BY_AGENT, createdAt = at)
        }

        // --- Station de travail, atlas-api : un premier tour terminé avec
        // outils, code, différence et fichier, puis un tour qui attend une
        // approbation.
        val atlas = JournalWriter(STATION, "s-atlas-a3f2")
        run {
            val j = atlas
            j.turnStart(at(13, 8, daysAgo = 3), "t0")
            val journalFile = Transfer(
                "f-journal-tests", TransferDirection.TO_DEVICE, STATION, "s-atlas-a3f2", "journal-tests.txt",
                6_300_000, "text/plain", state = TransferState.EXPIRED, createdAt = at(13, 9, daysAgo = 3),
            )
            j.agent(at(13, 9, daysAgo = 3), "Voici le journal complet des tests de la nuit.", "t0")
            j.file(at(13, 9, daysAgo = 3), journalFile)
            j.turnEnd(at(13, 9, 30, daysAgo = 3), "t0")
            transfers += journalFile

            j.turnStart(at(13, 9), "t1")
            j.agent(at(13, 10), "Voici la capture de la liste après correction.", "t1")
            val capture = Transfer(
                "f-capture-liste", TransferDirection.TO_DEVICE, STATION, "s-atlas-a3f2", "capture-liste.png",
                482_000, "image/png", digest = "b3:91f0", state = TransferState.VERIFIED, progress = 1f, createdAt = at(13, 10),
            )
            j.file(at(13, 10), capture)
            j.turnEnd(at(13, 10, 20), "t1")
            transfers += capture

            accepted(STATION, "s-atlas-a3f2", "c-atlas-1", "Ajoute une pagination par curseur à la liste des commandes, et mets à jour les tests.", at(14, 28))
            j.user(at(14, 28), "Ajoute une pagination par curseur à la liste des commandes, et mets à jour les tests.", phone, "t2", "c-atlas-1")
            j.turnStart(at(14, 28, 12), "t2")
            j.agent(at(14, 28, 15), "Je commence par lire le gestionnaire actuel et son stockage.", "t2")
            val read = j.toolStart(at(14, 28, 16), "t2", "read", "internal/orders/handler.go", listOf("path" to "internal/orders/handler.go"))
            j.toolEnd(at(14, 28, 17), read, ToolStatus.SUCCEEDED, HANDLER_SOURCE, totalLines = 128)
            j.agent(
                at(14, 28, 30),
                "Le gestionnaire charge toutes les commandes en une requête. Je remplace `offset` par un curseur opaque, " +
                    "construit à partir de la dernière ligne lue, puis j'adapte les tests.",
                "t2",
            )
            val test = j.toolStart(
                at(14, 28, 40), "t2", "bash", "go test ./internal/orders/...",
                listOf("command" to "go test ./internal/orders/...", "cwd" to "~/src/atlas-api", "timeout" to "120 s"),
                id = "call_7Qm2",
            )
            j.toolEnd(at(14, 28, 44, ), test, ToolStatus.FAILED, TEST_OUTPUT, totalLines = 212, exitCode = 1, truncated = true)
            val push = j.toolStart(
                at(14, 28, 50), "t2", "bash", "git push --force origin main",
                listOf("command" to "git push --force origin main", "cwd" to "~/src/atlas-api"),
            )
            j.approval(
                at(14, 28, 50),
                ApprovalRequest(
                    "a-push", STATION, "s-atlas-a3f2", push, "bash", "git push --force origin main",
                    listOf("command" to "git push --force origin main", "cwd" to "~/src/atlas-api"),
                    "~/src/atlas-api", requestedAt = at(14, 28, 50), deadline = at(14, 33, 50),
                ),
            )
            j.resolve(at(14, 29, 2), "a-push", ApprovalState.REFUSED, Decider.LocalUi)
            j.toolEnd(at(14, 29, 2), push, ToolStatus.REFUSED)
            j.agent(
                at(14, 29, 20),
                "Le test échoue parce que le curseur n'est jamais encodé. J'ajoute la fonction manquante :\n\n" +
                    "```go\n" +
                    "func encodeCursor(id int64, createdAt time.Time) string {\n" +
                    "\traw := fmt.Sprintf(\"%d:%d\", id, createdAt.UnixNano())\n" +
                    "\treturn base64.RawURLEncoding.EncodeToString([]byte(raw))\n" +
                    "}\n" +
                    "```",
                "t2",
            )
            j.agent(at(14, 30, 30), "J'ai remplacé l'offset par un curseur. Voici la modification principale :\n\n```diff\n$HANDLER_DIFF```", "t2")
            j.agent(at(14, 30, 58), "Les tests passent. Le rapport détaillé est joint.", "t2")
            val report = Transfer(
                "f-rapport", TransferDirection.TO_DEVICE, STATION, "s-atlas-a3f2", "rapport-pagination.md", 14_000,
                "text/markdown", digest = "b3:7c2e", caption = "Résumé des changements et résultats des tests.",
                state = TransferState.VERIFIED, progress = 1f, createdAt = at(14, 31),
            )
            j.file(at(14, 31), report)
            j.turnEnd(at(14, 31), "t2")
            transfers += report

            accepted(STATION, "s-atlas-a3f2", "c-atlas-2", "Prépare la version 1.8.0 et reconstruis les binaires.", at(14, 43))
            j.user(at(14, 43), "Prépare la version 1.8.0 et reconstruis les binaires.", phone, "t3", "c-atlas-2")
            j.turnStart(at(14, 43, 5), "t3")
            val export = Transfer(
                "f-export", TransferDirection.TO_DEVICE, STATION, "s-atlas-a3f2", "export-commandes.csv", 2_100_000,
                "text/csv", state = TransferState.IN_PROGRESS, progress = 0.62f, createdAt = at(14, 40),
            )
            val profile = Transfer(
                "f-pprof", TransferDirection.TO_DEVICE, STATION, "s-atlas-a3f2", "profil-cpu.pprof", 38_600_000,
                "application/octet-stream", state = TransferState.PROPOSED, createdAt = at(14, 44), awaitingUser = true,
            )
            j.agent(at(14, 43, 20), "J'exporte d'abord l'état actuel des commandes et un profil CPU de la version précédente.", "t3")
            j.file(at(14, 43, 40), export)
            j.file(at(14, 44), profile)
            transfers += export
            transfers += profile
            j.agent(at(14, 44, 30), "Je nettoie le répertoire de build avant de relancer la compilation.", "t3")
            val mk = j.toolStart(at(14, 44, 40), "t3", "read", "Makefile", listOf("path" to "Makefile"))
            j.toolEnd(at(14, 44, 41), mk, ToolStatus.SUCCEEDED, MAKEFILE, totalLines = 54)
            val rm = j.toolStart(
                at(14, 45, 24), "t3", "bash", "rm -rf ./build && make release",
                listOf("command" to "rm -rf ./build && make release", "cwd" to "~/src/atlas-api", "timeout" to "600 s"),
                id = "call_rm",
            )
            j.approval(
                at(14, 45, 24),
                ApprovalRequest(
                    "a-release", STATION, "s-atlas-a3f2", rm, "bash", "rm -rf ./build && make release",
                    listOf("command" to "rm -rf ./build && make release", "cwd" to "~/src/atlas-api", "timeout" to "600 s"),
                    "~/src/atlas-api", requestedAt = at(14, 45, 24), deadline = at(14, 50, 36),
                ),
            )
            j.state(at(14, 45, 24), SessionState.AWAITING_APPROVAL)
        }
        session(STATION, "s-atlas-a3f2", PI, FULL, "~/src/atlas-api", SessionState.AWAITING_APPROVAL, at(14, 45, 24), atlas, model = "claude-sonnet")

        // --- console-web : session sans réorientation ni historique, avec une
        // lacune, et un tour en cours de génération.
        val console = JournalWriter(STATION, "s-console-9c41")
        run {
            val j = console
            val terminal = Origin.LocalUi
            j.user(at(21, 52, daysAgo = 1), "Corrige les avertissements du linter dans le module pairing.", terminal, "t1")
            j.turnStart(at(21, 52, 2, daysAgo = 1), "t1")
            j.agent(at(21, 52, 10, daysAgo = 1), "Je parcours les avertissements un par un.", "t1")
            val lint = j.toolStart(at(21, 52, 20, daysAgo = 1), "t1", "bash", "npm run lint", listOf("command" to "npm run lint"))
            j.toolEnd(at(21, 52, 29, daysAgo = 1), lint, ToolStatus.SUCCEEDED, "> lint\n> eslint src\n\n14 problems (0 errors, 14 warnings)", exitCode = 0, totalLines = 4)
            j.gap(at(8, 30), at(22, 10, daysAgo = 1), at(8, 30))
            j.agent(at(8, 31), "Les 14 avertissements sont corrigés et le linter ne signale plus rien.", "t1")
            j.turnEnd(at(8, 31), "t1")
            j.unknown(at(8, 31), "x-opencode-usage")

            j.user(at(14, 45, 50), "Valide le format du code d'appairage côté client avant l'envoi.", terminal, "t2")
            j.turnStart(at(14, 45, 52), "t2")
            j.agent(
                at(14, 46, 0),
                "J'ajoute une fonction de validation dans le module d'appairage :\n\n```typescript\n$PARSE_TS```",
                "t2",
            )
            j.toolStart(at(14, 46, 21), "t2", "edit", "src/pairing/parse.test.ts", listOf("path" to "src/pairing/parse.test.ts"), id = "call_edit")
            j.state(at(14, 46, 21), SessionState.RUNNING)
        }
        session(STATION, "s-console-9c41", OPENCODE, NO_STEER, "~/src/console-web", SessionState.RUNNING, at(14, 46, 21), console)

        // --- site-vitrine : en attente d'instruction.
        val site = JournalWriter(STATION, "s-site-51be")
        run {
            val j = site
            accepted(STATION, "s-site-51be", "c-site-1", "Crée la page d'accueil à partir de la maquette.", at(14, 33, 10))
            j.user(at(14, 33, 10), "Crée la page d'accueil à partir de la maquette.", phone, "t1", "c-site-1")
            j.turnStart(at(14, 33, 19), "t1")
            j.agent(at(14, 34, 20), "La page d'accueil est en place. Dites-moi si l'en-tête doit rester fixe au défilement.", "t1")
            j.turnEnd(at(14, 34, 24), "t1")
        }
        session(STATION, "s-site-51be", PI, FULL, "~/src/site-vitrine", SessionState.IDLE, at(14, 34, 24), site)

        // --- outils-cli : l'agent n'est plus raccordé.
        val tools = JournalWriter(STATION, "s-outils-e07a")
        run {
            val j = tools
            j.user(at(11, 20), "Ajoute une commande pour lister les appareils autorisés.", Origin.LocalUi, "t1")
            j.turnStart(at(11, 20, 2), "t1")
            j.agent(at(11, 46), "J'ai ajouté la sous-commande et son test. Il reste la page d'aide à compléter.", "t1")
            j.turnEnd(at(11, 46, 10), "t1")
            j.state(at(12, 47), SessionState.UNAVAILABLE)
        }
        session(STATION, "s-outils-e07a", OPENCODE, NO_STEER, "~/src/outils-cli", SessionState.UNAVAILABLE, at(11, 46, 10), tools)

        // --- Sessions terminées.
        val migration = JournalWriter(STATION, "s-migration-2d18")
        run {
            val j = migration
            accepted(STATION, "s-migration-2d18", "c-mig-1", "Applique la migration sur la base de test et vérifie les index.", at(17, 40, daysAgo = 1))
            j.user(at(17, 40, daysAgo = 1), "Applique la migration sur la base de test et vérifie les index.", phone, "t1", "c-mig-1")
            j.turnStart(at(17, 54, 50, daysAgo = 1), "t1")
            j.agent(at(17, 57, daysAgo = 1), "La migration est appliquée. Les trois index attendus sont présents.", "t1")
            val mig = j.toolStart(at(17, 57, 10, daysAgo = 1), "t1", "bash", "make migrate-test", listOf("command" to "make migrate-test"))
            j.toolEnd(at(17, 57, 23, daysAgo = 1), mig, ToolStatus.SUCCEEDED, "migrate: 3 index créés", exitCode = 0, totalLines = 1)
            j.turnEnd(at(17, 58, daysAgo = 1), "t1")
            j.ended(at(18, 4, daysAgo = 1))
        }
        session(STATION, "s-migration-2d18", PI, FULL, "~/src/migration-sql", SessionState.ENDED, at(18, 4, daysAgo = 1), migration, endedAt = at(18, 4, daysAgo = 1))

        val docs = JournalWriter(STATION, "s-docs-77c0")
        run {
            val j = docs
            j.user(at(10, 2, daysAgo = 2), "Mets à jour la documentation de l'API des commandes.", Origin.LocalUi, "t1")
            j.turnStart(at(10, 2, 3, daysAgo = 2), "t1")
            j.agent(at(10, 9, daysAgo = 2), "La documentation est à jour : pagination, filtres et codes d'erreur.", "t1")
            j.turnEnd(at(10, 9, 5, daysAgo = 2), "t1")
            j.ended(at(10, 12, daysAgo = 2))
        }
        session(STATION, "s-docs-77c0", OPENCODE, NO_STEER, "~/src/docs-api", SessionState.ENDED, at(10, 12, daysAgo = 2), docs, endedAt = at(10, 12, daysAgo = 2))

        // --- Serveur maison : une session qui montre les états d'un message
        // sortant, et une session terminée visée par la file d'envoi.
        val backups = JournalWriter(SERVER, "s-backups-08d3")
        run {
            val j = backups
            accepted(SERVER, "s-backups-08d3", "c-bk-1", "Lance la suite de tests complète.", at(13, 1))
            j.user(at(13, 1), "Lance la suite de tests complète.", phone, "t1", "c-bk-1")
            j.turnStart(at(13, 1, 4), "t1")
            j.agent(at(13, 2, 40), "Tous les tests passent, en 1 min 31 s.", "t1")
            j.turnEnd(at(13, 2, 41), "t1")
            commands += OutgoingCommand(
                "c-bk-2", SERVER, "s-backups-08d3", "Pousse la branche sur le dépôt.", DeliveryMode.STANDARD,
                state = CommandState.UNKNOWN, createdAt = at(13, 4),
            )
            commands += OutgoingCommand(
                "c-bk-3", SERVER, "s-backups-08d3", "Ouvre une demande de fusion.", DeliveryMode.STANDARD,
                state = CommandState.FAILED, createdAt = at(13, 5), failure = Failure.Known(FailureCode.AGENT_REJECTED, "session busy"),
            )
        }
        session(SERVER, "s-backups-08d3", PI, FULL, "~/srv/sauvegardes", SessionState.IDLE, at(13, 5), backups)

        val archives = JournalWriter(SERVER, "s-archives-5f61")
        run {
            val j = archives
            j.user(at(9, 0, daysAgo = 2), "Archive les journaux de novembre.", Origin.LocalUi, "t1")
            j.turnStart(at(9, 0, 2, daysAgo = 2), "t1")
            j.agent(at(9, 3, daysAgo = 2), "Les journaux de novembre sont archivés.", "t1")
            j.turnEnd(at(9, 3, 1, daysAgo = 2), "t1")
            j.ended(at(16, 50))
        }
        session(SERVER, "s-archives-5f61", PI, FULL, "~/srv/archives", SessionState.ENDED, at(16, 50, daysAgo = 1), archives, endedAt = at(16, 50, daysAgo = 1))
        commands += OutgoingCommand(
            "c-arch-1", SERVER, "s-archives-5f61", "Liste les sauvegardes de plus de 30 jours.", DeliveryMode.STANDARD,
            state = CommandState.QUEUED, createdAt = at(16, 44), failure = Failure.Known(FailureCode.SESSION_ENDED), undeliverable = true,
        )

        // --- Portable, en reconnexion : sessions en cache.
        val notes = JournalWriter(LAPTOP, "s-notes-c3e9")
        run {
            val j = notes
            j.user(at(12, 30), "Range les notes de réunion par projet.", Origin.LocalUi, "t1")
            j.turnStart(at(12, 30, 1), "t1")
            j.agent(at(12, 33), "C'est fait : trois dossiers, un par projet, et un index.", "t1")
            j.turnEnd(at(12, 33, 2), "t1")
        }
        session(LAPTOP, "s-notes-c3e9", PI, FULL, "~/notes", SessionState.IDLE, at(12, 33, 2), notes)
        commands += OutgoingCommand(
            "c-notes-1", LAPTOP, "s-notes-c3e9", "Ajoute un résumé en tête de chaque dossier.", DeliveryMode.STANDARD,
            state = CommandState.QUEUED, createdAt = at(14, 45),
        )
        val dotfiles = JournalWriter(LAPTOP, "s-dotfiles-71aa")
        run {
            val j = dotfiles
            j.user(at(9, 15), "Ajoute un alias pour relancer le démon.", Origin.LocalUi, "t1")
            j.turnStart(at(9, 15, 1), "t1")
            j.agent(at(9, 16), "L'alias `tk-restart` est ajouté à la configuration du shell.", "t1")
            j.turnEnd(at(9, 16, 1), "t1")
        }
        session(LAPTOP, "s-dotfiles-71aa", OPENCODE, NO_STEER, "~/dotfiles", SessionState.IDLE, at(9, 16, 1), dotfiles)

        // --- Machine de build, injoignable.
        val nightly = JournalWriter(BUILD, "s-nightly-4b02")
        run {
            val j = nightly
            j.user(at(18, 30, daysAgo = 1), "Surveille le build nocturne.", Origin.LocalUi, "t1")
            j.turnStart(at(18, 30, 1, daysAgo = 1), "t1")
            j.agent(at(18, 40, daysAgo = 1), "Le build nocturne est lancé. Je regarde le résultat à la fin.", "t1")
            j.turnEnd(at(18, 40, 2, daysAgo = 1), "t1")
        }
        session(BUILD, "s-nightly-4b02", OPENCODE, NO_STEER, "~/ci/nightly", SessionState.IDLE, at(18, 40, 2, daysAgo = 1), nightly)
        commands += OutgoingCommand(
            "c-build-1", BUILD, "s-nightly-4b02", "Vérifie pourquoi le build nocturne a échoué.", DeliveryMode.STANDARD,
            state = CommandState.QUEUED, createdAt = at(8, 2),
        )

        // --- Poste du bureau, qui a révoqué ce téléphone.
        val monthly = JournalWriter(OFFICE, "s-rapport-e1d0")
        run {
            val j = monthly
            j.user(at(9, 10, daysAgo = 2), "Prépare le rapport mensuel.", Origin.LocalUi, "t1")
            j.turnStart(at(9, 10, 1, daysAgo = 2), "t1")
            j.agent(at(9, 15, daysAgo = 2), "Le rapport mensuel est prêt dans `rapports/novembre.md`.", "t1")
            j.turnEnd(at(9, 15, 1, daysAgo = 2), "t1")
        }
        session(OFFICE, "s-rapport-e1d0", PI, FULL, "~/rapports", SessionState.IDLE, at(9, 15, 1, daysAgo = 2), monthly)

        val machines = listOf(
            Machine(STATION, "Station de travail", "atelier-01", listOf("/ip4/192.168.1.20/udp/4001/quic-v1"), at(10, 0, daysAgo = 9), ConnectionState.CONNECTED_DIRECT, lastSync = now),
            Machine(SERVER, "Serveur maison", "nas", listOf("/p2p-circuit"), at(11, 0, daysAgo = 30), ConnectionState.CONNECTED_RELAYED, lastSync = now),
            Machine(LAPTOP, "Portable", "laptop-wp", emptyList(), at(9, 0, daysAgo = 20), ConnectionState.RECONNECTING, lastSync = now.minus(Duration.ofMinutes(2))),
            Machine(BUILD, "Machine de build", "build-01", emptyList(), at(9, 0, daysAgo = 40), ConnectionState.UNREACHABLE, lastSync = at(18, 42, daysAgo = 1)),
            Machine(OFFICE, "Poste du bureau", "bureau", emptyList(), at(9, 0, daysAgo = 60), ConnectionState.ACCESS_DENIED, lastSync = at(9, 15, daysAgo = 2)),
        )
        val drafts = mapOf(SessionRef(STATION, "s-site-51be") to "")
        return DemoWorld(machines, sessions, journals, commands, transfers, drafts)
    }

    val HANDLER_SOURCE = """
        package orders

        import (
        	"net/http"
        	"strconv"
        )

        func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
        	limit := parseLimit(r)
        	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
        	orders, err := h.store.List(r.Context(), offset, limit)
        	if err != nil {
        		http.Error(w, err.Error(), http.StatusInternalServerError)
        		return
        	}
        	writeJSON(w, orders)
        }
    """.trimIndent()

    val TEST_OUTPUT = buildString {
        appendLine("--- FAIL: TestListOrders_Cursor (0.02s)")
        appendLine("    handler_test.go:88: page 2: obtenu 0 commandes, attendu 20")
        appendLine("    handler_test.go:91: curseur suivant vide avant la dernière page")
        appendLine("FAIL    atlas/internal/orders   4.211s")
        appendLine("ok      atlas/internal/cursor   0.412s")
        appendLine("=== RUN   TestListOrders_Empty")
        appendLine("--- PASS: TestListOrders_Empty (0.00s)")
        appendLine("=== RUN   TestListOrders_Limit")
        appendLine("--- PASS: TestListOrders_Limit (0.01s)")
        for (i in 10..212) {
            appendLine("=== RUN   TestOrderFixture_$i")
        }
    }.trimEnd()

    val HANDLER_DIFF = """
        --- a/internal/orders/handler.go
        +++ b/internal/orders/handler.go
        @@ -12,4 +12,8 @@
         func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
        -	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
        -	orders, err := h.store.List(r.Context(), offset, limit)
        +	cur, err := decodeCursor(r.URL.Query().Get("cursor"))
        +	if err != nil {
        +		http.Error(w, "curseur invalide", http.StatusBadRequest)
        +		return
        +	}
        +	orders, next, err := h.store.ListAfter(r.Context(), cur, limit)
         	if err != nil {

    """.trimIndent()

    val PARSE_TS = """
        export function parsePairingCode(input: string): PairingCode | null {
          const [digits, ...words] = input.trim().toLowerCase().split("-");
          if (!/^\d{3}$/.test(digits) || words.length !== 3) return null;
          return { digits, words };
        }

    """.trimIndent()

    val MAKEFILE = """
        VERSION ?= 1.7.4
        build:
        	go build -o build/atlas ./cmd/atlas
        release: build
        	tar czf build/atlas-${'$'}(VERSION).tar.gz -C build atlas
    """.trimIndent()

    val REPORT = """
        # Pagination par curseur

        ## Changements

        - `List` lit un curseur opaque au lieu d'un `offset`.
        - `encodeCursor` et `decodeCursor` encodent l'identifiant et la date de création.
        - Le stockage expose `ListAfter`.

        ## Tests

        Tous les tests de `internal/orders` passent.
    """.trimIndent()
}
