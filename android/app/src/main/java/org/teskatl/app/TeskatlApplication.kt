package org.teskatl.app

import android.app.Application
import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.NetworkState

// TeskatlApplication tient le dépôt. Tant que la façade gomobile n'existe
// pas, c'est le dépôt factice, branché sur l'état réel du réseau : le mode
// avion fait passer l'application hors ligne.
class TeskatlApplication : Application() {
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    lateinit var repository: TeskatlRepository
        private set

    override fun onCreate() {
        super.onCreate()
        repository = FakeTeskatlRepository(scope, filesDir = filesDir, network = networkState(this)).also { it.start() }
    }

    companion object {
        fun from(context: Context) = context.applicationContext as TeskatlApplication
    }
}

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
