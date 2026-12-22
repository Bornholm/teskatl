plugins {
    id("com.android.application") version "9.4.1" apply false
    // Même version que le Kotlin intégré à AGP 9.
    id("org.jetbrains.kotlin.plugin.compose") version "2.2.10" apply false
    id("org.jetbrains.kotlin.plugin.serialization") version "2.2.10" apply false
    id("io.github.takahirom.roborazzi") version "1.82.0" apply false
}
