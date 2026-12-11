plugins {
    id("com.android.application")
}

// The remote's backend is the Go program in ../cmd/rtv-app, built as a static linux binary per ABI
// and packaged as lib/<abi>/librtv.so so Android installs it as an executable file.
val goAbis = mapOf(
    "arm64-v8a" to mapOf("GOARCH" to "arm64"),
    "armeabi-v7a" to mapOf("GOARCH" to "arm", "GOARM" to "7"),
    "x86_64" to mapOf("GOARCH" to "amd64"),
    "x86" to mapOf("GOARCH" to "386"),
)
val appVersion = (findProperty("rtvVersion") as String?)?.removePrefix("v") ?: "0.2.1"
val repoRoot = rootDir.parentFile
val goLibsDir = layout.buildDirectory.dir("go-jni")
val goBuildTasks = goAbis.map { (abi, goEnv) ->
    tasks.register<Exec>("buildGo-$abi") {
        val out = goLibsDir.map { it.file("$abi/librtv.so") }
        workingDir = repoRoot
        inputs.files(fileTree(repoRoot) { include("go.mod", "go.sum", "cmd/**", "internal/**", "web/**") })
            .withPropertyName("goSources")
        inputs.property("version", appVersion)
        outputs.file(out)
        environment("CGO_ENABLED", "0")
        environment("GOOS", "linux")
        goEnv.forEach { (k, v) -> environment(k, v) }
        commandLine("go", "build", "-trimpath", "-ldflags=-s -w -X github.com/sergey-telpuk/rtv/internal/version.Version=$appVersion", "-o", out.get().asFile.absolutePath, "./cmd/rtv-app")
    }
}

val appVersionCode = appVersion.split(".").map { it.takeWhile(Char::isDigit).ifEmpty { "0" }.toInt() }
    .let { (it + listOf(0, 0, 0)).take(3) }
    .let { (major, minor, patch) -> major * 10000 + minor * 100 + patch }

android {
    namespace = "io.github.sergeytelpuk.rtv"
    compileSdk = 35

    defaultConfig {
        applicationId = "io.github.sergeytelpuk.rtv"
        minSdk = 26
        targetSdk = 35
        versionCode = appVersionCode
        versionName = appVersion
    }

    // Without RTV_KEYSTORE the APK is signed with the public key in this directory, so every build
    // (local or CI) can update the previous install. Set RTV_KEYSTORE* to sign with a private key.
    signingConfigs {
        create("release") {
            storeFile = file(System.getenv("RTV_KEYSTORE") ?: "rtv-public.jks")
            storePassword = System.getenv("RTV_KEYSTORE_PASSWORD") ?: "rtv-remote"
            keyAlias = System.getenv("RTV_KEY_ALIAS") ?: "rtv"
            keyPassword = System.getenv("RTV_KEY_PASSWORD") ?: "rtv-remote"
            // Sign with every scheme: some vendor installers (MIUI) reject v2-only APKs as "invalid".
            enableV1Signing = true
            enableV2Signing = true
            enableV3Signing = true
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            signingConfig = signingConfigs.getByName("release")
        }
    }

    sourceSets {
        getByName("main") {
            jniLibs.srcDir(goLibsDir)
        }
    }

    packaging {
        jniLibs {
            // Extract librtv.so to nativeLibraryDir: it is executed, not loaded.
            useLegacyPackaging = true
            keepDebugSymbols += "**/librtv.so"
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    lint {
        checkReleaseBuilds = false
        abortOnError = false
    }
}

tasks.named("preBuild") {
    dependsOn(goBuildTasks)
}
