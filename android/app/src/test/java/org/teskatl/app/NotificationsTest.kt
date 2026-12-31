package org.teskatl.app

import android.app.NotificationManager
import android.content.Context
import android.os.Looper
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Duration
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.SessionRef
import org.teskatl.app.notifications.AndroidNotifications
import org.teskatl.app.notifications.NotificationAction
import org.teskatl.app.notifications.NotificationContent
import org.teskatl.app.notifications.NotificationKind
import org.teskatl.app.notifications.Posted

// Le résumé d'un groupe ne reste pas seul quand le résultat d'une décision
// s'efface à son échéance : Android le garderait, vide.
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class NotificationsTest {
    @Test
    fun summaryGoesWithTheDecisionResult() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        shadowOf(ApplicationProvider.getApplicationContext<android.app.Application>()).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS)
        val nm = context.getSystemService(NotificationManager::class.java)
        val sink = AndroidNotifications(context)
        val ref = SessionRef("m1", "s1")
        val n = Posted(
            "approval:m1:ap-1",
            NotificationContent(NotificationKind.APPROVAL, ref, "Poste", "projet", "bash ls", null, true, listOf(NotificationAction.ACCEPT, NotificationAction.REFUSE, NotificationAction.OPEN)),
        )
        sink.post(n)
        assertEquals(2, nm.activeNotifications.size)

        sink.decided(n, ApprovalDecision.ACCEPT, ApprovalReplyResult.Applied(ApprovalState.ACCEPTED))
        // Échéance du résultat : Android retire la notification, pas le résumé.
        nm.cancel(n.key, AndroidNotifications.ID)
        assertEquals(1, nm.activeNotifications.size)
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(17))
        assertEquals(0, nm.activeNotifications.size)
    }

    // Processus arrêté avant le retrait différé : le résumé resté vide part à
    // l'émission suivante.
    @Test
    fun emptySummaryGoesOnTheNextPost() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        shadowOf(ApplicationProvider.getApplicationContext<android.app.Application>()).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS)
        val nm = context.getSystemService(NotificationManager::class.java)
        val sink = AndroidNotifications(context)
        val n = Posted("turn_ended:m1:s1", NotificationContent(NotificationKind.TURN_ENDED, SessionRef("m1", "s1"), "Poste", "projet", null, null, true, listOf(NotificationAction.OPEN)))
        sink.post(n)
        // Retrait par Android (échéance), sans passer par le dépôt.
        nm.cancel(n.key, AndroidNotifications.ID)
        assertEquals(1, nm.activeNotifications.size)
        sink.post(n.copy(key = "turn_ended:m1:s2", content = n.content.copy(ref = SessionRef("m1", "s2"))))
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(1))
        assertEquals(listOf("turn_ended:m1:s2"), nm.activeNotifications.filter { it.id == AndroidNotifications.ID }.map { it.tag })
        assertEquals(1, nm.activeNotifications.count { it.id != AndroidNotifications.ID })
    }

    // Retrait par l'app : le résumé n'est cherché qu'une fois le retrait
    // appliqué par Android, et reste tant que le groupe a une notification.
    @Test
    fun summaryGoesAfterTheLastCancel() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        shadowOf(ApplicationProvider.getApplicationContext<android.app.Application>()).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS)
        val nm = context.getSystemService(NotificationManager::class.java)
        val sink = AndroidNotifications(context)
        val looper = shadowOf(Looper.getMainLooper())
        val n = Posted("turn_ended:m1:s1", NotificationContent(NotificationKind.TURN_ENDED, SessionRef("m1", "s1"), "Poste", "projet", null, null, true, listOf(NotificationAction.OPEN)))
        sink.post(n)
        sink.post(n.copy(key = "file_received:m1:s1"))
        sink.cancel(n.key)
        looper.idleFor(Duration.ofSeconds(1))
        assertEquals(2, nm.activeNotifications.size)

        sink.cancel("file_received:m1:s1")
        // Pas aussitôt : la liste relue pourrait être périmée.
        assertEquals(1, nm.activeNotifications.size)
        looper.idleFor(Duration.ofSeconds(1))
        assertEquals(0, nm.activeNotifications.size)
    }

    // Résumé resté vide d'un processus précédent : retiré au démarrage.
    @Test
    fun emptySummaryGoesAtStartup() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val nm = context.getSystemService(NotificationManager::class.java)
        org.teskatl.app.notifications.Channels.create(context)
        val leftover = android.app.Notification.Builder(context, org.teskatl.app.notifications.Channels.of(NotificationKind.TURN_ENDED))
            .setSmallIcon(R.drawable.ic_notification)
            .setGroup("session:m1:s1")
            .setGroupSummary(true)
            .build()
        nm.notify("session:m1:s1", 2, leftover)
        assertEquals(1, nm.activeNotifications.size)
        AndroidNotifications(context)
        assertEquals(0, nm.activeNotifications.size)
    }
}
