package org.teskatl.app.screenshots

import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertHeightIsAtLeast
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import com.github.takahirom.roborazzi.captureRoboImage
import java.time.Duration
import kotlinx.coroutines.flow.first
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.teskatl.app.data.AnswerDraft
import org.teskatl.app.data.Demo
import org.teskatl.app.data.QuestionDraft
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.Capability
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.DeviceIdentity
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.LocalPrompt
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.Origin
import org.teskatl.app.model.PairingStep
import org.teskatl.app.model.PromptKind
import org.teskatl.app.model.Question
import org.teskatl.app.model.QuestionAnswer
import org.teskatl.app.model.QuestionOption
import org.teskatl.app.model.QuestionOutcome
import org.teskatl.app.model.QuestionResolution
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.Settings
import org.teskatl.app.model.StorageUsage
import org.teskatl.app.model.Task
import org.teskatl.app.model.TaskStatus
import org.teskatl.app.model.ThemeChoice
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.TransferState
import org.teskatl.app.screenshots.Shots.ATLAS
import org.teskatl.app.screenshots.Shots.BACKUPS
import org.teskatl.app.screenshots.Shots.CONSOLE
import org.teskatl.app.screenshots.Shots.MIGRATION
import org.teskatl.app.screenshots.Shots.OUTILS
import org.teskatl.app.screenshots.Shots.SITE
import org.teskatl.app.screenshots.Shots.app
import org.teskatl.app.screenshots.Shots.capture
import org.teskatl.app.screenshots.Shots.conversation
import org.teskatl.app.screenshots.Shots.now
import org.teskatl.app.ui.Screen
import org.teskatl.app.ui.approval.ApprovalDetailScreen
import org.teskatl.app.ui.conversation.ConversationActions
import org.teskatl.app.ui.conversation.ConversationScreen
import org.teskatl.app.ui.conversation.Link
import org.teskatl.app.ui.conversation.UiMessage
import org.teskatl.app.ui.machines.NoMachineScreen
import org.teskatl.app.ui.pairing.CameraPlaceholder
import org.teskatl.app.ui.pairing.PairingScreen
import org.teskatl.app.ui.pairing.PairingStage
import org.teskatl.app.ui.questions.QuestionsActions
import org.teskatl.app.ui.questions.QuestionsScreen
import org.teskatl.app.ui.questions.QuestionsUiState
import org.teskatl.app.ui.questions.Sending
import org.teskatl.app.ui.settings.MachineSettingsScreen
import org.teskatl.app.ui.settings.MachineSettingsUiState
import org.teskatl.app.ui.settings.SettingsScreen
import org.teskatl.app.ui.settings.SettingsUiState

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = Shots.QUALIFIERS)
class ScreenshotTest {
    @get:Rule
    val rule = createComposeRule()

    @Before
    fun setUp() = Shots.setUp()

    // --- Machines ---------------------------------------------------------

    @Test
    fun machines() = app(rule, "machines", Screen.Machines)

    @Test
    fun machinesLight() = app(rule, "machines_light", Screen.Machines, theme = ThemeChoice.LIGHT)

    @Test
    @Config(qualifiers = "en-w390dp-h844dp-xxhdpi")
    fun conversationEnglish() = app(rule, "conversation_approval_en", Screen.Machines, Screen.Conversation(ATLAS))

    @Test
    fun machinesEmpty() = capture(rule, "machines_empty") { NoMachineScreen({}, {}) }

    @Test
    fun accessDenied() = app(rule, "access_denied", Screen.Machines, Screen.AccessDenied(Demo.OFFICE))

    // --- Appairage ----------------------------------------------------------

    private fun pairing(name: String, stage: PairingStage) = capture(rule, name) {
        PairingScreen(stage, { m -> CameraPlaceholder(m) }, {}, {}, {}, {}, {}, {}, {})
    }

    @Test
    fun pairingScan() = pairing("pairing_1_scan", PairingStage.Scan)

    @Test
    fun pairingCode() = pairing("pairing_2_code", PairingStage.Code("482-cactus-violon-sable"))

    @Test
    fun pairingCodeInvalid() = pairing("pairing_2_code_invalid", PairingStage.Code("482 cactus", invalid = true))

    @Test
    fun pairingProgress() = pairing(
        "pairing_3_progress",
        PairingStage.Progress(setOf(PairingStep.CODE_READ, PairingStep.MACHINE_FOUND), PairingStep.SECURE_EXCHANGE),
    )

    @Test
    fun pairingName() = pairing("pairing_4_name", PairingStage.Name("mx", "atelier-02", "Atelier"))

    @Test
    fun pairingFailed() = pairing("pairing_5_failed", PairingStage.Failed("482-cactus-violon-sabre", 2))

    @Test
    fun pairingError() = pairing("pairing_5_error", PairingStage.Error(Failure.Known(FailureCode.MACHINE_NOT_FOUND)))

    @Test
    fun pairingExpired() = pairing("pairing_6_expired", PairingStage.Expired)

    @Test
    fun pairingExhausted() = pairing("pairing_6_exhausted", PairingStage.Exhausted("482-cactus-violon-sabre"))

    // --- Sessions -------------------------------------------------------------

    @Test
    fun sessions() = app(rule, "sessions", Screen.Machines, Screen.Sessions(Demo.STATION))

    @Test
    fun sessionsUnreachable() = app(rule, "sessions_unreachable", Screen.Machines, Screen.Sessions(Demo.BUILD))

    // --- Conversation ---------------------------------------------------------

    private fun conv(name: String, state: org.teskatl.app.ui.conversation.ConversationUiState) = capture(rule, name) {
        ConversationScreen(state, 10_000_000, ConversationActions())
    }

    // Longue série d'outils reprise de l'historique, puis réponse en
    // Markdown : la réponse se lit d'un coup d'œil.
    private fun toolsThenAnswer(upTo: Int = Int.MAX_VALUE): org.teskatl.app.ui.conversation.ConversationUiState {
        val b = org.teskatl.app.conversation.TimelineBuilder()
        LongTools.events(now.minusSeconds(3600)).take(upTo).forEach(b::apply)
        return conversation(ATLAS, session = { it.copy(state = SessionState.IDLE, workingDirectory = LongTools.CWD) })
            .copy(timeline = b.build(emptyList(), emptyList()))
    }

    @Test
    fun conversationTools() = conv("conversation_tools", toolsThenAnswer())

    // Tableaux d'une réponse : le premier dépasse l'écran et défile, le
    // second y tient ; le dernier est en cours de réception.
    private fun tables(): org.teskatl.app.ui.conversation.ConversationUiState {
        val b = org.teskatl.app.conversation.TimelineBuilder()
        val text = """
            Les PR ouvertes ont été revues :

            | PR | Verdict | Révision | Rapport |
            |---|---|---|---|
            | #402 — 403 sur gel de cycle de vie (modèles personnels) | **Approved** | `60991b2` | `/tmp/conclave-review.37Mcif/review.md` |
            | #386 — pseudonymizer, personnes `PER` en mode indécis | **Changes requested** | `8ceaf5b` | `/tmp/conclave-review.EmxIsj/review.md` |

            Tests par paquet :

            | Paquet | État | `go test` |
            |:--|:-:|--:|
            | proto | ok | 41 |
            | remote | ok | 128 |
        """.trimIndent()
        b.apply(SessionEvent.TurnStarted(1, now, "t"))
        b.apply(SessionEvent.MessageStarted(2, now, "m", "t", MessageRole.AGENT, Origin.Agent))
        b.apply(SessionEvent.MessageEnded(3, now, "m", MessageStatus.COMPLETE, text))
        b.apply(SessionEvent.MessageStarted(4, now, "n", "t", MessageRole.AGENT, Origin.Agent))
        b.apply(SessionEvent.MessageDelta(5, now, "n", "| Fichier | Rôle |\n|---|---|\n| `a.go` | lect"))
        return conversation(ATLAS, session = { it.copy(state = SessionState.RUNNING) }).copy(timeline = b.build(emptyList(), emptyList()))
    }

    @Test
    fun conversationOutdated() = conv("conversation_outdated", conversation(ATLAS, session = { it.copy(state = SessionState.IDLE, agent = it.agent.copy(name = "claude-code"), outdated = true) }))

    @Test
    fun conversationTable() = conv("conversation_table", tables())

    @Test
    fun conversationToolsExpanded() {
        capture(rule, "conversation_tools_expanded") { ConversationScreen(toolsThenAnswer(), 10_000_000, ConversationActions()) }
        val group = rule.onNodeWithText("5 tool calls", substring = true)
        val before = group.fetchSemanticsNode().boundsInRoot.top
        group.performClick()
        rule.waitForIdle()
        // Le groupe reste sous le doigt.
        assertEquals(before, group.fetchSemanticsNode().boundsInRoot.top, 1f)
        rule.onRoot().captureRoboImage("src/test/screenshots/conversation_tools_expanded.png")
    }

    // Commande longue à approuver : montrée en entier, défilement compris.
    @Test
    fun conversationApprovalLong() {
        val s = toolsThenAnswer(LongTools.BEFORE_ANSWER)
        val command = "cd /home/dev/workspace/xolo-wt-287 && sed -n 1,140p internal/http/handler/webui/org/model_import.go; " +
            (1..14).joinToString("; ") { "grep -n 'case $it' internal/http/handler/webui/org/model_import_$it.go" }
        val request = ApprovalRequest("a", "m", "s", "last", "bash", command, workingDirectory = LongTools.CWD, requestedAt = now)
        val b = org.teskatl.app.conversation.TimelineBuilder()
        LongTools.events(now.minusSeconds(3600)).take(LongTools.BEFORE_ANSWER).forEach(b::apply)
        val n = LongTools.BEFORE_ANSWER.toLong()
        b.apply(org.teskatl.app.model.SessionEvent.ToolCallStarted(n + 1, now, org.teskatl.app.model.ToolCall("last", "t", "bash", command, status = org.teskatl.app.model.ToolStatus.IN_PROGRESS, startedAt = now)))
        b.apply(org.teskatl.app.model.SessionEvent.ApprovalRequested(n + 2, now, request))
        conv("conversation_approval_long", s.copy(session = s.session!!.copy(state = SessionState.AWAITING_APPROVAL), timeline = b.build(emptyList(), emptyList())))
    }

    @Test
    fun conversationApproval() = app(rule, "conversation_approval", Screen.Machines, Screen.Sessions(Demo.STATION), Screen.Conversation(ATLAS))

    @Test
    fun conversationSteer() = conv(
        "conversation_steer",
        conversation(ATLAS, session = { it.copy(state = SessionState.RUNNING) }, text = "Garde le paramètre limit, ne change que offset.", upTo = 30),
    )

    @Test
    fun conversationShell() = conv("conversation_shell", conversation(ATLAS, session = { it.copy(state = SessionState.RUNNING) }, text = "!git status --short", upTo = 30))

    @Test
    fun conversationNoSteer() = conv("conversation_no_steer", conversation(CONSOLE, text = "Ajoute aussi un test pour un code avec des majuscules."))

    @Test
    fun conversationMessageStates() = conv("conversation_message_states", conversation(BACKUPS))

    @Test
    fun conversationAttachments() = conv(
        "conversation_attachments",
        conversation(
            SITE, text = "L'en-tête recouvre le titre sur petit écran, voir la capture.",
            attachments = listOf(
                upload("u1", "capture-accueil.png", 482_000, "image/png", TransferState.VERIFIED, 1f),
                upload("u2", "maquette-v2.pdf", 3_400_000, "application/pdf", TransferState.IN_PROGRESS, 0.62f),
                upload("u3", "journal-build.zip", 48_000_000, "application/zip", TransferState.FAILED, 0f, Failure.Known(FailureCode.FILE_TOO_LARGE)),
            ),
        ),
    )

    @Test
    fun conversationOffline() = conv(
        "conversation_offline",
        conversation(
            ATLAS, session = { it.copy(state = SessionState.IDLE) }, network = NetworkState.OFFLINE,
            machine = { it.copy(lastSync = now.minus(Duration.ofMinutes(6))) }, text = "Puis prépare le message de commit.", queued = 1, upTo = 40,
        ),
    )

    @Test
    fun conversationReconnecting() = conv(
        "conversation_reconnecting",
        conversation(ATLAS, session = { it.copy(state = SessionState.RUNNING) }, machine = { it.copy(connection = ConnectionState.RECONNECTING) }, upTo = 30),
    )

    @Test
    fun conversationUnavailable() = conv("conversation_unavailable", conversation(OUTILS))

    @Test
    fun conversationEnded() = conv("conversation_ended", conversation(MIGRATION))

    @Test
    fun conversationHistory() = conv("conversation_history", conversation(CONSOLE, session = { it.copy(state = SessionState.IDLE) }))

    @Test
    @Config(qualifiers = "fr-w390dp-h4200dp-xxhdpi")
    fun conversationAtlasFull() = conv("conversation_full", conversation(ATLAS))

    @Test
    fun conversationNoCapabilities() = conv(
        "conversation_minimal_capabilities",
        conversation(CONSOLE, session = { it.copy(capabilities = setOf(Capability.STREAMING)) }, text = "Une instruction"),
    )

    // --- Détails --------------------------------------------------------------

    @Test
    fun toolDetail() = app(rule, "tool_detail", Screen.Machines, Screen.Conversation(ATLAS), Screen.ToolDetail(ATLAS, "call_7Qm2"))

    // Appel en échec, comme sur un vrai téléphone : la raison d'abord, en
    // entier.
    private val refusedPath = org.teskatl.app.model.ToolCall(
        "call_00_y0mwjzvxbwlj9uyn9dakxlxm", "t", "send_to_phone",
        arguments = listOf("path" to "/tmp/conclave-review-r367-r2/responses/findings-responses.txt", "note" to "Réponses aux findings"),
        status = org.teskatl.app.model.ToolStatus.FAILED,
        output = "/tmp/conclave-review-r367-r2/responses/findings-responses.txt est hors du répertoire de travail (path_refused) : copiez-le dans la session, ou demandez l'accord de l'utilisateur.",
        startedAt = now, endedAt = now,
    )

    private fun detail(name: String, call: org.teskatl.app.model.ToolCall, wrap: Boolean = true) = capture(rule, name) {
        org.teskatl.app.ui.conversation.ToolDetailScreen(call, null, "Station de travail", "xolo", org.teskatl.app.ui.LineWrap(wrap)) {}
    }

    @Test
    fun toolDetailFailed() {
        detail("tool_detail_failed", refusedPath)
        rule.onNodeWithText("Sortie").assertDoesNotExist()
        rule.onNodeWithText("Lignes 1", substring = true).assertDoesNotExist()
    }

    private val longOutput = refusedPath.copy(
        name = "bash", arguments = listOf("command" to "cd /home/dev/workspace/xolo && go test -race ./internal/catalog/... ./internal/http/...", "timeout" to "120"),
        output = (1..60).joinToString("\n") { "ok   github.com/exemple/xolo/internal/paquet$it   0.0${it}s   coverage: 8$it.0% of statements" } + "\nexit status 1",
    )

    private val edit = refusedPath.copy(
        name = "edit", status = org.teskatl.app.model.ToolStatus.SUCCEEDED, output = "Successfully replaced 2 block(s) in page.templ.",
        arguments = listOf(
            "path" to "/home/dev/workspace/xolo/plugins/script-processor/page.templ",
            "edits" to """[{"oldText":"\t\t\t\t@Field(FieldProps{\n\t\t\t\t\tName: \"timeout\",\n\t\t\t\t\tValue: pd.Config.TimeoutMs,\n\t\t\t\t})","newText":"\t\t\t\t@Field(FieldProps{\n\t\t\t\t\tName: \"timeout\",\n\t\t\t\t\tValue: zeroAsEmpty(pd.Config.TimeoutMs),\n\t\t\t\t\tPlaceholder: \"500\",\n\t\t\t\t})"},{"oldText":"import \"strconv\"\n","newText":""}]""",
        ),
    )

    @Test
    fun toolDetailEdit() {
        detail("tool_detail_edit", edit)
        rule.onNodeWithText("oldText", substring = true).assertDoesNotExist()
        rule.onNodeWithText("Bloc 1/2").assertExists()
    }

    // Au-delà de cent lignes, un bouton montre la suite.
    @Test
    fun longEditIsPaged() {
        val new = (1..230).joinToString("\n") { "ligne $it" }
        capture(rule, "tool_detail_edit_long") {
            org.teskatl.app.ui.conversation.ToolDetailScreen(edit.copy(arguments = listOf("path" to "a.txt", "oldText" to "", "newText" to new)), null, "Station de travail", "xolo", org.teskatl.app.ui.LineWrap()) {}
        }
        rule.onNodeWithText("ligne 100").assertExists()
        rule.onNodeWithText("ligne 101").assertDoesNotExist()
        rule.onNodeWithText("Afficher la suite (130 lignes)").performScrollTo().performClick()
        rule.onNodeWithText("ligne 200").assertExists()
        rule.onNodeWithText("Afficher la suite (30 lignes)").performScrollTo().performClick()
        rule.onNodeWithText("ligne 230").assertExists()
        rule.onNodeWithText("Afficher la suite", substring = true).assertDoesNotExist()
    }

    // Raison sur une seule longue ligne : entière, et pas répétée.
    @Test
    fun longReasonIsWhole() {
        val reason = "[pi-automode] Action blocked; the tool did not run. Fast classifier failed; auto mode fails closed: Fast classifier response did not stop cleanly (length). Do not claim success, rely on effects from this call, or attempt an equivalent workaround. Report the block to the user before continuing with dependent work. Independent work can continue."
        detail("tool_detail_long_reason", refusedPath.copy(name = "bash", output = reason))
        rule.onNodeWithText(reason).assertExists()
        rule.onNodeWithText("Sortie").assertDoesNotExist()
    }

    @Test
    fun toolDetailEditWholeLines() = detail("tool_detail_edit_whole_lines", edit, wrap = false)

    @Test
    fun toolDetailWrapped() = detail("tool_detail_wrapped", longOutput)

    @Test
    fun toolDetailWholeLines() = detail("tool_detail_whole_lines", longOutput, wrap = false)

    // Le bouton change le réglage, retrouvé par l'écran suivant.
    @Test
    fun wrapChoiceIsKeptFromOneScreenToTheNext() {
        val r = Shots.repo()
        val nav = org.teskatl.app.ui.Navigator(Screen.ToolDetail(ATLAS, "call_7Qm2"))
        capture(rule, "tool_detail") { org.teskatl.app.ui.TeskatlApp(r, nav, fixedNow = now) }
        val wrap = { kotlinx.coroutines.runBlocking { r.settings.first().wrapLines } }
        assertEquals(true, wrap())
        rule.onAllNodesWithContentDescription("Faire défiler les lignes longues").onFirst().performClick()
        rule.waitUntil(5_000) { !wrap() }
        rule.runOnIdle { nav.push(Screen.ToolDetail(ATLAS, "call_7Qm2")) }
        rule.waitUntil(5_000) { rule.onAllNodesWithContentDescription("Couper les lignes longues").fetchSemanticsNodes().isNotEmpty() }
    }

    // --- Questions, tâches, dialogue du terminal ------------------------------

    private val asked = Questionnaire(
        "q1",
        listOf(
            Question(
                "Quelle base de données faut-il retenir pour l'historique local ? Le choix engage le format des sauvegardes.", "Base",
                options = listOf(
                    QuestionOption("SQLite", "Un seul fichier, des requêtes SQL, une dépendance native à compiler pour chaque plateforme.", preview = true),
                    QuestionOption("bbolt", "Un seul fichier, clé et valeur, écrit en Go sans dépendance native."),
                ),
                freeText = true,
            ),
            Question(
                "Que faut-il livrer avec cette version ?", "Livraison", multiple = true,
                options = listOf(QuestionOption("Tests"), QuestionOption("Documentation", "Guide et schéma."), QuestionOption("Outil de migration des anciens journaux")),
                freeText = true,
            ),
        ),
    )
    private val tasks = listOf(
        Task("1", "Lire le code du stockage", TaskStatus.COMPLETED), Task("2", "Choisir la base", TaskStatus.IN_PROGRESS, "compare SQLite et bbolt"),
        Task("3", "Écrire la migration", TaskStatus.PENDING, dependsOn = listOf("2")), Task("4", "Mettre à jour la documentation", TaskStatus.PENDING),
    )
    private fun asking(change: (Session) -> Session = { it }) = toolsThenAnswer(LongTools.BEFORE_ANSWER).let { s ->
        s.copy(session = change(s.session!!.copy(state = SessionState.RUNNING, capabilities = s.session!!.capabilities + Capability.QUESTIONS)))
    }

    private fun answering(
        draft: QuestionDraft = QuestionDraft(), sending: Sending = Sending.Idle, link: Link = Link.OK, closed: Boolean = false, q: Questionnaire = asked,
    ) = QuestionsUiState(true, q, asking().session, asking().machine, link, closed, draft = draft, sending = sending)

    private val partial = QuestionDraft(mapOf(0 to AnswerDraft(setOf(1), note = "Vu avec l'équipe.")))
    private val full = partial.with(1) { AnswerDraft(setOf(0, 2), true, "Un guide de reprise") }

    private fun questions(name: String, state: QuestionsUiState) = capture(rule, name) { QuestionsScreen(state, QuestionsActions()) }

    @Test
    fun conversationQuestion() = conv("conversation_question", asking { it.copy(questions = listOf(asked), tasks = tasks) })

    @Test
    fun conversationTasks() {
        conv("conversation_tasks", asking { it.copy(tasks = tasks) })
        rule.onNodeWithText("Tâches 1/4", substring = true).performClick()
        rule.waitForIdle()
        rule.onRoot().captureRoboImage("src/test/screenshots/conversation_tasks.png")
    }

    @Test
    fun conversationLocalPrompt() =
        conv("conversation_local_prompt", asking { it.copy(localPrompt = LocalPrompt(PromptKind.CONFIRM, "Écraser le fichier de configuration ?")) })

    // Question répondue et message d'extension dans le fil.
    @Test
    fun conversationAnswered() {
        val b = org.teskatl.app.conversation.TimelineBuilder()
        LongTools.events(now.minusSeconds(3600)).take(LongTools.BEFORE_ANSWER).forEach(b::apply)
        var n = LongTools.BEFORE_ANSWER.toLong()
        val done = QuestionResolution(
            QuestionOutcome.ANSWERED, listOf(QuestionAnswer(0, listOf(1), note = "Vu avec l'équipe."), QuestionAnswer(1, listOf(0, 2), "Un guide de reprise")),
            decider = Decider.Device("Pixel", thisDevice = true),
        )
        b.apply(SessionEvent.QuestionClosed(++n, now, asked.copy(resolution = done)))
        b.apply(SessionEvent.MessageStarted(++n, now, "x", "t", MessageRole.AGENT, Origin.Extension("revue-auto")))
        b.apply(SessionEvent.MessageEnded(++n, now, "x", MessageStatus.COMPLETE, "Revue lancée sur **3 fichiers**, résultat dans quelques minutes."))
        b.apply(SessionEvent.MessageStarted(++n, now, "y", "t", MessageRole.AGENT, Origin.Agent))
        b.apply(SessionEvent.MessageEnded(++n, now, "y", MessageStatus.COMPLETE, "Je pars sur bbolt."))
        conv("conversation_answered", asking().copy(timeline = b.build(emptyList(), emptyList())))
        rule.onNodeWithText("Répondu depuis ce téléphone", substring = true).assertExists()
    }

    @Test
    fun questionsEmpty() {
        questions("questions_empty", answering())
        rule.onNodeWithText("Il manque 2 réponses : Base, Livraison").assertExists()
    }

    @Test
    fun questionsPartial() = questions("questions_partial", answering(partial))

    @Test
    fun questionsReady() = questions("questions_ready", answering(full))

    @Test
    fun questionsOffline() = questions("questions_offline", answering(partial, link = Link.OFFLINE))

    @Test
    fun questionsClosed() = questions(
        "questions_closed",
        answering(
            partial, closed = true,
            q = asked.copy(resolution = QuestionResolution(QuestionOutcome.ANSWERED, listOf(QuestionAnswer(0, listOf(0)), QuestionAnswer(1, listOf(1))), decider = Decider.LocalUi)),
        ),
    )

    // Plus annoncées, sans clôture constatée : suspendues.
    @Test
    fun questionsAbsent() = questions("questions_absent", answering(partial).copy(absent = true))

    @Test
    fun questionsUnsure() = questions("questions_unsure", answering(full, Sending.Unsure(asking = false)))

    // Longue question à choix multiple, petit écran, grande police.
    @Test
    @Config(qualifiers = "fr-w320dp-h568dp-xhdpi", fontScale = 1.6f)
    fun questionsSmallLargeFont() {
        questions("questions_small_large_font", answering(QuestionDraft(mapOf(0 to AnswerDraft(setOf(1)))), q = asked.copy(questions = asked.questions.reversed())))
        rule.onNodeWithText("Envoyer la réponse").assertIsDisplayed()
        rule.onNodeWithText("Ne pas répondre").performScrollTo().assertIsDisplayed()
    }

    @Test
    fun sessionsWaiting() = capture(rule, "sessions_waiting") {
        val list = Shots.world.sessions.filter { it.machineId == Demo.STATION }.mapIndexed { i, s ->
            when (i) {
                1 -> s.copy(state = SessionState.RUNNING, questions = listOf(asked))
                2 -> s.copy(state = SessionState.RUNNING, localPrompt = LocalPrompt(PromptKind.CONFIRM, "Écraser le fichier de configuration ?"))
                else -> s
            }
        }
        val (active, ended) = org.teskatl.app.ui.sessions.sortSessions(list)
        org.teskatl.app.ui.sessions.SessionsScreen(
            org.teskatl.app.ui.sessions.SessionsUiState(asking().machine, active, ended, loaded = true), {}, {}, {}, {},
        )
    }

    // Sessions terminées : repliées, puis dépliées ; l'état tient à un aller
    // et retour, et vaut pour une seule machine.
    @Test
    fun endedSessionsAreFolded() {
        val r = Shots.repo()
        val nav = org.teskatl.app.ui.Navigator(Screen.Machines).apply { push(Screen.Sessions(Demo.STATION)) }
        capture(rule, "sessions_ended_shown") { org.teskatl.app.ui.TeskatlApp(r, nav, fixedNow = now) }
        val line = rule.onNodeWithText("Terminées · 2")
        line.assert(androidx.compose.ui.test.hasStateDescription("Replié")).assertHeightIsAtLeast(48.dp)
        rule.onNodeWithText("migration-sql").assertDoesNotExist()
        line.performClick()
        rule.waitForIdle()
        rule.onNodeWithText("migration-sql").assertExists()
        rule.onRoot().captureRoboImage("src/test/screenshots/sessions_ended_shown.png")
        rule.runOnIdle { nav.pop(); nav.push(Screen.Sessions(Demo.STATION)) }
        rule.waitForIdle()
        rule.onNodeWithText("Terminées · 2").assert(androidx.compose.ui.test.hasStateDescription("Déplié"))
        assertEquals(setOf(Demo.STATION), nav.endedShown)
    }

    // Rien d'actif : l'écran le dit. Une session terminée qui a des envois en
    // attente se voit sans déplier.
    @Test
    fun onlyEndedSessions() {
        val path = "/tmp/conclave/20261222T150823Z-local-session-readability/pi-reviewer-4"
        val ended = Shots.world.sessions.filter { it.machineId == Demo.STATION && !it.isActive }.map { it.copy(workingDirectory = path) }
        capture(rule, "sessions_only_ended") {
            org.teskatl.app.ui.sessions.SessionsScreen(
                org.teskatl.app.ui.sessions.SessionsUiState(asking().machine, emptyList(), ended, loaded = true, outgoing = mapOf(ended[0].id to 2)), {}, {}, {}, {},
            )
        }
        rule.onNodeWithText("Aucune session active sur cette machine.").assertExists()
        rule.onNodeWithText("2 envois en attente").assertExists()
        rule.onNodeWithText("Terminées · 1").assertExists()
    }

    @Test
    fun historyFailed() {
        conv("conversation_history_failed", toolsThenAnswer(8).copy(older = org.teskatl.app.ui.conversation.Older.FAILED))
        rule.onNodeWithText("Réessayer").assertExists()
        rule.onNodeWithText("Début de la session").assertDoesNotExist()
    }

    // --- Modèle ------------------------------------------------------------

    private val models = Demo.MODELS
    private fun withModel(change: (Session) -> Session = { it }) = change(
        asking().session!!.copy(
            state = SessionState.IDLE, model = "acme/large-3", reasoning = org.teskatl.app.model.Reasoning("medium", Demo.LEVELS),
            capabilities = asking().session!!.capabilities + setOf(Capability.MODELS, Capability.REASONING, Capability.IMAGES),
        ),
    )
    private fun modelsState(
        list: org.teskatl.app.ui.models.ModelList = org.teskatl.app.ui.models.ModelList(models = models.take(100), total = models.size, loading = false),
        session: Session = withModel(), change: org.teskatl.app.ui.models.Change = org.teskatl.app.ui.models.Change.Idle, link: Link = Link.OK, text: String = "",
    ) = org.teskatl.app.ui.models.ModelsUiState(session, asking().machine, link, text, list, listOf(models[70], models[131]), change)

    private fun modelsShot(name: String, state: org.teskatl.app.ui.models.ModelsUiState) =
        capture(rule, name) { org.teskatl.app.ui.models.ModelsScreen(state, org.teskatl.app.ui.models.ModelsActions()) }

    @Test
    fun modelsList() = modelsShot("models", modelsState())

    @Test
    fun modelsDuringTurn() = modelsShot("models_turn", modelsState(session = withModel { it.copy(state = SessionState.RUNNING) }))

    // L'agent retient le choix pour ses prochaines sessions ; ses modèles sont
    // des alias, sans fournisseur.
    @Test
    fun modelsDefault() {
        val names = listOf("claude-opus-5-6", "default", "sonnet", "opus", "haiku", "sonnet[1m]")
        val list = names.map { org.teskatl.app.model.ModelInfo(it, it, "", images = true, reasoning = true) }
        val session = withModel { it.copy(model = names[0], capabilities = it.capabilities + Capability.MODEL_DEFAULT) }
        modelsShot("models_default", modelsState(org.teskatl.app.ui.models.ModelList(models = list, total = list.size, loading = false), session).copy(recent = emptyList()))
        rule.onNodeWithText("prochaines sessions", substring = true).assertExists()
    }

    @Test
    fun modelsSearch() {
        val found = models.filter { "5" in it.name }
        modelsShot("models_search", modelsState(org.teskatl.app.ui.models.ModelList("5", found, found.size, loading = false), text = "5"))
    }

    // Comme sur un vrai téléphone : fournisseur, contexte et capacités sur une
    // ligne, la valeur exacte pour l'accessibilité.
    @Test
    fun modelsRealNames() {
        val real = listOf("opencode-deepseek-v4.1-flash" to 1_048_576L, "codestral" to 128_000L, "deepseek-v4-pro" to 1_000_000_000L, "gemma-4-31b-it" to 262_144L)
            .map { (n, c) -> org.teskatl.app.model.ModelInfo("cadoles-xolo/$n", n, "cadoles-xolo", images = true, reasoning = true, context = c) }
        modelsShot("models_real_names", modelsState(org.teskatl.app.ui.models.ModelList("cadoles", real, real.size, loading = false), text = "cadoles"))
        val text = rule.onNode(androidx.compose.ui.test.hasContentDescription("cadoles-xolo · 1\u202f048\u202f576 tokens · images · reasoning"), useUnmergedTree = true)
        text.assertExists()
        assertEquals("une seule ligne", 1, Math.round(text.fetchSemanticsNode().size.height / rule.density.density / 16f))
        rule.onNodeWithText("cadoles-xolo · 1M tokens · images · reasoning", useUnmergedTree = true).assertExists()
    }

    @Test
    fun modelsRefused() = modelsShot("models_refused", modelsState(change = org.teskatl.app.ui.models.Change.Refused(Failure.Known(FailureCode.MODEL_UNAVAILABLE))))

    @Test
    fun modelsTimeout() = modelsShot("models_timeout", modelsState(org.teskatl.app.ui.models.ModelList(loading = false, failure = Failure.Known(FailureCode.RESULT_UNKNOWN))))

    @Test
    fun modelsOffline() = modelsShot("models_offline", modelsState(link = Link.OFFLINE))

    // Modèle sous le fil, changement dans le fil, image que le modèle ne lit
    // pas ; petit écran et grande police : la ligne passe sur deux.
    private fun modelConversation(link: NetworkState = NetworkState.ONLINE): org.teskatl.app.ui.conversation.ConversationUiState {
        val b = org.teskatl.app.conversation.TimelineBuilder()
        LongTools.events(now.minusSeconds(3600)).forEach(b::apply)
        b.apply(SessionEvent.ModelChanged(999, now, "acme/small-3", null, Origin.Device("Pixel", thisDevice = true)))
        val image = Transfer("i", TransferDirection.TO_AGENT, "m", "s", "capture.png", 482_000, "image/png", state = TransferState.VERIFIED, progress = 1f, createdAt = now)
        return asking().copy(
            session = withModel { it.copy(model = "acme/small-3", reasoning = null, capabilities = it.capabilities - Capability.IMAGES) },
            timeline = b.build(emptyList(), emptyList()), attachments = listOf(image), network = link,
        )
    }

    // Le motif de l'agent se lit sous l'instruction refusée.
    @Test
    fun conversationRefused() {
        fun refused(id: String, text: String, failure: Failure) = org.teskatl.app.model.OutgoingCommand(
            id = id, machineId = "m", sessionId = "s", text = text, mode = org.teskatl.app.model.DeliveryMode.STANDARD,
            state = org.teskatl.app.model.CommandState.FAILED, createdAt = now, failure = failure,
        )
        val commands = listOf(
            refused("a", "/bilan", Failure.Known(FailureCode.AGENT_REJECTED, "commande inconnue")),
            refused("b", "On en est où ?", Failure.Known(FailureCode.TERMINAL_INPUT, "interrompu")),
        )
        conv("conversation_refused", asking().copy(session = withModel(), timeline = org.teskatl.app.conversation.TimelineBuilder().build(commands, emptyList())))
        rule.onNodeWithText("L'agent a refusé l'instruction : commande inconnue", substring = true, useUnmergedTree = true).assertExists()
        rule.onNodeWithText("avant une saisie dans ce terminal", substring = true, useUnmergedTree = true).assertExists()
        assertEquals(2, rule.onAllNodesWithContentDescription("Supprimer").fetchSemanticsNodes().size)
    }

    @Test
    fun conversationModel() = conv("conversation_model", modelConversation())

    @Test
    fun conversationModelOffline() = conv("conversation_model_offline", modelConversation(NetworkState.OFFLINE))

    @Test
    @Config(qualifiers = "fr-w320dp-h568dp-xhdpi", fontScale = 1.6f)
    fun conversationModelSmallLargeFont() = conv("conversation_model_small_large_font", asking().copy(session = withModel()))

    @Test
    @Config(qualifiers = "fr-w320dp-h568dp-xhdpi", fontScale = 1.6f)
    fun modelsSmallLargeFont() = modelsShot("models_small_large_font", modelsState())

    @Test
    fun settingsAbout() {
        app(rule, "settings_about", Screen.Machines, Screen.Settings)
        rule.onNodeWithText("https://github.com/Bornholm/teskatl").performScrollTo()
        rule.waitForIdle()
        rule.onRoot().captureRoboImage("src/test/screenshots/settings_about.png")
        rule.onNodeWithText("AGPL-3.0-or-later").assertExists()
    }

    @Test
    fun approvalDetail() = app(rule, "approval_detail", Screen.Machines, Screen.Conversation(ATLAS), Screen.Approval(ATLAS, "a-release"))

    // Décision tardive : la demande était déjà terminale (F11-13).
    private val lateRequest = ApprovalRequest(
        "a-release", Demo.STATION, ATLAS.sessionId, "call_7Qm2", "bash", "rm -rf ./build && make release",
        arguments = listOf("command" to "rm -rf ./build && make release"), requestedAt = now,
        state = ApprovalState.ACCEPTED, decider = Decider.Device("Pixel de Léa", thisDevice = false), decidedAt = now,
    )

    private fun lateDetail(name: String) = capture(rule, name) {
        ApprovalDetailScreen(
            lateRequest, Shots.world.sessions.first { it.ref == ATLAS }, "Station de travail", busy = false,
            error = ApprovalReplyResult.Rejected(ApprovalState.ACCEPTED, lateRequest.decider), onBack = {}, onDecide = {},
        )
    }

    @Test
    fun approvalLateDecision() {
        lateDetail("approval_late_decision")
        rule.onNodeWithText("Décision non appliquée : la demande était déjà acceptée depuis « Pixel de Léa »").assertExists()
    }

    @Test
    @Config(qualifiers = "en-w390dp-h844dp-xxhdpi")
    fun approvalLateDecisionEnglish() {
        lateDetail("approval_late_decision_en")
        rule.onNodeWithText("Decision not applied: the request was already accepted from “Pixel de Léa”").assertExists()
    }

    private fun lateSnack(name: String) =
        conv(name, conversation(SITE).copy(message = UiMessage.LateDecision(ApprovalState.EXPIRED, Decider.Expiry)))

    @Test
    fun conversationLateDecision() {
        lateSnack("conversation_late_decision")
        rule.onNodeWithText("Décision non appliquée : la demande avait expiré.").assertExists()
    }

    @Test
    @Config(qualifiers = "en-w390dp-h844dp-xxhdpi")
    fun conversationLateDecisionEnglish() {
        lateSnack("conversation_late_decision_en")
        rule.onNodeWithText("Decision not applied: the request had expired.").assertExists()
    }

    @Test
    fun files() = app(rule, "files", Screen.Machines, Screen.Conversation(ATLAS), Screen.Files(ATLAS))

    @Test
    fun queue() = app(rule, "queue", Screen.Machines, Screen.Settings, Screen.Queue)

    @Test
    fun share() = app(
        rule, "share", Screen.Machines,
        Screen.Share(listOf(org.teskatl.app.model.AttachmentSource("/data/user/0/org.teskatl.app/files/outgoing/1/capture-accueil.png", "capture-accueil.png", 482_000, "image/png"))),
    )

    // --- Réglages -------------------------------------------------------------

    @Test
    @Config(qualifiers = "fr-w390dp-h1800dp-xxhdpi")
    fun settings() = app(rule, "settings", Screen.Machines, Screen.Settings)

    @Test
    fun settingsLight() = app(rule, "settings_light", Screen.Machines, Screen.Settings, theme = ThemeChoice.LIGHT)

    private fun settingsState() = SettingsUiState(Settings(), Shots.world.machines, 3, StorageUsage(184L shl 20, 96L shl 20), true)

    private fun relaysShot(name: String, state: org.teskatl.app.ui.settings.RelaysUiState) = capture(rule, name) {
        org.teskatl.app.ui.settings.RelaysScreen(state.copy(loaded = true), {}, org.teskatl.app.ui.settings.RelaysActions())
    }

    private val relaySite = "https://relay.example.org"
    private val relayDirect = "/dns4/r2.example.org/tcp/4002/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB"
    private fun relay(address: String, code: FailureCode? = null, known: Boolean = code == null) = org.teskatl.app.model.RelayAddress(
        address, site = !address.startsWith("/"),
        relays = if (known) listOf("/dns4/relay.example.org/udp/4002/quic-v1/p2p/12D3KooWM", "/dns4/relay.example.org/tcp/4002/p2p/12D3KooWM") else emptyList(),
        fetchedAt = java.time.Instant.EPOCH.takeIf { known }, failure = code?.let { Failure.Known(it) },
    )

    @Test
    fun relaysNotSaved() = relaysShot("relays_not_saved", org.teskatl.app.ui.settings.RelaysUiState(input = relaySite, notSaved = true))

    @Test
    fun relaysEmpty() = relaysShot("relays_empty", org.teskatl.app.ui.settings.RelaysUiState())

    @Test
    fun relaysRefused() = relaysShot(
        "relays_refused",
        org.teskatl.app.ui.settings.RelaysUiState(input = "https://example.org", refused = relay("https://example.org", FailureCode.RELAY_NO_DOCUMENT)),
    )

    @Test
    fun relaysList() = relaysShot(
        "relays_list",
        org.teskatl.app.ui.settings.RelaysUiState(
            listOf(
                org.teskatl.app.ui.settings.RelayRow(relaySite, info = relay(relaySite)),
                org.teskatl.app.ui.settings.RelayRow("https://relais.example.net", info = relay("https://relais.example.net", FailureCode.RELAY_NO_ANSWER, known = true)),
                org.teskatl.app.ui.settings.RelayRow("https://autre.example.net", info = relay("https://autre.example.net", FailureCode.RELAY_CERTIFICATE)),
                org.teskatl.app.ui.settings.RelayRow("https://pret.example.net", info = org.teskatl.app.model.RelayAddress("https://pret.example.net", site = true, checked = false)),
                org.teskatl.app.ui.settings.RelayRow("/dns4/r3.example.org/tcp/4002/p2p/xyz", relay = false, unused = true, info = org.teskatl.app.model.RelayAddress("/dns4/r3.example.org/tcp/4002/p2p/xyz", site = false, failure = Failure.Known(FailureCode.RELAY_BAD_ADDRESS))),
                org.teskatl.app.ui.settings.RelayRow(relayDirect, relay = false, info = relay(relayDirect)),
            ),
        ),
    )

    @Test
    fun settingsPurge() = capture(rule, "settings_purge_dialog") {
        SettingsScreen(settingsState(), DeviceIdentity("tk-7f3a91d2c21e", "0.1.0"), {}, {}, {}, {}, {}, {}, initialDialog = "purge")
    }

    @Test
    fun settingsLimit() = capture(rule, "settings_limit_dialog") {
        SettingsScreen(settingsState(), DeviceIdentity("tk-7f3a91d2c21e", "0.1.0"), {}, {}, {}, {}, {}, {}, initialDialog = "limit")
    }

    @Test
    fun machineSettings() = app(rule, "machine_settings", Screen.Machines, Screen.Settings, Screen.MachineSettings(Demo.STATION))

    @Test
    fun machineForget() = capture(rule, "machine_forget_dialog") {
        MachineSettingsScreen(
            MachineSettingsUiState(Shots.world.machines.first { it.id == Demo.STATION }, 2, null, true),
            {}, {}, {}, {}, {}, initialForgetDialog = true,
        )
    }

    private fun upload(id: String, name: String, size: Long, mime: String, state: TransferState, progress: Float, failure: Failure? = null) =
        Transfer(id, TransferDirection.TO_AGENT, Demo.STATION, SITE.sessionId, name, size, mime, state = state, progress = progress, failure = failure, createdAt = now)

    // --- Façade réelle : fichiers et révocation pas encore pris en charge --------

    private val limited = org.teskatl.app.model.Features(files = false, revocation = false)

    @Test
    @Config(qualifiers = "fr-w390dp-h1800dp-xxhdpi")
    fun settingsCore() = capture(rule, "settings_core") {
        SettingsScreen(settingsState(), DeviceIdentity("12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB", "0.1.0"), {}, {}, {}, {}, {}, {}, features = limited, defaultName = "Google Pixel 8")
    }

    @Test
    fun machineForgetCore() = capture(rule, "machine_forget_dialog_core") {
        MachineSettingsScreen(
            MachineSettingsUiState(Shots.world.machines.first { it.id == Demo.STATION }, 2, null, true),
            {}, {}, {}, {}, {}, initialForgetDialog = true, revocationSupported = false,
        )
    }

    @Test
    fun shareCore() = capture(rule, "share_core") {
        org.teskatl.app.ui.share.ShareScreen(
            org.teskatl.app.ui.share.ShareUiState(emptyList(), true),
            listOf(org.teskatl.app.model.AttachmentSource("/o/1/capture-accueil.png", "capture-accueil.png", 482_000, "image/png")),
            filesSupported = false, onCancel = {}, onContinue = {},
        )
    }

    // --- Mises à jour -------------------------------------------------------

    private val release = org.teskatl.app.updates.Release("0.7.0", 63_400_000, "0".repeat(64))

    @Test
    fun machinesUpdate() = capture(rule, "machines_update") {
        org.teskatl.app.ui.machines.MachinesScreen(
            org.teskatl.app.ui.machines.MachinesUiState(Shots.world.machines, loaded = true), {}, {}, {}, {}, {}, update = release,
        )
    }

    private fun updateShot(name: String, download: org.teskatl.app.updates.Download) = capture(rule, name) {
        org.teskatl.app.ui.updates.UpdateDialog(release, download, {}, {}, {}, {})
    }

    @Test
    fun updateDialog() = updateShot("update_dialog", org.teskatl.app.updates.Download.None)

    @Test
    fun updateDownloading() = updateShot("update_downloading", org.teskatl.app.updates.Download.Running(0.42f))

    @Test
    fun updateFailed() = updateShot("update_failed", org.teskatl.app.updates.Download.Failed(invalid = false))

    @Test
    @Config(qualifiers = "fr-w390dp-h1900dp-xxhdpi")
    fun settingsUpdate() = capture(rule, "settings_update") {
        SettingsScreen(
            settingsState(), DeviceIdentity("tk-7f3a91d2c21e", "0.6.0"), {}, {}, {}, {}, {}, {}, defaultName = "Google Pixel 8",
            update = org.teskatl.app.ui.updates.UpdateUi(org.teskatl.app.updates.UpdateState(check = org.teskatl.app.updates.Check.UP_TO_DATE)),
        )
    }
}
