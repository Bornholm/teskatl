package org.teskatl.app

import java.io.File
import java.time.LocalDate
import java.time.ZoneId
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.teskatl.app.data.Demo
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.RevocationResult
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.InterruptResult
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.SessionRef

// Motifs d'échec : codes typés, alignés sur le contrat du démon, traduits
// par l'interface.
class FailureTest {
    private val now = LocalDate.of(2026, 12, 21).atTime(14, 46, 24).atZone(ZoneId.of("Europe/Paris")).toInstant()
    private val console = SessionRef(Demo.STATION, "s-console-9c41")
    private val migration = SessionRef(Demo.STATION, "s-migration-2d18")
    private val site = SessionRef(Demo.STATION, "s-site-51be")

    private fun TestScope.repo() = FakeTeskatlRepository(backgroundScope, clock = { now }, chunkDelayMs = 10)

    // Codes stables de proto/model.go (branche main).
    private val protoCodes = listOf(
        "bad_request", "unsupported_version", "unknown_session", "ambiguous_session", "session_ended",
        "session_unavailable", "capability_missing", "agent_rejected", "not_confirmed", "lagging",
        "command_timeout", "internal", "terminal_input_required",
    )

    @Test
    fun protocolCodesAreKnown() {
        for (code in protoCodes) {
            val f = Failure.of(code, "message")
            assertTrue(code, f is Failure.Known)
            assertEquals(code, f.code)
        }
    }

    @Test
    fun unknownCodeKeepsCodeAndMessage() {
        val f = Failure.of("quota_exceeded", "Quota dépassé sur la machine")
        assertEquals(Failure.Other("quota_exceeded", "Quota dépassé sur la machine"), f)
        assertEquals("quota_exceeded", f.code)
    }

    @Test
    fun everyCodeHasStringsInBothLanguages() {
        for (dir in listOf("values", "values-en")) {
            val xml = File("src/main/res/$dir/strings.xml").readText()
            for (c in FailureCode.entries) {
                assertTrue("$dir: failure_${c.wire}", xml.contains("name=\"failure_${c.wire}\""))
            }
            assertTrue("$dir: failure_other", xml.contains("name=\"failure_other\""))
        }
    }

    @Test
    fun repositoryReturnsTypedReasons() = runTest {
        val r = repo()
        r.setNetwork(NetworkState.OFFLINE)
        runCurrent()
        val refused = r.interrupt(console, "t2") as InterruptResult.Refused
        assertEquals(Failure.Known(FailureCode.MACHINE_UNREACHABLE), refused.reason)
        val failed = r.replyApproval(Demo.STATION, "a-release", ApprovalDecision.ACCEPT) as ApprovalReplyResult.Failed
        assertEquals(Failure.Known(FailureCode.MACHINE_UNREACHABLE), failed.reason)
        val revoke = r.requestRevocation(Demo.STATION).also { advanceTimeBy(1000) }
        assertEquals(RevocationResult.NotConfirmed(Failure.Known(FailureCode.MACHINE_UNREACHABLE)), revoke)
        r.setNetwork(NetworkState.ONLINE)
        runCurrent()

        val unknown = r.replyApproval(Demo.STATION, "a-nope", ApprovalDecision.ACCEPT) as ApprovalReplyResult.Failed
        assertEquals(FailureCode.UNKNOWN_APPROVAL, (unknown.reason as Failure.Known).kind)
        val ended = r.interrupt(site, "t-none") as InterruptResult.Refused
        assertEquals(FailureCode.TURN_ENDED, (ended.reason as Failure.Known).kind)

        r.sendInstruction(migration, "cmd-x", "Encore ?", DeliveryMode.STANDARD, null, emptyList())
        assertEquals(Failure.Known(FailureCode.SESSION_ENDED), r.commands(migration).first().first { it.id == "cmd-x" }.failure)

        val big = r.attach(site, AttachmentSource("/tmp/absent/gros.bin", "gros.bin", 30_000_000, null))
        assertEquals(Failure.Known(FailureCode.FILE_TOO_LARGE), big.failure)
    }

    // Les termes techniques que tout le monde dit en anglais ne sont pas
    // traduits, et l'interface dit « machine », pas « démon ».
    @Test
    fun technicalTermsStayInEnglish() {
        val french = java.io.File("src/main/res/values/strings.xml").readText().lowercase()
        for (word in listOf("jeton", "raisonnement", "d\\'outil", "code de sortie", "multiadresse", "démon")) {
            org.junit.Assert.assertFalse(word, word in french)
        }
    }
}
