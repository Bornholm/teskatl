package org.teskatl.app

import android.net.NetworkCapabilities
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowNetwork
import org.robolectric.shadows.ShadowNetworkCapabilities
import org.teskatl.app.model.NetworkState

// L'état du réseau suit les capacités du réseau par défaut : un réseau
// disponible sans accès à Internet (portail captif, réseau local seul)
// laisse l'application hors ligne.
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class NetworkCallbackTest {
    private val network = ShadowNetwork.newInstance(7)

    private fun caps(internet: Boolean): NetworkCapabilities = ShadowNetworkCapabilities.newInstance().also {
        if (internet) shadowOf(it).addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
    }

    @Test
    fun followsInternetCapability() {
        val seen = mutableListOf<NetworkState>()
        val cb = NetworkStateCallback { seen += it }
        cb.onAvailable(network)
        // onAvailable seul ne dit rien de l'accès à Internet.
        assertEquals(emptyList<NetworkState>(), seen)
        cb.onCapabilitiesChanged(network, caps(internet = false))
        assertEquals(listOf(NetworkState.OFFLINE), seen)
        cb.onCapabilitiesChanged(network, caps(internet = true))
        assertEquals(listOf(NetworkState.OFFLINE, NetworkState.ONLINE), seen)
        cb.onCapabilitiesChanged(network, caps(internet = false))
        cb.onLost(network)
        assertEquals(listOf(NetworkState.OFFLINE, NetworkState.ONLINE, NetworkState.OFFLINE, NetworkState.OFFLINE), seen)
    }
}
