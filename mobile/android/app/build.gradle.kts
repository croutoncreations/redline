import java.util.Base64

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.serialization")
}

// The environment path is consumed in place: the owner's client config never
// needs to be copied into this checkout, even temporarily.
val externalGoogleServices = System.getenv("REDLINE_GOOGLE_SERVICES_JSON")?.takeIf { it.isNotBlank() }
val googleServicesFile = externalGoogleServices?.let { file(it) } ?: file("google-services.json")
if (externalGoogleServices != null && !googleServicesFile.isFile) {
    throw GradleException("REDLINE_GOOGLE_SERVICES_JSON must point to an existing client config")
}
val pushEnabled = googleServicesFile.isFile
if (pushEnabled) {
    apply(plugin = "com.google.gms.google-services")
    afterEvaluate {
        tasks.withType<com.google.gms.googleservices.GoogleServicesTask>().configureEach {
            googleServicesJsonFiles.set(listOf(googleServicesFile))
        }
    }
}

android {
    // Share the synthetic desktop responses with the iOS offline demo.
    sourceSets.getByName("main").resources.srcDir("../../ios/Sources/RedlineMobileKit/Fixtures")

    namespace = "com.croutoncreations.redline"
    compileSdk = 36

    defaultConfig {
        applicationId = "com.croutoncreations.redline"
        // Matches the -androidapi passed to gomobile in
        // scripts/build-mobile-core.sh.
        minSdk = 26
        // Google Play requires targetSdk 36 for new apps after Aug 31 2026;
        // compileSdk is bumped to match above, per Android convention.
        targetSdk = 36
        // CI supplies a real build number per release (the Play internal
        // track requires a strictly increasing versionCode); local and PR
        // builds fall back to 1, which is fine because they are never
        // uploaded anywhere versionCode monotonicity matters.
        versionCode = (System.getenv("REDLINE_ANDROID_VERSION_CODE") ?: "1").toInt()
        // Matches how the macOS release is versioned (REDLINE_VERSION in
        // scripts/build-macos-app.sh): the git tag drives both.
        versionName = System.getenv("REDLINE_VERSION") ?: "0.1.0-dev"
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
        buildConfigField("boolean", "PUSH_ENABLED", pushEnabled.toString())
        // Allow local builds to opt out of the synthetic hosted environment.
        buildConfigField("boolean", "HOSTED_DEMO", (System.getenv("REDLINE_ANDROID_HOSTED_DEMO") != "false").toString())
        // Personal and internal-track builds can show every desktop account.
        // Off unless asked for, so a production build cannot include it by accident.
        buildConfigField("boolean", "FULL_VIEW", (System.getenv("REDLINE_ANDROID_FULL_VIEW") == "true").toString())
        manifestPlaceholders["pushEnabled"] = pushEnabled.toString()
    }

    // Populated only when every credential is present, so an unsigned local
    // or PR build is unaffected -- there is deliberately no committed
    // keystore, and a partially configured signing block would fail the
    // build with a confusing missing-alias error rather than a clear one.
    val releaseKeystoreBase64 = System.getenv("REDLINE_ANDROID_KEYSTORE_B64")
    val releaseKeystorePassword = System.getenv("REDLINE_ANDROID_KEYSTORE_PASSWORD")
    val releaseKeyAlias = System.getenv("REDLINE_ANDROID_KEY_ALIAS")
    val releaseKeyPassword = System.getenv("REDLINE_ANDROID_KEY_PASSWORD")
    val hasReleaseSigningCredentials = listOf(
        releaseKeystoreBase64, releaseKeystorePassword, releaseKeyAlias, releaseKeyPassword,
    ).all { !it.isNullOrBlank() }

    if (hasReleaseSigningCredentials) {
        signingConfigs {
            create("release") {
                // Decoded once per build into the build directory, never
                // committed and never logged: this is the upload key, kept
                // distinct from the Play App Signing key it uploads to.
                val decodedKeystore = layout.buildDirectory.file("redline-release.keystore").get().asFile
                decodedKeystore.parentFile.mkdirs()
                decodedKeystore.writeBytes(Base64.getDecoder().decode(releaseKeystoreBase64))
                storeFile = decodedKeystore
                storePassword = releaseKeystorePassword
                keyAlias = releaseKeyAlias
                keyPassword = releaseKeyPassword
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            if (hasReleaseSigningCredentials) {
                signingConfig = signingConfigs.getByName("release")
            }
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    kotlinOptions {
        jvmTarget = "17"
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    composeOptions {
        kotlinCompilerExtensionVersion = "1.5.14"
    }

    packaging {
        resources {
            excludes += "/META-INF/{AL2.0,LGPL2.1}"
        }
        jniLibs {
            // Current devices such as the Pixel 9 use 16KB memory pages, and
            // Android warns on every launch when a bundled library is packed
            // for 4KB. Storing the libraries uncompressed and page-aligned is
            // what makes the alignment survive packaging; linking them for
            // 16KB is necessary but not sufficient on its own.
            useLegacyPackaging = false
        }
    }
}

dependencies {
    // The shared Go core, built by scripts/build-mobile-core.sh.
    implementation(files("libs/redlinecore.aar"))

    implementation("androidx.core:core-ktx:1.13.1")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.8.4")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.8.4")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.8.4")
    implementation("androidx.activity:activity-compose:1.9.1")
    implementation(platform("androidx.compose:compose-bom:2024.09.02"))
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.ui:ui-graphics")
    implementation("androidx.compose.ui:ui-tooling-preview")
    implementation("androidx.compose.material3:material3")
    implementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.6.3")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.8.1")
    implementation(platform("com.google.firebase:firebase-bom:33.7.0"))
    implementation("com.google.firebase:firebase-messaging")

    // Keystore-backed storage for the API token, which grants full access.
    implementation("androidx.security:security-crypto:1.1.0-alpha06")

    // Camera and barcode scanning for QR pairing.
    //
    // CameraX 1.4+ is required for 16KB memory pages: 1.3.x shipped a
    // libimage_processing_util_jni.so linked for 4KB, which current devices
    // such as the Pixel 9 reject as incompatible.
    implementation("androidx.camera:camera-camera2:1.4.2")
    implementation("androidx.camera:camera-lifecycle:1.4.2")
    implementation("androidx.camera:camera-view:1.4.2")

    // The Play Services variant rather than the bundled one. Both recognise
    // barcodes entirely on the device -- a pairing credential is never sent to
    // a cloud recogniser either way -- but this variant keeps the model in
    // Play Services instead of bundling libbarhopper_v3.so, which is not 16KB
    // aligned and is not something this project can rebuild. It also drops
    // several megabytes from the APK.
    implementation("com.google.android.gms:play-services-mlkit-barcode-scanning:18.3.1")

    testImplementation("junit:junit:4.13.2")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.8.1")

    // On-device tests: the QR decoder and the Keystore both need a real device.
    androidTestImplementation(platform("androidx.compose:compose-bom:2024.09.02"))
    androidTestImplementation("androidx.test.ext:junit:1.2.1")
    // Renders composables on device so a screen state can be asserted and
    // photographed without needing a paired desktop behind it.
    androidTestImplementation("androidx.compose.ui:ui-test-junit4")
    // Provides the empty activity the Compose test rule launches into.
    debugImplementation("androidx.compose.ui:ui-test-manifest")
    androidTestImplementation("androidx.test:runner:1.6.1")

    debugImplementation("androidx.compose.ui:ui-tooling")
}

/**
 * Fails the build when the bundled Go core is older than its source.
 *
 * The app links a compiled AAR, not the Go source, so editing mobile/core and
 * forgetting to rebuild produces an app that reads fields the native library
 * never emits. That has happened: `banked_resets` was added, every test on both
 * sides passed, and the row was missing on a real phone until the built .so was
 * grepped and found not to contain the string at all.
 *
 * Nothing else catches it. The AAR is gitignored, so a fresh checkout has none
 * and CI never builds this module, which leaves the mistake purely local and
 * silent.
 */
val checkCoreFreshness by tasks.registering {
    group = "verification"
    description = "Fails if mobile/core is newer than the bundled redlinecore.aar."

    val aar = layout.projectDirectory.file("libs/redlinecore.aar").asFile
    val coreDir = rootProject.layout.projectDirectory.dir("../../mobile/core").asFile
    val buildScript = "scripts/build-mobile-core.sh"

    // Declared so Gradle can skip the task when neither side has changed.
    //
    // The AAR is registered as an optional file collection rather than
    // inputs.file: a missing AAR is the case this task exists to explain, and
    // inputs.file rejects it during configuration with a plumbing error before
    // doLast can say anything useful.
    inputs.dir(coreDir).withPropertyName("goCore").withPathSensitivity(PathSensitivity.RELATIVE)
    inputs.files(project.files(aar)).withPropertyName("coreAar")
        .withPathSensitivity(PathSensitivity.RELATIVE)
        .optional()

    doLast {
        if (!aar.exists()) {
            throw GradleException(
                "The Go core has not been built.\n" +
                    "  Run: ./$buildScript android && cp mobile/build/redlinecore.aar mobile/android/app/libs/"
            )
        }

        // Only .go files matter: a change to a test fixture or a README beside
        // the core does not alter the compiled library.
        val newest = coreDir.walkTopDown()
            .filter { it.isFile && it.extension == "go" && !it.name.endsWith("_test.go") }
            .maxByOrNull { it.lastModified() }
            ?: return@doLast

        if (newest.lastModified() > aar.lastModified()) {
            throw GradleException(
                "The bundled Go core is stale: ${newest.name} is newer than redlinecore.aar.\n" +
                    "  The app would run against the previous native library, so a field added to\n" +
                    "  mobile/core would be missing at runtime with every test still passing.\n" +
                    "  Run: ./$buildScript android && cp mobile/build/redlinecore.aar mobile/android/app/libs/"
            )
        }
    }
}

// Runs before compilation, so the failure arrives before a stale build is
// installed rather than after someone notices a missing value on a phone.
tasks.named("preBuild") { dependsOn(checkCoreFreshness) }

/**
 * Fails the build when a declaration is referenced only by its own tests.
 *
 * This is the bug shape that recurred four times in the relay work, each time
 * shipping green: relayClient() was written and never called, nine Transport.kt
 * helpers were kept alive solely by their tests, CoreClientHolder.transport was
 * written on every dial and read by nothing, and a UsageSource seam let a source
 * under-report by taking a default. Every one of them had passing tests.
 *
 * An unused branch that looks tested is worse than an absent one, because it
 * reads as covered. The Kotlin compiler does not warn on unused internal
 * declarations, so nothing caught these.
 *
 * Deliberately narrow: it checks declarations in the app's own package that no
 * main-source file mentions. Compose entry points, serializable models and
 * anything reached by reflection or the framework are exempt, because "no
 * caller in main" is normal for those and a guard that cries wolf gets muted.
 */
val checkNoTestOnlyDeclarations by tasks.registering {
    group = "verification"
    description = "Fails if a declaration is referenced only from tests."

    val mainDir = layout.projectDirectory.dir("src/main/java/com/croutoncreations/redline").asFile
    val testDir = layout.projectDirectory.dir("src/test/java/com/croutoncreations/redline").asFile

    inputs.dir(mainDir).withPropertyName("mainSources").withPathSensitivity(PathSensitivity.RELATIVE)
    inputs.dir(testDir).withPropertyName("testSources").withPathSensitivity(PathSensitivity.RELATIVE)

    doLast {
        val mainFiles = mainDir.walkTopDown().filter { it.isFile && it.extension == "kt" }.toList()
        val testFiles = testDir.walkTopDown().filter { it.isFile && it.extension == "kt" }.toList()
        if (mainFiles.isEmpty() || testFiles.isEmpty()) return@doLast

        val mainText = mainFiles.associateWith { it.readText() }
        val testText = testFiles.joinToString("\n") { it.readText() }

        // Top-level functions only. Classes and properties have too many
        // legitimate framework-only references to judge this way.
        val declaration = Regex("""^(?:internal |private )?fun ([a-z][A-Za-z0-9_]*)\s*\(""", RegexOption.MULTILINE)

        val offenders = mutableListOf<String>()
        for ((file, text) in mainText) {
            for (match in declaration.findAll(text)) {
                val name = match.groupValues[1]
                // Composables and lifecycle overrides are called by the
                // framework, never by name from our own sources.
                if (name.startsWith("on") || name == "main") continue
                val calledInMain = mainText.any { (other, otherText) ->
                    val body = if (other == file) otherText.replace(match.value, "") else otherText
                    body.contains("$name(")
                }
                if (calledInMain) continue
                if (!testText.contains("$name(")) continue
                offenders += "${file.name}: $name"
            }
        }

        if (offenders.isNotEmpty()) {
            throw GradleException(
                "These declarations are referenced only by tests:\n" +
                    offenders.joinToString("\n") { "  $it" } +
                    "\n\nEither wire them into the app or delete them. Code kept alive by its\n" +
                    "own tests reads as covered while doing nothing, which is how the relay\n" +
                    "fallback shipped missing four separate times."
            )
        }
    }
}

tasks.named("check") { dependsOn(checkNoTestOnlyDeclarations) }
