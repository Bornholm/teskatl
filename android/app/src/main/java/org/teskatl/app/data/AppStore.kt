package org.teskatl.app.data

import androidx.datastore.core.CorruptionException
import androidx.datastore.core.DataStore
import androidx.datastore.core.DataStoreFactory
import androidx.datastore.core.Serializer
import androidx.datastore.core.handlers.ReplaceFileCorruptionHandler
import java.io.File
import java.io.InputStream
import java.io.OutputStream
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import org.teskatl.app.data.core.WireJson
import org.teskatl.app.model.LockScreenContent
import org.teskatl.app.model.NotificationSettings
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.Settings
import org.teskatl.app.model.ThemeChoice
import org.teskatl.app.updates.Release

// Données propres à l'application, que le cœur ne garde pas : réglages,
// brouillons, notifications coupées par machine. Elles sont écrites dans un
// fichier JSON privé, par DataStore.
@Serializable
data class AppData(
    @SerialName("settings") val settings: StoredSettings = StoredSettings(),
    // Brouillons, par session (clé de [key]).
    @SerialName("drafts") val drafts: Map<String, String> = emptyMap(),
    // Machines dont les notifications sont coupées.
    @SerialName("muted_machines") val mutedMachines: Set<String> = emptySet(),
    // L'autorisation de notifier a déjà été demandée (Android 13 et plus) :
    // elle ne l'est plus d'elle-même, le réglage reste accessible.
    @SerialName("notification_permission_asked") val notificationPermissionAsked: Boolean = false,
    // Le dernier démarrage avec le téléphone a été refusé par Android.
    @SerialName("boot_start_refused") val bootStartRefused: Boolean = false,
    // Identifiants des dernières décisions prises sur ce téléphone
    // (approbations, interruptions) : une décision relue dans l'historique
    // après un redémarrage reste « de ce téléphone ».
    @SerialName("own_decisions") val ownDecisions: List<String> = emptyList(),
    // Modèles choisis depuis ce téléphone, par machine et agent.
    @SerialName("recent_models") val recentModels: Map<String, List<StoredModel>> = emptyMap(),
    // Réponses en cours de saisie, par session et questionnaire.
    @SerialName("question_drafts") val questionDrafts: Map<String, QuestionDraft> = emptyMap(),
    // Dernière version publiée, d'après GitHub, et date de la réponse.
    @SerialName("latest_release") val latestRelease: Release? = null,
    @SerialName("update_checked_at") val updateCheckedAt: Long = 0,
    // Version remise à plus tard.
    @SerialName("postponed_update") val postponedUpdate: String = "",
)

// De quoi montrer un modèle récent avant que la machine ait répondu.
@Serializable
data class StoredModel(
    @SerialName("id") val id: String,
    @SerialName("name") val name: String = id,
    @SerialName("provider") val provider: String = "",
)

@Serializable
data class StoredSettings(
    @SerialName("theme") val theme: String = ThemeChoice.DARK.name,
    @SerialName("notify_approvals") val notifyApprovals: Boolean = true,
    @SerialName("notify_turn_ended") val notifyTurnEnded: Boolean = true,
    @SerialName("notify_file_received") val notifyFileReceived: Boolean = false,
    @SerialName("notify_turn_failed") val notifyTurnFailed: Boolean = true,
    @SerialName("notify_questions") val notifyQuestions: Boolean = true,
    @SerialName("lock_screen") val lockScreen: String = LockScreenContent.REDUCED.name,
    @SerialName("auto_download_limit") val autoDownloadLimit: Long = 10_000_000L,
    @SerialName("muted_sessions") val mutedSessions: Set<String> = emptySet(),
    @SerialName("device_name") val deviceName: String = "",
    @SerialName("rendezvous") val rendezvous: List<String> = emptyList(),
    @SerialName("relays") val relays: List<String> = emptyList(),
    @SerialName("keep_in_background") val keepInBackground: Boolean = true,
    @SerialName("start_at_boot") val startAtBoot: Boolean = true,
    @SerialName("wrap_lines") val wrapLines: Boolean = true,
    @SerialName("check_updates") val checkUpdates: Boolean = true,
) {
    fun toSettings() = Settings(
        theme = ThemeChoice.entries.firstOrNull { it.name == theme } ?: ThemeChoice.DARK,
        notifications = NotificationSettings(notifyApprovals, notifyTurnEnded, notifyFileReceived, notifyTurnFailed, notifyQuestions),
        lockScreen = LockScreenContent.entries.firstOrNull { it.name == lockScreen } ?: LockScreenContent.REDUCED,
        autoDownloadLimit = autoDownloadLimit,
        mutedSessions = mutedSessions.mapNotNull(::refOf).toSet(),
        deviceName = deviceName,
        rendezvous = rendezvous,
        relays = relays,
        keepInBackground = keepInBackground,
        startAtBoot = startAtBoot,
        wrapLines = wrapLines,
        checkUpdates = checkUpdates,
    )

    companion object {
        fun of(s: Settings) = StoredSettings(
            theme = s.theme.name,
            notifyApprovals = s.notifications.approvals,
            notifyTurnEnded = s.notifications.turnEnded,
            notifyFileReceived = s.notifications.fileReceived,
            notifyTurnFailed = s.notifications.turnFailed,
            notifyQuestions = s.notifications.questions,
            lockScreen = s.lockScreen.name,
            autoDownloadLimit = s.autoDownloadLimit,
            mutedSessions = s.mutedSessions.map(::key).toSet(),
            deviceName = s.deviceName.trim(),
            rendezvous = s.rendezvous.map { it.trim() }.filter { it.isNotEmpty() }.distinct(),
            relays = s.relays.map { it.trim() }.filter { it.isNotEmpty() }.distinct(),
            keepInBackground = s.keepInBackground,
            startAtBoot = s.startAtBoot,
            wrapLines = s.wrapLines,
            checkUpdates = s.checkUpdates,
        )
    }
}

// Clé d'une session : identifiants de la machine et de la session, séparés
// par un caractère qu'aucun des deux ne contient.
private const val SEP = '\n'

private const val MAX_QUESTION_DRAFTS = 20
private const val MAX_RECENT_MODELS = 5

fun key(ref: SessionRef) = ref.machineId + SEP + ref.sessionId

fun refOf(k: String): SessionRef? {
    val i = k.indexOf(SEP)
    return if (i <= 0 || i == k.lastIndex) null else SessionRef(k.substring(0, i), k.substring(i + 1))
}

object AppDataSerializer : Serializer<AppData> {
    override val defaultValue = AppData()

    override suspend fun readFrom(input: InputStream): AppData = try {
        WireJson.decodeFromString(AppData.serializer(), input.readBytes().decodeToString())
    } catch (e: SerializationException) {
        throw CorruptionException("données de l'application illisibles", e)
    } catch (e: IllegalArgumentException) {
        throw CorruptionException("données de l'application illisibles", e)
    }

    override suspend fun writeTo(t: AppData, output: OutputStream) {
        output.write(WireJson.encodeToString(AppData.serializer(), t).encodeToByteArray())
    }
}

class AppStore(private val store: DataStore<AppData>) {
    val data: Flow<AppData> = store.data

    val settings: Flow<Settings> = store.data.map { it.settings.toSettings() }.distinctUntilChanged()

    val mutedMachines: Flow<Set<String>> = store.data.map { it.mutedMachines }.distinctUntilChanged()

    fun draft(ref: SessionRef): Flow<String> = store.data.map { it.drafts[key(ref)].orEmpty() }.distinctUntilChanged()

    suspend fun saveDraft(ref: SessionRef, text: String) {
        store.updateData { d -> d.copy(drafts = if (text.isEmpty()) d.drafts - key(ref) else d.drafts + (key(ref) to text)) }
    }

    fun questionDraft(ref: SessionRef, id: String): Flow<QuestionDraft> =
        store.data.map { it.questionDrafts[key(ref) + SEP + id] ?: QuestionDraft() }.distinctUntilChanged()

    fun recentModels(machineId: String, agent: String): Flow<List<StoredModel>> =
        store.data.map { it.recentModels[machineId + SEP + agent].orEmpty() }.distinctUntilChanged()

    suspend fun addRecentModel(machineId: String, agent: String, model: StoredModel) {
        val k = machineId + SEP + agent
        store.updateData { d ->
            d.copy(recentModels = d.recentModels + (k to (listOf(model) + d.recentModels[k].orEmpty().filterNot { it.id == model.id }).take(MAX_RECENT_MODELS)))
        }
    }

    // Un brouillon vide est retiré ; seuls les derniers sont gardés, un
    // questionnaire clos sans être rouvert laisse le sien.
    suspend fun saveQuestionDraft(ref: SessionRef, id: String, draft: QuestionDraft?) {
        val k = key(ref) + SEP + id
        store.updateData { d ->
            val rest = d.questionDrafts - k
            d.copy(questionDrafts = if (draft == null || draft.isEmpty) rest else (rest + (k to draft)).entries.toList().takeLast(MAX_QUESTION_DRAFTS).associate { it.toPair() })
        }
    }

    suspend fun update(transform: (AppData) -> AppData) {
        store.updateData(transform)
    }

    suspend fun updateSettings(transform: (Settings) -> Settings) {
        store.updateData { d -> d.copy(settings = StoredSettings.of(transform(d.settings.toSettings()))) }
    }

    suspend fun setMachineNotifications(machineId: String, enabled: Boolean) {
        store.updateData { d -> d.copy(mutedMachines = if (enabled) d.mutedMachines - machineId else d.mutedMachines + machineId) }
    }

    // Retire tout ce qui concerne une machine oubliée.
    suspend fun forgetMachine(machineId: String) {
        store.updateData { d ->
            d.copy(
                drafts = d.drafts.filterKeys { refOf(it)?.machineId != machineId },
                recentModels = d.recentModels.filterKeys { it.substringBefore(SEP) != machineId },
                questionDrafts = d.questionDrafts.filterKeys { refOf(it)?.machineId != machineId },
                mutedMachines = d.mutedMachines - machineId,
                settings = d.settings.copy(mutedSessions = d.settings.mutedSessions.filterTo(HashSet()) { refOf(it)?.machineId != machineId }),
            )
        }
    }

    suspend fun clearDrafts() {
        store.updateData { it.copy(drafts = emptyMap(), questionDrafts = emptyMap()) }
    }

    companion object {
        // Un fichier illisible est remplacé par les valeurs par défaut,
        // plutôt que d'empêcher l'application de démarrer.
        fun create(file: File, scope: CoroutineScope): AppStore = AppStore(
            DataStoreFactory.create(
                serializer = AppDataSerializer,
                corruptionHandler = ReplaceFileCorruptionHandler { AppData() },
                scope = scope,
                produceFile = { file },
            ),
        )
    }
}
