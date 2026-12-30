package org.teskatl.app

import android.app.Application
import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.wifi.WifiManager
import android.os.Build
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import java.io.File
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.onEach
import org.teskatl.app.data.AppStore
import org.teskatl.app.data.GoTeskatlRepository
import org.teskatl.app.data.Reach
import org.teskatl.app.data.core.WireJson
import org.teskatl.app.data.core.WireOptions
import org.teskatl.app.data.core.openCore
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.NetworkState
import org.teskatl.app.background.Background
import org.teskatl.app.background.LinkService
import org.teskatl.app.notifications.AndroidNotifications
import org.teskatl.app.notifications.Notifier
import org.teskatl.app.updates.Updates
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.shareIn
import kotlinx.coroutines.launch

// TeskatlApplication tient le dépôt : le cœur Go (façade gomobile), ou le
// dépôt factice dans la variante demo. L'un et l'autre suivent l'état réel
// du réseau ; le cœur suit aussi le passage au premier plan.
open class TeskatlApplication : Application() {
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    lateinit var repository: TeskatlRepository
        private set

    // Données de l'application (réglages, brouillons), avec le cœur Go.
    var store: AppStore? = null
        private set

    // Notifications et service d'arrière-plan, avec le cœur Go seulement :
    // la variante demo et les tests n'en ont pas.
    var notifier: Notifier? = null
        private set
    var background: Background? = null
        private set

    // Nouvelles versions, sur une version publiée seulement : une
    // construction locale garde le versionCode 1.
    var updates: Updates? = null
        private set

    // Premier plan de l'application, partagé par le cœur et le service.
    private val foreground: Flow<Boolean> by lazy { foregroundState().shareIn(scope, SharingStarted.Eagerly, replay = 1) }

    override fun onCreate() {
        super.onCreate()
        repository = createRepository()
        if (repository is GoTeskatlRepository) startBackground()
    }

    private fun startBackground() {
        notifier = Notifier(repository, scope, AndroidNotifications(this)).also { it.start() }
        background = Background(this, repository, scope, foreground).also { it.start() }
        // Une ouverture efface l'avis d'un arrêt imposé (le suivi reprend),
        // et montre la notification permanente si l'autorisation de
        // notifier a été donnée depuis les réglages d'Android.
        scope.launch {
            foreground.filter { it }.collect {
                LinkService.clearStopped(this@TeskatlApplication)
                LinkService.refresh(this@TeskatlApplication)
            }
        }
        val code = BuildConfig.VERSION_CODE
        store?.takeIf { code > 1 }?.let { s ->
            updates = Updates(s, scope, foreground, File(cacheDir, "updates"), code, installable = { Updates.isNewerApk(this, it, code) }).also { it.start() }
        }
    }

    protected open fun createRepository(): TeskatlRepository =
        if (BuildConfig.DEMO) demoRepository() else coreRepository()

    protected fun demoRepository(): TeskatlRepository =
        FakeTeskatlRepository(scope, filesDir = filesDir, network = networkState(this)).also { it.start() }

    private fun coreRepository(): TeskatlRepository {
        val store = AppStore.create(File(filesDir, "app-data.json"), CoroutineScope(SupervisorJob() + Dispatchers.IO))
        this.store = store
        val foreground = foreground.onEach { multicast(it) }
        // Lues une fois, hors du fil principal, à la première ouverture.
        val options by lazy { coreOptions() }
        return GoTeskatlRepository(
            scope, store, BuildConfig.VERSION_NAME, defaultDeviceName(),
            networkState(this), foreground, filesDir = filesDir,
            extraReach = { Reach(options.rendezvous.orEmpty(), options.relays.orEmpty()) },
        ) { name, reach, listener ->
            openCore(File(filesDir, "core").absolutePath, name, options.copy(rendezvous = reach.rendezvous.ifEmpty { null }, relays = reach.relays.ifEmpty { null }), listener)
        }.also { it.start() }
    }

    // Options du cœur. Les serveurs de rendez-vous viennent des réglages ;
    // un fichier files/core-options.json (objet options de mobile/SCHEMA.md),
    // facultatif, sert aux essais : il complète les valeurs par défaut.
    private fun coreOptions(): WireOptions {
        val base = WireOptions(appVersion = BuildConfig.VERSION_NAME, logLevel = if (BuildConfig.DEBUG) "info" else "warn")
        val file = File(filesDir, "core-options.json")
        if (!file.isFile) return base
        val o = runCatching { WireJson.decodeFromString(WireOptions.serializer(), file.readText()) }.getOrNull() ?: return base
        return o.copy(appVersion = base.appVersion, logLevel = o.logLevel ?: base.logLevel)
    }

    // La découverte des machines sur le réseau local (mDNS) reçoit des
    // paquets multicast, que le Wi-Fi filtre sans ce verrou. Il n'est tenu
    // qu'au premier plan.
    private var multicastLock: WifiManager.MulticastLock? = null

    private fun multicast(foreground: Boolean) {
        val lock = multicastLock ?: runCatching {
            getSystemService(WifiManager::class.java)?.createMulticastLock("teskatl-mdns")?.apply { setReferenceCounted(false) }
        }.getOrNull()?.also { multicastLock = it } ?: return
        runCatching { if (foreground) lock.acquire() else lock.release() }
    }

    companion object {
        fun from(context: Context) = context.applicationContext as TeskatlApplication
    }
}

// Nom proposé par défaut aux machines : le modèle du téléphone.
fun defaultDeviceName(): String = listOf(Build.MANUFACTURER.orEmpty(), Build.MODEL.orEmpty())
    .let { (maker, model) ->
        if (maker.isBlank() || maker.equals("unknown", ignoreCase = true) || model.startsWith(maker, ignoreCase = true)) model else "$maker $model"
    }
    .replaceFirstChar { it.uppercase() }
    .trim()
    .ifBlank { "Android" }

// Premier plan de l'application, d'après le cycle de vie du processus.
private fun foregroundState(): Flow<Boolean> = callbackFlow {
    val lifecycle = ProcessLifecycleOwner.get().lifecycle
    val observer = object : DefaultLifecycleObserver {
        override fun onStart(owner: LifecycleOwner) {
            trySend(true)
        }

        override fun onStop(owner: LifecycleOwner) {
            trySend(false)
        }
    }
    lifecycle.addObserver(observer)
    awaitClose { lifecycle.removeObserver(observer) }
}.distinctUntilChanged()

private fun networkState(context: Context): Flow<NetworkState> = callbackFlow {
    val cm = context.getSystemService(ConnectivityManager::class.java)
    fun current(): NetworkState {
        val caps = cm.getNetworkCapabilities(cm.activeNetwork)
        return if (caps?.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET) == true) NetworkState.ONLINE else NetworkState.OFFLINE
    }
    val callback = NetworkStateCallback { trySend(it) }
    trySend(current())
    cm.registerDefaultNetworkCallback(callback)
    awaitClose { cm.unregisterNetworkCallback(callback) }
}.distinctUntilChanged()

// Suivi du réseau par défaut. Depuis Android 8, onAvailable est toujours
// suivi de onCapabilitiesChanged, qui porte des capacités à jour : c'est là
// que se décide l'état, d'après NET_CAPABILITY_INTERNET. La documentation
// déconseille d'interroger le gestionnaire dans onAvailable (course).
// onLost signifie qu'il n'y a plus de réseau par défaut.
class NetworkStateCallback(private val emit: (NetworkState) -> Unit) : ConnectivityManager.NetworkCallback() {
    override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
        emit(if (caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)) NetworkState.ONLINE else NetworkState.OFFLINE)
    }

    override fun onLost(network: Network) {
        emit(NetworkState.OFFLINE)
    }
}
