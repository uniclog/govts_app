import java.util.Properties

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}

android {
    namespace = "io.uniclog.sonoryx.app"
    // Compose 1.13 requires API 37.1 (minCompileSdk in its AAR metadata).
    compileSdk {
        version = release(37) { minorApiLevel = 1 }
    }

    defaultConfig {
        applicationId = "io.uniclog.sonoryx.app"
        minSdk = 26
        targetSdk = 37
        // A release passes -PversionName=1.2.3 (from the tag); Studio builds stay 0.1.0.
        val release = providers.gradleProperty("versionName").orNull
        versionName = release ?: "0.1.0"
        versionCode = release?.let(::versionCodeOf) ?: 1
    }

    // Release signing from keystore.properties (not in version control):
    // storeFile=..., storePassword=..., keyAlias=..., keyPassword=...
    // Without the file the release build stays unsigned; CI signs it later
    // with apksigner (see .github/workflows/release.yml).
    val signing = rootProject.file("keystore.properties").takeIf { it.exists() }?.let { file ->
        Properties().apply { file.inputStream().use { load(it) } }
    }
    if (signing != null) {
        signingConfigs.create("release") {
            storeFile = rootProject.file(signing.getProperty("storeFile"))
            storePassword = signing.getProperty("storePassword")
            keyAlias = signing.getProperty("keyAlias")
            keyPassword = signing.getProperty("keyPassword")
        }
    }

    buildTypes {
        release {
            if (signing != null) signingConfig = signingConfigs.getByName("release")
            isMinifyEnabled = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
    }

    // Go and libwebrtc are native: one APK per ABI is about a quarter of the
    // universal one. Phones take arm64-v8a; the emulator x86_64.
    splits {
        abi {
            isEnable = true
            reset()
            include("arm64-v8a", "armeabi-v7a", "x86_64")
            isUniversalApk = true
        }
    }
}

dependencies {
    // Sonoryx SDK: npm run build:android in the repository root builds it and
    // puts sonoryx.aar here (or take it from android-sdk.zip of a release).
    implementation(files("libs/sonoryx.aar"))

    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.androidx.lifecycle.process)
    implementation(platform(libs.androidx.compose.bom))
    implementation(libs.androidx.compose.ui)
    implementation(libs.androidx.compose.ui.tooling.preview)
    implementation(libs.androidx.compose.material3)
    implementation(libs.kotlinx.serialization.json)
    // libwebrtc for screens (view and share); the SDK only signals.
    implementation(libs.webrtc.android)
    testImplementation(libs.junit)
    debugImplementation(libs.androidx.compose.ui.tooling)
}

// 1.2.3 -> 1_002_003: every release tag gets a larger code than the last one.
fun versionCodeOf(name: String): Int {
    val parts = name.split('.').map { it.toIntOrNull() ?: error("versionName must look like 1.2.3, got '$name'") }
    require(parts.size == 3 && parts.all { it in 0..999 }) { "versionName must look like 1.2.3, got '$name'" }
    return parts[0] * 1_000_000 + parts[1] * 1_000 + parts[2]
}
