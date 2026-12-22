package org.teskatl.app.data.core

import java.time.Instant
import kotlinx.serialization.builtins.ListSerializer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalSource
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.Capability
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.InterruptResult
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.Origin
import org.teskatl.app.model.PairingProgress
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.AttachmentRef
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.TransferState

// Décodage des exemples du schéma de la façade (mobile/testdata, copiés
// dans les ressources de test), et traduction vers le modèle.
class WireTest {
    private val machineId = "12D3KooWHhp1f7UoXcvbZ14RNSZms68AhVGZcMp7FbyLc6byVW9u"

    private fun read(name: String): String =
        requireNotNull(javaClass.classLoader!!.getResource("facade/$name")) { name }.readText()

    // Questions, tâches et dialogue du terminal d'une session.
    @Test
    fun sessionCarriesQuestionsTasksAndLocalPrompt() {
        val wire = WireJson.decodeFromString(WireSession.serializer(), read("session_questions.json"))
        val s = wire.toSession()
        assertTrue(s.awaitsAnswer)
        assertTrue(s.can(org.teskatl.app.model.Capability.QUESTIONS))
        val q = s.questions.single()
        assertEquals("call-2", q.toolCallId)
        assertEquals(listOf(false, true), q.questions.map { it.multiple })
        assertEquals("un fichier", q.questions[0].options[0].description)
        assertEquals(listOf(org.teskatl.app.model.TaskStatus.COMPLETED, org.teskatl.app.model.TaskStatus.IN_PROGRESS), s.tasks!!.map { it.status })
        assertEquals("Refonte", s.title)
        // Sans ces champs, rien ne change ; une liste vide n'est pas une absence.
        val plain = wire.copy(questions = emptyList(), tasks = null).toSession()
        assertFalse(plain.awaitsAnswer)
        assertNull(plain.tasks)
        assertEquals(emptyList<Any>(), wire.copy(tasks = WireTaskList()).toSession().tasks)
        // Un écran quelconque n'est pas une attente ; un dialogue, oui.
        assertFalse(plain.copy(localPrompt = WireLocalPrompt("nouveau").let { wire.copy(localPrompt = it).toSession().localPrompt }).awaitsTerminal)
        assertTrue(wire.copy(localPrompt = WireLocalPrompt("confirm", "Continuer ?")).toSession().awaitsTerminal)
    }

    @Test
    fun modelsAndTheirChanges() {
        val page = WireJson.decodeFromString(WireModelsPage.serializer(), read("models_page.json"))
        val large = page.models[0].toModel()
        assertEquals(listOf("Large", "acme", 200_000L), listOf(large.name, large.provider, large.context))
        assertTrue(large.current && large.favorite && large.images && large.reasoning)
        // Sans nom, l'identifiant.
        assertEquals("a/b", WireModelInfo("a/b").toModel().name)
        val refused = WireJson.decodeFromString(WireChangeResult.serializer(), read("change_refused.json")).toResult()
        assertEquals(org.teskatl.app.model.FailureCode.MODEL_UNAVAILABLE, ((refused as org.teskatl.app.model.ChangeResult.Refused).reason as org.teskatl.app.model.Failure.Known).kind)
        val record = WireJson.decodeFromString(WireRecord.serializer(), read("event_model_changed.json"))
        val e = record.toEvent({ it == "m-81" }) as org.teskatl.app.model.SessionEvent.ModelChanged
        assertEquals("acme/large" to "medium", e.model to e.level)
        assertEquals(org.teskatl.app.model.Origin.Device("Pixel", thisDevice = true), e.origin)
        // Un titre, ou des capacités seules, ne disent rien du modèle.
        val title = record.copy(event = WireEvent("session_updated", title = "Refonte", origin = record.event.origin))
        assertTrue(title.toEvent() is org.teskatl.app.model.SessionEvent.Unknown)
        // Aucun niveau : le modèle n'a pas ce réglage.
        val wire = WireJson.decodeFromString(WireSession.serializer(), read("session_questions.json"))
        assertNull(wire.copy(reasoning = WireReasoning("", emptyList())).toSession().reasoning)
        assertEquals("low", wire.copy(reasoning = WireReasoning("low", listOf("off", "low"))).toSession().reasoning!!.level)
    }

    @Test
    fun everyExampleDecodes() {
        val all = javaClass.classLoader!!.getResource("facade")!!.let { java.io.File(it.toURI()).list()!!.sorted() }
        assertEquals(36, all.size)
        val decoders: Map<String, (String) -> Any> = mapOf(
            "approval_applied.json" to { s -> WireJson.decodeFromString(WireApprovalResult.serializer(), s) },
            "approval_rejected.json" to { s -> WireJson.decodeFromString(WireApprovalResult.serializer(), s) },
            "relay_resolved.json" to { s -> WireJson.decodeFromString(WireRelay.serializer(), s) },
            "relay_failed.json" to { s -> WireJson.decodeFromString(WireRelay.serializer(), s) },
            "command_deleted.json" to { s -> WireJson.decodeFromString(WireCommand.serializer(), s) },
            "command_queued.json" to { s -> WireJson.decodeFromString(WireCommand.serializer(), s) },
            "command_rejected.json" to { s -> WireJson.decodeFromString(WireCommand.serializer(), s) },
            "command_with_files.json" to { s -> WireJson.decodeFromString(WireCommand.serializer(), s) },
            "transfer_deleted.json" to { s -> WireJson.decodeFromString(WireTransfer.serializer(), s) },
            "transfer_failed.json" to { s -> WireJson.decodeFromString(WireTransfer.serializer(), s) },
            "transfer_offered.json" to { s -> WireJson.decodeFromString(WireTransfer.serializer(), s) },
            "transfer_upload.json" to { s -> WireJson.decodeFromString(WireTransfer.serializer(), s) },
            "transfer_verified.json" to { s -> WireJson.decodeFromString(WireTransfer.serializer(), s) },
            "event_gap.json" to { s -> WireJson.decodeFromString(WireRecord.serializer(), s) },
            "event_message.json" to { s -> WireJson.decodeFromString(WireRecord.serializer(), s) },
            "models_page.json" to { s -> WireJson.decodeFromString(WireModelsPage.serializer(), s) },
            "change_applied.json" to { s -> WireJson.decodeFromString(WireChangeResult.serializer(), s) },
            "change_refused.json" to { s -> WireJson.decodeFromString(WireChangeResult.serializer(), s) },
            "event_model_changed.json" to { s -> WireJson.decodeFromString(WireRecord.serializer(), s) },
            "question_answer.json" to { s -> WireJson.decodeFromString(WireQuestionAnswer.serializer(), s) },
            "question_applied.json" to { s -> WireJson.decodeFromString(WireQuestionResult.serializer(), s) },
            "question_rejected.json" to { s -> WireJson.decodeFromString(WireQuestionResult.serializer(), s) },
            "session_questions.json" to { s -> WireJson.decodeFromString(WireSession.serializer(), s) },
            "failure.json" to { s -> WireJson.decodeFromString(WireFailure.serializer(), s) },
            "history_page.json" to { s -> WireJson.decodeFromString(WireHistoryPage.serializer(), s) },
            "interrupt_refused.json" to { s -> WireJson.decodeFromString(WireInterruptResult.serializer(), s) },
            "interrupt_requested.json" to { s -> WireJson.decodeFromString(WireInterruptResult.serializer(), s) },
            "machines.json" to { s -> WireJson.decodeFromString(ListSerializer(WireMachine.serializer()), s) },
            "options.json" to { s -> WireJson.decodeFromString(WireOptions.serializer(), s) },
            "pair_attempt_failed.json" to { s -> WireJson.decodeFromString(WirePairResult.serializer(), s) },
            "pair_failed.json" to { s -> WireJson.decodeFromString(WirePairResult.serializer(), s) },
            "pair_succeeded.json" to { s -> WireJson.decodeFromString(WirePairResult.serializer(), s) },
            "pending_approvals.json" to { s -> WireJson.decodeFromString(ListSerializer(WirePendingApproval.serializer()), s) },
            "sessions.json" to { s -> WireJson.decodeFromString(ListSerializer(WireSession.serializer()), s) },
            "status.json" to { s -> WireJson.decodeFromString(WireStatus.serializer(), s) },
            "storage.json" to { s -> WireJson.decodeFromString(WireStorage.serializer(), s) },
        )
        assertEquals(all, decoders.keys.sorted())
        all.forEach { decoders.getValue(it)(read(it)) }
    }

    @Test
    fun machine() {
        val m = WireJson.decodeFromString(ListSerializer(WireMachine.serializer()), read("machines.json")).single().toMachine(notificationsEnabled = false)
        assertEquals(machineId, m.id)
        assertEquals("Bureau", m.localName)
        assertEquals("poste", m.proposedName)
        assertEquals(ConnectionState.CONNECTED_RELAYED, m.connection)
        assertEquals(Instant.parse("2026-12-21T09:30:00Z"), m.pairedAt)
        assertEquals(Instant.parse("2026-12-21T09:31:30Z"), m.lastSync)
        assertEquals(1, m.activeSessions)
        assertEquals(2, m.knownSessions)
        assertEquals(1, m.pendingApprovals)
        assertEquals(false, m.notificationsEnabled)
        assertTrue(m.addresses.any { it.startsWith("/dns4/relay.example.org") })
    }

    @Test
    fun linkStates() {
        assertEquals(ConnectionState.CONNECTED_DIRECT, connectionOf("direct"))
        assertEquals(ConnectionState.CONNECTED_RELAYED, connectionOf("relayed"))
        assertEquals(ConnectionState.RECONNECTING, connectionOf("connecting"))
        assertEquals(ConnectionState.UNREACHABLE, connectionOf("offline"))
        assertEquals(ConnectionState.ACCESS_DENIED, connectionOf("refused"))
        assertEquals(ConnectionState.UNREACHABLE, connectionOf("inconnu"))
    }

    @Test
    fun session() {
        val s = WireJson.decodeFromString(ListSerializer(WireSession.serializer()), read("sessions.json")).single().toSession()
        assertEquals(machineId, s.machineId)
        assertEquals("s-7f3a", s.id)
        assertEquals("test-agent", s.agent.name)
        assertEquals("1.2.0", s.agent.version)
        assertEquals(setOf(Capability.STREAMING, Capability.STEER, Capability.FOLLOW_UP, Capability.CANCEL, Capability.APPROVALS), s.capabilities)
        assertEquals("/home/dev/projet", s.workingDirectory)
        assertEquals("modele-x", s.model)
        assertEquals(SessionState.AWAITING_APPROVAL, s.state)
        assertEquals(1L, s.firstSeq)
        assertEquals(42L, s.lastSeq)
        assertEquals("""{"thinking":"high"}""", s.extra["test-agent"])
        // Une session que la machine ne liste plus se lit comme terminée.
        val gone = WireJson.decodeFromString(ListSerializer(WireSession.serializer()), read("sessions.json")).single().copy(gone = true)
        assertEquals(SessionState.ENDED, gone.toSession().state)
    }

    @Test
    fun userMessageFromThisPhone() {
        val rec = WireJson.decodeFromString(WireRecord.serializer(), read("event_message.json"))
        val e = rec.toEvent(mine = { it == "m-0f1e" }) as SessionEvent.MessageStarted
        assertEquals(41L, e.seq)
        assertEquals("m-5", e.messageId)
        assertEquals("t-3", e.turnId)
        assertEquals(MessageRole.USER, e.role)
        assertEquals("Lance les tests", e.text)
        assertEquals("m-0f1e", e.commandId)
        assertEquals(Origin.Device("Pixel", thisDevice = true), e.origin)
        // Même nom de client, autre commande : un autre appareil.
        assertEquals(Origin.Device("Pixel", thisDevice = false), (rec.toEvent() as SessionEvent.MessageStarted).origin)
    }

    @Test
    fun historyPageWithApproval() {
        val page = WireJson.decodeFromString(WireHistoryPage.serializer(), read("history_page.json"))
        assertTrue(page.more)
        assertEquals(listOf(41L, 42L), page.events.map { it.seq })
        val a = page.events[1].toEvent(cwd = "/home/dev/projet") as SessionEvent.ApprovalRequested
        assertEquals("ap-1", a.request.id)
        assertEquals("call-1", a.request.toolCallId)
        assertEquals("bash", a.request.toolName)
        assertEquals("rm -rf build", a.request.summary)
        assertEquals(listOf("command" to "rm -rf build"), a.request.arguments)
        assertEquals(ApprovalSource.ADAPTER_POLICY, a.request.source)
        assertEquals(ApprovalState.PENDING, a.request.state)
        assertEquals("/home/dev/projet", a.request.workingDirectory)
        assertEquals(Instant.parse("2026-12-21T09:31:30Z"), a.request.deadline)
    }

    @Test
    fun gapDetectedByThePhone() {
        val e = WireJson.decodeFromString(WireRecord.serializer(), read("event_gap.json")).toEvent()
        assertTrue(e is SessionEvent.HistoryGap)
        assertEquals(9L, e.seq)
        // Bornes en numéros et nombre d'événements perdus, gardés.
        e as SessionEvent.HistoryGap
        assertEquals(4L, e.fromSeq)
        assertEquals(9L, e.toSeq)
        assertEquals(6L, e.missing)
        // Pas de date de lacune : celle de l'enregistrement est celle du constat.
        assertNull(e.from)
        assertNull(e.to)
    }

    private fun transfer(name: String) = WireJson.decodeFromString(WireTransfer.serializer(), read(name))

    @Test
    fun transfers() {
        val up = transfer("transfer_upload.json").toTransfer()
        assertEquals(TransferDirection.TO_AGENT, up.direction)
        assertEquals(TransferState.IN_PROGRESS, up.state)
        assertEquals(262144f / 482133f, up.progress, 0.0001f)
        assertEquals("image/png", up.mimeType)

        val offered = transfer("transfer_offered.json").toTransfer(autoLimit = 1000)
        assertEquals(TransferDirection.TO_DEVICE, offered.direction)
        assertEquals(TransferState.PROPOSED, offered.state)
        assertEquals("le rapport demandé", offered.caption)
        assertEquals("f-77aa", offered.fileId)
        assertTrue(offered.awaitingUser)
        assertFalse(transfer("transfer_offered.json").toTransfer(autoLimit = 4096).awaitingUser)

        assertEquals(TransferState.VERIFIED, transfer("transfer_verified.json").toTransfer().state)
        val failed = transfer("transfer_failed.json").toTransfer()
        assertEquals(TransferState.FAILED, failed.state)
        assertEquals("checksum_mismatch", failed.failure!!.code)
        // Récupération en échec : relancée par le bouton de téléchargement.
        assertFalse(failed.resumable)
        assertTrue(transfer("transfer_deleted.json").deleted)
        // Reçu puis effacé du téléphone : de nouveau proposé, jamais en
        // attente du seuil (il ne repart pas seul).
        val local = transfer("transfer_verified.json").copy(state = "deleted_locally").toTransfer(autoLimit = 0)
        assertTrue(local.removed)
        assertEquals(TransferState.PROPOSED, local.state)
        assertFalse(local.awaitingUser)
        assertFalse(transfer("transfer_verified.json").toTransfer().removed)

        // Un fichier expiré sur la machine ne se récupère plus.
        val gone = transfer("transfer_failed.json").copy(failure = WireFailure("unknown_file")).toTransfer()
        assertEquals(TransferState.EXPIRED, gone.state)
        // Un envoi annulé est en échec, et peut être relancé.
        val cancelled = transfer("transfer_upload.json").copy(state = "cancelled").toTransfer()
        assertEquals(TransferState.FAILED, cancelled.state)
        assertTrue(cancelled.resumable)
        // Un envoi refusé pour sa taille ne se relance pas.
        assertFalse(transfer("transfer_upload.json").copy(state = "failed", failure = WireFailure("file_too_large")).toTransfer().resumable)
    }

    @Test
    fun commandWithFiles() {
        val w = WireJson.decodeFromString(WireCommand.serializer(), read("command_with_files.json"))
        assertEquals(listOf("t-5b1c0e9a"), w.attachments)
        val up = transfer("transfer_upload.json")
        val c = w.toCommand { id -> if (id == up.id) up.attachmentRef() else null }
        assertEquals(listOf(AttachmentRef("capture.png", 482133, "image/png")), c.attachments)
        assertEquals("", c.text)
    }

    @Test
    fun fileEvents() {
        val offered = WireJson.decodeFromString(
            WireRecord.serializer(),
            """{"machine_id":"$machineId","session_id":"s-7f3a","seq":12,"time":"2026-12-21T09:30:00Z","event":{"kind":"file_offered","key":"f-77aa","file":{"id":"f-77aa","name":"rapport.md","size":2048,"mime_type":"text/markdown","caption":"le rapport"}}}""",
        ).toEvent() as SessionEvent.FileOffered
        assertEquals("f-77aa", offered.transfer.fileId)
        assertEquals(TransferState.PROPOSED, offered.transfer.state)
        assertEquals("rapport.md", offered.transfer.name)
        assertEquals("le rapport", offered.transfer.caption)

        val received = WireJson.decodeFromString(
            WireRecord.serializer(),
            """{"machine_id":"$machineId","session_id":"s-7f3a","seq":13,"time":"2026-12-21T09:30:00Z","event":{"kind":"file_received","file":{"id":"f-1","name":"capture.png","path":"inbox/capture.png"}}}""",
        ).toEvent() as SessionEvent.FileReceivedByAgent
        assertEquals("capture.png", received.name)

        val message = WireJson.decodeFromString(
            WireRecord.serializer(),
            """{"machine_id":"$machineId","session_id":"s-7f3a","seq":14,"time":"2026-12-21T09:30:00Z","event":{"kind":"message_started","message_id":"m1","role":"user","content":[{"type":"text","text":"lis ceci"},{"type":"file","file":{"id":"f-1","name":"capture.png","size":10,"mime_type":"image/png"}}]}}""",
        ).toEvent() as SessionEvent.MessageStarted
        assertEquals("lis ceci", message.text)
        assertEquals(listOf(AttachmentRef("capture.png", 10, "image/png")), message.attachments)
    }

    @Test
    fun eventKinds() {
        fun rec(json: String) = WireJson.decodeFromString(WireRecord.serializer(), """{"seq":7,"time":"2026-12-21T09:30:00.5Z","event":$json}""").toEvent()
        assertEquals(SessionEvent.TurnStarted(7, Instant.parse("2026-12-21T09:30:00.5Z"), "t1"), rec("""{"kind":"turn_started","turn_id":"t1"}"""))
        val ended = rec("""{"kind":"turn_ended","turn_id":"t1","stop_reason":"cancelled"}""") as SessionEvent.TurnEnded
        assertEquals(org.teskatl.app.model.TurnEndReason.INTERRUPTED, ended.reason)
        val delta = rec("""{"kind":"message_delta","message_id":"m1","part":"text","text":"bon"}""") as SessionEvent.MessageDelta
        assertEquals("bon", delta.text)
        assertTrue(rec("""{"kind":"message_delta","message_id":"m1","part":"thought","text":"…"}""") is SessionEvent.Unknown)
        val tool = rec("""{"kind":"tool_call_started","turn_id":"t1","tool_call":{"id":"c1","name":"read","arguments":{"path":"a.go","limit":20},"status":"in_progress"}}""") as SessionEvent.ToolCallStarted
        assertEquals("read", tool.call.name)
        assertEquals("a.go", tool.call.mainArgument)
        assertEquals(listOf("path" to "a.go", "limit" to "20"), tool.call.arguments)
        val done = rec("""{"kind":"tool_call_ended","tool_call":{"id":"c1","status":"completed","output":"ok"}}""") as SessionEvent.ToolCallEnded
        assertEquals(ToolStatus.SUCCEEDED, done.status)
        assertEquals("ok", done.output)
        val resolved = rec("""{"kind":"approval_resolved","approval":{"id":"ap-1","source":"agent","resolution":{"outcome":"denied","decided_by":{"kind":"expiry"}}}}""") as SessionEvent.ApprovalResolved
        assertEquals(ApprovalState.REFUSED, resolved.state)
        assertEquals(Decider.Expiry, resolved.decider)
        assertEquals(SessionEvent.StateChanged(7, Instant.parse("2026-12-21T09:30:00.5Z"), SessionState.UNAVAILABLE), rec("""{"kind":"state_changed","state":"unavailable"}"""))
        // Un type inconnu, un champ inconnu : tolérés.
        assertEquals("nouveau", (rec("""{"kind":"nouveau","champ":1}""") as SessionEvent.Unknown).kind)
    }

    @Test
    fun commands() {
        val queued = WireJson.decodeFromString(WireCommand.serializer(), read("command_queued.json"))
        val q = queued.toCommand()
        assertEquals("m-0f1e", q.id)
        assertEquals(CommandState.QUEUED, q.state)
        assertEquals(DeliveryMode.FOLLOW_UP, q.mode)
        assertEquals("Lance les tests\net corrige", q.text)
        assertTrue(queued.pending())
        val rejected = WireJson.decodeFromString(WireCommand.serializer(), read("command_rejected.json")).toCommand()
        assertEquals(CommandState.FAILED, rejected.state)
        assertEquals(Failure.Known(FailureCode.SESSION_ENDED, "session terminée"), rejected.failure)
        assertTrue(rejected.undeliverable)
        assertTrue(WireJson.decodeFromString(WireCommand.serializer(), read("command_deleted.json")).deleted)
        assertEquals(CommandState.UNKNOWN, commandStateOf("unknown"))
        assertEquals(CommandState.RECEIVED_BY_MACHINE, commandStateOf("received"))
        assertEquals(CommandState.ACCEPTED_BY_AGENT, commandStateOf("accepted"))
    }

    @Test
    fun pairing() {
        val ok = WireJson.decodeFromString(WirePairResult.serializer(), read("pair_succeeded.json")).toProgress()
        assertEquals(PairingProgress.Succeeded(machineId, "poste"), ok)
        assertEquals(PairingProgress.AttemptFailed("4-lune-zebre-ocre", 2), WireJson.decodeFromString(WirePairResult.serializer(), read("pair_attempt_failed.json")).toProgress())
        assertEquals(
            PairingProgress.Failed(Failure.Known(FailureCode.MACHINE_NOT_FOUND, "aucune machine trouvée")),
            WireJson.decodeFromString(WirePairResult.serializer(), read("pair_failed.json")).toProgress(),
        )
        assertEquals(PairingProgress.Expired, WirePairResult("expired", code = "1-a-b-c").toProgress())
        assertEquals(PairingProgress.Cancelled, WirePairResult("cancelled").toProgress())
    }

    @Test
    fun approvalResults() {
        val applied = WireJson.decodeFromString(WireApprovalResult.serializer(), read("approval_applied.json")).toReply(ApprovalState.ACCEPTED) { false }
        assertEquals(ApprovalReplyResult.Applied(ApprovalState.ACCEPTED), applied)
        val late = WireJson.decodeFromString(WireApprovalResult.serializer(), read("approval_rejected.json")).toReply(ApprovalState.ACCEPTED) { false }
        assertEquals(ApprovalReplyResult.Rejected(ApprovalState.REFUSED, Decider.LocalUi), late)
        val failed = WireApprovalResult("failed", failure = WireFailure("result_unknown")).toReply(ApprovalState.ACCEPTED) { false }
        assertEquals(ApprovalReplyResult.Failed(Failure.Known(FailureCode.RESULT_UNKNOWN)), failed)
    }

    @Test
    fun interruptResults() {
        assertEquals(InterruptResult.Requested, WireJson.decodeFromString(WireInterruptResult.serializer(), read("interrupt_requested.json")).toResult())
        assertEquals(
            InterruptResult.Refused(Failure.Known(FailureCode.TURN_ENDED)),
            WireJson.decodeFromString(WireInterruptResult.serializer(), read("interrupt_refused.json")).toResult(),
        )
    }

    @Test
    fun pendingApprovalsStorageStatus() {
        val p = WireJson.decodeFromString(ListSerializer(WirePendingApproval.serializer()), read("pending_approvals.json")).single()
        val r = p.approval.toRequest(p.machineId, p.sessionId, Instant.EPOCH, p.cwd)
        assertEquals("s-7f3a", r.sessionId)
        assertEquals("/home/dev/projet", r.workingDirectory)
        assertEquals("2026-12-21T09:30:00Z", p.createdAt)
        assertEquals("2026-12-21T09:30:00Z", p.approval.requestedAt)
        val st = WireJson.decodeFromString(WireStorage.serializer(), read("storage.json")).toUsage()
        assertEquals(524288L, st.historyBytes)
        assertEquals(0L, st.filesBytes)
        val status = WireJson.decodeFromString(WireStatus.serializer(), read("status.json"))
        assertEquals(1, status.schemaVersion)
        assertEquals("Pixel", status.deviceName)
    }

    @Test
    fun failures() {
        val f = WireJson.decodeFromString(WireFailure.serializer(), read("failure.json")).toFailure()
        assertEquals(Failure.Known(FailureCode.MACHINE_UNREACHABLE, "lien non établi"), f)
        assertEquals(Failure.Other("nouveau_code", null), WireFailure("nouveau_code").toFailure())
        val e = coreError(Exception("[not_supported] envoi de fichiers : non pris en charge"))
        assertEquals("not_supported", e.code)
        assertEquals(Failure.Known(FailureCode.NOT_SUPPORTED, "envoi de fichiers : non pris en charge"), e.toFailure())
        assertEquals("internal", coreError(Exception("panne sans code")).code)
    }

    @Test
    fun dates() {
        assertEquals(Instant.parse("2026-12-21T09:30:00Z"), instantOf("2026-12-21T09:30:00Z"))
        assertEquals(Instant.parse("2026-12-21T09:30:00.123456789Z"), instantOf("2026-12-21T09:30:00.123456789Z"))
        assertEquals(Instant.parse("2026-12-21T08:30:00Z"), instantOf("2026-12-21T09:30:00+01:00"))
        assertNull(instantOf("0001-01-01T00:00:00Z"))
        assertNull(instantOf("hier"))
        assertNull(instantOf(null))
    }

    @Test
    fun optionsEncodeOnlyWhatIsSet() {
        assertEquals("""{"app_version":"0.1.0"}""", WireJson.encodeToString(WireOptions.serializer(), WireOptions(appVersion = "0.1.0")))
    }
}
