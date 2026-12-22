plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
    id("org.jetbrains.kotlin.plugin.serialization")
    id("io.github.takahirom.roborazzi")
}

// Cœur mobile en Go (façade gomobile), construit hors de ce projet par
// `make aar` à la racine du dépôt, puis copié ici (voir android/README.md).
// Le fichier n'est pas versionné.
val coreAar = file("libs/teskatl.aar")
if (!coreAar.isFile) {
    throw GradleException(
        "Cœur mobile absent : ${coreAar.path}. Construire l'archive avec `make aar` à la racine du dépôt, " +
            "puis la copier : cp build/android/teskatl.aar android/app/libs/ (voir android/README.md).",
    )
}

// Signature de la variante release, hors du dépôt : variables
// d'environnement, ou propriétés Gradle (-P, ~/.gradle/gradle.properties).
// Sans keystore, l'APK release est produit non signé
// (app-release-unsigned.apk) : jamais signé avec la clé de debug.
fun signingValue(env: String, prop: String): String? =
    providers.environmentVariable(env).orNull?.takeIf { it.isNotBlank() }
        ?: (findProperty(prop) as String?)?.takeIf { it.isNotBlank() }

val releaseKeystore = signingValue("TESKATL_ANDROID_KEYSTORE", "teskatl.keystore")
val releaseStorePassword = signingValue("TESKATL_ANDROID_KEYSTORE_PASSWORD", "teskatl.keystorePassword")
val releaseKeyAlias = signingValue("TESKATL_ANDROID_KEY_ALIAS", "teskatl.keyAlias")
// Un keystore PKCS12 (défaut de keytool) n'a qu'un mot de passe.
val releaseKeyPassword = signingValue("TESKATL_ANDROID_KEY_PASSWORD", "teskatl.keyPassword") ?: releaseStorePassword

// Vérifié seulement quand le graphe de tâches produit un APK ou un bundle
// release (assemble, build, bundle...) : une variable qui traîne ne gêne pas
// une construction debug.
val releasePackagingTasks = listOf("packageRelease", "packageReleaseBundle", "signReleaseBundle").map { "$path:$it" }
gradle.taskGraph.whenReady {
    if (releasePackagingTasks.none { hasTask(it) }) {
        return@whenReady
    }
    if (releaseKeystore == null) {
        logger.warn("Pas de keystore (TESKATL_ANDROID_KEYSTORE) : l'APK ou le bundle release sera non signé, voir android/README.md.")
        return@whenReady
    }
    if (!file(releaseKeystore).isFile) {
        throw GradleException("Keystore de signature introuvable : $releaseKeystore (TESKATL_ANDROID_KEYSTORE).")
    }
    if (releaseStorePassword == null || releaseKeyAlias == null) {
        throw GradleException(
            "Signature release incomplète : TESKATL_ANDROID_KEYSTORE est donné, mais il manque " +
                "TESKATL_ANDROID_KEYSTORE_PASSWORD ou TESKATL_ANDROID_KEY_ALIAS (voir android/README.md).",
        )
    }
}

android {
    namespace = "org.teskatl.app"
    compileSdk = 36

    defaultConfig {
        applicationId = "org.teskatl.app"
        minSdk = 26
        targetSdk = 36
        versionCode = (findProperty("versionCode") as String?)?.toInt() ?: 1
        versionName = (findProperty("versionName") as String?) ?: "0.1.0"
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
        // Dépôt factice, sans réseau, au lieu du cœur Go : variante demo.
        buildConfigField("boolean", "DEMO", "false")
    }

    signingConfigs {
        if (releaseKeystore != null) {
            create("release") {
                storeFile = file(releaseKeystore)
                storePassword = releaseStorePassword
                keyAlias = releaseKeyAlias
                keyPassword = releaseKeyPassword
            }
        }
    }

    buildTypes {
        // Démonstration et captures : données fictives, installable à côté
        // de la version réelle.
        create("demo") {
            initWith(getByName("debug"))
            applicationIdSuffix = ".demo"
            matchingFallbacks += "debug"
            buildConfigField("boolean", "DEMO", "true")
        }
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            if (releaseKeystore != null) {
                signingConfig = signingConfigs.getByName("release")
            }
        }
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    testOptions {
        unitTests {
            // Robolectric et Roborazzi lisent les ressources de l'application.
            isIncludeAndroidResources = true
            all { it.systemProperty("robolectric.pixelCopyRenderMode", "hardware") }
        }
    }
}

// Captures d'écran de référence, versionnées : ./gradlew recordRoborazziDebug.
roborazzi {
    outputDir.set(file("src/test/screenshots"))
}

dependencies {
    implementation(files(coreAar))
    implementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.9.0")
    implementation("androidx.datastore:datastore:1.1.7")
    val composeBom = platform("androidx.compose:compose-bom:2025.12.00")
    implementation(composeBom)
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.ui:ui-tooling-preview")
    implementation("androidx.activity:activity-compose:1.11.0")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.9.4")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.9.4")
    implementation("androidx.lifecycle:lifecycle-process:2.9.4")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")

    // Lecture du QR code d'appairage : CameraX et ZXing, sans services Google.
    implementation("androidx.camera:camera-camera2:1.5.0")
    implementation("androidx.camera:camera-lifecycle:1.5.0")
    implementation("androidx.camera:camera-view:1.5.0")
    implementation("com.google.zxing:core:3.5.3")

    debugImplementation("androidx.compose.ui:ui-tooling")
    debugImplementation("androidx.compose.ui:ui-test-manifest")

    // Tests JVM : ViewModels, logique d'état, captures d'écran.
    testImplementation("junit:junit:4.13.2")
    testImplementation("androidx.test.ext:junit:1.2.1")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.10.2")
    testImplementation("org.robolectric:robolectric:4.18.1")
    testImplementation(composeBom)
    testImplementation("androidx.compose.ui:ui-test-junit4")
    testImplementation("io.github.takahirom.roborazzi:roborazzi:1.82.0")
    testImplementation("io.github.takahirom.roborazzi:roborazzi-compose:1.82.0")
    testImplementation("io.github.takahirom.roborazzi:roborazzi-junit-rule:1.82.0")
}
