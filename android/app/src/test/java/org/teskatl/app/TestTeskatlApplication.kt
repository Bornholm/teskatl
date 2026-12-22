package org.teskatl.app

import org.teskatl.app.data.TeskatlRepository

// Application des tests Robolectric : le dépôt factice, sans cœur natif.
class TestTeskatlApplication : TeskatlApplication() {
    override fun createRepository(): TeskatlRepository = demoRepository()
}
