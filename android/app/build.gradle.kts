plugins {
    alias(libs.plugins.android.application)
}

android {
    namespace = "app.kuchiyose"
    compileSdk = 37

    defaultConfig {
        applicationId = "app.kuchiyose"
        minSdk = 35
        targetSdk = 37
        versionCode = 1
        versionName = "0.1.0"
    }

    buildTypes {
        release {
            // R8 でコードと使わない部品を削る。署名はここではしない(リリースの workflow で行う)。
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"))
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

dependencies {
    implementation(libs.androidx.activity)
    implementation(libs.androidx.camera.core)
    implementation(libs.androidx.camera.camera2)
    implementation(libs.androidx.camera.lifecycle)
    implementation(libs.androidx.camera.view)
    // Google Play 開発者サービスから読み取りのモデルを読み込む版(APK に入れる版より小さい)。
    implementation(libs.mlkit.barcode)
    // 表紙の撮影。撮影・四隅の検出・手での直し・歪みの補正の画面ごと Google Play 開発者サービスから読み込む。
    implementation(libs.mlkit.document.scanner)
    testImplementation(libs.junit)
}
