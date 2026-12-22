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
}
