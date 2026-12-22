package org.teskatl.app

import java.time.Instant
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.CoreHealth
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.RelayAddress
import org.teskatl.app.model.Settings
import org.teskatl.app.ui.settings.RelaysViewModel

@OptIn(ExperimentalCoroutinesApi::class)
class RelaysTest {
    private val t0 = Instant.parse("2026-12-21T10:00:00Z")
    private val main = StandardTestDispatcher()
    private val site = "https://relay.example.org"
    private val direct = "/dns4/r.example.org/tcp/4002/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB"
    private val found = RelayAddress(site, site = true, relays = listOf(direct), rendezvous = listOf(direct), fetchedAt = t0, checkedAt = t0)

    @Before
    fun setUp() = Dispatchers.setMain(main)

    @After
    fun tearDown() = Dispatchers.resetMain()

    private inner class Repo(base: TeskatlRepository) : TeskatlRepository by base {
        override val settings = MutableStateFlow(Settings())
        var known = emptyList<RelayAddress>()
        var answer = found
        var gate: CompletableDeferred<Unit>? = null
        val health = MutableStateFlow<CoreHealth>(CoreHealth.Ready)
        override val coreHealth = health
        var saving: CompletableDeferred<Unit>? = null
        var full = false
        override val unusedRelays = MutableStateFlow(emptySet<String>())
        var running = 0
        var most = 0
        val asked = mutableListOf<String>()
        override suspend fun updateSettings(transform: (Settings) -> Settings) {
            saving?.await()
            if (full) throw java.io.IOException("plus de place")
            settings.update(transform)
        }
        override suspend fun relays() = known
        override suspend fun resolveRelay(address: String): RelayAddress {
            asked += address
            if (health.value != CoreHealth.Ready) return RelayAddress(address, site = true, failure = Failure.Known(FailureCode.CLOSED), checked = false)
            val a = answer
            most = maxOf(most, ++running)
            gate?.await()
            running--
            return a
        }
    }

    private fun TestScope.repo() = Repo(FakeTeskatlRepository(backgroundScope, clock = { t0 }))
    private fun TestScope.settle() {
        advanceTimeBy(1)
        runCurrent()
    }
    private fun failed(code: FailureCode, site: Boolean = true, fetched: Instant? = null) =
        found.copy(site = site, relays = emptyList(), rendezvous = emptyList(), fetchedAt = fetched, failure = Failure.Known(code))

    // La forme canonique va dans les deux listes ; la même adresse redonnée
    // autrement ne fait pas de doublon.
    @Test
    fun addressIsReadThenKeptForBothUses() = runTest(main) {
        val r = repo()
        val vm = RelaysViewModel(r)
        settle()
        repeat(2) {
            vm.edit(" relay.example.org ")
            vm.add()
            settle()
            assertEquals(listOf(site), r.settings.value.relays)
            assertEquals(listOf(site), r.settings.value.rendezvous)
            assertEquals("", vm.state.value.input)
            assertEquals(found, vm.state.value.rows.single().info)
        }
        assertEquals("relay.example.org", r.asked.first())
    }

    @Test
    fun failureIsShownAndOnlyASiteCanBeKept() = runTest(main) {
        val r = repo()
        val vm = RelaysViewModel(r)
        settle()
        r.answer = failed(FailureCode.RELAY_BAD_ADDRESS, site = false)
        vm.edit("http://x")
        vm.add()
        settle()
        assertTrue(vm.state.value.refused!!.malformed)
        assertFalse(vm.state.value.canAddAnyway)
        vm.addAnyway()
        settle()
        assertTrue(r.settings.value.relays.isEmpty())

        // Hors ligne : l'adresse peut servir plus tard.
        r.answer = failed(FailureCode.RELAY_NO_ANSWER)
        vm.edit(site)
        settle()
        assertEquals(null, vm.state.value.refused)
        vm.add()
        settle()
        assertTrue(r.settings.value.relays.isEmpty())
        assertTrue(vm.state.value.canAddAnyway)
        vm.addAnyway()
        settle()
        assertEquals(listOf(site), r.settings.value.relays)
        assertEquals(FailureCode.RELAY_NO_ANSWER.wire, vm.state.value.rows.single().info!!.failure!!.code)
    }

    // Modifier la saisie abandonne la lecture : sa réponse n'ajoute rien.
    @Test
    fun editedInputDropsTheReading() = runTest(main) {
        val r = repo()
        val vm = RelaysViewModel(r)
        settle()
        r.gate = CompletableDeferred()
        vm.edit(site)
        vm.add()
        settle()
        assertTrue(vm.state.value.adding)
        assertFalse(vm.state.value.canAdd)
        vm.edit("$site/x")
        r.gate!!.complete(Unit)
        settle()
        assertTrue(r.settings.value.relays.isEmpty())
        assertEquals("$site/x", vm.state.value.input)
        assertFalse(vm.state.value.adding)
    }

    // Réglages d'avant : montrés tels quels, sans rien réécrire ; seul ce que
    // le cœur n'a pas lu est demandé.
    @Test
    fun existingSettingsAreShownUntouched() = runTest(main) {
        val r = repo()
        val old = "/ip4/203.0.113.5/tcp/4001/p2p/12D3KooWMwj8MJgBpGPDyTWaeVhhBdNH8HLfyVm9Na8TNZwqGAhB"
        val before = Settings(rendezvous = listOf(old, site), relays = listOf(direct, site))
        r.settings.value = before
        r.known = listOf(RelayAddress(direct, false, relays = listOf(direct)), RelayAddress(old, false, rendezvous = listOf(old)), RelayAddress(site, true))
        val vm = RelaysViewModel(r)
        settle()
        assertEquals(before, r.settings.value)
        assertEquals(listOf(site), r.asked)
        assertEquals(listOf(Triple(direct, true, false), Triple(site, true, true), Triple(old, false, true)), vm.state.value.rows.map { Triple(it.address, it.relay, it.rendezvous) })
        vm.remove(site)
        settle()
        assertEquals(listOf(direct) to listOf(old), r.settings.value.relays to r.settings.value.rendezvous)
    }

    // Cœur indisponible : l'adresse peut être ajoutée quand même, et tout est
    // vérifié dès qu'il est prêt.
    @Test
    fun uncheckedAddressesAreCheckedOnceTheCoreIsReady() = runTest(main) {
        val r = repo()
        r.health.value = CoreHealth.Unavailable(1, t0)
        r.settings.value = Settings(rendezvous = listOf(site), relays = listOf(site))
        val vm = RelaysViewModel(r)
        settle()
        assertFalse(vm.state.value.rows.single().info!!.checked)
        vm.edit("autre.example.org")
        vm.add()
        settle()
        assertTrue(vm.state.value.canAddAnyway)
        vm.addAnyway()
        settle()
        assertEquals(listOf(site, "autre.example.org"), r.settings.value.relays)

        r.answer = found.copy(address = "https://autre.example.org")
        r.health.value = CoreHealth.Ready
        settle()
        assertTrue(vm.state.value.rows.all { it.info!!.checked && !it.checking })
        // Gardée sans vérification, l'adresse prend sa forme canonique.
        assertEquals("https://autre.example.org", r.settings.value.relays.last())
        assertEquals(r.settings.value.relays, r.settings.value.rendezvous)
    }

    // Une saisie restée en attente est vérifiée, puis ajoutée.
    @Test
    fun uncheckedInputIsTakenUpOnceTheCoreIsReady() = runTest(main) {
        val r = repo()
        r.health.value = CoreHealth.Unavailable(1, t0)
        val vm = RelaysViewModel(r)
        vm.edit(site)
        vm.add()
        settle()
        assertFalse(vm.state.value.refused!!.checked)
        r.health.value = CoreHealth.Ready
        settle()
        assertEquals(listOf(site), r.settings.value.relays)
        assertEquals("", vm.state.value.input)
    }

    // Écriture impossible : rien n'est annoncé comme réglé, et la saisie
    // peut repartir.
    @Test
    fun failedSaveIsSaidAndCanBeRetried() = runTest(main) {
        val r = repo()
        val vm = RelaysViewModel(r)
        settle()
        r.full = true
        vm.edit(site)
        vm.add()
        settle()
        assertTrue(vm.state.value.notSaved)
        assertTrue(vm.state.value.canAdd)
        assertEquals(site, vm.state.value.input)
        assertTrue(vm.state.value.rows.isEmpty())
        r.full = false
        vm.add()
        settle()
        assertFalse(vm.state.value.notSaved)
        assertEquals(listOf(site), r.settings.value.relays)
        r.full = true
        vm.remove(site)
        settle()
        assertTrue(vm.state.value.notSaved)
        assertEquals(site, vm.state.value.rows.single().address)
    }

    // Le site répond, mais le cœur n'en veut pas : la ligne le dit.
    @Test
    fun unusedAddressIsMarked() = runTest(main) {
        val r = repo()
        r.settings.value = Settings(rendezvous = listOf(site), relays = listOf(site))
        r.unusedRelays.value = setOf(site)
        val vm = RelaysViewModel(r)
        settle()
        assertTrue(vm.state.value.rows.single().unused)
    }

    @Test
    fun addAnywayIsSentOnce() = runTest(main) {
        val r = repo()
        val vm = RelaysViewModel(r)
        settle()
        r.answer = failed(FailureCode.RELAY_NO_ANSWER)
        vm.edit(site)
        vm.add()
        settle()
        r.saving = CompletableDeferred()
        vm.addAnyway()
        settle()
        assertTrue(vm.state.value.adding)
        assertFalse(vm.state.value.canAdd || vm.state.value.canAddAnyway)
        r.saving!!.complete(Unit)
        settle()
        assertFalse(vm.state.value.adding)
        assertEquals(listOf(site), r.settings.value.relays)
    }

    // Beaucoup de sites jamais lus : quelques lectures à la fois.
    @Test
    fun fewSitesAreReadAtOnce() = runTest(main) {
        val r = repo()
        val sites = (1..8).map { "https://r$it.example.org" }
        r.settings.value = Settings(rendezvous = sites, relays = sites)
        r.answer = failed(FailureCode.RELAY_NO_ANSWER)
        r.gate = CompletableDeferred()
        RelaysViewModel(r)
        settle()
        assertEquals(3, r.most)
        r.gate!!.complete(Unit)
        settle()
        assertEquals(8, r.asked.size)
    }

    // La démonstration accepte ce que le cœur accepte.
    @Test
    fun demoReadsAddressesLikeTheCore() = runTest(main) {
        val demo = FakeTeskatlRepository(backgroundScope, clock = { t0 })
        for ((typed, kept) in listOf(
            "HTTPS://Relay.example.org/" to site, "relay.example.org" to site,
            "https://host.example:8443/x" to "https://host.example:8443/x", "relay.example.org:443" to site,
            "localhost" to "https://localhost", "https://[2001:DB8::1]:8443" to "https://[2001:db8::1]:8443",
        )) assertEquals(kept, demo.resolveRelay(typed).address)
        for (typed in listOf("", "http://relay.example.org", "relais", "https://a b", "https://x.example?q=1", "https://x.example:0", "https://x.example:70000")) assertTrue(typed, demo.resolveRelay(typed).malformed)
    }

    @Test
    fun failedSiteIsReadAgainOnDemand() = runTest(main) {
        val r = repo()
        r.settings.value = Settings(rendezvous = listOf(site), relays = listOf(site))
        r.known = listOf(failed(FailureCode.RELAY_NO_ANSWER, fetched = t0))
        val vm = RelaysViewModel(r)
        settle()
        assertTrue(r.asked.isEmpty())
        vm.check(site)
        settle()
        assertEquals(null, vm.state.value.rows.single().info!!.failure)
        assertFalse(vm.state.value.rows.single().checking)
    }
}
