package org.teskatl.app.notifications

import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.Capability
import org.teskatl.app.model.LockScreenContent
import org.teskatl.app.model.Machine
import org.teskatl.app.model.NotificationSettings
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionRef

// Contenu d'une notification, décidé sans Android pour être testé. Le
// service d'arrière-plan, à venir, le traduira en NotificationCompat.
enum class NotificationKind { APPROVAL, QUESTION, LOCAL_PROMPT, TURN_ENDED, TURN_FAILED, FILE_RECEIVED }

enum class NotificationAction { ACCEPT, REFUSE, OPEN }

data class NotificationContent(
    val kind: NotificationKind,
    val ref: SessionRef,
    // Destination toujours visible : « machine › session ».
    val machineName: String,
    val sessionName: String,
    // Détail (outil et commande, texte du message) ; null s'il est masqué.
    val detail: String?,
    // Version publique, montrée sur l'écran verrouillé ; null si masquée.
    val publicDetail: String?,
    val publicDestination: Boolean,
    val actions: List<NotificationAction>,
)

// Notification d'une demande d'approbation (F-11, F-16). Les actions de
// décision ne sont offertes que si le contenu est complet : une
// notification réduite ou masquée n'offre aucune décision, elle ouvre
// l'application. Une session sans capacité d'approbation n'en produit pas,
// ni la session affichée à l'écran, où la demande se voit déjà (F16-09).
fun approvalNotification(
    request: ApprovalRequest,
    machine: Machine,
    session: Session,
    settings: NotificationSettings,
    lockScreen: LockScreenContent,
    muted: Boolean,
    visible: SessionRef?,
): NotificationContent? {
    if (!session.can(Capability.APPROVALS)) return null
    if (!settings.approvals || muted || !machine.notificationsEnabled || visible == session.ref) return null
    val detail = "${request.toolName}  ${request.summary}"
    val full = lockScreen == LockScreenContent.FULL
    return NotificationContent(
        kind = NotificationKind.APPROVAL,
        ref = session.ref,
        machineName = machine.localName,
        sessionName = session.displayName,
        detail = detail,
        publicDetail = if (full) detail else null,
        publicDestination = lockScreen != LockScreenContent.HIDDEN,
        actions = if (full) listOf(NotificationAction.ACCEPT, NotificationAction.REFUSE, NotificationAction.OPEN) else listOf(NotificationAction.OPEN),
    )
}

// Notification d'une question de l'agent, d'un dialogue du terminal, d'une fin
// de tour, d'un échec ou d'un fichier reçu. Aucune ne porte de réponse. La
// session affichée à l'écran n'en produit pas (F16-06).
fun eventNotification(
    kind: NotificationKind,
    machine: Machine,
    session: Session,
    detail: String?,
    settings: NotificationSettings,
    lockScreen: LockScreenContent,
    muted: Boolean,
    visible: SessionRef?,
): NotificationContent? {
    val enabled = when (kind) {
        NotificationKind.TURN_ENDED -> settings.turnEnded
        NotificationKind.TURN_FAILED -> settings.turnFailed
        NotificationKind.FILE_RECEIVED -> settings.fileReceived
        NotificationKind.APPROVAL -> settings.approvals
        NotificationKind.QUESTION, NotificationKind.LOCAL_PROMPT -> settings.questions
    }
    if (!enabled || muted || !machine.notificationsEnabled || visible == session.ref) return null
    return NotificationContent(
        kind = kind,
        ref = session.ref,
        machineName = machine.localName,
        sessionName = session.displayName,
        detail = detail,
        publicDetail = if (lockScreen == LockScreenContent.FULL) detail else null,
        publicDestination = lockScreen != LockScreenContent.HIDDEN,
        actions = listOf(NotificationAction.OPEN),
    )
}
