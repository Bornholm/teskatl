package org.teskatl.app.ui.pairing

import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotSame
import org.junit.Assert.assertTrue
import org.junit.Test

// Chaque passage de l'effet de la caméra a son propre exécuteur, arrêté à
// la fin de ce passage ; une caméra prête après la fin n'est pas liée.
class ScanSessionTest {
    @Test
    fun eachSessionOwnsItsExecutor() {
        val first = ScanSession()
        val e1 = first.executor
        assertTrue(first.bind { })
        first.close()
        assertTrue(e1.isShutdown)
        // Le fournisseur de caméra répond après la fin : rien n'est lié.
        var bound = false
        assertFalse(first.bind { bound = true })
        assertFalse(bound)

        // Changement de cycle de vie : un nouvel exécuteur, utilisable.
        val second = ScanSession()
        assertNotSame(e1, second.executor)
        assertFalse(second.executor.isShutdown)
        second.executor.execute { }
        second.close()
    }
}
