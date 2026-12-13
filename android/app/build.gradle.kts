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
    testImplementation(libs.junit)
}
